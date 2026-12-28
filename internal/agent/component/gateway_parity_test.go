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
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"hanhai-mingwei/internal/agent/chat"
	agenttool "hanhai-mingwei/internal/agent/tool"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/gatewaytest"
)

// The canvas reached its models itself once: it read the model's provider,
// endpoint and key and called the provider. It reaches them through the model
// gateway now. What the provider is sent did not change. testdata holds what
// the old path sent the vendor for the canvas chat shapes, captured before the
// change against the vendor scripted below; the same shapes are run through
// the gateway against the same vendor, and what reaches the vendor, and what
// the node returns, are compared with it. The capture was written again for
// one thing that is the prompt's and not the path's: the document rules of
// the Agent's guardrail, when documents came to be made by the document
// pipeline.

// The references of the captured shapes, as the canvas names them.
const (
	parityChatID      = "0123456789abcdef0123456789abcdef"
	parityDecisionID  = "1123456789abcdef0123456789abcdef"
	parityTongyiID    = "2123456789abcdef0123456789abcdef"
	parityAnthropicID = "3123456789abcdef0123456789abcdef"
)

// canvasVendor is the vendor the old path's requests were captured against: a
// completion that calls a tool when the request declares tools, a stream that
// reasons before it answers, a plain completion, a decision endpoint and the
// Anthropic messages endpoint.
func canvasVendor(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if strings.HasSuffix(r.URL.Path, "/systemone") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"dec-1","answers":{"category_0":{"type":"noul","noul":0.2},"category_1":{"type":"noul","noul":0.9}},"usage":{"input_tokens":41,"output_tokens":3}}`)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/v1/messages") {
		anthropicVendorTurn(w, body)
		return
	}
	if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		http.NotFound(w, r)
		return
	}
	toolResult := hasToolResult(body["messages"])
	_, hasTools := body["tools"]
	switch {
	case !toolResult && hasTools:
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-tool","object":"chat.completion","model":"vendor-chat","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_retrieve_1","type":"function","function":{"name":"search_my_dateset","arguments":"{\"query\":\"hanhai-mingwei 是什么\"}"}}]}}],"usage":{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70}}`)
	case !toolResult && body["stream"] == true:
		streamVendor(w,
			`{"id":"chatcmpl-think","object":"chat.completion.chunk","model":"vendor-chat","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Let me "},"finish_reason":null}]}`,
			`{"id":"chatcmpl-think","object":"chat.completion.chunk","model":"vendor-chat","choices":[{"index":0,"delta":{"reasoning_content":"think."},"finish_reason":null}]}`,
			`{"id":"chatcmpl-think","object":"chat.completion.chunk","model":"vendor-chat","choices":[{"index":0,"delta":{"content":"Hello "},"finish_reason":null}]}`,
			`{"id":"chatcmpl-think","object":"chat.completion.chunk","model":"vendor-chat","choices":[{"index":0,"delta":{"content":"from the vendor"},"finish_reason":"stop"}]}`,
			`{"id":"chatcmpl-think","object":"chat.completion.chunk","model":"vendor-chat","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`,
		)
	case toolResult:
		streamVendor(w,
			`{"id":"chatcmpl-final","object":"chat.completion.chunk","model":"vendor-chat","choices":[{"index":0,"delta":{"role":"assistant","content":"hanhai-mingwei is "},"finish_reason":null}]}`,
			`{"id":"chatcmpl-final","object":"chat.completion.chunk","model":"vendor-chat","choices":[{"index":0,"delta":{"content":"an engine."},"finish_reason":"stop"}]}`,
			`{"id":"chatcmpl-final","object":"chat.completion.chunk","model":"vendor-chat","choices":[],"usage":{"prompt_tokens":80,"completion_tokens":5,"total_tokens":85}}`,
		)
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-plain","object":"chat.completion","model":"vendor-chat","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Hello from the vendor"}}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`)
	}
}

