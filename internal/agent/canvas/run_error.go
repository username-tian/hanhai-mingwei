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

package canvas

import (
	"errors"
	"net/http"

	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
)

const (
	// RunErrorKindInternal marks an internal Agent execution failure.
	RunErrorKindInternal = "internal"

	// InternalRunErrorMessage is the public message for internal Agent failures.
	InternalRunErrorMessage = "Internal storage error while accessing the agent."

	// RunErrorKindModelNotAllowed marks the model gateway's refusal of a run
	// whose caller may not use the model a node asked for. The message is the
	// gateway's.
	RunErrorKindModelNotAllowed = "model_not_allowed"

	// RunErrorKindQuotaExceeded marks a run the model gateway refused because
	// a quota on the caller, the team or the model is used up. The message
	// says which limit, and how much of it is used.
	RunErrorKindQuotaExceeded = "quota_exceeded"

	// RunErrorKindModelGatewayUnavailable marks a run that could not ask the
	// model gateway at all, so no model was called.
	RunErrorKindModelGatewayUnavailable = "gateway_unavailable"
)

// ModelGatewayUnavailableMessage is what a caller is told when the model
// gateway cannot be reached: nothing of the run's models was asked, and the
// run is worth trying again.
const ModelGatewayUnavailableMessage = "模型网关不可用，请稍后重试"

type internalRunError struct {
	cause error
}

// NewInternalRunError preserves cause and classifies the terminal RunEvent.
func NewInternalRunError(cause error) error {
	if cause == nil {
		cause = errors.New("internal agent run error")
	}
	return &internalRunError{cause: cause}
}

func (e *internalRunError) Error() string {
	return e.cause.Error()
}

func (e *internalRunError) Unwrap() error {
	return e.cause
}

// ErrorEventFor classifies an error the way the runner reports it on the run
// event stream. A caller that has to answer a run failing before any event
// was emitted uses the same classification, so both answers agree.
func ErrorEventFor(err error) ErrorEvent {
	return runErrorEvent(err)
}

func runErrorEvent(err error) ErrorEvent {
	var userErr *runtime.UserFacingError
	if errors.As(err, &userErr) {
		return ErrorEvent{Message: userErr.Error(), Kind: "user"}
	}
	var internalErr *internalRunError
	if errors.As(err, &internalErr) {
		return ErrorEvent{
			Message: InternalRunErrorMessage,
			Kind:    RunErrorKindInternal,
		}
	}
	if refusal := client.AsError(err); refusal != nil {
		return gatewayRefusalEvent(refusal)
	}
	return ErrorEvent{Message: runtime.MarkdownSafeErrorText(err)}
}

// gatewayRefusalEvent is the event for a refusal the model gateway made. A
// caller that may not use the model, or that has no quota left, is answered
// with the status that says so and the gateway's own words; a gateway that
// could not be reached is reported as that, since no refusal was made and
// the gateway's words describe a transport and not the run. Anything else the
// gateway answered is passed on as it is.
func gatewayRefusalEvent(refusal *client.Error) ErrorEvent {
	code := string(refusal.Code)
	switch {
	case errors.Is(refusal, gateway.ErrModelNotAllowed):
		return ErrorEvent{Message: refusal.Message, Kind: RunErrorKindModelNotAllowed, Status: http.StatusForbidden, Code: code}
	case errors.Is(refusal, gateway.ErrQuotaExceeded):
		return ErrorEvent{Message: refusal.Message, Kind: RunErrorKindQuotaExceeded, Status: http.StatusTooManyRequests, Code: code}
	case errors.Is(refusal, gateway.ErrGatewayUnavailable):
		return ErrorEvent{Message: ModelGatewayUnavailableMessage, Kind: RunErrorKindModelGatewayUnavailable, Status: http.StatusServiceUnavailable, Code: code}
	}
	return ErrorEvent{Message: runtime.MarkdownSafeErrorText(refusal), Code: code}
}

// Refusal is how a caller that cannot be streamed to is answered with the
// event: the HTTP status that says what was refused, and the application code
// of the same number. ok is false for an error that is no refusal of the model
// gateway's: that is answered as any failed run is.
func (e ErrorEvent) Refusal() (status int, code common.ErrorCode, ok bool) {
	switch e.Status {
	case http.StatusForbidden:
		return e.Status, common.CodeForbidden, true
	case http.StatusTooManyRequests:
		return e.Status, common.CodeTooManyRequests, true
	case http.StatusServiceUnavailable:
		return e.Status, common.CodeServiceUnavailable, true
	}
	return 0, 0, false
}
