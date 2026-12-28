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

package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// The model factory is the main service's one way into a model, and it reaches
// every model through the model gateway. These tests run the real gateway over
// the test's store, so what they assert is what a call site gets back over the
// wire: the same verdict for the same reference, whichever way it is written.

func TestModelFactoryIDAndNameShareValidation(t *testing.T) {
	for _, test := range []struct {
		name    string
		table   string
		updates map[string]interface{}
	}{
		{name: "active"},
		{name: "disabled model", table: "tenant_model", updates: map[string]interface{}{"status": "inactive"}},
		{name: "disabled instance", table: "tenant_model_instance", updates: map[string]interface{}{"status": "inactive"}},
		{name: "foreign tenant", table: "tenant_model_provider", updates: map[string]interface{}{"tenant_id": "foreign"}},
		{name: "foreign owner", table: "tenant_model_provider", updates: map[string]interface{}{"user_id": "foreign"}},
		{name: "wrong provider", table: "tenant_model_instance", updates: map[string]interface{}{"provider_id": "foreign"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := setupModelProviderServiceTestDB(t)
			useModelProviderServiceTestDB(t, db)
			seedModelProviderServiceScope(t, db)
			if test.table != "" {
				if err := db.Table(test.table).Where("1 = 1").Updates(test.updates).Error; err != nil {
					t.Fatal(err)
				}
			}
			ctx := serviceTestContext(t, "user-1", "user-1")
			if test.name == "foreign owner" {
				revokeServiceTestResource(t, "user-1", "model_instance", "instance-1", "user-1")
			}
			factory := client.NewFactory()
			for _, ref := range []string{"model-1", "gpt-test@default@OpenAI"} {
				info, infoErr := factory.ResolveInfo(ctx, entity.ModelTypeChat, ref)
				types, typeErr := factory.ResolveModelType(ctx, ref)
				_, runErr := factory.NewChatModel(ctx, ref)
				for _, err := range []error{infoErr, typeErr, runErr} {
					if test.table != "" {
						if !errors.Is(err, modelconfig.ErrConfigUnavailable) {
							t.Fatalf("%s: error = %v, want unavailable", ref, err)
						}
					} else if err != nil {
						t.Fatalf("%s: %v", ref, err)
					}
				}
				if test.table == "" {
					if info.ID != "model-1" {
						t.Fatalf("%s: ID = %q", ref, info.ID)
					}
					if !reflect.DeepEqual(types, []entity.ModelType{entity.ModelTypeChat}) {
						t.Fatalf("%s: types = %v", ref, types)
					}
				}
			}
		})
	}
}

func TestModelFactoryMetadataDoesNotBuildExecutionConfig(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").Update("extra", "invalid JSON").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", "user-tenant-1").Updates(map[string]interface{}{"llm_id": "gpt-test@default@OpenAI", "tenant_llm_id": "model-1"}).Error; err != nil {
		t.Fatal(err)
	}
	factory := client.NewFactory()
	ctx := serviceTestContext(t, "user-1", "user-1")
	for _, ref := range []string{"model-1", "gpt-test@default@OpenAI"} {
		if _, err := factory.ResolveInfo(ctx, entity.ModelTypeChat, ref); err != nil {
			t.Fatalf("metadata %s: %v", ref, err)
		}
		if _, err := factory.ResolveModelType(ctx, ref); err != nil {
			t.Fatalf("types %s: %v", ref, err)
		}
		if _, err := factory.NewChatModel(ctx, ref); err == nil {
			t.Fatalf("execution %s accepted malformed configuration", ref)
		}
	}
	if _, err := factory.ResolveDefaultInfo(ctx, entity.ModelTypeChat); err != nil {
		t.Fatal(err)
	}
}

func TestModelFactoryCompositeSelectsRequestedType(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	if err := db.Create(&entity.TenantModel{
		ID: "model-embedding", ProviderID: "provider-1", InstanceID: "instance-1", ModelName: "gpt-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active",
	}).Error; err != nil {
		t.Fatal(err)
	}
	factory := client.NewFactory()
	ctx := serviceTestContext(t, "user-1", "user-1")
	ref := "gpt-test@default@OpenAI"
	types, err := factory.ResolveModelType(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(types, []entity.ModelType{entity.ModelTypeChat, entity.ModelTypeEmbedding}) {
		t.Fatalf("types = %v", types)
	}
	info, err := factory.ResolveInfo(ctx, entity.ModelTypeEmbedding, ref)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "model-embedding" {
		t.Fatalf("selected model = %q", info.ID)
	}
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-embedding").Update("status", "inactive").Error; err != nil {
		t.Fatal(err)
	}
	for _, modelRef := range []string{"model-embedding", ref} {
		if _, err := factory.ResolveInfo(ctx, entity.ModelTypeEmbedding, modelRef); !errors.Is(err, modelconfig.ErrConfigUnavailable) {
			t.Fatalf("%s: disabled model error = %v", modelRef, err)
		}
	}
}

