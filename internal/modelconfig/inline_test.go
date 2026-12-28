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
	"errors"
	"testing"

	"hanhai-mingwei/internal/entity"
)

func TestResolveLocal(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	ctx := t.Context()

	// A built-in embedding model comes with its driver: the main service calls
	// it itself.
	target, err := ResolveLocal(ctx, db, personalOwner, entity.ModelTypeEmbedding, "BAAI/bge-small-en-v1.5@Builtin")
	if err != nil {
		t.Fatalf("ResolveLocal(a built-in embedding model): %v", err)
	}
	if target.ProviderName != "Builtin" || target.ModelName != "BAAI/bge-small-en-v1.5" || target.Driver == nil || target.APIConfig == nil {
		t.Errorf("a built-in embedding model = %+v, want one with its driver", target)
	}

	// The built-in document parser comes with no driver: nothing calls it
	// through one. It says what it is, as any model does.
	target, err = ResolveLocal(ctx, db, personalOwner, entity.ModelTypeOCR, DeepDocModelRef)
	if err != nil {
		t.Fatalf("ResolveLocal(the document parser): %v", err)
	}
	if target.Driver != nil || target.APIConfig != nil || target.ModelName != "deepdoc" || target.ProviderName != "infiniflow" {
		t.Errorf("the document parser = %+v, want what it is and no driver", target)
	}
	if info := target.Info(); info == nil || info.Name != "deepdoc" || len(info.ModelTypes) != 1 || info.ModelTypes[0] != "ocr" {
		t.Errorf("the document parser's metadata = %+v, want an OCR model", info)
	}

	// Nothing else runs in this process, whatever it names: a saved model and
	// a composite name are the gateway's to resolve, and each of the two local
	// models is one type of model only.
	for _, tc := range []struct {
		name      string
		ref       string
		modelType entity.ModelType
	}{
		{name: "a saved model", ref: "model-1", modelType: entity.ModelTypeChat},
		{name: "a composite name", ref: "gpt-test@default@OpenAI", modelType: entity.ModelTypeChat},
		{name: "a built-in embedding model asked for as chat", ref: "BAAI/bge-small-en-v1.5@Builtin", modelType: entity.ModelTypeChat},
		{name: "the document parser asked for as an embedding model", ref: DeepDocModelRef, modelType: entity.ModelTypeEmbedding},
		{name: "an empty reference", modelType: entity.ModelTypeChat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, err := ResolveLocal(ctx, db, personalOwner, tc.modelType, tc.ref)
			if !errors.Is(err, ErrConfigUnavailable) || target != nil {
				t.Fatalf("ResolveLocal(%q) = (%+v, %v), want ErrConfigUnavailable and nothing", tc.ref, target, err)
			}
		})
	}

	// The caller is held to the same rule as for any model, and a store is needed.
	for name, caller := range map[string]Caller{
		"no team":                 {UserID: "user-1"},
		"a user outside the team": {UserID: "outsider", TenantID: "user-1"},
	} {
		if target, err := ResolveLocal(ctx, db, caller, entity.ModelTypeEmbedding, "BAAI/bge-small-en-v1.5@Builtin"); !errors.Is(err, ErrConfigUnavailable) || target != nil {
			t.Errorf("ResolveLocal for %s = (%+v, %v), want ErrConfigUnavailable and nothing", name, target, err)
		}
	}
	// Nothing is looked up for the document parser, so it is described even
	// without a store.
	if target, err := ResolveLocal(ctx, nil, personalOwner, entity.ModelTypeOCR, DeepDocModelRef); err != nil || target == nil || target.ModelName != "deepdoc" {
		t.Errorf("ResolveLocal without a store = (%+v, %v), want the document parser", target, err)
	}
}
