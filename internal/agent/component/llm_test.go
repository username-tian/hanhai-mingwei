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

// Package component — LLM unit tests.
//
// Tests stub the ChatInvoker, the seam the production path leaves between a
// node and the model: the production path flows through einoChatInvoker, which
// resolves the model through the model gateway and streams what the provider
// sends. What the gateway says of the model is asked for before the seam, so
// the tests name a model the gateway has (stubModelID) as a run of its team
// (stubRun), and the gateway is the real one over the test's store. The
// provider is what is spared. Here we focus on the component contract:
//   - inputs → outputs map shape
//   - json_output parsing
//   - Stream variant emits the same payload + closes
//   - error path surfaces invoker errors
//   - variable reference substitution is the canvas engine's job, not
//     this component's — we only verify the raw user_prompt is passed
//     through to the invoker.
package component

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/tokenizer"

	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"
)

// stubInvoker is a programmable ChatInvoker used by these tests.
type stubInvoker struct {
	resp     *ChatInvokeResponse
	err      error
	captured *ChatInvokeRequest
	calls    int
}

func (s *stubInvoker) Invoke(_ context.Context, _ *gorm.DB, req ChatInvokeRequest) (*ChatInvokeResponse, error) {
	s.calls++
	cp := req
	s.captured = &cp
	if s.err != nil {
		return nil, s.err
	}
	return s.resp, nil
}

// userContent is the user message of the request the invoker captured.
func (s *stubInvoker) userContent(t *testing.T) string {
	t.Helper()
	if s.captured == nil {
		t.Fatal("invoker was not called")
	}
	for _, m := range s.captured.Messages {
		if m.Role == schema.User {
			return m.Content
		}
	}
	t.Fatalf("no user message captured: %+v", s.captured.Messages)
	return ""
}

// withStubInvoker swaps the package-level ChatInvoker for the duration of t.
// The node asks the model gateway what it may do with its model before it asks
// the invoker, so the store the gateway serves is opened with the stub model
// in it; the store is returned for a test that saves other models in it.
func withStubInvoker(t *testing.T, s ChatInvoker) *modelGateway {
	t.Helper()
	g := stubModelGateway(t)
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(s)
	t.Cleanup(func() { SetDefaultChatInvoker(prev) })
	return g
}

func TestLLM_Invoke_HappyPath(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "hello", Model: "echo-model", Stopped: true, Tokens: 7}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: stubModelID})
	out, err := c.Invoke(stubRun(t), nil, map[string]any{
		"user_prompt": "hi",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], "hello"; got != want {
		t.Errorf("content=%v, want %v", got, want)
	}
	if got, want := out["model"], "echo-model"; got != want {
		t.Errorf("model=%v, want %v", got, want)
	}
	if got, want := out["stopped"], true; got != want {
		t.Errorf("stopped=%v, want %v", got, want)
	}
	if stub.calls != 1 {
		t.Errorf("invoker calls=%d, want 1", stub.calls)
	}
	if stub.captured == nil || stub.captured.ModelName != stubModelID {
		t.Errorf("ModelName not propagated: %+v", stub.captured)
	}
	if len(stub.captured.Messages) != 1 || stub.captured.Messages[0].Role != schema.User || stub.captured.Messages[0].Content != "hi" {
		t.Errorf("messages not built correctly: %+v", stub.captured.Messages)
	}
}

func TestLLM_Invoke_JSONOutput(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: `{"k":"v"}`, Model: "echo", Stopped: true}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: stubModelID})
	out, err := c.Invoke(stubRun(t), nil, map[string]any{
		"user_prompt": "give me json",
		"json_output": true,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got, want := out["content"], `{"k":"v"}`; got != want {
		t.Errorf("content=%v, want %v", got, want)
	}
	parsed, ok := out["json"].(map[string]any)
	if !ok {
		t.Fatalf("json output missing or wrong type: %T", out["json"])
	}
	if parsed["k"] != "v" {
		t.Errorf("json[k]=%v, want v", parsed["k"])
	}
}

func TestLLM_Invoke_SystemAndUser(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "echo"}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: stubModelID})
	_, err := c.Invoke(stubRun(t), nil, map[string]any{
		"system_prompt": "you are helpful",
		"user_prompt":   "say hi",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if got := len(stub.captured.Messages); got != 2 {
		t.Fatalf("messages=%d, want 2", got)
	}
	if stub.captured.Messages[0].Role != schema.System || stub.captured.Messages[0].Content != "you are helpful" {
		t.Errorf("system msg wrong: %+v", stub.captured.Messages[0])
	}
	if stub.captured.Messages[1].Role != schema.User || stub.captured.Messages[1].Content != "say hi" {
		t.Errorf("user msg wrong: %+v", stub.captured.Messages[1])
	}
}

func TestLLM_Stream(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "streamed", Model: "echo", Stopped: true}}
	withStubInvoker(t, stub)

	c := NewLLMComponent(LLMParam{ModelID: stubModelID})
	ch, err := c.Stream(stubRun(t), nil, map[string]any{"user_prompt": "go"})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	// Drain all chunks; the implementation emits content + done
	// over the goroutine-streaming pattern.
	var got []map[string]any
	for chunk := range ch {
		got = append(got, chunk)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 chunks (content + done), got %d", len(got))
	}
	if got[0]["content"] != "streamed" {
		t.Errorf("chunk[0].content=%v, want 'streamed'", got[0]["content"])
	}
	if got[1]["done"] != true {
		t.Errorf("chunk[1].done=%v, want true", got[1]["done"])
	}
}

