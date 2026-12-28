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

package gateway

import (
	"errors"
	"fmt"
)

// Code names why the gateway refused a call. It is what an API translates;
// the reason that goes with it is for people.
type Code string

const (
	// CodeModelNotFound: the reference names no model the gateway knows.
	CodeModelNotFound Code = "model_not_found"
	// CodeModelNotAllowed: the caller may not use the model.
	CodeModelNotAllowed Code = "model_not_allowed"
	// CodeQuotaExceeded: a quota on the caller, the team or the model is used up.
	CodeQuotaExceeded Code = "quota_exceeded"
	// CodeUnavailable: the gateway could not read what it decides on. The
	// call was not made.
	CodeUnavailable Code = "gateway_unavailable"
	// CodeBadRequest: the request itself is wrong, a body that does not read
	// or a target that names no model. The call was not made.
	CodeBadRequest Code = "bad_request"
)

// Error is a gateway refusal: a stable code, a reason a person can read, and
// the detail behind it. Reasons are English; the API layer translates them.
type Error struct {
	Code Code
	// Reason says what was refused, in words that need no lookup.
	Reason string
	// Quota names the limit a call would break. It is set for ErrQuotaExceeded.
	Quota *QuotaExceeded
	err   error
}

func (e *Error) Error() string {
	if e.err != nil {
		return e.Reason + ": " + e.err.Error()
	}
	return e.Reason
}

// Unwrap returns the underlying failure, such as the store error behind
// ErrGatewayUnavailable.
func (e *Error) Unwrap() error {
	return e.err
}

// Is reports whether both errors carry the same code, so a refusal that
// carries its detail still matches the sentinel.
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && e.Code == other.Code
}

// The gateway's refusals. Compare them with errors.Is and read the detail
// back with errors.As.
var (
	ErrModelNotFound      = &Error{Code: CodeModelNotFound, Reason: "the model was not found"}
	ErrModelNotAllowed    = &Error{Code: CodeModelNotAllowed, Reason: "you are not allowed to use this model"}
	ErrQuotaExceeded      = &Error{Code: CodeQuotaExceeded, Reason: "the model usage quota is exceeded"}
	ErrGatewayUnavailable = &Error{Code: CodeUnavailable, Reason: "the model gateway is unavailable"}
)

// QuotaExceeded says which limit a call would break.
type QuotaExceeded struct {
	// Scope is "team" for a limit on a whole team, or on every team, and
	// "user" for one on the caller alone.
	Scope string
	// TenantID is empty when the limit spans every team.
	TenantID string
	// UserID is empty for a team-wide limit.
	UserID string
	// ModelID is empty when the limit covers every model.
	ModelID string
	// Period is "day" or "month"; Metric is "tokens" or "calls".
	Period string
	Metric string
	// Limit is never zero: an unlimited quota is never exceeded.
	Limit int64
	// Used is what was spent in the current period before this call.
	Used int64
}

// message spells the limit out: the scope, the model, the period, the metric,
// and how much of the limit is used.
func (q *QuotaExceeded) message() string {
	var who string
	switch {
	case q.Scope == quotaScopeUser && q.TenantID != "":
		who = fmt.Sprintf("user %s in team %s", q.UserID, q.TenantID)
	case q.Scope == quotaScopeUser:
		who = fmt.Sprintf("user %s in every team", q.UserID)
	case q.TenantID != "":
		who = "team " + q.TenantID
	default:
		who = "every team"
	}
	model := "every model"
	if q.ModelID != "" {
		model = "model " + q.ModelID
	}
	return fmt.Sprintf("the %s %s quota for %s on %s is exceeded: %d of %d %s used",
		q.Period, q.Metric, who, model, q.Used, q.Limit, q.Metric)
}

// refuse copies a sentinel and adds what happened.
func refuse(sentinel *Error, format string, args ...any) *Error {
	return &Error{Code: sentinel.Code, Reason: sentinel.Reason, err: fmt.Errorf(format, args...)}
}

// unavailable reports that the gateway could not read what it decides on.
func unavailable(format string, args ...any) *Error {
	return refuse(ErrGatewayUnavailable, format, args...)
}

// badRequest reports a request that is wrong itself: what it asks cannot be
// made out, let alone allowed.
func badRequest(format string, args ...any) *Error {
	return &Error{Code: CodeBadRequest, Reason: "the request cannot be made as it is", err: fmt.Errorf(format, args...)}
}

func quotaExceeded(detail QuotaExceeded) *Error {
	return &Error{Code: CodeQuotaExceeded, Reason: ErrQuotaExceeded.Reason, Quota: &detail, err: errors.New(detail.message())}
}
