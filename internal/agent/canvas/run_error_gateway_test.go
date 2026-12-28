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

package canvas

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"hanhai-mingwei/internal/agent/component"
	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
)

// A run the model gateway refuses ends with an error event that says how the
// caller is answered: with the status that says what was refused, and in the
// gateway's own words. The refusal reaches the runner wrapped in what each
// layer added on its way out of the node, and is recognised all the same.
func TestRunRefusedByTheModelGatewayEndsWithHowToAnswerIt(t *testing.T) {
	quota := protocol.NewError(protocol.CodeQuotaExceeded, "the model usage quota is exceeded: the day calls quota for team t1 on model m1 is exceeded: 100 of 100 calls used")
	quota.Detail.Quota = &protocol.Quota{Scope: "team", TenantID: "t1", ModelID: "m1", Period: "day", Metric: "calls", Limit: 100, Used: 100}
	for _, tc := range []struct {
		name string
		// answer is what the gateway answers every request of the run with.
		answer    *protocol.Error
		unreached bool
		want      ErrorEvent
	}{
		{
			name:   "a model the caller may not use",
			answer: protocol.NewError(protocol.CodeNotAllowed, "you are not allowed to use this model"),
			want: ErrorEvent{
				Message: "you are not allowed to use this model", Kind: RunErrorKindModelNotAllowed,
				Status: http.StatusForbidden, Code: "not_allowed",
			},
		},
		{
			name:   "a quota that is used up",
			answer: quota,
			want: ErrorEvent{
				Message: "the model usage quota is exceeded: the day calls quota for team t1 on model m1 is exceeded: 100 of 100 calls used",
				Kind:    RunErrorKindQuotaExceeded, Status: http.StatusTooManyRequests, Code: "quota_exceeded",
			},
		},
		{
			name:   "a model that was not saved",
			answer: protocol.NewError(protocol.CodeNotFound, "the model was not found: model m1"),
			// Nothing was refused that a status of its own says: the run
			// failed, as it did before there was a gateway.
			want: ErrorEvent{Message: "the model was not found: model m1", Code: "not_found"},
		},
		{
			name:   "a provider that failed the call",
			answer: protocol.NewError(protocol.CodeProviderError, "the provider answered HTTP 500"),
			want:   ErrorEvent{Message: "the provider answered HTTP 500", Code: "provider_error"},
		},
		{
			name:      "a gateway that cannot be reached",
			unreached: true,
			// No refusal was made, and the transport's words are not the run's.
			want: ErrorEvent{
				Message: ModelGatewayUnavailableMessage, Kind: RunErrorKindModelGatewayUnavailable,
				Status: http.StatusServiceUnavailable, Code: "unavailable",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gatewaytest.Refusing(t, tc.answer)
			if tc.unreached {
				gatewaytest.Unreachable(t)
			}
			// The node is on the production chat invoker, whatever another
			// test left in its place.
			previous := component.GetDefaultChatInvokerForTest()
			component.SetDefaultChatInvoker(nil)
			t.Cleanup(func() { component.SetDefaultChatInvoker(previous) })

			// run is what the agent service does with a canvas: compiles it
			// and invokes it, handing back what it ended with.
			run := func(ctx context.Context, _ map[string]any) (*CanvasState, error) {
				compiled, err := Compile(ctx, &Canvas{
					Components: map[string]CanvasComponent{
						"begin_0": {
							Obj:        CanvasComponentObj{ComponentName: "Begin", Params: map[string]any{}},
							Downstream: []string{"llm_0"},
						},
						"llm_0": {
							Obj: CanvasComponentObj{
								ComponentName: "LLM",
								Params:        map[string]any{"model_id": "m1", "user_prompt": "hello"},
							},
							Upstream: []string{"begin_0"},
						},
					},
					Path: []string{"begin_0", "llm_0"},
				})
				if err != nil {
					return nil, err
				}
				state := NewCanvasState("run-refused", "task-refused")
				state.Sys["tenant_id"] = "t1"
				ctx = runtime.WithState(ctx, state)
				ctx = runtime.WithDeferredNodeRegistry(ctx)
				_, err = compiled.Workflow.Invoke(ctx, map[string]any{"query": "go"})
				return state, err
			}

			var got *ErrorEvent
			for event := range NewRunner().Run(t.Context(), run, "canvas", "session", nil, map[string]any{}) {
				if event.Type != "error" {
					continue
				}
				var payload ErrorEvent
				if err := json.Unmarshal([]byte(event.Data), &payload); err != nil {
					t.Fatalf("decode the error event: %v", err)
				}
				got = &payload
			}
			if got == nil {
				t.Fatal("the run ended without an error event")
			}
			if *got != tc.want {
				t.Errorf("the run ended with %+v, want %+v", *got, tc.want)
			}
		})
	}
}
