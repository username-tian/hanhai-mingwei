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
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/agent/chat"
	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/permission"
)

// The ways a call through the model gateway fails, as the gateway answers
// them, and what the canvas makes of each.
type gatewayFailure struct {
	name string
	// answer is what the gateway answers; unreached is a gateway that could
	// not be asked at all.
	answer    *protocol.Error
	unreached bool
	// refused: the gateway settled the call, so no retry and no other member
	// of a group can change the answer.
	refused bool
	// attempts is how many times a call is made for it: the first, and the
	// retries a failure that may pass gets.
	attempts int
	// failsOver: worth asking another member of a model group.
	failsOver bool
	// rejected: the provider rejected the request itself, so no member of a
	// group would take it either.
	rejected bool
	// sentinel is the gateway's own name for the refusal, when it has one.
	sentinel error
}

func providerAnswered(status int) *protocol.Error {
	answer := protocol.NewError(protocol.CodeProviderError, "the provider answered HTTP %d", status)
	answer.Detail.Status = status
	return answer
}

func gatewayFailures() []gatewayFailure {
	return []gatewayFailure{
		{name: "a model the caller may not use", answer: protocol.NewError(protocol.CodeNotAllowed, "you are not allowed to use this model"),
			refused: true, attempts: 1, sentinel: gateway.ErrModelNotAllowed},
		{name: "a quota that is used up", answer: protocol.NewError(protocol.CodeQuotaExceeded, "the model usage quota is exceeded"), refused: true, attempts: 1, sentinel: gateway.ErrQuotaExceeded},
		{name: "a model that was not saved", answer: protocol.NewError(protocol.CodeNotFound, "the model was not found"), refused: true, attempts: 1, sentinel: gateway.ErrModelNotFound},
		{name: "a gateway that cannot be reached", unreached: true, attempts: 4, failsOver: true, sentinel: gateway.ErrGatewayUnavailable},
		// What the provider answered is not the gateway's refusal: the next
		// call may be served by another instance of the model.
		{name: "a provider that failed the call", answer: providerAnswered(http.StatusInternalServerError), attempts: 4, failsOver: true},
		{name: "a provider that refused the credential", answer: providerAnswered(http.StatusUnauthorized), attempts: 4, failsOver: true},
		// A request the provider rejects is rejected however many times it is
		// made, by whichever member of a group.
		{name: "a provider that rejected the request", answer: providerAnswered(http.StatusBadRequest), attempts: 4, rejected: true},
	}
}

// attemptCountingInvoker counts the calls made on the invoker it wraps.
type attemptCountingInvoker struct {
	ChatInvoker
	calls atomic.Int32
}

func (c *attemptCountingInvoker) Invoke(ctx context.Context, db *gorm.DB, req ChatInvokeRequest) (*ChatInvokeResponse, error) {
	c.calls.Add(1)
	return c.ChatInvoker.Invoke(ctx, db, req)
}

func (c *attemptCountingInvoker) Stream(ctx context.Context, db *gorm.DB, req ChatInvokeRequest, onDelta func(string, bool) error) (*ChatInvokeResponse, error) {
	c.calls.Add(1)
	return c.ChatInvoker.(chat.StreamingInvoker).Stream(ctx, db, req, onDelta)
}

// A refusal of the model gateway's is final, and is recognised as the
// gateway's through everything the call wrapped it in: it is not retried, no
// other member of a group is asked, and the run is answered with it. The
// calls are the production invoker's, against a gateway that answers each
// with the one failure.
func TestAModelGatewayRefusalIsFinal(t *testing.T) {
	request := ChatInvokeRequest{ModelName: "m1", Messages: []schema.Message{{Role: schema.User, Content: "a question"}}}
	for _, tc := range gatewayFailures() {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unreached {
				gatewaytest.Unreachable(t)
			} else {
				gatewaytest.Refusing(t, tc.answer)
			}
			inner := &attemptCountingInvoker{ChatInvoker: &einoChatInvoker{}}
			retrying := newRetryInvoker(inner, 3, time.Millisecond)

			_, err := retrying.Invoke(gatewayRun(), nil, request)
			if err == nil {
				t.Fatal("the call succeeded against a gateway that refuses it")
			}
			if got := int(inner.calls.Load()); got != tc.attempts {
				t.Errorf("the call was made %d times, want %d", got, tc.attempts)
			}
			if refusal(err) != tc.refused {
				t.Errorf("counted as the gateway's refusal = %t, want %t", refusal(err), tc.refused)
			}
			if failoverCanRetry(err) != tc.failsOver {
				t.Errorf("worth asking another member = %t, want %t", failoverCanRetry(err), tc.failsOver)
			}
			if tc.sentinel != nil && !errors.Is(err, tc.sentinel) {
				t.Errorf("the failure no longer matches %v", tc.sentinel)
			}
			if models.IsRequestRejected(err) != tc.rejected {
				t.Errorf("read as a request the provider rejected = %t, want %t", models.IsRequestRejected(err), tc.rejected)
			}

			// A stream is retried by the same rule.
			inner.calls.Store(0)
			if _, err := retrying.Stream(gatewayRun(), nil, request, nil); err == nil {
				t.Fatal("the stream succeeded against a gateway that refuses it")
			}
			if got := int(inner.calls.Load()); got != tc.attempts {
				t.Errorf("the stream was made %d times, want %d", got, tc.attempts)
			}
		})
	}
}