// anthropicVendorTurn answers the two turns of a ReAct round: a tool call
// first, and the answer once the tool's result is back.
func anthropicVendorTurn(w http.ResponseWriter, body map[string]any) {
	if !hasToolResult(body["messages"]) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_001","type":"message","role":"assistant","content":[{"type":"tool_use","id":"toolu_01","name":"search_my_dateset","input":{"query":"hanhai-mingwei 是什么"}}],"stop_reason":"tool_use","usage":{"input_tokens":50,"output_tokens":20}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []string{
		"event: message_start\n" + `data: {"type": "message_start", "message": {"id": "msg_002", "type": "message", "role": "assistant", "content": [], "model": "qwen3.5-27b", "usage": {"input_tokens": 80, "output_tokens": 1}}}` + "\n\n",
		"event: content_block_start\n" + `data: {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}}` + "\n\n",
		"event: content_block_delta\n" + `data: {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Anthropic answer."}}` + "\n\n",
		"event: content_block_stop\n" + `data: {"type": "content_block_stop", "index": 0}` + "\n\n",
		"event: message_delta\n" + `data: {"type": "message_delta", "delta": {"stop_reason": "end_turn"}, "usage": {"output_tokens": 30}}` + "\n\n",
		"event: message_stop\n" + `data: {"type": "message_stop"}` + "\n\n",
	} {
		_, _ = io.WriteString(w, event)
	}
}

// hasToolResult reports whether a request's messages carry a tool's answer,
// which is how the vendor tells the turn after a tool call.
func hasToolResult(raw any) bool {
	messages, _ := raw.([]any)
	for _, message := range messages {
		m, _ := message.(map[string]any)
		if role, _ := m["role"].(string); role == "tool" {
			return true
		}
		blocks, _ := m["content"].([]any)
		for _, block := range blocks {
			if kind, _ := block.(map[string]any)["type"].(string); kind == "tool_result" {
				return true
			}
		}
	}
	return false
}

