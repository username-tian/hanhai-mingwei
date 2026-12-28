//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

// Package gateway is the one place a model call goes through: it decides who
// may use a model and whether they have quota left, makes the call, and keeps
// the count of what it used. The count feeds the next quota check and the audit
// record.
//
// Service is the deciding and the counting. Call and Record are handed a
// target that internal/modelconfig resolved and the function that makes the
// call, and answer the call's own error or a gateway refusal; the usage report
// and the quotas are what an administrator reads and sets. The HTTP server in
// this package is how the rest of the deployment reaches it: it resolves the
// target, runs the provider's driver itself, and keeps the provider's
// credential to itself.
package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// Kind is what a caller does with a model. It names the audit operation of
// the call, "model.<kind>", and tells calls of one model type apart in usage.
type Kind string

const (
	KindChat   Kind = "chat"
	KindEmbed  Kind = "embed"
	KindRerank Kind = "rerank"
	KindASR    Kind = "asr"
	KindTTS    Kind = "tts"
	KindOCR    Kind = "ocr"
	KindDecide Kind = "decide"
	// KindParseFile parses a document into layout and text. It is kept under
	// its own name: a document parser is whichever model its catalog says
	// parses documents, not one model type.
	KindParseFile Kind = "parse_file"
	// KindRelay is one HTTP request the gateway makes to the provider's
	// instance for a caller, whose protocol no other kind carries whole. It
	// counts as a call and as nothing else: no tokens are read off it. A
	// request that reads the result of a task a relay gave the provider is a
	// poll of it: recorded as a poll, and counted as no call.
	KindRelay Kind = "relay"
)

// recordTimeout bounds the writing of a call's record once the call is over.
const recordTimeout = 10 * time.Second

// KindOf names the kind of call a model type serves. A vision model is spoken
// to like a chat model, so both are a chat call. A type with no kind of call
// of its own gives "".
func KindOf(modelType entity.ModelType) Kind {
	switch modelType {
	case entity.ModelTypeChat, entity.ModelTypeImage2Text:
		return KindChat
	case entity.ModelTypeEmbedding:
		return KindEmbed
	case entity.ModelTypeRerank:
		return KindRerank
	case entity.ModelTypeSpeech2Text:
		return KindASR
	case entity.ModelTypeTTS:
		return KindTTS
	case entity.ModelTypeOCR:
		return KindOCR
	case entity.ModelTypeDecision:
		return KindDecide
	default:
		return ""
	}
}

// Request is what a call asked of the model beyond using it. The audit record
// of the call keeps it.
type Request struct {
	// Thinking says whether the request switched the model's deep thinking on
	// or off. nil when the request said nothing and the model's own default
	// applies.
	Thinking *bool
	// Poll says the call is the reading of the result of a call made before, as
	// a parser that answers a document later is asked for the task it was
	// given. It is authorized and recorded like any call, and the quotas are
	// not read for it: the call that gave the provider the task was the one
	// counted. The relay sets it for a request it has verified is that reading;
	// nothing else does.
	Poll bool
	// Detail is what a kind of call has to say for itself in its audit record,
	// beyond the counts every call is recorded with: a relay names the request
	// it made and the status the provider answered. nil adds nothing.
	Detail map[string]any
}

// Service is the model gateway over the metadata database. Its calendar is the
// server's: quota days and months are cut on it.
type Service struct {
	db  *gorm.DB
	now func() time.Time
	// loc is the calendar the days and months follow. nil is the server's.
	loc *time.Location
}

// New creates the gateway. A nil db selects the metadata database.
func New(db *gorm.DB) *Service {
	if db == nil {
		db = dao.DB
	}
	return &Service{db: db, now: time.Now, loc: time.Now().Location()}
}

// location is the calendar the gateway counts on.
func (s *Service) location() *time.Location {
	if s.loc != nil {
		return s.loc
	}
	return time.Local
}