// TestModelFactoryBuildsASavedModelWithoutItsCredential verifies that a model
// reached by its saved ID is built on the gateway's driver under the name its
// provider knows, and that nothing of its endpoint or credential reaches the
// main service: the gateway holds them.
func TestModelFactoryBuildsASavedModelWithoutItsCredential(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	for _, ref := range []string{"model-1", "gpt-test@default@OpenAI"} {
		model, err := client.NewFactory().NewChatModel(serviceTestContext(t, "user-1", "user-1"), ref)
		if err != nil {
			t.Fatalf("%s: NewChatModel() error = %v", ref, err)
		}
		if model.ModelName == nil || *model.ModelName != "gpt-test" {
			t.Fatalf("%s: model name = %v, want gpt-test", ref, model.ModelName)
		}
		if model.ModelID != "model-1" {
			t.Fatalf("%s: model ID = %q, want model-1", ref, model.ModelID)
		}
		if model.APIConfig != nil {
			t.Fatalf("%s: the model was built with an endpoint configuration of its own", ref)
		}
	}
}

// TestModelFactoryKeepsTheLookupFailureAcrossTheWire verifies that the errors
// a caller compares a resolution failure with survive the wire: a reference
// that names no saved provider or instance is reported as a configuration
// that cannot serve the caller and as a record that is not there, in the
// resolver's words.
func TestModelFactoryKeepsTheLookupFailureAcrossTheWire(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-1",
		UserID:       "user-1",
		TenantID:     "tenant-1",
		ProviderName: "OpenAI",
	}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}

	for _, modelRef := range []string{
		"unknown@ZHIPU-AI",
		"unknown@default@OpenAI",
	} {
		t.Run(modelRef, func(t *testing.T) {
			_, err := client.NewFactory().NewEmbeddingModel(
				permission.WithTenantID(serviceTestContext(t, "user-1", "tenant-1"), "tenant-1"), modelRef,
			)
			if !errors.Is(err, modelconfig.ErrConfigUnavailable) || !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("NewEmbeddingModel() error = %v, want unavailable record-not-found error", err)
			}
			if !strings.Contains(err.Error(), "lookup failed: record not found") {
				t.Fatalf("NewEmbeddingModel() error = %q, want lookup failure contract", err)
			}
		})
	}
}

// TestModelFactoryReportsToolSupport covers the saved-ID reference shape: the
// capabilities the gateway reports for a model carry tool support, and
// invalid references fail instead.
func TestModelFactoryReportsToolSupport(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "ut-1", UserID: "tenant-1", TenantID: "tenant-1", Role: "owner", InvitedBy: "tenant-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-own", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelProvider{ID: "provider-other", UserID: "owner-2", TenantID: "tenant-2", ProviderName: "Anthropic"},
		&entity.TenantModelInstance{ID: "instance-own", ProviderID: "provider-own", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModelInstance{ID: "instance-other", ProviderID: "provider-other", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-active", ProviderID: "provider-own", InstanceID: "instance-own", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":true}`},
		&entity.TenantModel{ID: "model-disabled", ProviderID: "provider-own", InstanceID: "instance-own", ModelName: "gpt-test-off", ModelType: int(entity.ModelTypeChat), Status: "inactive", Extra: `{"is_tools":true}`},
		&entity.TenantModel{ID: "model-embedding", ProviderID: "provider-own", InstanceID: "instance-own", ModelName: "text-embedding-test", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: `{"is_tools":true}`},
		&entity.TenantModel{ID: "model-foreign", ProviderID: "provider-other", InstanceID: "instance-other", ModelName: "claude-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":true}`},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	factory := client.NewFactory()
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")

	// A reference that passes validation still reads the persisted flag.
	driver, err := factory.Driver(ctx, entity.ModelTypeChat, "model-active")
	if err != nil || !driver.Resolution().Capabilities.Tools {
		t.Fatalf("active chat model = (%v, %v), want tool support", driver, err)
	}

	for _, tc := range []struct {
		name    string
		modelID string
	}{
		{"disabled", "model-disabled"},
		{"not enrolled as chat", "model-embedding"},
		{"provider owned by another tenant", "model-foreign"},
	} {
		if driver, err := factory.Driver(ctx, entity.ModelTypeChat, tc.modelID); err == nil {
			t.Errorf("%s: err = nil, want a validation error (%+v)", tc.name, driver)
		}
	}
}