// streamVendor answers a streamed completion with the frames, as the
// OpenAI-compatible driver reads them.
func streamVendor(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, frame := range frames {
		_, _ = io.WriteString(w, "data: "+frame+"\n\n")
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func TestCanvasCallsSendTheVendorWhatTheOldModelPathSent(t *testing.T) {
	g := startModelGateway(t)
	g.vendor.Script(canvasVendor)
	for _, model := range []seededModel{
		{ID: parityChatID, Provider: "OpenAI-API-Compatible", ModelName: "vendor-chat", ModelType: entity.ModelTypeChat},
		{ID: parityDecisionID, Provider: "SystemOne", ModelName: "vendor-decision", ModelType: entity.ModelTypeDecision},
		{ID: parityTongyiID, Provider: "Tongyi-Qianwen", ModelName: "qwen-flash", ModelType: entity.ModelTypeChat},
		{ID: parityAnthropicID, Provider: "Anthropic", ModelName: "qwen3.5-27b", ModelType: entity.ModelTypeChat},
	} {
		g.seedModel(t, model)
	}
	previous := agenttool.GetRetrievalService()
	agenttool.SetRetrievalService(&fakeAgentRetrievalService{chunks: []agenttool.RetrievalChunk{{ID: "c1", Content: "STAGE3C-CHUNK hanhai-mingwei is an engine."}}})
	t.Cleanup(func() { agenttool.SetRetrievalService(previous) })

	ctx, db := gatewayRun(), g.db
	invoker := &einoChatInvoker{}
	// agent is an Agent with the Retrieval tool, on the model ref names.
	agent := func(ref string) map[string]any {
		return map[string]any{
			"llm_id": ref, "max_rounds": 3, "sys_prompt": "You are a test assistant.",
			"prompts": []any{map[string]any{"role": "user", "content": "The user query is hanhai-mingwei 是什么"}},
			"tools":   []any{map[string]any{"component_name": "Retrieval", "name": "Retrieval", "params": map[string]any{"dataset_ids": []any{"8d4eec40b50548cab31d4985bd807e23"}}}},
		}
	}
	// react runs the production ReAct runner, as the Agent node does.
	react := func(ref string) (any, error) {
		msg, err := runEinoReActAgent(ctx, agentParamFromMap(agent(ref)))
		if msg == nil {
			return nil, err
		}
		return map[string]any{"content": msg.Content, "reasoning": msg.ReasoningContent}, err
	}
	// component runs a node and returns its outputs, an empty map when it
	// returned none, as the old path's capture recorded them.
	component := func(run func() (map[string]any, error)) (any, error) {
		out, err := run()
		if out == nil {
			out = map[string]any{}
		}
		return out, err
	}
	shapes := []struct {
		name string
		run  func() (any, error)
	}{
		{"invoke_nostream_tools", func() (any, error) {
			return invoker.Invoke(ctx, db, ChatInvokeRequest{
				ModelName:   parityChatID,
				Messages:    []schema.Message{{Role: schema.System, Content: "You are terse."}, {Role: schema.User, Content: "what is hanhai-mingwei?"}},
				Temperature: new(0.3), TopP: new(0.9), MaxTokens: new(64), Thinking: "disabled",
				Tools:      []chat.Tool{{Type: "function", Function: chat.ToolFunction{Name: "lookup", Description: "Look a term up", Parameters: map[string]any{"type": "object", "properties": map[string]any{"term": map[string]any{"type": "string"}}}}}},
				ToolChoice: chat.ToolChoiceRequired,
			})
		}},
		{"stream_thinking", func() (any, error) {
			var deltas []string
			resp, err := invoker.Stream(ctx, db, ChatInvokeRequest{
				ModelName: parityChatID,
				Messages:  []schema.Message{{Role: schema.User, Content: "hello"}},
				MaxTokens: new(32), Thinking: "enabled",
			}, func(delta string, isThink bool) error {
				deltas = append(deltas, fmt.Sprintf("%t:%s", isThink, delta))
				return nil
			})
			if deltas == nil {
				deltas = []string{}
			}
			return map[string]any{"deltas": deltas, "response": resp}, err
		}},
		{"llm_component", func() (any, error) {
			return component(func() (map[string]any, error) {
				return NewLLMComponent(LLMParam{ModelID: parityChatID, UserPrompt: "Summarize: hanhai-mingwei", Cite: false, MaxTokens: new(16)}).Invoke(ctx, db, nil)
			})
		}},
		{"categorize_decision", func() (any, error) {
			return component(func() (map[string]any, error) {
				return NewCategorizeComponent(CategorizeParam{
					ModelID: parityDecisionID, Categories: []string{"billing", "technical"},
					CategoryDescriptions: map[string]string{"billing": "Payments and invoices", "technical": "Bugs and errors"},
					CategoryRoutes:       map[string]string{"technical": "node-tech", "billing": "node-billing"},
					SysPrompt:            "Prefer technical for error reports.",
				}).Invoke(ctx, db, map[string]any{"query": "Login is broken"})
			})
		}},
		{"agent_react", func() (any, error) { return react(parityChatID) }},
		{"tongyi_suffix", func() (any, error) {
			return component(func() (map[string]any, error) {
				return NewLLMComponent(LLMParam{ModelID: parityTongyiID, UserPrompt: "hi", Cite: false}).Invoke(ctx, db, nil)
			})
		}},
		{"agent_react_anthropic", func() (any, error) { return react(parityAnthropicID) }},
	}

	captured := gatewaytest.ReadShapes(t, "testdata/stage3c_old_vendor.json")
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			want, ok := captured[shape.name]
			if !ok {
				t.Fatalf("the old path's capture has no shape %q", shape.name)
			}
			before := len(g.vendor.Paths())
			observable, err := shape.run()
			message := ""
			if err != nil {
				message = err.Error()
			}
			if message != want.Error {
				t.Fatalf("the node failed otherwise than the old path did: got %q, want %q", message, want.Error)
			}
			gatewaytest.AssertVendorMatch(t, want.Vendor, g.vendor.RequestsSince(before))
			gatewaytest.AssertObservableMatch(t, want.Observable, observable)
		})
	}
}
