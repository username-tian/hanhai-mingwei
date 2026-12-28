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

package models

import (
	"encoding/json"
	"reflect"
	"testing"
)

// extraBodyDrivers are the drivers that build a chat request with
// buildRequestBody.
var extraBodyDrivers = []struct {
	name string
	new  func(baseURL string) ModelDriver
}{
	{name: "openai", new: func(baseURL string) ModelDriver {
		return NewOpenAIModel(map[string]string{"default": baseURL}, URLSuffix{Chat: "chat/completions"})
	}},
	{name: "openai-api-compatible", new: func(baseURL string) ModelDriver {
		return NewOpenAIAPICompatibleModel(map[string]string{"default": baseURL}, URLSuffix{Chat: "chat/completions"})
	}},
	{name: "vllm", new: func(baseURL string) ModelDriver {
		return NewVllmModel(map[string]string{"default": baseURL}, URLSuffix{Chat: "chat/completions"})
	}},
}

// asJSON round-trips a value through JSON, which is how it appears in a
// request body the test's endpoint decoded.
func asJSON(t *testing.T, value any) any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %#v: %v", value, err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return decoded
}

// chatBody sends one message through a driver and returns the request body
// the endpoint decoded.
func chatBody(t *testing.T, newDriver func(baseURL string) ModelDriver, modelName string, stream bool, config *ChatConfig) map[string]any {
	t.Helper()
	requestBody := make(chan map[string]any, 1)
	server := newThinkingPayloadServer(t, requestBody)
	defer server.Close()

	runThinkingPayloadRequest(t, newDriver(server.URL), modelName, stream, config)
	return <-requestBody
}

func TestExtraBodyIsMergedLast(t *testing.T) {
	withSSRFBypass(t)

	tools := []map[string]any{{"type": "function", "function": map[string]any{"name": "lookup"}}}
	extra := map[string]any{
		// A field the driver sets from the config is replaced.
		"temperature": 0.9,
		// A field the driver does not know is added, nested values included.
		"thinking":    map[string]any{"type": "enabled"},
		"web_search":  map[string]any{"options": map[string]any{"search_context_size": "medium"}},
		"tool_choice": map[string]any{"type": "function", "function": map[string]any{"name": "lookup"}},
		// What the driver owns is left alone.
		"model": "hijacked", "messages": "hijacked", "stream": "hijacked", "tools": "hijacked",
	}
	before := asJSON(t, extra)
	config := &ChatConfig{Temperature: ptr(0.3), MaxTokens: ptr(64), Tools: tools, ExtraBody: extra}

	for _, driverCase := range extraBodyDrivers {
		for _, stream := range []bool{false, true} {
			name := driverCase.name
			if stream {
				name += ", streamed"
			}
			t.Run(name, func(t *testing.T) {
				body := chatBody(t, driverCase.new, "gpt-test", stream, config)

				if body["model"] != "gpt-test" || body["stream"] != stream {
					t.Errorf("model and stream = %v and %v, want gpt-test and %v", body["model"], body["stream"], stream)
				}
				if messages, ok := body["messages"].([]any); !ok || len(messages) != 1 {
					t.Errorf("messages = %#v, want the one message sent", body["messages"])
				}
				if !reflect.DeepEqual(body["tools"], asJSON(t, tools)) {
					t.Errorf("tools = %#v, want the tools of the config", body["tools"])
				}
				if body["temperature"] != 0.9 || body["max_tokens"] != float64(64) {
					t.Errorf("temperature and max_tokens = %v and %v, want 0.9 from the extra body and 64 from the config",
						body["temperature"], body["max_tokens"])
				}
				for field, want := range map[string]any{
					"thinking":    map[string]any{"type": "enabled"},
					"web_search":  map[string]any{"options": map[string]any{"search_context_size": "medium"}},
					"tool_choice": map[string]any{"type": "function", "function": map[string]any{"name": "lookup"}},
				} {
					if !reflect.DeepEqual(body[field], want) {
						t.Errorf("%s = %#v, want %#v", field, body[field], want)
					}
				}
				if _, sent := body["extra_body"]; sent {
					t.Errorf("the extra body travelled as a field of its own: %#v", body["extra_body"])
				}
			})
		}
	}

	if after := asJSON(t, extra); !reflect.DeepEqual(after, before) {
		t.Errorf("the extra body was changed by the requests: %#v", after)
	}
}

