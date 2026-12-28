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

package service

import (
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/permission"
)

// TestDatasetEmbeddingResolvesAsOwningTeam verifies that the embedding model
// of a dataset is reachable for a caller who belongs to another team, which
// is what retrieving from a published dataset requires.
func TestDatasetEmbeddingResolvesAsOwningTeam(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	for _, row := range []interface{}{
		&entity.TenantModel{ID: "model-emb", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "text-embedding-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatalf("migrate knowledgebase: %v", err)
	}
	embdID := "text-embedding-test@default@OpenAI"
	tenantEmbdID := "model-emb"
	dataset := &entity.Knowledgebase{
		ID: "kb-1", UserID: "user-1", TenantID: "user-1", CreatedBy: "user-1",
		EmbdID: embdID, TenantEmbdID: &tenantEmbdID, Permission: "me",
	}
	if err := db.Create(dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if err := db.Create(&entity.User{ID: "user-2", Nickname: "Caller", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"}).Error; err != nil {
		t.Fatalf("create caller: %v", err)
	}

	// user-2 holds no membership in the dataset's team.
	caller := permission.WithIdentity(t.Context(), "user-2", "user-2")
	factory := client.NewFactory()
	if _, err := factory.NewEmbeddingModel(permission.WithIdentity(caller, "user-2", "user-1"), embdID); err == nil ||
		!strings.Contains(err.Error(), "no access to tenant") {
		t.Fatalf("resolving as the caller: error = %v, want no access to the dataset's team", err)
	}

	model, err := factory.NewDatasetEmbeddingModelForRetrieval(caller, dataset)
	if err != nil {
		t.Fatalf("resolve as the owning team: %v", err)
	}
	if model == nil || model.ModelName == nil || *model.ModelName != "text-embedding-test" {
		t.Fatalf("model = %+v, want the dataset's embedding model", model)
	}
}
