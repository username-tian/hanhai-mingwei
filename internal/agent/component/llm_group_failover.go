//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package component

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/agent/chat"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
)

// chatGroupFailover carries what the invocation of a model group needs to
// fail over to its next member: the reference as the canvas named it, and the
// team the group belongs to. A reference that is no group makes the failover
// helpers collapse to a single attempt. No member is resolved here: every
// attempt asks the gateway which member serves the group now, as every other
// model call asks it for a model.
type chatGroupFailover struct {
	modelRef string
	tenantID string
}

// chatTarget is one attempt at a chat call: the request the invoker takes,
// and the identity of the group member behind it. The identity is what a
// failover flip retires, and only a member of a group has one.
type chatTarget struct {
	req      ChatInvokeRequest
	memberID string
}

// resolveChatTarget resolves fo.modelRef to the group member the gateway
// picks now and points the request at that member, so the invoker calls
// exactly the member whose identity the attempt carries. Messages and
// sampling parameters are carried over unchanged; a reference that is no
// group is the request as it is.
func resolveChatTarget(ctx context.Context, fo chatGroupFailover, req ChatInvokeRequest) (chatTarget, error) {
	memberRef, memberID, err := groupMember(ctx, entity.ModelTypeChat, fo.modelRef)
	if err != nil {
		return chatTarget{}, err
	}
	attempt := req
	attempt.ModelName = memberRef
	return chatTarget{req: attempt, memberID: memberID}, nil
}

// invokeChatWithGroupFailover runs one chat invocation with model group
// failover: a retryable failure flips the member that served it inactive and
// the group is resolved again for the next member. Non-group references
// collapse to a single attempt (nothing is flipped for them). It returns the
// response together with the request of the member that served it, so a
// caller that re-invokes stays on the member that produced the result.
func invokeChatWithGroupFailover(
	ctx context.Context,
	db *gorm.DB,
	fo chatGroupFailover,
	inv ChatInvoker,
	req ChatInvokeRequest,
	canRetry func(error) bool,
) (*ChatInvokeResponse, ChatInvokeRequest, error) {
	usedReq := req
	var resp *ChatInvokeResponse
	err := dao.InvokeWithGroupFailover(ctx, db, fo.tenantID, entity.ModelTypeChat, fo.modelRef,
		func(ctx context.Context) (chatTarget, error) { return resolveChatTarget(ctx, fo, req) },
		nil,
		func(ctx context.Context, attempt chatTarget) error {
			var ierr error
			resp, ierr = inv.Invoke(ctx, db, attempt.req)
			if ierr == nil {
				usedReq = attempt.req
			}
			return ierr
		},
		func(t chatTarget) string { return t.memberID },
		canRetry,
	)
	return resp, usedReq, err
}

// streamChatWithGroupFailover performs one streaming chat invocation with
// model group failover. onDelta delivers one streaming delta to its
// destination; emit delivers a whole response when the invoker is not a
// StreamingInvoker. Returning an error from either aborts the current
// attempt. Failover only happens while nothing was delivered: once output
// reached the caller the output cannot be replayed on another model, so the
// error surfaces as-is.
func streamChatWithGroupFailover(
	ctx context.Context,
	db *gorm.DB,
	fo chatGroupFailover,
	inv ChatInvoker,
	req ChatInvokeRequest,
	onDelta func(delta string, isThink bool) error,
	emit func(thinking, content string) error,
) (*ChatInvokeResponse, ChatInvokeRequest, error) {
	delivered := false
	usedReq := req
	var resp *ChatInvokeResponse
	err := dao.InvokeWithGroupFailover(ctx, db, fo.tenantID, entity.ModelTypeChat, fo.modelRef,
		func(ctx context.Context) (chatTarget, error) { return resolveChatTarget(ctx, fo, req) },
		nil,
		func(ctx context.Context, attempt chatTarget) error {
			delivered = false
			var ierr error
			if streamer, ok := inv.(chat.StreamingInvoker); ok {
				resp, ierr = streamer.Stream(ctx, db, attempt.req, func(delta string, isThink bool) error {
					if derr := onDelta(delta, isThink); derr != nil {
						return derr
					}
					if delta != "" {
						delivered = true
					}
					return nil
				})
			} else {
				resp, ierr = inv.Invoke(ctx, db, attempt.req)
				if ierr == nil && resp != nil {
					if derr := emit(resp.Thinking, resp.Content); derr != nil {
						return derr
					}
					delivered = true
				}
			}
			if ierr == nil {
				usedReq = attempt.req
			}
			return ierr
		},
		func(t chatTarget) string { return t.memberID },
		func(error) bool { return !delivered },
	)
	return resp, usedReq, err
}

// agentModelGroup carries what an Agent needs to fail over its chat model
// across the members of a model group: the reference as the canvas named it,
// the team it belongs to and the handle its members are retired through.
type agentModelGroup struct {
	modelRef string
	tenantID string
	db       *gorm.DB
}