func TestLLM_Invoke_MissingModelID(t *testing.T) {
	withStubInvoker(t, &stubInvoker{resp: &ChatInvokeResponse{Content: "should not be called"}})
	c := NewLLMComponent(LLMParam{}) // no model_id
	_, err := c.Invoke(stubRun(t), nil, map[string]any{"user_prompt": "x"})
	if err == nil {
		t.Fatal("expected ParamError for missing model_id")
	}
	var pe *ParamError
	if !errors.As(err, &pe) {
		t.Errorf("err type=%T, want *ParamError", err)
	}
}

func TestLLM_Invoke_InvokerError(t *testing.T) {
	stub := &stubInvoker{err: errors.New("upstream blew up")}
	withStubInvoker(t, stub)
	c := NewLLMComponent(LLMParam{ModelID: stubModelID})
	_, err := c.Invoke(stubRun(t), nil, map[string]any{"user_prompt": "x"})
	if err == nil {
		t.Fatal("expected error to propagate")
	}
	if stub.calls != 1 {
		t.Errorf("calls=%d, want 1", stub.calls)
	}
}

func TestLLM_Registered(t *testing.T) {
	names := RegisteredNames()
	if !slices.Contains(names, "llm") {
		t.Fatalf("LLM not registered; names=%v", names)
	}
	// And a factory round-trip.
	c, err := New("LLM", map[string]any{"model_id": "echo"})
	if err != nil {
		t.Fatalf("New(LLM): %v", err)
	}
	if c.Name() != "LLM" {
		t.Errorf("Name()=%q, want LLM", c.Name())
	}
}

func TestComponentThinkingDefaults(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		base   string
		inputs map[string]any
		want   string
	}{
		{name: "missing", want: "disabled"},
		{name: "empty", inputs: map[string]any{"thinking": ""}, want: "disabled"},
		{name: "default", inputs: map[string]any{"thinking": "default"}, want: "disabled"},
		{name: "disabled", inputs: map[string]any{"thinking": "disabled"}, want: "disabled"},
		{name: "enabled", inputs: map[string]any{"thinking": "enabled"}, want: "enabled"},
		{name: "saved default", base: "default", want: "disabled"},
		{name: "saved enabled", base: "enabled", want: "enabled"},
		{name: "reset enabled to default", base: "enabled", inputs: map[string]any{"thinking": "default"}, want: "disabled"},
		{name: "reset enabled to empty", base: "enabled", inputs: map[string]any{"thinking": ""}, want: "disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeLLMParam(LLMParam{Thinking: tc.base}, tc.inputs).Thinking; got != tc.want {
				t.Errorf("LLM thinking = %q, want %q", got, tc.want)
			}
			if got := mergeAgentParam(AgentParam{Thinking: tc.base}, tc.inputs).Thinking; got != tc.want {
				t.Errorf("Agent thinking = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLLM_ForwardsThinkingParam(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok"}}
	withStubInvoker(t, stub)
	for _, thinking := range []string{"", "default", "disabled", "enabled"} {
		t.Run(thinking, func(t *testing.T) {
			c := NewLLMComponent(LLMParam{ModelID: stubModelID, Thinking: thinking})
			if _, err := c.Invoke(stubRun(t), nil, map[string]any{"user_prompt": "hello"}); err != nil {
				t.Fatal(err)
			}
			want := "disabled"
			if thinking == "enabled" {
				want = "enabled"
			}
			if stub.captured.Thinking != want {
				t.Fatalf("invoker thinking = %q, want %q", stub.captured.Thinking, want)
			}
		})
	}
}

