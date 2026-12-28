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

package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// typedKey is the credential a caller hands the factory with a model it was
// given as it is. It opens nothing.
const typedKey = "typed-not-a-key-that-opens-anything"

// decisionAnswers makes the vendor answer a decision request with one noul for
// each question it was asked.
func decisionAnswers(vendor *gatewaytest.Vendor) {
	vendor.Script(func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		questions, _ := body["questions"].(map[string]any)
		answers := make(map[string]any, len(questions))
		for key := range questions {
			answers[key] = map[string]any{"type": "noul", "noul": 0.25}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	})
}

func oneQuestion() *models.DecideRequest {
	return &models.DecideRequest{
		State:     map[string]string{"passage": "a passage"},
		Questions: map[string]models.Question{"relevant": models.Noul{Instructions: "is the passage relevant?"}},
	}
}

// A model the deployment gives as it is reaches the provider through the
// gateway as a saved one does: the driver is the gateway's, the provider is
// asked with the credential the deployment holds, and the call is counted to
// the caller the context names.
func TestFactoryInlineDriverCallsTheModelGivenAsItIs(t *testing.T) {
	b := newBench(t)
	decisionAnswers(b.vendor)
	ctx := as(member)

	driver, err := client.NewFactory().InlineDriver(ctx, "SystemOne", "decision-model", b.vendor.URL()+"/systemone", typedKey)
	if err != nil {
		t.Fatalf("InlineDriver: %v", err)
	}
	if driver.Name() != "SystemOne" || driver.Resolution() == nil || driver.Resolution().Info.Name != "decision-model" {
		t.Fatalf("the driver = %q for %+v, want SystemOne's for decision-model", driver.Name(), driver.Resolution())
	}
	answer, err := driver.Decide(ctx, nil, oneQuestion(), nil, nil)
	if err != nil {
		t.Fatalf("a decision through the inline driver: %v", err)
	}
	if answer == nil || answer.Answers["relevant"].Noul == nil || *answer.Answers["relevant"].Noul != 0.25 {
		t.Fatalf("the answer = %+v, want the vendor's", answer)
	}

	// The model was resolved, then called; the vendor was asked once, where the
	// model was said to be, with the credential the caller gave.
	if paths := b.gateway.Paths(); len(paths) != 2 || paths[0] != "POST /v1/resolve" || paths[1] != "POST /v1/call/decide" {
		t.Errorf("the gateway was asked for %v, want the model resolved and then called", paths)
	}
	if paths := b.vendor.Paths(); len(paths) != 1 || paths[0] != "POST /systemone" {
		t.Errorf("the vendor was asked for %v, want one POST /systemone", paths)
	}
	if authorizations := b.vendor.Authorizations(); authorizations[0] != "Bearer "+typedKey {
		t.Errorf("the vendor was asked as %q, want the typed key", authorizations[0])
	}
	if requests := b.vendor.Requests(); len(requests) != 1 || requests[0]["model"] != "decision-model" {
		t.Errorf("the vendor was asked %+v, want the model as it was given", requests)
	}
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].UserID != member || rows[0].TenantID != team ||
		rows[0].ModelName != "decision-model" || rows[0].ProviderName != "SystemOne" || !rows[0].Succeeded {
		t.Errorf("the usage rows = %+v, want the member's call counted", rows)
	}
}