// groupFailoverChatModel wraps the Agent's ReAct chat model with model group
// failover: when the current member's model call fails retryably, it flips
// the member inactive in the group and retries the next active member with a
// freshly resolved, freshly tool-bound chat model. Non-streaming Generate
// reuses dao.InvokeWithGroupFailover; Stream reuses it inside the goroutine
// that feeds a pipe, because the reader outlives the call, and only flips
// while no delta reached the caller.
type groupFailoverChatModel struct {
	inner model.ToolCallingChatModel // current member, tool-bound when tools were applied
	// memberID is the tenant-model ID of the member behind inner: the group
	// member this wrapper would invoke right now, and the one the failover
	// flip retires.
	memberID string
	group    agentModelGroup
	// build resolves the group again and builds the next member's chat model,
	// reporting the member as the gateway did.
	build func(ctx context.Context) (*models.EinoChatModel, *models.ModelInfo, error)
	tools []*schema.ToolInfo
	mu    sync.Mutex
}

func newGroupFailoverChatModel(
	inner model.ToolCallingChatModel,
	memberID string,
	group agentModelGroup,
	build func(ctx context.Context) (*models.EinoChatModel, *models.ModelInfo, error),
) *groupFailoverChatModel {
	return &groupFailoverChatModel{inner: inner, memberID: memberID, group: group, build: build}
}

// member reports the tenant-model ID of the member a new invocation would
// use.
func (w *groupFailoverChatModel) member() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.memberID
}

func (w *groupFailoverChatModel) current() model.ToolCallingChatModel {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.inner
}

func (w *groupFailoverChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := w.current().WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &groupFailoverChatModel{
		inner:    bound,
		memberID: w.member(),
		group:    w.group,
		build:    w.build,
		tools:    tools,
	}, nil
}

// failoverCanRetry reports whether a failed member invocation should flip it
// inactive and replay on the next member. A rejected payload (HTTP 4xx other
// than the transient 408/429 and the member-health 401/402/403) fails
// identically on any member, so it must not flip one. Neither must the
// gateway's refusal of the caller: a caller that may not use the model, or
// has no quota left, is not served by another member, and retiring a healthy
// member for it would be a false kill. It intentionally does not reuse
// service.AuxChatFailoverCanRetry to avoid importing the service package from
// the agent component.
func failoverCanRetry(err error) bool {
	return err != nil && !refusal(err) && !models.IsRequestRejected(err)
}

func (w *groupFailoverChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	var msg *schema.Message
	err := dao.InvokeWithGroupFailover(ctx, w.group.db, w.group.tenantID, entity.ModelTypeChat, w.group.modelRef,
		func(context.Context) (model.ToolCallingChatModel, error) { return w.current(), nil },
		func(ctx context.Context) (model.ToolCallingChatModel, error) { return w.rebuildMember(ctx) },
		func(ctx context.Context, member model.ToolCallingChatModel) error {
			var gerr error
			msg, gerr = member.Generate(ctx, input, opts...)
			return gerr
		},
		func(model.ToolCallingChatModel) string { return w.member() },
		failoverCanRetry)
	return msg, err
}

func (w *groupFailoverChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		delivered := false
		err := dao.InvokeWithGroupFailover(ctx, w.group.db, w.group.tenantID, entity.ModelTypeChat, w.group.modelRef,
			func(context.Context) (model.ToolCallingChatModel, error) { return w.current(), nil },
			func(ctx context.Context) (model.ToolCallingChatModel, error) { return w.rebuildMember(ctx) },
			func(ctx context.Context, member model.ToolCallingChatModel) error {
				return w.copyModelStream(ctx, member, input, writer, &delivered, opts)
			},
			func(model.ToolCallingChatModel) string { return w.member() },
			func(err error) bool { return !delivered && ctx.Err() == nil && failoverCanRetry(err) },
		)
		if err != nil {
			writer.Send(nil, err)
		}
	}()
	return reader, nil
}

// copyModelStream runs one member's stream attempt and forwards every delta
// to the pipe writer. It resets the delivered flag, so the failover gate
// always reflects the attempt that just failed.
func (w *groupFailoverChatModel) copyModelStream(
	ctx context.Context,
	member model.ToolCallingChatModel,
	input []*schema.Message,
	writer *schema.StreamWriter[*schema.Message],
	delivered *bool,
	opts []model.Option,
) error {
	*delivered = false
	stream, err := member.Stream(ctx, input, opts...)
	if err != nil {
		return err
	}
	defer stream.Close()
	for {
		message, rerr := stream.Recv()
		if errors.Is(rerr, io.EOF) {
			return nil
		}
		if rerr != nil {
			return rerr
		}
		if message == nil {
			continue
		}
		if writer.Send(message, nil) {
			// The caller stopped reading: stop the cascade rather than keep
			// pumping deltas no one will see.
			return context.Canceled
		}
		*delivered = true
	}
}

// rebuildMember resolves the group again and builds the next member's chat
// model, re-binding the tools the ReAct agent applied to the previous
// member. Round accounting and retry configuration are carried over via
// withSwappedModel when the current member sits behind the round limiter.
func (w *groupFailoverChatModel) rebuildMember(ctx context.Context) (model.ToolCallingChatModel, error) {
	built, info, err := w.build(ctx)
	if err != nil {
		return nil, fmt.Errorf("build failover model: %w", err)
	}
	member := model.ToolCallingChatModel(built)
	if w.tools != nil {
		bound, err := member.WithTools(w.tools)
		if err != nil {
			return nil, fmt.Errorf("bind tools on failover model: %w", err)
		}
		member = bound
	}
	if limiter, ok := w.current().(*roundLimitedChatModel); ok {
		member = limiter.withSwappedModel(member, info.Name)
	}
	w.mu.Lock()
	w.inner = member
	w.memberID = info.ID
	w.mu.Unlock()
	return member, nil
}