// TestModelFactoryPrefersTenantToolFlag covers the composite
// "<model>@<instance>@<provider>" reference shape (chat.llm_id and the harness
// ModelID accept both a UUID and a composite ref): the flag persisted on the
// tenant_model row must beat the provider catalog in both directions, and a
// disabled row must be rejected instead of falling back to the catalog.
func TestModelFactoryPrefersTenantToolFlag(t *testing.T) {
	catalog := dao.GetModelProviderManager().FindProvider("OpenAI")
	if catalog == nil {
		t.Skip("OpenAI catalog is unavailable")
	}
	var toolsOn, toolsOff string
	for _, m := range catalog.Models {
		if strings.Contains(m.Name, "@") {
			continue // the composite ref parser would split such a name
		}
		if toolsOn == "" && m.Tools != nil && m.Tools.Support {
			toolsOn = m.Name
		}
		if toolsOff == "" && (m.Tools == nil || !m.Tools.Support) {
			toolsOff = m.Name
		}
	}
	if toolsOn == "" || toolsOff == "" {
		t.Skipf("OpenAI catalog lacks both a tool-capable and a tool-incapable model (on=%q off=%q)", toolsOn, toolsOff)
	}

	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	rows := []interface{}{
		&entity.TenantModelProvider{ID: "provider-openai", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-openai", ProviderID: "provider-openai", InstanceName: "default", APIKey: "sk-test", Status: "active", Extra: "{}"},
		// Catalog says tools are supported; the tenant disabled them.
		&entity.TenantModel{ID: "model-on-off", ProviderID: "provider-openai", InstanceID: "instance-openai", ModelName: toolsOn, ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":false}`},
		// Catalog does not declare tools; the tenant enabled them.
		&entity.TenantModel{ID: "model-off-on", ProviderID: "provider-openai", InstanceID: "instance-openai", ModelName: toolsOff, ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"is_tools":true}`},
		// Disabled row: must be rejected rather than resolved from the catalog.
		&entity.TenantModel{ID: "model-on-disabled", ProviderID: "provider-openai", InstanceID: "instance-openai", ModelName: toolsOn + "-disabled", ModelType: int(entity.ModelTypeChat), Status: "inactive", Extra: `{"is_tools":true}`},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}

	factory := client.NewFactory()
	ctx := serviceTestContext(t, "tenant-1", "tenant-1")

	driver, err := factory.Driver(ctx, entity.ModelTypeChat, toolsOn+"@default@OpenAI")
	if err != nil {
		t.Fatalf("tool-capable model: err = %v", err)
	}
	if driver.Resolution().Capabilities.Tools {
		t.Errorf("tool support = true, want false: the tenant_model flag must win over the catalog")
	}

	driver, err = factory.Driver(ctx, entity.ModelTypeChat, toolsOff+"@default@OpenAI")
	if err != nil {
		t.Fatalf("tool-incapable model: err = %v", err)
	}
	if !driver.Resolution().Capabilities.Tools {
		t.Errorf("tool support = false, want true: the tenant_model flag must win over the catalog")
	}

	if driver, err := factory.Driver(ctx, entity.ModelTypeChat, toolsOn+"-disabled@default@OpenAI"); err == nil {
		t.Errorf("disabled model = (%+v, nil), want an error", driver)
	}
}

// TestModelFactoryPropagatesLookupFailure verifies that a store that cannot be
// read is reported as a failure instead of a verdict about the model.
func TestModelFactoryPropagatesLookupFailure(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	factory := client.NewFactory()
	ctx := permission.WithTenantID(serviceTestContext(t, "user-1", "user-1"), "user-1")
	// Composite refs resolve the provider row directly.
	if err := db.Migrator().DropTable(&entity.TenantModelProvider{}); err != nil {
		t.Fatalf("failed to drop provider table: %v", err)
	}
	if driver, err := factory.Driver(ctx, entity.ModelTypeChat, "gpt-test@default@OpenAI"); err == nil {
		t.Errorf("composite provider lookup failure = (%v, nil), want a propagated error", driver)
	}
	// The UUID path too.
	if driver, err := factory.Driver(ctx, entity.ModelTypeChat, "model-1"); err == nil {
		t.Errorf("uuid provider lookup failure = (%v, nil), want a propagated error", driver)
	}

	// A failing tenant_model lookup must propagate as well.
	if err := db.Migrator().DropTable(&entity.TenantModel{}); err != nil {
		t.Fatalf("failed to drop model table: %v", err)
	}
	if driver, err := factory.Driver(ctx, entity.ModelTypeChat, "model-1"); err == nil {
		t.Errorf("model lookup failure = (%v, nil), want a propagated error", driver)
	}
}