// A chat model given as it is is built as a saved one is: on the gateway's
// driver, with nothing that opens the provider, and calling it is the
// caller's. What the gateway says of it is read the same way.
func TestFactoryBuildsAChatModelGivenAsItIs(t *testing.T) {
	b := newBench(t)
	factory := client.NewFactory()
	ctx := as(member)

	model, err := factory.NewInlineChatModel(ctx, "OpenAI-API-Compatible", "vendor-chat", b.vendor.URL()+"/v1", typedKey)
	if err != nil {
		t.Fatalf("NewInlineChatModel: %v", err)
	}
	// The key was the caller's to give, and stays with the gateway.
	if _, onTheWire := model.ModelDriver.(*client.Driver); !onTheWire {
		t.Fatalf("the model was built on %T, want the gateway's driver", model.ModelDriver)
	}
	if model.ModelName == nil || *model.ModelName != "vendor-chat" || model.ModelID != "" || model.APIConfig != nil {
		t.Fatalf("the model = name %v, id %q, config %+v; want vendor-chat with no saved id and no endpoint configuration", model.ModelName, model.ModelID, model.APIConfig)
	}
	answer, err := model.ChatWithMessages(ctx, hello(), nil, nil)
	if err != nil || answer == nil || answer.Answer == nil || *answer.Answer != "Hello from the vendor" {
		t.Fatalf("a completion through the inline chat model = (%+v, %v), want the vendor's answer", answer, err)
	}
	if paths := b.vendor.Paths(); len(paths) != 1 || paths[0] != "POST /v1/chat/completions" {
		t.Errorf("the vendor was asked for %v, want one POST /v1/chat/completions", paths)
	}
	if authorizations := b.vendor.Authorizations(); authorizations[0] != "Bearer "+typedKey {
		t.Errorf("the vendor was asked as %q, want the typed key", authorizations[0])
	}
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].UserID != member || rows[0].ModelName != "vendor-chat" || !rows[0].Succeeded {
		t.Errorf("the usage rows = %+v, want the member's call counted", rows)
	}

	// What the gateway says of a model given as it is is what the catalog
	// knows of it, and asking is not calling.
	info, err := factory.ResolveInlineInfo(ctx, "OpenAI", "gpt-4o", "", "")
	if err != nil || info == nil || info.Name != "gpt-4o" || !slices.Contains(info.ModelTypes, "chat") || info.ContextLength <= 0 {
		t.Fatalf("what the gateway says of gpt-4o = (%+v, %v), want the catalog's chat model", info, err)
	}
	if b.vendor.Hits() != 1 {
		t.Errorf("the vendor was asked %d times, want the one call", b.vendor.Hits())
	}
}

// A model given inline is nobody's saved configuration: a caller without a
// team of their own is answered as one is.
func TestFactoryInlineDriverServesACallerWithoutATeam(t *testing.T) {
	b := newBench(t)
	decisionAnswers(b.vendor)

	driver, err := client.NewFactory().InlineDriver(context.Background(), "SystemOne", "decision-model", b.vendor.URL(), typedKey)
	if err != nil {
		t.Fatalf("InlineDriver: %v", err)
	}
	if answer, err := driver.Decide(context.Background(), nil, oneQuestion(), nil, nil); err != nil || answer == nil {
		t.Fatalf("a decision by a caller without a team = (%+v, %v), want the vendor's answer", answer, err)
	}
	if paths := b.vendor.Paths(); len(paths) != 1 || paths[0] != "POST /systemone" {
		t.Errorf("the vendor was asked for %v, want one POST /systemone", paths)
	}
}

// What the gateway cannot serve is refused where the driver is asked for, in
// words that carry no credential, and nothing reaches a provider for it.
func TestFactoryInlineDriverRefusesWhatItCannotServe(t *testing.T) {
	b := newBench(t)
	factory := client.NewFactory()
	ctx := as(member)

	refused := func(provider, model string) error {
		t.Helper()
		driver, err := factory.InlineDriver(ctx, provider, model, b.vendor.URL(), typedKey)
		if driver != nil {
			t.Fatalf("InlineDriver(%q, %q) built a driver, want none", provider, model)
		}
		if strings.Contains(err.Error(), typedKey) {
			t.Errorf("InlineDriver(%q, %q) = %v, which carries the credential", provider, model, err)
		}
		return err
	}

	// A model with no provider or no name is no model to call.
	for _, tc := range []struct{ name, provider, model string }{
		{"a model with no name", "SystemOne", ""},
		{"a model with no provider", "", "decision-model"},
	} {
		if err := refused(tc.provider, tc.model); !errors.Is(err, modelconfig.ErrConfigUnavailable) {
			t.Errorf("%s: InlineDriver = %v, want ErrConfigUnavailable", tc.name, err)
		}
	}
	// A provider the catalog does not have is the gateway's to say.
	unknown := refused("No-Such-Provider", "decision-model")
	if failure := client.AsError(unknown); failure == nil || failure.Code != protocol.CodeBadRequest || !strings.Contains(failure.Message, "No-Such-Provider") {
		t.Errorf("a provider the catalog does not have = %v, want the gateway's refusal naming it", unknown)
	}

	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closed.Close()
	client.Configure(closed.URL, "a-token")
	if err := refused("SystemOne", "decision-model"); !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a gateway that cannot be reached = %v, want ErrGatewayUnavailable", err)
	}

	if b.vendor.Hits() != 0 {
		t.Errorf("the vendor was asked %d times, want none", b.vendor.Hits())
	}
	if rows := b.usageRows(t); len(rows) != 0 {
		t.Errorf("the usage rows = %+v, want none", rows)
	}
}