// Authorize reports whether caller may use target at all. A model without an
// allow list is everyone's; with one, it is for the listed users only.
//
// Two callers are not held by the list. The owner and the admins of the team
// that owns the configuration manage the models, so they use what they
// configured. A caller without a user is a service acting for a resource's
// team, and access to that resource was settled before.
func (s *Service) Authorize(ctx context.Context, caller modelconfig.Caller, target *modelconfig.Target) error {
	if target == nil {
		return ErrModelNotFound
	}
	allow := target.AllowUsers
	if len(allow) == 0 {
		return nil
	}
	userID := strings.TrimSpace(caller.UserID)
	// A service-level caller was authorized to the resource it acts for.
	if userID == "" {
		return nil
	}
	if slices.Contains(allow, userID) {
		return nil
	}
	manages, err := permission.TeamAdmin(ctx, s.db, userID, target.TenantID)
	if err != nil {
		return unavailable("read whether user %s administers team %s: %w", userID, target.TenantID, err)
	}
	if manages {
		return nil
	}
	return refuse(ErrModelNotAllowed, "user %s is not on the allow list of model %q", userID, target.ModelName)
}

// Call makes a model call the one way there is: it authorizes the caller,
// checks the quotas, makes the call, and records what it used. A call that
// fails is recorded too, as failed. The error is the call's own, or the
// refusal that kept the call from being made. request says what the call asked
// of the model, for the record.
func (s *Service) Call(ctx context.Context, caller modelconfig.Caller, target *modelconfig.Target, kind Kind, request Request, invoke func(ctx context.Context) (common.ModelUsage, error)) error {
	if err := s.Authorize(ctx, caller, target); err != nil {
		return err
	}
	if !request.Poll {
		if err := s.CheckQuota(ctx, caller, target); err != nil {
			return err
		}
	}
	if invoke == nil {
		return errors.New("gateway: a call needs the function that makes it")
	}
	start := s.now()
	usage, callErr := invoke(ctx)
	if callErr != nil && usage.ErrorMessage == "" {
		usage.ErrorMessage = callErr.Error()
	}
	recordCtx, cancelRecord := recordContext(ctx)
	defer cancelRecord()
	if err := s.record(recordCtx, caller, target, kind, request, usage, s.now().Sub(start), callErr); err != nil {
		// The call is over and its outcome stands. A count that could not be
		// written is reported here, not turned into a failure of the call,
		// which the caller would retry and pay for twice.
		common.Error("A model call could not be recorded", err,
			zap.String("model", target.ModelID), zap.String("kind", string(kind)))
	}
	return callErr
}

// recordContext is what a call is recorded under. A caller that stopped
// waiting cancelled the call's context, but what the call spent was spent: the
// record is still written, under the caller's identity, and on its own clock.
func recordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
}

// Record counts a call that was already made: it adds the usage and writes
// the audit event. Call does this for a call it made; Record is for a caller
// that made the call itself. request says what the call asked of the model.
func (s *Service) Record(ctx context.Context, caller modelconfig.Caller, target *modelconfig.Target, request Request, usage common.ModelUsage, elapsed time.Duration, succeeded bool) error {
	if target == nil {
		return ErrModelNotFound
	}
	var failure error
	if !succeeded {
		failure = errCallFailed
	}
	return s.record(ctx, caller, target, KindOf(target.ModelType), request, usage, elapsed, failure)
}

// errCallFailed stands for a call that failed and whose failure the caller
// kept to itself.
var errCallFailed = errors.New("the call failed")

