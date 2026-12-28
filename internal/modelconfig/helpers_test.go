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

package modelconfig

import (
	"reflect"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

func TestSplitRightAnchoredModelName(t *testing.T) {
	tests := []struct {
		name         string
		composite    string
		wantModel    string
		wantInstance string
		wantProvider string
	}{
		{
			name:         "three parts: model@instance@provider",
			composite:    "text-embedding-3-small@primary@OpenAI",
			wantModel:    "text-embedding-3-small",
			wantInstance: "primary",
			wantProvider: "OpenAI",
		},
		{
			name:         "two parts: model@provider defaults instance",
			composite:    "BAAI/bge-m3@Builtin",
			wantModel:    "BAAI/bge-m3",
			wantInstance: "default",
			wantProvider: "Builtin",
		},
		{
			name:         "single part bare name returns empty provider and instance",
			composite:    "BAAI/bge-m3",
			wantModel:    "BAAI/bge-m3",
			wantInstance: "",
			wantProvider: "",
		},
		{
			// Regression for the CodeRabbit "Major" comment on PR #16468:
			// a 2-segment key whose '@' is part of the model name (not a
			// provider separator) must stay bare. Without this branch the
			// helper would return ("text-embedding-nomic-embed-text-v1.5",
			// "default", "q8_0"), mis-classifying the quantization tag as a
			// provider and missing the TEI fast path's `modelName == teiModel`
			// match when TEI_MODEL is the full embedded string.
			name:         "two parts bare default with embedded '@' stays bare",
			composite:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantModel:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantInstance: "",
			wantProvider: "",
		},
		{
			name:         "embedded @ in modelName preserved (four parts)",
			composite:    "text-embedding-nomic-embed-text-v1.5@q8_0@default@LM-Studio",
			wantModel:    "text-embedding-nomic-embed-text-v1.5@q8_0",
			wantInstance: "default",
			wantProvider: "LM-Studio",
		},
		{
			name:         "multiple embedded @ in modelName preserved (five parts)",
			composite:    "org/repo@tag@1.0@default@Ollama",
			wantModel:    "org/repo@tag@1.0",
			wantInstance: "default",
			wantProvider: "Ollama",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, instance, provider := splitRightAnchoredModelName(tt.composite)
			if model != tt.wantModel {
				t.Errorf("splitRightAnchoredModelName(%q) model = %q, want %q", tt.composite, model, tt.wantModel)
			}
			if instance != tt.wantInstance {
				t.Errorf("splitRightAnchoredModelName(%q) instance = %q, want %q", tt.composite, instance, tt.wantInstance)
			}
			if provider != tt.wantProvider {
				t.Errorf("splitRightAnchoredModelName(%q) provider = %q, want %q", tt.composite, provider, tt.wantProvider)
			}
		})
	}
}

// A decision model stored with model_type = 1<<7 must come back as the decision
// type. ModelTypesOf is the "which types does this bitmask contain" helper,
// so an unlisted bit makes the types of a reference report that the model
// supports no type at all.
func TestModelTypesFromBitmaskIncludesDecision(t *testing.T) {
	got := ModelTypesOf(entity.ModelTypeDecision)
	if len(got) != 1 || got[0] != entity.ModelTypeDecision {
		t.Fatalf("ModelTypesOf(decision) = %v, want [decision]", got)
	}

	// A combined row keeps every type it declares, in declaration order.
	combined := entity.ModelTypeChat | entity.ModelTypeDecision
	got = ModelTypesOf(combined)
	want := []entity.ModelType{entity.ModelTypeChat, entity.ModelTypeDecision}
	if len(got) != len(want) {
		t.Fatalf("ModelTypesOf(chat|decision) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ModelTypesOf(chat|decision) = %v, want %v", got, want)
		}
	}
}

// The generic "default model of type X" path must read the tenant's decision
// model from the same two columns the model field map already uses.
func TestSlotRefsIncludesDecision(t *testing.T) {
	name := "minimax-m3@cbn@OpenAI-API-Compatible"
	rowID := "d806c1155725406b840821e9e2897f01"
	membership := &entity.UserTenant{DecisionID: &name, TenantDecisionID: &rowID}

	gotName, gotID := SlotRefs(membership, entity.ModelTypeDecision)
	if gotName != name {
		t.Errorf("name = %q, want %q", gotName, name)
	}
	if gotID != rowID {
		t.Errorf("row id = %q, want %q", gotID, rowID)
	}

	if n, id := SlotRefs(nil, entity.ModelTypeDecision); n != "" || id != "" {
		t.Errorf("nil membership = (%q, %q), want empty", n, id)
	}
	if n, id := SlotRefs(membership, entity.ModelType(1<<20)); n != "" || id != "" {
		t.Errorf("unknown slot = (%q, %q), want empty", n, id)
	}
}

