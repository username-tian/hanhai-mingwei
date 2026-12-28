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
	"context"
	"errors"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
)

// A node gives a model as it is when a provider is typed for it, which is how
// one is tried before its configuration is saved. Nobody saved it, and it is
// had through the model gateway as a saved model is: the gateway calls the
// provider with the credential typed for it and counts the call to the
// caller, and a provider it does not know is refused before anyone is asked.

// typedKey is the credential typed for a model given as it is. It opens
// nothing.
const typedKey = "typed-not-a-key-that-opens-anything"

func TestANodeCallsTheModelItIsGivenThroughTheGateway(t *testing.T) {
	for _, tc := range []struct {
		name string
		// model is the model given as it is, and output the key it is read
		// back under.
		model  string
		output string
		// script is the vendor's way of answering, when the plain completion
		// is not it.
		script func() gatewaytest.Script
		run    func(ctx context.Context, endpoint string) (map[string]any, error)
		want   string
	}{
		{
			name: "the LLM", model: "typed-chat", output: "content", want: "Hello from the vendor",
			run: func(ctx context.Context, endpoint string) (map[string]any, error) {
				return NewLLMComponent(LLMParam{ModelID: "typed-chat", Driver: "OpenAI-API-Compatible", APIKey: typedKey, BaseURL: endpoint, UserPrompt: "hello"}).Invoke(ctx, nil, nil)
			},
		},
		{
			name: "the Agent", model: "typed-chat", output: "content", want: "Hello from the vendor",
			run: func(ctx context.Context, endpoint string) (map[string]any, error) {
				return NewAgentComponent(agentParamFromMap(map[string]any{
					"llm_id": "typed-chat", "driver": "OpenAI-API-Compatible", "api_key": typedKey, "base_url": endpoint,
					"user_prompt": "hello", "max_rounds": 1,
				})).Invoke(ctx, nil, nil)
			},
		},
		{
			name: "the Categorize node, with a chat model", model: "typed-chat", output: "category", want: "Hello from the vendor",
			run: func(ctx context.Context, endpoint string) (map[string]any, error) {
				return NewCategorizeComponent(CategorizeParam{
					ModelID: "typed-chat", Driver: "OpenAI-API-Compatible", APIKey: typedKey, BaseURL: endpoint,
					Categories: []string{"Hello from the vendor", "other"},
				}).Invoke(ctx, nil, map[string]any{"query": "hi"})
			},
		},
		{
			// drex-max is a decision model as the catalog lists it, which is what
			// tells the node to ask the model for a decision.
			name: "the Categorize node, with a decision model", model: "drex-max", output: "category", want: "billing",
			script: func() gatewaytest.Script { return decisionAnswer(0.9, 0.1) },
			run: func(ctx context.Context, endpoint string) (map[string]any, error) {
				return NewCategorizeComponent(CategorizeParam{
					ModelID: "drex-max", Driver: "Nace", APIKey: typedKey, BaseURL: endpoint,
					Categories: []string{"billing", "sales"},
				}).Invoke(ctx, nil, map[string]any{"query": "hi"})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			if tc.script != nil {
				g.vendor.Script(tc.script())
			}
			// The production chat invoker, whatever another test left in its place.
			previous := getDefaultChatInvoker()
			SetDefaultChatInvoker(nil)
			t.Cleanup(func() { SetDefaultChatInvoker(previous) })

			out, err := tc.run(gatewayRun(), g.vendor.URL())
			if err != nil {
				t.Fatalf("the node failed: %v", err)
			}
			if got := out[tc.output]; got != tc.want {
				t.Fatalf("%s = %v, want %q", tc.output, got, tc.want)
			}

			// The provider was asked for the model as it was given, as the
			// credential typed for it, and the calls are the caller's team's.
			requests := g.vendor.Requests()
			if len(requests) == 0 || requests[0]["model"] != tc.model {
				t.Fatalf("the vendor was asked %+v, want the model %q", requests, tc.model)
			}
			for _, authorization := range g.vendor.Authorizations() {
				if authorization != "Bearer "+typedKey {
					t.Errorf("the vendor was asked as %q, want the typed key", authorization)
				}
			}
			var usage []entity.ModelUsage
			if err := g.db.Find(&usage).Error; err != nil {
				t.Fatal(err)
			}
			if len(usage) == 0 || usage[0].ModelName != tc.model || usage[0].TenantID != gatewayTeam || !usage[0].Succeeded {
				t.Errorf("the usage rows = %+v, want the call to %q counted to the team", usage, tc.model)
			}
		})
	}
}

// A model given as it is is the gateway's to serve: one given with a provider
// the catalog does not have is refused in words that name the provider and
// carry no credential, and a gateway that cannot be reached is reported as
// that. Nothing reaches a provider for either.
func TestAModelGivenAsItIsIsRefusedByTheGateway(t *testing.T) {
	for _, tc := range []struct {
		name      string
		unreached bool
		refused   func(err error) bool
	}{
		{"a provider the catalog does not have", false, func(err error) bool {
			failure := client.AsError(err)
			return failure != nil && failure.Code == protocol.CodeBadRequest && strings.Contains(failure.Message, "No-Such-Provider")
		}},
		{"a gateway that cannot be reached", true, func(err error) bool { return errors.Is(err, gateway.ErrGatewayUnavailable) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			if tc.unreached {
				gatewaytest.Unreachable(t)
			}
			_, err := NewLLMComponent(LLMParam{
				ModelID: "typed-chat", Driver: "No-Such-Provider", APIKey: typedKey, BaseURL: g.vendor.URL(), UserPrompt: "hello",
			}).Invoke(gatewayRun(), nil, nil)
			if err == nil || !tc.refused(err) {
				t.Fatalf("the node failed with %v, want the gateway's refusal", err)
			}
			if strings.Contains(err.Error(), typedKey) {
				t.Errorf("the refusal carries the credential: %v", err)
			}
			if g.vendor.Hits() != 0 {
				t.Errorf("the vendor was asked %d times, want none", g.vendor.Hits())
			}
		})
	}
}

// A key or an endpoint typed without a provider names no model of its own: the
// model is the reference's, served as its saved configuration says.
func TestAKeyTypedWithoutAProviderIsNotAModel(t *testing.T) {
	g := startModelGateway(t)
	g.seedModel(t, seededModel{ID: parityChatID, Provider: "OpenAI-API-Compatible", ModelName: "vendor-chat", ModelType: entity.ModelTypeChat})
	previous := getDefaultChatInvoker()
	SetDefaultChatInvoker(nil)
	t.Cleanup(func() { SetDefaultChatInvoker(previous) })

	if _, err := NewLLMComponent(LLMParam{ModelID: parityChatID, APIKey: typedKey, BaseURL: "http://127.0.0.1:9", UserPrompt: "hello"}).Invoke(gatewayRun(), nil, nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if requests := g.vendor.Requests(); len(requests) != 1 || requests[0]["model"] != "vendor-chat" {
		t.Fatalf("the vendor was asked %+v, want the saved model once", requests)
	}
	if authorizations := g.vendor.Authorizations(); authorizations[0] != "Bearer "+gatewayKey {
		t.Errorf("the vendor was asked as %q, want the saved model's key", authorizations[0])
	}
}