// TestExtraBodyNeverBringsWhatTheDriverOwns checks the reserved fields against
// a config that leaves them to the driver.
func TestExtraBodyNeverBringsWhatTheDriverOwns(t *testing.T) {
	withSSRFBypass(t)

	config := &ChatConfig{ExtraBody: map[string]any{
		"tools": []map[string]any{{"type": "function", "function": map[string]any{"name": "lookup"}}},
	}}
	for _, driverCase := range extraBodyDrivers {
		t.Run(driverCase.name, func(t *testing.T) {
			body := chatBody(t, driverCase.new, "gpt-test", false, config)
			for _, field := range []string{"tools", "tool_choice", "extra_body"} {
				if _, sent := body[field]; sent {
					t.Errorf("%s = %#v, want it left out: the config named no tools", field, body[field])
				}
			}
		})
	}
}

// TestExtraBodyIsTheLastWordOverTheDriversThinkingMapping checks that a
// driver's own thinking mapping yields to the extra body, and that mapping
// leaves the caller's map as it was.
func TestExtraBodyIsTheLastWordOverTheDriversThinkingMapping(t *testing.T) {
	withSSRFBypass(t)

	for _, tc := range []struct {
		name     string
		driver   func(baseURL string) ModelDriver
		model    string
		thinking *bool
		extra    map[string]any
		check    func(t *testing.T, body map[string]any)
	}{
		{
			// The driver writes "off" into the root field for Qwen3.
			name: "openai enable_thinking", driver: extraBodyDrivers[0].new, model: "qwen3-8b", thinking: ptr(false),
			extra: map[string]any{"enable_thinking": true},
			check: func(t *testing.T, body map[string]any) {
				if body["enable_thinking"] != true {
					t.Errorf("enable_thinking = %#v, want true from the extra body", body["enable_thinking"])
				}
			},
		},
		{
			// The driver writes its own chat_template_kwargs for Qwen3, which
			// must not be written into the caller's object.
			name: "vllm chat_template_kwargs", driver: extraBodyDrivers[2].new, model: "qwen3-8b", thinking: ptr(false),
			extra: map[string]any{"chat_template_kwargs": map[string]any{"enable_thinking": true}},
			check: func(t *testing.T, body map[string]any) {
				kwargs, _ := body["chat_template_kwargs"].(map[string]any)
				if !reflect.DeepEqual(kwargs, map[string]any{"enable_thinking": true}) || body["enable_thinking"] != nil {
					t.Errorf("enable_thinking = %#v and %#v, want only chat_template_kwargs switched on", body["enable_thinking"], body["chat_template_kwargs"])
				}
			},
		},
		{
			// The driver maps the switch onto thinking.type for other models.
			name: "openai-api-compatible thinking", driver: extraBodyDrivers[1].new, model: "deepseek-r1", thinking: ptr(true),
			extra: map[string]any{"thinking": map[string]any{"type": "disabled"}},
			check: func(t *testing.T, body map[string]any) {
				if !reflect.DeepEqual(body["thinking"], map[string]any{"type": "disabled"}) {
					t.Errorf("thinking = %#v, want disabled from the extra body", body["thinking"])
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := asJSON(t, tc.extra)
			config := &ChatConfig{Thinking: tc.thinking, ExtraBody: tc.extra}
			tc.check(t, chatBody(t, tc.driver, tc.model, false, config))
			if after := asJSON(t, tc.extra); !reflect.DeepEqual(after, before) {
				t.Errorf("the extra body was changed by the request: %#v", after)
			}
		})
	}
}

// TestBuildRequestBodyCarriesNoExtraBodyField checks the shared builder on its
// own: the extra body's fields go into the request, and nothing says where
// they came from.
func TestBuildRequestBodyCarriesNoExtraBodyField(t *testing.T) {
	messages := []Message{{Role: "user", Content: "hello"}}

	body := buildRequestBody(&ChatConfig{ExtraBody: map[string]any{"thinking": "provider"}}, "m", messages, false)
	if len(body) != 4 || body["model"] != "m" || body["stream"] != false || body["thinking"] != "provider" ||
		!reflect.DeepEqual(body["messages"], buildChatMessages(messages)) {
		t.Errorf("body = %#v, want the model, the messages, the stream and the extra field", body)
	}

	// Without a config there is nothing to merge.
	body = buildRequestBody(nil, "m", messages, true)
	if len(body) != 3 || body["stream"] != true {
		t.Errorf("body = %#v, want only the model, the messages and the stream", body)
	}
}
