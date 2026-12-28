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

package agentic_rag

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

func TestDecisionScopeRoundTrip(t *testing.T) {
	if got := decisionScopeFrom(context.Background()); got.tenantID != "" || got.chatID != "" {
		t.Fatalf("empty context carried %+v", got)
	}

	ctx := withDecisionScope(context.Background(), "tenant-1", "chat-1")
	got := decisionScopeFrom(ctx)
	if got.tenantID != "tenant-1" || got.chatID != "chat-1" {
		t.Fatalf("scope = %+v, want tenant-1/chat-1", got)
	}

	// A child context must not lose the scope: the filter runs inside tool
	// calls that derive their own contexts.
	if child := decisionScopeFrom(context.WithValue(ctx, "k", "v")); child.chatID != "chat-1" {
		t.Fatalf("child scope = %+v", child)
	}
}

// The whole point of the resolver is the fallback order. With no configuration,
// a scoped run must get exactly the backend it got before the UI existed — not
// nil, which would silently turn the gate off.
func TestResolveDecisionBackendFallsBackToEnvWhenUnconfigured(t *testing.T) {
	env := backendFor(t, 0.15)

	ctx := withDecisionScope(context.Background(), "tenant-1", "chat-1")
	got := resolveDecisionBackend(ctx)
	if got == nil {
		t.Fatal("resolveDecisionBackend returned nil; the env backend must survive")
	}
	if got != env {
		t.Fatalf("resolveDecisionBackend = %p, want the env backend %p", got, env)
	}
}

// A run with no scope at all must not be able to pick up somebody else's judge.
func TestResolveDecisionBackendWithoutScope(t *testing.T) {
	env := backendFor(t, 0.15)

	if got := resolveDecisionBackend(context.Background()); got != env {
		t.Fatalf("resolveDecisionBackend = %p, want the env backend %p", got, env)
	}
}

// The instance's own settings must not be needed for the backend to exist: a
// missing database is a state the filter has to survive, not crash on.
func TestDecisionModelIDForWithoutDatabase(t *testing.T) {
	if got := decisionModelIDFor(context.Background(), decisionScope{tenantID: "t", chatID: "c"}); got != "" {
		t.Fatalf("decisionModelIDFor = %q, want empty without a database", got)
	}
}

func seedTenantDecisionDefault(t *testing.T, db *gorm.DB, tenantID string, decisionID string, tenantDecisionID *string) {
	t.Helper()
	status := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{
		ID: "owner-" + tenantID, UserID: tenantID, TenantID: tenantID, Role: "owner", Status: &status,
		DecisionID: &decisionID, TenantDecisionID: tenantDecisionID,
	}).Error; err != nil {
		t.Fatalf("seed owner model settings: %v", err)
	}
}

func seedChat(t *testing.T, db *gorm.DB, id, tenantID string, decisionID *string) {
	t.Helper()
	chat := entity.Chat{ID: id, TenantID: tenantID, LLMSetting: entity.JSONMap{}, PromptConfig: entity.JSONMap{}, KBIDs: entity.JSONSlice{}, DecisionID: decisionID}
	if err := db.Create(&chat).Error; err != nil {
		t.Fatalf("seed chat: %v", err)
	}
}

