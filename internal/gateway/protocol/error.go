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

package protocol

import (
	"fmt"
	"net/http"
)

// Code says why the gateway did not do what a request asked. It is what a
// program branches on; the message that goes with it is for people.
type Code string

const (
	// CodeNotFound: the reference names no model the gateway can hand to the
	// caller.
	CodeNotFound Code = "not_found"
	// CodeNotAllowed: the caller may not use the model.
	CodeNotAllowed Code = "not_allowed"
	// CodeQuotaExceeded: a quota on the caller, the team or the model is used
	// up.
	CodeQuotaExceeded Code = "quota_exceeded"
	// CodeUnauthorized: the request carries no bearer token, or one that is
	// not the gateway's shared secret.
	CodeUnauthorized Code = "unauthorized"
	// CodeUnavailable: the gateway could not read what it decides on. The
	// call was not made.
	CodeUnavailable Code = "unavailable"
	// CodeProviderError: the call was made and the model's provider failed it.
	// The message is the provider's own.
	CodeProviderError Code = "provider_error"
	// CodeBadRequest: the request itself is wrong: a body that does not read,
	// a target that names no model, a call the model cannot take.
	CodeBadRequest Code = "bad_request"
)

// Status is the HTTP status a code is answered with.
func (c Code) Status() int {
	switch c {
	case CodeNotFound:
		return http.StatusNotFound
	case CodeNotAllowed:
		return http.StatusForbidden
	case CodeQuotaExceeded:
		return http.StatusTooManyRequests
	case CodeUnauthorized:
		return http.StatusUnauthorized
	case CodeUnavailable:
		return http.StatusServiceUnavailable
	case CodeProviderError:
		return http.StatusBadGateway
	case CodeBadRequest:
		return http.StatusBadRequest
	default:
		return http.StatusBadRequest
	}
}

// Quota says which limit was used up.
type Quota struct {
	// Scope is "team" for a limit on a whole team or on every team, and "user"
	// for a limit on the caller alone.
	Scope string `json:"scope"`
	// TenantID is empty when the limit spans every team.
	TenantID string `json:"tenant_id"`
	// UserID is empty for a team-wide limit.
	UserID string `json:"user_id"`
	// ModelID is empty when the limit covers every model.
	ModelID string `json:"model_id"`
	// Period is "day" or "month"; Metric is "tokens" or "calls".
	Period string `json:"period"`
	Metric string `json:"metric"`
	// Used is what was spent of Limit in the current period.
	Used  int64 `json:"used"`
	Limit int64 `json:"limit"`
}

// The causes a refusal can name. Each is an error the gateway's own error
// wraps, by a name both ends of the wire know, so the caller can tell the
// kinds of failure apart the way it did before there was a wire between them.
const (
	// CauseNoDefaultModel: no model is configured as the default that was
	// asked for.
	CauseNoDefaultModel = "no_default_model"
	// CauseConfigUnavailable: a model's configuration cannot serve the
	// caller, whether the row is missing, disabled or out of the caller's
	// reach.
	CauseConfigUnavailable = "config_unavailable"
	// CauseRecordNotFound: a record the request names is not in the store.
	CauseRecordNotFound = "record_not_found"
	// CausePermissionDenied: the caller may not do what it asked.
	CausePermissionDenied = "permission_denied"
	// CauseResourceNotFound: a resource the request names is not one the
	// caller can see.
	CauseResourceNotFound = "resource_not_found"
	// CauseMembershipNotFound: the caller is not a member of the team it
	// asked as.
	CauseMembershipNotFound = "membership_not_found"
)

// ErrorDetail says more about some failures.
type ErrorDetail struct {
	// Quota names the limit a call would break. It is set when the code is
	// quota_exceeded.
	Quota *Quota `json:"quota,omitempty"`
	// Status is the HTTP status the provider answered with when the code is
	// provider_error and the provider said, and Body is what it answered. A
	// driver that hides the provider's body sends an empty Body.
	Status int    `json:"status,omitempty"`
	Body   string `json:"body,omitempty"`
	// Causes names the errors the gateway's own error wraps, so that a caller
	// which branches on one of them still can. A refusal to resolve a model
	// carries the resolver's: a default that is not set, a configuration that
	// is unavailable, a permission that was denied.
	Causes []string `json:"causes,omitempty"`
}

// Error is the body of every request the gateway did not answer as asked. The
// message says what happened in words that need no lookup: for a quota, which
// limit was hit and how much of it is used.
type Error struct {
	Code    Code        `json:"code"`
	Message string      `json:"message"`
	Detail  ErrorDetail `json:"detail"`
}

func (e *Error) Error() string {
	return e.Message
}

// NewError is an error of a code with its message.
func NewError(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}
