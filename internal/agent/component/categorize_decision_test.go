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
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/entity"
)

const categorizeDecisionModelID = "3d2d824e7e5d11f1a845455b140cef91"

// categorizeDecisionModel saves the decision model the categorize tests
// classify with: decision-model-preview, served by provider.
func categorizeDecisionModel(t *testing.T, g *modelGateway, provider string) {
	t.Helper()
	g.seedModel(t, seededModel{ID: categorizeDecisionModelID, Provider: provider, ModelName: "decision-model-preview", ModelType: entity.ModelTypeDecision})
}

func TestCategorizeDecisionRegisteredRouting(t *testing.T) {
	g := startModelGateway(t)
	categorizeDecisionModel(t, g, "SystemOne")
	answer := decisionAnswer(0.1, 0.9)
	var request map[string]any
	g.vendor.Script(func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		request = body
		answer(w, r, body)
	})
	c, err := New("Categorize", map[string]any{
		"llm_id": categorizeDecisionModelID,
		"query":  "sys.query", "message_history_window_size": 2,
		"sys_prompt": "Prefer the customer's current request.",
		"items": []any{
			map[string]any{"name": "sales", "description": "New purchases", "uuid": "sales-route"},
			map[string]any{"name": "support", "description": "Fix product problems", "uuid": "support-route", "examples": []any{map[string]any{"value": "Login failed"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	state := canvas.NewCanvasState("run", "task")
	state.Sys["tenant_id"] = gatewayTeam
	state.Sys["query"] = "My login is broken"
	state.History = []map[string]any{{"role": "assistant", "content": "How can I help?"}, {"role": "user", "content": "stale query"}}
	out, err := c.Invoke(canvas.WithState(t.Context(), state), g.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out["category"] != "support" || out["category_name"] != "support" || !reflect.DeepEqual(out["_next"], []string{"support-route"}) {
		t.Fatalf("unexpected category routing: %v", out)
	}
	if !reflect.DeepEqual(out["scores"], map[string]float64{"sales": 0, "support": 1}) {
		t.Fatalf("unexpected scores: %v", out["scores"])
	}
	// The gateway made the request with the instance's own credential.
	if requests := g.vendor.RequestsSince(0); len(requests) != 1 || requests[0].Method != http.MethodPost || requests[0].Path != "/systemone" || requests[0].Auth != "Bearer" {
		t.Fatalf("unexpected decision request: %+v", requests)
	}
	captured, _ := request["model"].(string)
	if captured != "decision-model-preview" {
		t.Fatalf("model = %q, want the model as its provider knows it", captured)
	}
	decisionState, _ := request["state"].(map[string]any)
	conversation, _ := decisionState["conversation"].(string)
	if decisionState["query"] != "My login is broken" || !strings.Contains(conversation, "How can I help?") || strings.Contains(conversation, "stale query") {
		t.Fatalf("incorrect classification state: %v", decisionState)
	}
	questions, _ := request["questions"].(map[string]any)
	if len(questions) != 2 {
		t.Fatalf("questions = %v", questions)
	}
	for _, raw := range questions {
		question, _ := raw.(map[string]any)
		if question["type"] != "noul" {
			t.Errorf("question type: %v", question["type"])
		}
		instructions, _ := question["instructions"].(string)
		for _, want := range []string{"New purchases", "Fix product problems", "Login failed", "Prefer the customer's current request."} {
			if !strings.Contains(instructions, want) {
				t.Errorf("instructions missing %q", want)
			}
		}
	}
}

func TestCategorizeDecisionModelReferences(t *testing.T) {
	// A model is named by its row, or by its composite name with the instance
	// or without it.
	for _, ref := range []string{categorizeDecisionModelID, "decision-model-preview@default@Nace", "decision-model-preview@Nace"} {
		t.Run(ref, func(t *testing.T) {
			g := startModelGateway(t)
			categorizeDecisionModel(t, g, "Nace")
			g.vendor.Script(decisionAnswer(0.1, 0.9))
			c := NewCategorizeComponent(CategorizeParam{ModelID: ref, Categories: []string{"sales", "support"}, CategoryRoutes: map[string]string{"support": "support-route"}})
			out, err := c.Invoke(gatewayRun(), g.db, map[string]any{"query": "Login is broken"})
			if err != nil {
				t.Fatal(err)
			}
			requests := g.vendor.RequestsSince(0)
			if len(requests) != 1 || out["category"] != "support" || !reflect.DeepEqual(out["_next"], []string{"support-route"}) {
				t.Fatalf("Invoke = %v; decision requests = %+v", out, requests)
			}
			if model, _ := requests[0].Body.(map[string]any)["model"].(string); model != "decision-model-preview" {
				t.Fatalf("the vendor was asked for model %q", model)
			}
		})
	}
}

// An instance's id is not a model reference to the model gateway: a node that
// saved one is refused, and nothing is asked of the provider.
func TestCategorizeInstanceIDIsNotAModelReference(t *testing.T) {
	g := startModelGateway(t)
	categorizeDecisionModel(t, g, "Nace")
	g.vendor.Script(decisionAnswer(0.1, 0.9))
	var instances []string
	if err := g.db.Model(&entity.TenantModelInstance{}).Where("provider_id = ?", g.providers["Nace"]).Pluck("id", &instances).Error; err != nil || len(instances) != 1 {
		t.Fatalf("the provider's instance: %v, %v", instances, err)
	}
	c := NewCategorizeComponent(CategorizeParam{ModelID: instances[0], Categories: []string{"sales", "support"}})
	if _, err := c.Invoke(gatewayRun(), g.db, map[string]any{"query": "Login is broken"}); err == nil {
		t.Fatal("an instance id was accepted as a model reference")
	}
	if g.vendor.Hits() != 0 {
		t.Fatalf("the vendor was asked %d times", g.vendor.Hits())
	}
}

func TestCategorizeCompositeRejectsUnavailableModels(t *testing.T) {
	for _, tc := range []struct {
		name   string
		update func(*gorm.DB, string) error
	}{
		{"disabled model", func(db *gorm.DB, _ string) error {
			return db.Model(&entity.TenantModel{}).Where("id = ?", categorizeDecisionModelID).Update("status", "inactive").Error
		}},
		{"disabled instance", func(db *gorm.DB, providerID string) error {
			return db.Model(&entity.TenantModelInstance{}).Where("provider_id = ?", providerID).Update("status", "inactive").Error
		}},
		{"mismatched instance", func(db *gorm.DB, providerID string) error {
			return db.Model(&entity.TenantModelInstance{}).Where("provider_id = ?", providerID).Update("provider_id", "other-provider").Error
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			categorizeDecisionModel(t, g, "Nace")
			g.vendor.Script(decisionAnswer(0.1, 0.9))
			if err := tc.update(g.db, g.providers["Nace"]); err != nil {
				t.Fatal(err)
			}
			c := NewCategorizeComponent(CategorizeParam{ModelID: "decision-model-preview@default@Nace", Categories: []string{"sales", "support"}})
			if _, err := c.Invoke(gatewayRun(), g.db, nil); err == nil || g.vendor.Hits() != 0 {
				t.Fatalf("Invoke error=%v; vendor requests=%d", err, g.vendor.Hits())
			}
		})
	}
}

func TestCategorizeDecisionSelection(t *testing.T) {
	for _, tc := range []struct {
		name            string
		probabilities   []float64
		defaultCategory string
		want            string
	}{
		{"highest", []float64{0.2, 0.8, 0.1}, "a", "b"},
		{"tie", []float64{0.8, 0.8, 0.1}, "c", "a"},
		{"zero", []float64{0, 0, 0}, "c", "c"},
		{"zero without default", []float64{0, 0, 0}, "", "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			categorizeDecisionModel(t, g, "SystemOne")
			g.vendor.Script(decisionAnswer(tc.probabilities...))
			c := NewCategorizeComponent(CategorizeParam{ModelID: categorizeDecisionModelID, Categories: []string{"a", "b", "c"}, DefaultCategory: tc.defaultCategory})
			out, err := c.Invoke(gatewayRun(), g.db, map[string]any{"query": "query"})
			if err != nil || out["category"] != tc.want {
				t.Fatalf("Invoke = %v, %v; want %s", out, err, tc.want)
			}
		})
	}
}

func TestCategorizeDecisionBatchesAllCategories(t *testing.T) {
	g := startModelGateway(t)
	categorizeDecisionModel(t, g, "SystemOne")
	var batchSizes []int
	g.vendor.Script(func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		questions, _ := body["questions"].(map[string]any)
		batchSizes = append(batchSizes, len(questions))
		decisionAnswerFor(w, questions)
	})
	categories := make([]string, 33)
	for i := range categories {
		categories[i] = fmt.Sprintf("category %d", i)
	}
	c := NewCategorizeComponent(CategorizeParam{ModelID: categorizeDecisionModelID, Categories: categories})
	out, err := c.Invoke(gatewayRun(), g.db, nil)
	if err != nil || out["category"] != "category 32" || !reflect.DeepEqual(batchSizes, []int{16, 16, 1}) {
		t.Fatalf("Invoke = %v, %v; batches=%v", out, err, batchSizes)
	}
}

// decisionAnswerFor answers each question with a low probability, but
// category_32 with a high one.
func decisionAnswerFor(w http.ResponseWriter, questions map[string]any) {
	answers := map[string]any{}
	for key := range questions {
		probability := 0.1
		if key == "category_32" {
			probability = 0.9
		}
		answers[key] = map[string]any{"type": "noul", "noul": probability}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
}

func TestCategorizeDecisionPreservesCategoryNames(t *testing.T) {
	g := startModelGateway(t)
	categorizeDecisionModel(t, g, "SystemOne")
	g.vendor.Script(decisionAnswer(0.1, 0.9))
	for _, name := range []string{"Category:support", `"support"`, " support "} {
		c := NewCategorizeComponent(CategorizeParam{
			ModelID: categorizeDecisionModelID, Categories: []string{"sales", name}, CategoryRoutes: map[string]string{name: "support-route"},
		})
		out, err := c.Invoke(gatewayRun(), g.db, nil)
		if err != nil || out["category"] != name || !reflect.DeepEqual(out["_next"], []string{"support-route"}) {
			t.Fatalf("category %q: Invoke = %v, %v", name, out, err)
		}
	}
}

func TestCategorizeDecisionErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"missing answer", `{"answers":{"category_0":{"type":"noul","noul":0.9}}}`, 200},
		{"missing probability", `{"answers":{"category_0":{"type":"noul"},"category_1":{"type":"noul","noul":0.1}}}`, 200},
		{"wrong type", `{"answers":{"category_0":{"type":"choice","noul":0.9},"category_1":{"type":"noul","noul":0.1}}}`, 200},
		{"invalid probability", `{"answers":{"category_0":{"type":"noul","noul":1.5}}}`, 200},
		{"invalid json", `invalid`, 200},
		{"unauthorized", `{}`, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			categorizeDecisionModel(t, g, "SystemOne")
			g.vendor.Script(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			c := NewCategorizeComponent(CategorizeParam{ModelID: categorizeDecisionModelID, Categories: []string{"a", "b"}})
			if _, err := c.Invoke(gatewayRun(), g.db, nil); err == nil {
				t.Fatal("invalid model response did not fail")
			}
		})
	}
}

func TestCategorizeDecisionRejectsUnavailableModels(t *testing.T) {
	for _, tc := range []struct {
		name, tenant string
		update       func(*gorm.DB, string) error
	}{
		{"other tenant", "tenant-2", nil},
		{"disabled model", "tenant-1", func(db *gorm.DB, _ string) error {
			return db.Model(&entity.TenantModel{}).Where("id = ?", categorizeDecisionModelID).Update("status", "inactive").Error
		}},
		{"disabled instance", "tenant-1", func(db *gorm.DB, providerID string) error {
			return db.Model(&entity.TenantModelInstance{}).Where("provider_id = ?", providerID).Update("status", "inactive").Error
		}},
		{"wrong type", "tenant-1", func(db *gorm.DB, _ string) error {
			return db.Model(&entity.TenantModel{}).Where("id = ?", categorizeDecisionModelID).Update("model_type", int(entity.ModelTypeEmbedding)).Error
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			categorizeDecisionModel(t, g, "SystemOne")
			if tc.update != nil {
				if err := tc.update(g.db, g.providers["SystemOne"]); err != nil {
					t.Fatal(err)
				}
			}
			c := NewCategorizeComponent(CategorizeParam{ModelID: categorizeDecisionModelID, Categories: []string{"a", "b"}})
			if _, err := c.Invoke(stateWithTenant(tc.tenant), g.db, nil); err == nil {
				t.Fatal("unavailable model was accepted")
			}
			if g.vendor.Hits() != 0 {
				t.Fatalf("the vendor was asked %d times", g.vendor.Hits())
			}
		})
	}
}

func TestCategorizeDecisionCanceled(t *testing.T) {
	g := startModelGateway(t)
	categorizeDecisionModel(t, g, "SystemOne")
	ctx, cancel := context.WithCancel(gatewayRun())
	cancel()
	c := NewCategorizeComponent(CategorizeParam{ModelID: categorizeDecisionModelID, Categories: []string{"a", "b"}})
	if _, err := c.Invoke(ctx, g.db, nil); err == nil {
		t.Fatal("canceled classification succeeded")
	}
}

func TestCategorizeDecisionTimeout(t *testing.T) {
	if got := categorizeDecisionTimeout("SystemOne"); got != 30*time.Second {
		t.Errorf("SystemOne timeout = %v, want 30s", got)
	}
	if got := categorizeDecisionTimeout("Nace"); got < 60*time.Second {
		t.Errorf("Nace timeout = %v, want at least 60s", got)
	}
	if got := categorizeDecisionBudget("Nace", 33); got != 3*categorizeDecisionTimeout("Nace") {
		t.Errorf("Nace budget for 33 categories = %v, want three request budgets", got)
	}
	if got := categorizeDecisionBudget("Nace", 200); got != 5*time.Minute {
		t.Errorf("Nace budget for 200 categories = %v, want the 5m cap", got)
	}
	if got := categorizeDecisionBudget("SystemOne", 33); got != 30*time.Second {
		t.Errorf("SystemOne budget = %v, want 30s", got)
	}
}