// Tenant default, no chat override: the common case. The judge is the saved
// model, asked as its provider knows it, where its instance serves, with the
// instance's own credential.
func TestResolveDecisionBackendUsesTenantDefault(t *testing.T) {
	g := judgeGatewayFor(t)
	_, _, modelID := g.seedDecisionModel(t, "tenant-1", "decision-model-preview", int(entity.ModelTypeDecision))
	seedTenantDecisionDefault(t, g.db, "tenant-1", modelID, nil)
	seedChat(t, g.db, "chat-1", "tenant-1", nil)
	var seen map[string]any
	g.vendor.Script(judgeAnswer([]float64{0.9}, http.StatusOK, &seen))

	backend := resolveDecisionBackend(withDecisionScope(context.Background(), "tenant-1", "chat-1"))
	if backend == nil {
		t.Fatal("no backend resolved for a configured tenant")
	}
	if backend.model != "decision-model-preview" {
		t.Errorf("model = %q", backend.model)
	}
	result, err := backend.askBatch(context.Background(), "Where is my order?", "", []string{"Your order ships tomorrow."})
	if err != nil || len(result.probs) != 1 || result.probs[0] != 0.9 {
		t.Fatalf("askBatch = %+v, %v", result, err)
	}
	requests := g.vendor.RequestsSince(0)
	if len(requests) != 1 || requests[0].Method != http.MethodPost || requests[0].Path != "/v1/systemone" || requests[0].Auth != "Bearer" {
		t.Fatalf("the judge's provider was asked %+v, want one POST /v1/systemone with the instance's credential", requests)
	}
	if seen["model"] != "decision-model-preview" {
		t.Errorf("the provider was asked for model %v, want the model as its provider knows it", seen["model"])
	}
}

// The chat's own choice must win over the tenant default.
func TestResolveDecisionBackendPrefersChatOverride(t *testing.T) {
	g := judgeGatewayFor(t)
	_, _, tenantModel := g.seedDecisionModel(t, "tenant-1", "tenant-model", int(entity.ModelTypeDecision))
	_, _, chatModel := g.seedDecisionModel(t, "tenant-1", "chat-model", int(entity.ModelTypeDecision))
	seedTenantDecisionDefault(t, g.db, "tenant-1", tenantModel, nil)
	seedChat(t, g.db, "chat-1", "tenant-1", &chatModel)

	backend := resolveDecisionBackend(withDecisionScope(context.Background(), "tenant-1", "chat-1"))
	if backend == nil || backend.model != "chat-model" {
		t.Fatalf("resolved %+v, want the chat's own model", backend)
	}
}

// A model that is not a decision model must not be used as one: the picker is
// filtered by type, but the configuration holds whatever it was saved with.
// The env-configured judge, which exists here, must not stand in either.
func TestResolveDecisionBackendRejectsWrongModelType(t *testing.T) {
	g := judgeGatewayFor(t)
	_, _, modelID := g.seedDecisionModel(t, "tenant-1", "chat-model", int(entity.ModelTypeChat))
	seedTenantDecisionDefault(t, g.db, "tenant-1", modelID, nil)
	backendFor(t, 0.15)

	if backend := resolveDecisionBackend(withDecisionScope(context.Background(), "tenant-1", "")); backend != nil {
		t.Fatalf("resolved %+v, want no judge (the model is not a decision model)", backend)
	}
}

// Another tenant's model must not be reachable, even by id.
func TestResolveDecisionBackendRejectsForeignTenant(t *testing.T) {
	g := judgeGatewayFor(t)
	_, _, modelID := g.seedDecisionModel(t, "tenant-2", "decision-model-preview", int(entity.ModelTypeDecision))
	seedTenantDecisionDefault(t, g.db, "tenant-1", modelID, nil)
	backendFor(t, 0.15)

	if backend := resolveDecisionBackend(withDecisionScope(context.Background(), "tenant-1", "")); backend != nil {
		t.Fatalf("resolved %+v, want no judge (the model belongs to another tenant)", backend)
	}
}

// The resolved row id wins over the value the operator typed. DecisionID holds
// the composite "name@provider@type" string, which the model lookup cannot key
// on; TenantDecisionID holds what that string resolved to at save time.
func TestDecisionModelIDPrefersResolvedRowID(t *testing.T) {
	g := judgeGatewayFor(t)
	_, _, modelID := g.seedDecisionModel(t, "tenant-1", "resolved", int(entity.ModelTypeDecision))
	composite := "resolved@systemone@chat"
	seedTenantDecisionDefault(t, g.db, "tenant-1", composite, &modelID)

	if got := decisionModelIDFor(context.Background(), decisionScope{tenantID: "tenant-1"}); got != modelID {
		t.Errorf("model id = %q, want the resolved row id %q", got, modelID)
	}
}

