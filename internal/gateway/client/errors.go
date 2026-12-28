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

package client

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// Error is why the gateway did not answer a request as asked, or why it could
// not be asked at all. It is read back with errors.As.
//
// It matches the gateway's sentinels: errors.Is reports gateway.ErrModelNotFound,
// gateway.ErrModelNotAllowed, gateway.ErrQuotaExceeded and
// gateway.ErrGatewayUnavailable for an Error of the matching code, so a caller
// branches on those and reads the detail off the Error. What a call's failure
// and a provider's failure have in common is kept too: a provider that
// answered with an HTTP status is reached with errors.As as a
// *models.APIStatusError, which is what tells a payload refusal from a
// provider that is down.
type Error struct {
	// Code is what the gateway answered, one of the protocol's codes. It is
	// unavailable when the gateway could not be reached at all.
	Code protocol.Code
	// Message says what happened: in the gateway's words for a refusal, in
	// the provider's for a failed call.
	Message string
	// Quota names the limit a refused call would break. It is set when the
	// code is quota_exceeded.
	Quota *gateway.QuotaExceeded
	// Status is the HTTP status the provider answered with when the code is
	// provider_error and the provider said.
	Status int
	// causes are the errors the gateway's own error was found to wrap, as the
	// values this process compares them with: the resolver's sentinels and
	// the permission checker's. They are what lets a caller tell a default
	// that is not set from a model it may not use, across the wire.
	causes []error
	// cause is the provider's failure for a failed call, and the reason the
	// gateway could not be reached when it could not.
	cause error
}

func (e *Error) Error() string {
	return e.Message
}

// Unwrap is the cause, for a caller that reads the provider's failure itself.
func (e *Error) Unwrap() error {
	return e.cause
}

// Is reports whether the error is the gateway's sentinel target, by code. Any
// other target is one of the causes the gateway named, or is looked for in
// the cause.
func (e *Error) Is(target error) bool {
	refusal, ok := target.(*gateway.Error)
	if !ok {
		return slices.Contains(e.causes, target) || errors.Is(e.cause, target)
	}
	switch refusal.Code {
	case gateway.CodeModelNotFound:
		return e.Code == protocol.CodeNotFound
	case gateway.CodeModelNotAllowed:
		return e.Code == protocol.CodeNotAllowed
	case gateway.CodeQuotaExceeded:
		return e.Code == protocol.CodeQuotaExceeded
	case gateway.CodeUnavailable:
		// A gateway that could not be reached and one that refuses this
		// process's token leave the caller equally without a gateway.
		return e.Code == protocol.CodeUnavailable || e.Code == protocol.CodeUnauthorized
	default:
		// A refused request is the caller's own doing and is no gateway
		// sentinel.
		return false
	}
}

// AsError is the Error an error carries, or nil when it is not one.
func AsError(err error) *Error {
	var failure *Error
	if errors.As(err, &failure) {
		return failure
	}
	return nil
}

// ErrNoEndpoint reports a relay the gateway could not send: the model's
// instance has no address. A caller that has an address of its own for the
// provider, one that needs no credential, may relay to it inline instead.
var ErrNoEndpoint = errors.New("the model's instance has no endpoint")

// causesByName is the error each cause name stands for. The gateway names the
// errors its own error wraps; these are the values, so that errors.Is answers
// the same on this side of the wire as it would where the error was made.
var causesByName = map[string]error{
	protocol.CauseNoDefaultModel:     modelconfig.ErrNoDefaultModel,
	protocol.CauseConfigUnavailable:  modelconfig.ErrConfigUnavailable,
	protocol.CauseRecordNotFound:     gorm.ErrRecordNotFound,
	protocol.CausePermissionDenied:   permission.ErrPermissionDenied,
	protocol.CauseResourceNotFound:   permission.ErrResourceNotFound,
	protocol.CauseMembershipNotFound: permission.ErrMembershipNotFound,
	protocol.CauseNoEndpoint:         ErrNoEndpoint,
}

// answered is the Error the gateway answered.
func answered(failure *protocol.Error) *Error {
	var quota *gateway.QuotaExceeded
	if detail := failure.Detail.Quota; detail != nil {
		quota = &gateway.QuotaExceeded{
			Scope: detail.Scope, TenantID: detail.TenantID, UserID: detail.UserID, ModelID: detail.ModelID,
			Period: detail.Period, Metric: detail.Metric, Limit: detail.Limit, Used: detail.Used,
		}
	}
	var causes []error
	for _, name := range failure.Detail.Causes {
		if cause, known := causesByName[name]; known {
			causes = append(causes, cause)
		}
	}
	return &Error{
		Code: failure.Code, Message: failure.Message, Quota: quota, Status: failure.Detail.Status,
		causes: causes, cause: providerCause(failure),
	}
}

// providerCause is a failed call's own error, rebuilt: a provider's HTTP
// failure as the type the code that acts on its status reads.
func providerCause(failure *protocol.Error) error {
	if failure.Code != protocol.CodeProviderError {
		return nil
	}
	if failure.Detail.Status > 0 {
		return &providerStatus{
			APIStatusError: models.APIStatusError{Status: failure.Detail.Status, Body: failure.Detail.Body},
			message:        failure.Message,
		}
	}
	return errors.New(failure.Message)
}

// providerStatus is a provider's HTTP failure as the gateway reported it. It
// is a models.APIStatusError to whoever asks for one, and says what the
// gateway said: where the driver kept the provider's body out of its message,
// the status alone is carried and the message stays as the driver wrote it.
type providerStatus struct {
	models.APIStatusError
	message string
}

func (e *providerStatus) Error() string {
	return e.message
}

func (e *providerStatus) Unwrap() error {
	return &e.APIStatusError
}

// unreachable is a reason the gateway could not be used: it was not reached,
// or it answered something that is not an answer.
func unreachable(format string, args ...any) *Error {
	return &Error{
		Code:    protocol.CodeUnavailable,
		Message: "the model gateway is unavailable: " + fmt.Sprintf(format, args...),
	}
}

// unanswered is a gateway that answered with a status that says nothing. Its
// answer is quoted, short, because a reverse proxy's error page is how a
// wrong address shows up.
func unanswered(status string, contentType string, body []byte) *Error {
	return unreachable("it answered %s with %s", status, excerpt(contentType, body))
}

const excerptBytes = 200

// excerpt is the start of an answer that is not the gateway's JSON.
func excerpt(contentType string, body []byte) string {
	if len(body) > excerptBytes {
		body = body[:excerptBytes]
	}
	if text := strings.TrimSpace(string(body)); text != "" {
		return fmt.Sprintf("%q", text)
	}
	if contentType == "" {
		return "an empty body"
	}
	return fmt.Sprintf("an empty body of %s", contentType)
}