func TestDefaultModelFields(t *testing.T) {
	legacy, id, modelType, err := DefaultModelFields("embedding")
	if err != nil || legacy != "embd_id" || id != "tenant_embd_id" || modelType != entity.ModelTypeEmbedding {
		t.Fatalf(`DefaultModelFields("embedding") = (%q, %q, %v, %v)`, legacy, id, modelType, err)
	}
	// The settings API also takes the other spellings of a slot.
	for _, alias := range []string{"vlm", "vision", "image2text"} {
		if _, _, modelType, err := DefaultModelFields(alias); err != nil || modelType != entity.ModelTypeImage2Text {
			t.Errorf("DefaultModelFields(%q) = (%v, %v), want the vision slot", alias, modelType, err)
		}
	}
	if _, _, modelType, err := DefaultModelFields("quantum"); err == nil || modelType != 0 {
		t.Errorf("DefaultModelFields(\"quantum\") = (%v, %v), want an error", modelType, err)
	}
	// Every listed slot name maps, so a membership never loses a reference.
	for _, name := range DefaultModelTypeNames {
		if _, _, _, err := DefaultModelFields(name); err != nil {
			t.Errorf("DefaultModelFields(%q): %v", name, err)
		}
	}
}

func TestMemberReferences(t *testing.T) {
	legacy, saved, padded := "gpt-test@default@OpenAI", "model-1", " model-2 "
	membership := &entity.UserTenant{LLMID: legacy, TenantLLMID: &saved, EmbdID: legacy, TenantEmbdID: &padded}

	// The saved id is preferred; the composite name stands in where there is none.
	refs := MemberReferences(membership)
	if refs[entity.ModelTypeChat] != saved || refs[entity.ModelTypeEmbedding] != "model-2" {
		t.Fatalf("references = %v, want the saved ids", refs)
	}
	if _, set := refs[entity.ModelTypeRerank]; set {
		t.Fatalf("references = %v, want no rerank reference", refs)
	}
	if refs[entity.ModelTypeChat] == legacy {
		t.Fatalf("references = %v, want the saved id over the legacy name", refs)
	}

	nameOnly := &entity.UserTenant{RerankID: " bge-reranker@default@OpenAI "}
	if got := MemberReferences(nameOnly)[entity.ModelTypeRerank]; got != "bge-reranker@default@OpenAI" {
		t.Fatalf("rerank reference = %q, want the trimmed legacy name", got)
	}
	// Without the team role defaults, which only the enterprise edition has,
	// the effective references are the member's own.
	effective, err := EffectiveReferences(t.Context(), membership)
	if err != nil || !reflect.DeepEqual(effective, refs) {
		t.Fatalf("EffectiveReferences = (%v, %v), want %v", effective, err, refs)
	}
}

func TestBuiltinEmbeddingName(t *testing.T) {
	for ref, want := range map[string]string{
		"BAAI/bge-small-en-v1.5@Builtin": "BAAI/bge-small-en-v1.5",
		"bge-m3@default@Builtin":         "bge-m3",
	} {
		if name, ok := BuiltinEmbeddingName(ref); !ok || name != want {
			t.Errorf("BuiltinEmbeddingName(%q) = (%q, %v), want (%q, true)", ref, name, ok, want)
		}
	}
	for _, ref := range []string{"BAAI/bge-small-en-v1.5", "gpt-test@default@OpenAI", "bge-m3@q8_0"} {
		if name, ok := BuiltinEmbeddingName(ref); ok {
			t.Errorf("BuiltinEmbeddingName(%q) = (%q, %v), want not built in", ref, name, ok)
		}
	}

	// The server's own TEI model is built in under its bare name, but only
	// while the deployment runs one.
	t.Setenv(common.EnvComposeProfiles, "tei-gpu")
	t.Setenv(common.EnvTEIModel, "bge-m3")
	if name, ok := BuiltinEmbeddingName("bge-m3"); !ok || name != "bge-m3" {
		t.Errorf("BuiltinEmbeddingName(\"bge-m3\") = (%q, %v), want the TEI model", name, ok)
	}
	if _, ok := BuiltinEmbeddingName("bge-m3@default@OpenAI"); ok {
		t.Error("BuiltinEmbeddingName took a provider model for the TEI model")
	}
	if _, ok := BuiltinEmbeddingName("other-model"); ok {
		t.Error("BuiltinEmbeddingName took a model the deployment does not serve")
	}
}