// What the gateway says of a node's model is asked for before the node does
// anything with it. A gateway that cannot say fails the node with its own
// answer: the prompt is not fitted to a window nobody named and sent on. The
// chat invoker is a stub that would answer anything, and is never asked.
func TestANodeFailsWithTheGatewaysAnswerBeforeItCallsTheModel(t *testing.T) {
	for _, tc := range gatewayFailures() {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unreached {
				gatewaytest.Unreachable(t)
			} else {
				gatewaytest.Refusing(t, tc.answer)
			}
			stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok"}}
			previous := getDefaultChatInvoker()
			SetDefaultChatInvoker(stub)
			t.Cleanup(func() { SetDefaultChatInvoker(previous) })

			c := NewLLMComponent(LLMParam{ModelID: stubModelID, UserPrompt: strings.Repeat("x ", 20000)}) // ~40k tokens
			_, err := c.Invoke(stubRun(t), nil, nil)
			if err == nil {
				t.Fatal("the node answered against a gateway that cannot speak of its model")
			}
			failure := client.AsError(err)
			if failure == nil {
				t.Fatalf("Invoke = %v, want the gateway's own answer", err)
			}
			if !tc.unreached && (failure.Code != tc.answer.Code || failure.Message != tc.answer.Message) {
				t.Errorf("the node failed with %q %q, want the gateway's answer %q %q", failure.Code, failure.Message, tc.answer.Code, tc.answer.Message)
			}
			if tc.sentinel != nil && !errors.Is(err, tc.sentinel) {
				t.Errorf("the failure no longer matches %v", tc.sentinel)
			}
			if stub.calls != 0 {
				t.Errorf("the invoker was asked %d times, want none", stub.calls)
			}
		})
	}
}

// Nothing stands in for the gateway: a refusal reaches the caller as it is,
// with nothing asked of the provider.
func TestNoCallReachesAProviderOnceTheGatewayRefusesIt(t *testing.T) {
	g := startModelGateway(t)
	g.seedModel(t, seededModel{ID: parityChatID, Provider: "OpenAI-API-Compatible", ModelName: "vendor-chat", ModelType: entity.ModelTypeChat})
	invoker := &einoChatInvoker{}
	request := ChatInvokeRequest{ModelName: parityChatID, Messages: []schema.Message{{Role: schema.User, Content: "a question"}}}
	// The run belongs to a team the model is not saved for.
	_, err := invoker.Invoke(stateWithTenant("another-team"), nil, request)
	var refusal *client.Error
	if err == nil || !errors.As(err, &refusal) || !errors.Is(err, gateway.ErrModelNotFound) {
		t.Fatalf("Invoke = %v, want the gateway's refusal of the model", err)
	}
	if g.vendor.Hits() != 0 {
		t.Fatalf("the vendor was asked %d times", g.vendor.Hits())
	}
}

// A model is resolved for the run's identity: the one the context carries, or
// else the one the canvas run's state holds. The two never disagree.
func TestAModelIsResolvedForTheRunsIdentity(t *testing.T) {
	identity := func(ctx context.Context) (string, string) {
		return permission.UserIDFromContext(ctx), permission.TenantIDFromContext(ctx)
	}
	run := func(user, team string) context.Context {
		state := canvas.NewCanvasState("run-identity", "task-identity")
		state.Sys["user_id"], state.Sys["tenant_id"] = user, team
		return runtime.WithState(context.Background(), state)
	}
	for _, tc := range []struct {
		name string
		ctx  context.Context
		// wantUser and wantTeam are the identity a model is resolved for; a
		// run without a user is the service acting for the team.
		wantUser, wantTeam string
		mismatch           bool
	}{
		{"no canvas run", context.Background(), "", "", false},
		{"a run of a team, by nobody in particular", run("", "t1"), "", "t1", false},
		{"a run by a user, of the team named by the user", run("u1", ""), "u1", "u1", false},
		{"a run by a user of a team", run("u1", "t1"), "u1", "t1", false},
		{"a context that carries the identity already", permission.WithIdentity(run("u1", "t1"), "u1", "t1"), "u1", "t1", false},
		{"a context that carries it and a run that names none", permission.WithIdentity(run("", ""), "u1", "t1"), "u1", "t1", false},
		{"another user than the context carries", permission.WithIdentity(run("u2", "t1"), "u1", "t1"), "", "", true},
		{"another team than the context carries", permission.WithIdentity(run("u1", "t2"), "u1", "t1"), "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, err := modelContext(tc.ctx)
			if tc.mismatch {
				if !errors.Is(err, permission.ErrIdentityMismatch) {
					t.Fatalf("modelContext = %v, want the identity mismatch", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if gotUser, gotTeam := identity(ctx); gotUser != tc.wantUser || gotTeam != tc.wantTeam {
				t.Errorf("resolved as (%q, %q), want (%q, %q)", gotUser, gotTeam, tc.wantUser, tc.wantTeam)
			}
		})
	}
}

// The identity reaches the gateway: a model is resolved for the user a run's
// state names, and a user who is not of the run's team is refused the team's
// model.
func TestTheGatewaysCallerIsTheRunsOwn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		user    string
		member  bool
		refused bool
	}{
		{"a member of the team", "member-1", true, false},
		{"a user of another team", "outsider-1", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			g.seedModel(t, seededModel{ID: parityChatID, Provider: "OpenAI-API-Compatible", ModelName: "vendor-chat", ModelType: entity.ModelTypeChat})
			if tc.member {
				g.seedMember(t, tc.user)
			}
			_, err := (&einoChatInvoker{}).Invoke(gatewayRunAs(tc.user), nil, ChatInvokeRequest{
				ModelName: parityChatID, Messages: []schema.Message{{Role: schema.User, Content: "a question"}},
			})
			if (err != nil) != tc.refused {
				t.Fatalf("Invoke = %v, refused = %t", err, tc.refused)
			}
			if hits, want := g.vendor.Hits(), map[bool]int{false: 1, true: 0}[tc.refused]; hits != want {
				t.Fatalf("the vendor was asked %d times, want %d", hits, want)
			}
		})
	}
}
