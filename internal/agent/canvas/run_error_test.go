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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
)

func TestRunnerRedactsInternalRunError(t *testing.T) {
	cause := errors.New("dial mysql.internal:3306 password=secret")
	runErr := NewInternalRunError(fmt.Errorf("persist session: %w", cause))
	if !errors.Is(runErr, cause) {
		t.Fatal("NewInternalRunError must preserve the original cause")
	}

	runner := NewRunner()
	events := runner.Run(t.Context(), func(context.Context, map[string]any) (*CanvasState, error) {
		return nil, runErr
	}, "canvas", "session", nil, map[string]any{})

	ev, ok := <-events
	if !ok {
		t.Fatal("runner closed without an error event")
	}
	if ev.Type != "error" {
		t.Fatalf("event type = %q, want error", ev.Type)
	}
	var payload ErrorEvent
	if err := json.Unmarshal([]byte(ev.Data), &payload); err != nil {
		t.Fatalf("decode error event: %v", err)
	}
	if payload.Kind != RunErrorKindInternal {
		t.Errorf("error kind = %q, want %q", payload.Kind, RunErrorKindInternal)
	}
	if payload.Message != InternalRunErrorMessage {
		t.Errorf("error message = %q, want %q", payload.Message, InternalRunErrorMessage)
	}
	if strings.Contains(ev.Data, "mysql.internal") || strings.Contains(ev.Data, "password=secret") {
		t.Fatalf("error event leaked its internal cause: %s", ev.Data)
	}
	if _, open := <-events; open {
		t.Fatal("runner should close after the terminal error event")
	}
}

func TestRunErrorEventPreservesPublicMessage(t *testing.T) {
	payload := runErrorEvent(errors.New("invalid variable reference"))
	if payload.Message != "invalid variable reference" {
		t.Errorf("message = %q, want public runtime error", payload.Message)
	}
	if payload.Kind != "" {
		t.Errorf("kind = %q, want empty for public runtime error", payload.Kind)
	}
}

func TestRunErrorEventPreservesUserFacingMessage(t *testing.T) {
	payload := runErrorEvent(runtime.NewUserFacingError("Image input is not supported by the selected model \"glm-4.7\". Please select a vision-capable model."))
	if payload.Message != "Image input is not supported by the selected model \"glm-4.7\". Please select a vision-capable model." {
		t.Errorf("message = %q, want clean user-facing message", payload.Message)
	}
	if payload.Kind != "user" {
		t.Errorf("kind = %q, want user", payload.Kind)
	}
}

func TestRunErrorEventNeutralizesEinoNodePathSeparator(t *testing.T) {
	// eino's internalError.Error() decorates node failures with a dash-only
	// line, which Markdown clients parse as a setext heading underline.
	einoText := "[NodeRunError] agent: component \"Retrieval:SweetDogsAct\" invoke: aliyun rerank API error: 404 Not Found" +
		"\n------------------------\nnode path: [Retrieval:SweetDogsAct]"
	payload := runErrorEvent(fmt.Errorf("agent invoke: %w", errors.New(einoText)))
	if strings.Contains(payload.Message, "------------------------") {
		t.Fatalf("message still carries the setext heading separator: %q", payload.Message)
	}
	want := "agent invoke: [NodeRunError] agent: component \"Retrieval:SweetDogsAct\" invoke: aliyun rerank API error: 404 Not Found" +
		"\n\nnode path: [Retrieval:SweetDogsAct]"
	if payload.Message != want {
		t.Errorf("message = %q, want %q", payload.Message, want)
	}
}

// How a caller that cannot be streamed to is answered is read off the event:
// with the status that says what the model gateway refused, and the
// application code of the same number. An error that is no such refusal is
// answered as any failed run is.
func TestErrorEventRefusalIsHowACallerIsAnswered(t *testing.T) {
	for _, tc := range []struct {
		name       string
		event      ErrorEvent
		wantStatus int
		wantCode   common.ErrorCode
	}{
		{"a model the caller may not use", ErrorEvent{Kind: RunErrorKindModelNotAllowed, Status: http.StatusForbidden, Code: "not_allowed"}, http.StatusForbidden, common.CodeForbidden},
		{"a quota that is used up", ErrorEvent{Kind: RunErrorKindQuotaExceeded, Status: http.StatusTooManyRequests, Code: "quota_exceeded"}, http.StatusTooManyRequests, common.CodeTooManyRequests},
		{"a gateway that cannot be reached", ErrorEvent{Kind: RunErrorKindModelGatewayUnavailable, Status: http.StatusServiceUnavailable, Code: "unavailable"}, http.StatusServiceUnavailable, common.CodeServiceUnavailable},
		{"a failure of the run's own", ErrorEvent{Message: "failure"}, 0, 0},
		{"a model that was not saved", gatewayRefusalEvent(&client.Error{Code: protocol.CodeNotFound, Message: "missing"}), 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if status, code, refused := tc.event.Refusal(); refused != (tc.wantStatus != 0) || status != tc.wantStatus || code != tc.wantCode {
				t.Fatalf("Refusal() = (%d, %d, %t), want (%d, %d, %t)", status, code, refused, tc.wantStatus, tc.wantCode, tc.wantStatus != 0)
			}
		})
	}
}
