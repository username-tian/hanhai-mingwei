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

package component

import (
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity"
)

// How the Extractor is handed the chat model of a run: as the model gateway
// hands it over for the team of the run. The provider's address and its
// credential are the gateway's, and are not had here.

func TestResolveExtractorChatModelNamesTheModelOfTheRunsTeam(t *testing.T) {
	b := newBench(t)
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"}, benchModel{id: "chat", name: "vendor-gpt"})
	ctx := extractorStateCtx(t, benchTenant)

	model, err := resolveExtractorChatModelUncached(ctx, nil, "chat")
	if err != nil {
		t.Fatalf("resolveExtractorChatModelUncached: %v", err)
	}
	if model == nil || model.driver == nil {
		t.Fatalf("no driver was handed over for the team's model: %+v", model)
	}
	if model.modelID != "chat" || model.modelName != "vendor-gpt" || model.fromGroup {
		t.Errorf("the model = id %q, name %q, from a group %t; want the saved model, not from a group", model.modelID, model.modelName, model.fromGroup)
	}
	// A cache of what the model produced knows it by its provider's driver and
	// the model as the provider names it.
	if got := model.cacheKey(); got != "openai-api-compatible/vendor-gpt" {
		t.Errorf("the model's cache key = %q", got)
	}
	asks := b.asked()
	if len(asks) != 1 || asks[0].Path != "/v1/resolve" || asks[0].Ref != "chat" || asks[0].Type != entity.ModelTypeChat.String() {
		t.Errorf("the gateway was asked %+v, want the team's chat model by its id", asks)
	}
}

// An empty llm_id is the team's default chat model, read by the gateway as it
// reads it for the caller.
func TestResolveExtractorChatModelDefaultsToTheTeamsChatModel(t *testing.T) {
	b := newBench(t)
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"}, benchModel{id: "chat", name: "vendor-gpt"})
	b.setDefault(entity.ModelTypeChat, "chat")
	ctx := extractorStateCtx(t, benchTenant)

	model, err := resolveExtractorChatModelUncached(ctx, nil, "")
	if err != nil {
		t.Fatalf("resolveExtractorChatModelUncached: %v", err)
	}
	if model == nil || model.modelID != "chat" {
		t.Fatalf("the default chat model resolved to %+v, want the team's", model)
	}
	asks := b.asked()
	if len(asks) != 1 || asks[0].Named {
		t.Errorf("the gateway was asked %+v, want the caller's default and no model by name", asks)
	}
}

// A model that cannot be had is named in the error, and a team with no default
// chat model has none to fall back on.
func TestResolveExtractorChatModelNamesTheModelThatCouldNotBeHad(t *testing.T) {
	b := newBench(t)
	ctx := extractorStateCtx(t, benchTenant)

	const saved = "0123456789abcdef0123456789abcdef"
	_, err := resolveExtractorChatModelUncached(ctx, nil, saved)
	if err == nil || !strings.Contains(err.Error(), `tenant model "`+saved+`" not found or not usable`) {
		t.Errorf("a saved model that is not there = %v, want it named as the tenant's", err)
	}
	const composite = "nope@OpenAI-API-Compatible"
	_, err = resolveExtractorChatModelUncached(ctx, nil, composite)
	if err == nil || !strings.Contains(err.Error(), `resolve model "`+composite+`"`) {
		t.Errorf("a composite that is not there = %v, want it named", err)
	}
	if _, err := resolveExtractorChatModelUncached(ctx, nil, ""); err == nil {
		t.Error("a team with no default chat model resolved one")
	}
	if asks := b.asked(); len(asks) != 3 {
		t.Errorf("the gateway was asked %+v, want the three models that could not be had", asks)
	}
}

// A run that carries no team has no model of a team's to resolve. A composite
// then names a model of the catalog under its provider: it is had inline
// through the gateway, for which nothing is looked up, and a provider the
// catalog does not have is named in the error.
func TestResolveExtractorChatModelWithoutATeamNamesAModelOfTheCatalog(t *testing.T) {
	b := newBench(t)

	model, err := resolveExtractorChatModelUncached(t.Context(), nil, "vendor-chat@OpenAI-API-Compatible")
	if err != nil {
		t.Fatalf("a model of the catalog was not had inline: %v", err)
	}
	if model == nil || model.driver == nil || model.modelName != "vendor-chat" || model.modelID != "" {
		t.Errorf("the inline model = %+v, want the catalog's model and no saved row", model)
	}
	asks := b.asked()
	if len(asks) != 1 || asks[0].Path != "/v1/resolve" || asks[0].Named {
		t.Errorf("the gateway was asked %+v, want one resolve of a model given inline", asks)
	}

	_, err = resolveExtractorChatModelUncached(t.Context(), nil, "anything@definitely-not-a-real-provider-xyz")
	if err == nil || !strings.Contains(err.Error(), "definitely-not-a-real-provider-xyz") {
		t.Errorf("a provider the catalog does not have = %v, want it named", err)
	}
}

// A bare model name in a run that carries no team resolves to nothing, and the
// gateway is asked for nothing; the call made with it says so.
func TestResolveExtractorChatModelWithoutATeamResolvesABareNameToNothing(t *testing.T) {
	b := newBench(t)

	model, err := resolveExtractorChatModelUncached(t.Context(), nil, "gpt-4o-mini")
	if err != nil {
		t.Fatalf("resolveExtractorChatModelUncached: %v", err)
	}
	if model == nil || model.driver != nil || model.modelName != "gpt-4o-mini" || model.cacheKey() != "" {
		t.Fatalf("a bare name resolved to %+v, want nothing but the name", model)
	}
	if asks := b.asked(); len(asks) != 0 {
		t.Fatalf("the gateway was asked %+v, want nothing", asks)
	}
	if _, err := (&einoExtractorChatInvoker{}).Chat(t.Context(), extractorChatRequest{Model: model}); err == nil ||
		!strings.Contains(err.Error(), `no model was resolved for "gpt-4o-mini"`) {
		t.Errorf("a call with nothing resolved = %v, want it to say so", err)
	}
}
