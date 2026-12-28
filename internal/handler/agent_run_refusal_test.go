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

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/service"
	"hanhai-mingwei/internal/utility"
)

// A run the model gateway refused reaches the caller as an answer about the
// gateway's decision, not as a failed turn: with the status that says what was
// refused, and in the gateway's words. These tests run the real chain a chat
// request goes through (agent service, canvas, node, gateway client) against a
// model gateway that refuses everything, or that cannot be reached.

// gatewayRefusal is one way the model gateway refuses a run, and how the
// caller is answered for it.
type gatewayRefusal struct {
	name string
	// answer is what the gateway answers every request of the run with.
	// unreached is a gateway nobody listens on.
	answer    *protocol.Error
	unreached bool
	// status and code are the HTTP status and the application code of the same
	// number. errorCode is the gateway's own name for the refusal, errorType
	// the OpenAI-compatible one, and message the words the caller reads.
	status, code         int
	errorCode, errorType string
	message              string
}

func gatewayRefusals() []gatewayRefusal {
	quota := protocol.NewError(protocol.CodeQuotaExceeded, "the model usage quota is exceeded: the day calls quota for team user-1 on model model-1 is exceeded: 100 of 100 calls used")
	return []gatewayRefusal{
		{
			name: "a model the caller may not use", answer: protocol.NewError(protocol.CodeNotAllowed, "you are not allowed to use this model"),
			status: http.StatusForbidden, code: int(common.CodeForbidden), errorCode: "not_allowed", errorType: "permission_error",
			message: "you are not allowed to use this model",
		},
		{
			name: "a quota that is used up", answer: quota,
			status: http.StatusTooManyRequests, code: int(common.CodeTooManyRequests), errorCode: "quota_exceeded", errorType: "rate_limit_error",
			message: quota.Message,
		},
		{
			name: "a gateway that cannot be reached", unreached: true,
			status: http.StatusServiceUnavailable, code: int(common.CodeServiceUnavailable), errorCode: "unavailable", errorType: "server_error",
			message: canvas.ModelGatewayUnavailableMessage,
		},
	}
}

// refusedAgentChat is a request by the agent's owner, whose one node asks a
// model. The run is the agent service's own, and the model gateway answers it
// as refusal says. call is what the handler is asked for with the request.
func refusedAgentChat(t *testing.T, refusal gatewayRefusal, body string, call func(*AgentHandler, *gin.Context)) *httptest.ResponseRecorder {
	t.Helper()
	c, w, db := setupGinContextWithUserAndDB(t, http.MethodPost, "/")
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	// One pinned connection: the run asks the store from its own goroutines.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.Tenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	gatewaytest.Migrate(t, db)
	dsl := map[string]any{"components": map[string]any{
		"begin": map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"llm"}},
		"llm": map[string]any{
			"obj":      map[string]any{"component_name": "LLM", "params": map[string]any{"model_id": "model-1", "user_prompt": "hello"}},
			"upstream": []any{"begin"},
		},
	}, "path": []any{"begin", "llm"}}
	for _, row := range []any{
		&entity.User{ID: "user-1", Nickname: "Owner", Email: "owner@example.com"},
		&entity.Tenant{ID: "user-1", Name: new("Owner")},
		&entity.UserTenant{ID: "membership", UserID: "user-1", TenantID: "user-1", Role: "owner", Status: new("1")},
		&entity.UserCanvas{ID: "refused", UserID: "user-1", TenantID: new("user-1"), Permission: "me", CanvasCategory: "agent_canvas", DSL: entity.JSONMap(dsl)},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if refusal.unreached {
		gatewaytest.Unreachable(t)
	} else {
		gatewaytest.Refusing(t, refusal.answer)
	}
	c.Params = gin.Params{{Key: "canvas_id", Value: "refused"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions", strings.NewReader(body)).WithContext(c.Request.Context())
	c.Request.Header.Set("Content-Type", "application/json")
	call(&AgentHandler{chatRunner: service.NewAgentService()}, c)
	return w
}

// chatCompletions is the chat completion route.
func chatCompletions(h *AgentHandler, c *gin.Context) {
	h.AgentChatCompletions(c)
}

// openAIError is the error object of the OpenAI-compatible wire.
type openAIError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
}

// A caller that cannot be streamed to is answered with the status itself.
func TestAgentChatCompletions_AnswersAModelGatewayRefusalWithItsStatus(t *testing.T) {
	for _, refusal := range gatewayRefusals() {
		t.Run(refusal.name, func(t *testing.T) {
			w := refusedAgentChat(t, refusal, `{"agent_id":"refused","question":"hello"}`, chatCompletions)
			var got struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("the answer is not JSON: %v: %s", err, w.Body.String())
			}
			if w.Code != refusal.status || got.Code != refusal.code || got.Message != refusal.message {
				t.Fatalf("answered with HTTP %d and %+v, want HTTP %d and code %d with %q", w.Code, got, refusal.status, refusal.code, refusal.message)
			}
		})
	}
}