// A legacy row that stored the row id in DecisionID still resolves.
func TestDecisionModelIDFallsBackToRequestedValue(t *testing.T) {
	g := judgeGatewayFor(t)
	_, _, modelID := g.seedDecisionModel(t, "tenant-1", "legacy", int(entity.ModelTypeDecision))
	seedTenantDecisionDefault(t, g.db, "tenant-1", modelID, nil)

	if got := decisionModelIDFor(context.Background(), decisionScope{tenantID: "tenant-1"}); got != modelID {
		t.Errorf("model id = %q, want %q", got, modelID)
	}
}

// The resolution cache must not hand one tenant's backend to another. Keyed by
// model id alone, the second tenant would skip the gateway's check entirely and
// be handed the first tenant's judge.
func TestDecisionBackendCacheIsScopedToTenant(t *testing.T) {
	g := judgeGatewayFor(t)
	t.Setenv("HANHAI_MINGWEI_DECISION_BACKEND", "")
	t.Setenv("HANHAI_MINGWEI_DECISION_KEY", "")

	_, _, modelID := g.seedDecisionModel(t, "tenant-a", "shared", int(entity.ModelTypeDecision))
	for _, tenantID := range []string{"tenant-a", "tenant-b"} {
		id := modelID
		seedTenantDecisionDefault(t, g.db, tenantID, "", &id)
	}

	if backend := resolveDecisionBackend(withDecisionScope(context.Background(), "tenant-a", "")); backend == nil {
		t.Fatal("tenant A owns the model and must resolve it")
	}
	if backend := resolveDecisionBackend(withDecisionScope(context.Background(), "tenant-b", "")); backend != nil {
		t.Fatalf("tenant B received a cached judge it does not own: %+v", backend)
	}
}

// A judge is asked in the protocol of the provider it was saved under: the
// gateway runs that provider's driver, as the judge ran it itself before.
func TestResolvedDecisionBackendUsesSelectedProviderProtocol(t *testing.T) {
	g := judgeGatewayFor(t)
	t.Setenv(common.EnvDecisionPhrasings, "1")
	g.vendor.Script(func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/decisions" {
			t.Errorf("request = %s %s, want POST /v1/decisions", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer key-gpt-6-luna" {
			t.Errorf("the provider was not proved with the instance's credential")
		}
		raw, _ := json.Marshal(body)
		var payload struct {
			Model     string `json:"model"`
			Input     string `json:"input"`
			Questions []struct {
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"questions"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Errorf("decode: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if payload.Model != "gpt-6-luna" || payload.Input == "" || len(payload.Questions) != 1 || payload.Questions[0].Type != "predicate" {
			t.Errorf("incorrect provider payload: %+v", payload)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": []map[string]any{{"name": "p0_t0", "type": "predicate", "probability": 0.8}}})
	})
	providerID, _, modelID := g.seedDecisionModel(t, "tenant-1", "gpt-6-luna", int(entity.ModelTypeDecision))
	if err := g.db.Model(&entity.TenantModelProvider{}).Where("id = ?", providerID).Update("provider_name", "OpenAI").Error; err != nil {
		t.Fatal(err)
	}
	seedTenantDecisionDefault(t, g.db, "tenant-1", modelID, nil)
	backend := resolveDecisionBackend(withDecisionScope(t.Context(), "tenant-1", ""))
	if backend == nil {
		t.Fatal("selected provider did not resolve")
	}
	result, err := backend.askBatch(t.Context(), "Where is my order?", "", []string{"Your order ships tomorrow."})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.probs) != 1 || result.probs[0] != 0.8 || !result.judged[0] {
		t.Fatalf("incorrect normalized verdict: %+v", result)
	}
}
