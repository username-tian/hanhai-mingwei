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

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/service"
)

// refusedAssistantChat is like refusedAgentChat, but the canvas is the shape
// of the built-in home assistant: a Begin node feeds an Agent node whose
// deferred stream a Message node consumes ("{Agent@content}").
func refusedAssistantChat(t *testing.T, refusal gatewayRefusal, body string, call func(*AgentHandler, *gin.Context)) *httptest.ResponseRecorder {
	t.Helper()
	c, w, db := setupGinContextWithUserAndDB(t, http.MethodPost, "/")
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.Tenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	gatewaytest.Migrate(t, db)
	dsl := map[string]any{"components": map[string]any{
		"begin": map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"Agent:assistant"}},
		"Agent:assistant": map[string]any{
			"obj": map[string]any{"component_name": "Agent", "params": map[string]any{
				"llm_id": "model-1", "max_rounds": 1, "user_prompt": "{sys.query}", "system_prompt": "You are a helpful assistant.",
			}},
			"upstream":   []any{"begin"},
			"downstream": []any{"Message:card"},
		},
		"Message:card": map[string]any{
			"obj":      map[string]any{"component_name": "Message", "params": map[string]any{"content": []any{"{Agent:assistant@content}"}}},
			"upstream": []any{"Agent:assistant"},
		},
	}, "path": []any{"begin", "Agent:assistant", "Message:card"}}
	for _, row := range []any{
		&entity.User{ID: "user-1", Nickname: "Owner", Email: "owner@example.com"},
		&entity.Tenant{ID: "user-1", Name: new("Owner")},
		&entity.UserTenant{ID: "membership", UserID: "user-1", TenantID: "user-1", Role: "owner", Status: new("1")},
		&entity.UserCanvas{ID: "assistant", UserID: "user-1", TenantID: new("user-1"), Permission: "me", CanvasCategory: "agent_canvas", DSL: entity.JSONMap(dsl)},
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
	c.Params = gin.Params{{Key: "canvas_id", Value: "assistant"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions", strings.NewReader(body)).WithContext(c.Request.Context())
	c.Request.Header.Set("Content-Type", "application/json")
	call(&AgentHandler{chatRunner: service.NewAgentService()}, c)
	return w
}

// The built-in home assistant (an Agent node consumed by a Message node) is
// answered a model gateway refusal the same way any other canvas is: with
// the status that says what was refused and the gateway's words, never as a
// normal answer whose text is an error message.
func TestAgentChatCompletions_TheAssistantAnswersAModelGatewayRefusalWithItsStatus(t *testing.T) {
	for _, refusal := range gatewayRefusals() {
		t.Run(refusal.name, func(t *testing.T) {
			w := refusedAssistantChat(t, refusal, `{"agent_id":"assistant","question":"hello"}`, chatCompletions)
			var got struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("the answer is not JSON: %v: %s", err, w.Body.String())
			}
			if w.Code != refusal.status || got.Code != refusal.code || !strings.Contains(got.Message, refusal.message) {
				t.Fatalf("answered HTTP %d, code %d, %q; want HTTP %d, code %d, containing %q",
					w.Code, got.Code, got.Message, refusal.status, refusal.code, refusal.message)
			}
		})
	}
}

// The same for a streamed answer: nothing is streamed before the refusal, so
// it is answered whole with the status too.
func TestAgentChatCompletions_TheAssistantStreamsAModelGatewayRefusalWhole(t *testing.T) {
	// The refusal is answered before the stream starts, so its status is the
	// HTTP status of the response.

	for _, refusal := range gatewayRefusals() {
		t.Run(refusal.name, func(t *testing.T) {
			w := refusedAssistantChat(t, refusal, `{"agent_id":"assistant","question":"hello","stream":true}`, chatCompletions)
			var got struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("the answer is not JSON: %v: %s", err, w.Body.String())
			}
			if w.Code != refusal.status || got.Code != refusal.code || !strings.Contains(got.Message, refusal.message) {
				t.Fatalf("answered HTTP %d, code %d, %q; want HTTP %d, code %d, containing %q",
					w.Code, got.Code, got.Message, refusal.status, refusal.code, refusal.message)
			}
		})
	}
}