// streamFrames is each JSON frame of an agent stream.
func streamFrames(t *testing.T, body string) []map[string]any {
	t.Helper()
	var frames []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		data, ok := strings.CutPrefix(line, "data:")
		if !ok || data == "[DONE]" {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			t.Fatalf("the frame %q is not JSON: %v", data, err)
		}
		frames = append(frames, frame)
	}
	return frames
}

// The run's first events start the stream before the node asks the model, so
// the refusal arrives in a stream whose status is set: it is the error frame,
// which says what was refused the way the status would have.
func TestAgentChatCompletions_StreamSaysAModelGatewayRefusalInItsErrorFrame(t *testing.T) {
	for _, refusal := range gatewayRefusals() {
		t.Run(refusal.name, func(t *testing.T) {
			w := refusedAgentChat(t, refusal, `{"agent_id":"refused","question":"hello","stream":true}`, chatCompletions)
			if w.Code != http.StatusOK || !strings.HasSuffix(w.Body.String(), "data:[DONE]\n\n") {
				t.Fatalf("answered with HTTP %d and %q, want a stream closed by [DONE]", w.Code, w.Body.String())
			}
			frames := streamFrames(t, w.Body.String())
			last := frames[len(frames)-1]
			if last["code"] != float64(refusal.code) || last["message"] != refusal.message || last["data"] != false || last["error_code"] != refusal.errorCode {
				t.Fatalf("the last frame = %v, want the refusal as code %d, error_code %q and %q", last, refusal.code, refusal.errorCode, refusal.message)
			}
			// The refusal is the one error of the stream, and is not also said
			// as the conversation's content.
			if strings.Contains(w.Body.String(), `"content":"`+refusal.message+`"`) {
				t.Fatalf("the refusal is also the conversation's content: %q", w.Body.String())
			}
			for _, frame := range frames[:len(frames)-1] {
				if _, saysCode := frame["code"]; saysCode {
					t.Fatalf("a frame before the last one says a code: %v", frame)
				}
			}
		})
	}
}

// The run route streams every event of the run as it is.
func TestRunAgent_StreamSaysAModelGatewayRefusalInItsErrorFrame(t *testing.T) {
	for _, refusal := range gatewayRefusals() {
		t.Run(refusal.name, func(t *testing.T) {
			w := refusedAgentChat(t, refusal, `{"user_input":"hello"}`, func(h *AgentHandler, c *gin.Context) { h.RunAgent(c) })
			if w.Code != http.StatusOK {
				t.Fatalf("answered with HTTP %d and %q", w.Code, w.Body.String())
			}
			frames := streamFrames(t, w.Body.String())
			if last := frames[len(frames)-1]; last["code"] != float64(refusal.code) || last["error_code"] != refusal.errorCode || last["message"] != refusal.message {
				t.Fatalf("the last frame = %v, want the refusal as code %d, error_code %q and %q", last, refusal.code, refusal.errorCode, refusal.message)
			}
		})
	}
}

// An OpenAI-compatible client gets the refusal in its own wire's shape. Its
// stream writes nothing before the first piece of an answer, so a run refused
// at its model is answered whole, with the status, streamed or not.
func TestAgentChatCompletions_OpenAICompatAnswersAModelGatewayRefusalWithItsStatus(t *testing.T) {
	const request = `{"agent_id":"refused","openai-compatible":true,"messages":[{"role":"user","content":"hello"}]`
	for name, tail := range map[string]string{"answered whole": `}`, "streamed": `,"stream":true}`} {
		t.Run(name, func(t *testing.T) {
			for _, refusal := range gatewayRefusals() {
				w := refusedAgentChat(t, refusal, request+tail, chatCompletions)
				var got openAIError
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatalf("the answer is not JSON: %v: %s", err, w.Body.String())
				}
				if w.Code != refusal.status || got.Error.Message != refusal.message {
					t.Fatalf("answered with HTTP %d and %+v, want HTTP %d with %q", w.Code, got.Error, refusal.status, refusal.message)
				}
				if got.Error.Type != refusal.errorType || got.Error.Code != refusal.errorCode {
					t.Fatalf("the error = %+v, want type %q and code %q", got.Error, refusal.errorType, refusal.errorCode)
				}
			}
		})
	}
}

// A refusal that is the first thing a run has to say is answered with the
// status on the stream routes too: nothing of the response was started yet.
func TestAgentChatCompletions_StreamAnswersAFirstEventRefusalWithItsStatus(t *testing.T) {
	for _, refusal := range gatewayRefusals() {
		t.Run(refusal.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions",
				strings.NewReader(`{"agent_id":"a1","stream":true,"query":"hi"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("user", &entity.User{ID: "u1"})
			c.Set("user_id", "u1")
			event := canvas.ErrorEvent{Message: refusal.message, Status: refusal.status, Code: refusal.errorCode}
			runner := &stubChatRunner{events: []canvas.RunEvent{{Type: "error", Data: utility.MustJSON(event)}}}

			(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)

			var got struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("the answer is not JSON: %v: %s", err, w.Body.String())
			}
			if w.Code != refusal.status || got.Code != refusal.code || got.Message != refusal.message || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("answered with HTTP %d, %q and %+v, want HTTP %d and code %d with %q", w.Code, w.Header().Get("Content-Type"), got, refusal.status, refusal.code, refusal.message)
			}
		})
	}
}