func (s *Service) record(ctx context.Context, caller modelconfig.Caller, target *modelconfig.Target, kind Kind, request Request, usage common.ModelUsage, elapsed time.Duration, callErr error) error {
	succeeded := callErr == nil
	team, user, model := scope(caller, target)
	// A model type with no kind of call of its own is kept under its own name.
	// A poll is kept under a name of its own, where it is counted as a poll and
	// as no call.
	usageType := string(kind)
	switch {
	case request.Poll:
		usageType = relayPollUsage
	case usageType == "":
		usageType = target.ModelType.String()
	}
	if err := s.addUsage(ctx, entity.ModelUsage{
		TenantID: team, UserID: user, ModelID: model,
		ModelName: target.ModelName, ProviderName: target.ProviderName, ModelType: usageType,
		Hour: s.hourOf(s.now()), Succeeded: succeeded,
		Calls:            1,
		PromptTokens:     int64(usage.InputTokens),
		CompletionTokens: int64(usage.OutputTokens),
		TotalTokens:      countedTokens(usage),
		ElapsedMS:        elapsed.Milliseconds(),
	}); err != nil {
		return unavailable("record the call: %w", err)
	}

	detail := map[string]any{
		"model_name":        target.ModelName,
		"provider_name":     target.ProviderName,
		"model_type":        usageType,
		"prompt_tokens":     usage.InputTokens,
		"completion_tokens": usage.OutputTokens,
		"total_tokens":      countedTokens(usage),
		"elapsed_ms":        elapsed.Milliseconds(),
		"succeeded":         succeeded,
	}
	failureCode := ""
	if !succeeded {
		failureCode = "model_call_failed"
		detail["error"] = failureCode
	}
	if request.Poll {
		detail["poll"] = true
	}
	if kind == KindChat {
		// What this request asked of the model, and whether the model could
		// give it. A request that said nothing leaves thinking out.
		if request.Thinking != nil {
			detail["thinking"] = *request.Thinking
		}
		detail["thinking_supported"] = target.Capabilities.Thinking.Supported
	}
	// 工单 P0-1: 模型审计字段白名单——上面的显式字段，加上中继调用的路由
	// 元数据（方法/路径/上游状态码）就是全部；调用方自带的其余 request.Detail
	// （提示词、回答正文等）一律不进审计。
	for _, name := range []string{"relay_method", "relay_path", "upstream_status", "parse_mode"} {
		if value, ok := request.Detail[name]; ok {
			detail[name] = value
		}
	}
	operation := "model." + string(kind)
	if kind == "" {
		operation = "model.call"
	}
	audit.Record(audit.Event{
		Category:     audit.CategoryModel,
		Operation:    operation,
		UserID:       user,
		TenantID:     team,
		DurationMS:   elapsed.Milliseconds(),
		StatusCode:   auditStatus(callErr),
		Error:        failureCode,
		ResourceKind: string(permission.ResourceKindModel),
		ResourceID:   target.ModelID,
		Detail:       audit.DetailOf(detail),
	})
	return nil
}

// auditStatus is the status the audit record keeps for a call, the way it
// keeps the status of a request: 200 for a call the model answered, and for
// one that failed the status the provider answered with, or 502 when it failed
// without one.
func auditStatus(callErr error) int {
	if callErr == nil {
		return http.StatusOK
	}
	var status *modelModule.APIStatusError
	if errors.As(callErr, &status) && status.Status > 0 {
		return status.Status
	}
	return http.StatusBadGateway
}

// hourOf is the usage row a call at now adds to: the start of the hour it fell
// in on the gateway's calendar, as a UTC instant.
//
// Quota days and months are cut on that calendar, and its days and months
// start on the hour, so every row lies inside one day and one month of it.
// The hour is what a call at 23:30 and one at 00:30 the next morning are told
// apart by, wherever the server keeps its clock.
func (s *Service) hourOf(now time.Time) time.Time {
	local := now.In(s.location())
	return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, local.Location()).UTC()
}

// dayOf is the local midnight of the day a moment falls in on the gateway's
// calendar.
func (s *Service) dayOf(moment time.Time) time.Time {
	local := moment.In(s.location())
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
}

// scope is the team, the user and the model a call is accounted to. A caller
// without a team of its own is counted against the team that owns the model.
func scope(caller modelconfig.Caller, target *modelconfig.Target) (team, user, model string) {
	team, user = strings.TrimSpace(caller.TenantID), strings.TrimSpace(caller.UserID)
	if team == "" {
		team = strings.TrimSpace(target.TenantID)
	}
	return team, user, target.ModelID
}

// countedTokens is what a call spent in tokens. A driver that reports no
// total still reports the two halves, and they are what was spent.
func countedTokens(usage common.ModelUsage) int64 {
	if usage.TotalTokens > 0 {
		return int64(usage.TotalTokens)
	}
	return int64(usage.InputTokens) + int64(usage.OutputTokens)
}