// TestLLM_Invoke_FitsToTheSavedModelsContextWindow covers the reference paths
// of the fitting budget: the context window of the model the reference names,
// whichever way it is named. A row's own max_tokens override drives trimming
// even though the catalog reports 128k; without one the catalog's window
// applies and a prompt far beyond the 8192 fallback survives.
//
// NOTE: the catalog half couples to the provider catalog ("gpt-4o" must carry
// a context_length well above 8000). The >=8000 threshold is robust to catalog
// bumps; if gpt-4o's context_length were ever lowered below ~8k, the test
// failing is the correct signal.
func TestLLM_Invoke_FitsToTheSavedModelsContextWindow(t *testing.T) {
	const modelID = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name     string
		ref      string
		extra    string
		min, max int
	}{
		{"catalog window by id", modelID, "", 8000, 1 << 30},
		{"catalog window by composite name", "gpt-4o@default@OpenAI", "", 8000, 1 << 30},
		{"catalog window by name without instance", "gpt-4o@OpenAI", "", 8000, 1 << 30},
		{"row override by id", modelID, `{"max_tokens": 2000}`, 1000, 2000},
		{"row override by composite name", "gpt-4o@OpenAI", `{"max_tokens": 2000}`, 1000, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "stub"}}
			g := withStubInvoker(t, stub)
			g.seedModel(t, seededModel{ID: modelID, Provider: "OpenAI", ModelName: "gpt-4o", ModelType: entity.ModelTypeChat, Extra: tc.extra})

			bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
			c := NewLLMComponent(LLMParam{ModelID: tc.ref})
			if _, err := c.Invoke(gatewayRun(), g.db, map[string]any{"user_prompt": bigPrompt}); err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			userContent := stub.userContent(t)
			// 97% of the 2000-token override budget; the catalog's 128k must not
			// apply to a row that overrides it.
			if got := tokenizer.NumTokensFromString(userContent); got < tc.min || got > tc.max {
				t.Fatalf("user message = %d tokens; want it fitted to [%d, %d]", got, tc.min, tc.max)
			}
			if tc.min == 8000 && !strings.Contains(userContent, bigPrompt) {
				t.Fatal("user prompt was modified by fitting despite fitting the context window")
			}
		})
	}
}

// TestLLM_Invoke_MaxTokensStillOutputCapAndNotBudget pins the core semantics
// of the content_length change: the canvas max_tokens must still reach the
// invoker as the generation cap, but must NOT be the message-fitting budget.
// A small max_tokens with a 40k-token prompt would be trimmed to ~500 tokens
// under the old behavior; the prompt must survive under the content_length
// budget.
func TestLLM_Invoke_MaxTokensStillOutputCapAndNotBudget(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "echo", Stopped: true}}
	g := withStubInvoker(t, stub)
	g.seedModel(t, seededModel{ID: "0123456789abcdef0123456789abcdef", Provider: "OpenAI", ModelName: "gpt-4o", ModelType: entity.ModelTypeChat})

	bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
	maxOut := 512
	c := NewLLMComponent(LLMParam{ModelID: "0123456789abcdef0123456789abcdef", MaxTokens: &maxOut})
	if _, err := c.Invoke(gatewayRun(), g.db, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}
	// Generation cap still flows to the invoker.
	if stub.captured.MaxTokens == nil || *stub.captured.MaxTokens != maxOut {
		t.Fatalf("MaxTokens = %v, want %d (generation cap must still be forwarded)", stub.captured.MaxTokens, maxOut)
	}
	// ...but is not the fitting budget: the 40k prompt must survive.
	if got := tokenizer.NumTokensFromString(stub.userContent(t)); got < 8000 {
		t.Fatalf("user message trimmed to %d tokens; max_tokens must not be the fitting budget", got)
	}
}

// TestLLM_Invoke_ModelWithoutContextWindowFitsTo8192 is the one case a prompt
// is fitted to a budget nobody named: the gateway answers that the model has
// no context length configured, and the messages are fitted to 8192, matching
// Python's chat_mdl.max_length default.
func TestLLM_Invoke_ModelWithoutContextWindowFitsTo8192(t *testing.T) {
	stub := &stubInvoker{resp: &ChatInvokeResponse{Content: "ok", Model: "echo", Stopped: true}}
	g := withStubInvoker(t, stub)
	// A model the catalog has no entry for, and one with no max_tokens of its
	// own: the gateway has no context window to answer with.
	const modelID = "7123456789abcdef0123456789abcdef"
	g.seedModel(t, seededModel{ID: modelID, Provider: "OpenAI-API-Compatible", ModelName: "no-window-model", ModelType: entity.ModelTypeChat})

	bigPrompt := strings.Repeat("x ", 20000) // ~40k tokens
	c := NewLLMComponent(LLMParam{ModelID: modelID})
	if _, err := c.Invoke(stubRun(t), nil, map[string]any{"user_prompt": bigPrompt}); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if stub.captured == nil {
		t.Fatal("invoker was not called")
	}
	userContent := stub.userContent(t)
	if got := tokenizer.NumTokensFromString(userContent); got >= 8000 {
		t.Fatalf("user message not trimmed under the 8192 default budget: %d tokens", got)
	}
}

// TestCleanFormattedAnswer pins cleanFormattedAnswer's pipeline: think-block
// strip (common.StripThinkTrailing) first, then JSON-fence prefix/suffix.
func TestCleanFormattedAnswer(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "plain answer", want: "plain answer"},
		{name: "think prefix", in: "<think>reasoning</think>{\"a\":1}", want: "{\"a\":1}"},
		{name: "mid-text think", in: "note<think>reasoning</think>{\"a\":1}", want: "{\"a\":1}"},
		{name: "json fence", in: "```json\n{\"a\":1}\n```", want: "\n{\"a\":1}\n"},
		{name: "think then fence", in: "<think>reasoning</think>```json\n{\"a\":1}\n```", want: "\n{\"a\":1}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanFormattedAnswer(tt.in); got != tt.want {
				t.Errorf("cleanFormattedAnswer(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
