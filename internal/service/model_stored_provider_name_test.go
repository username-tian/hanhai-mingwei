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
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/permission"
)

// mistralOCRStoredKey is the api_key Python's "Mistral OCR" factory stored when
// provisioned from the environment; the model migration copies it verbatim.
const mistralOCRStoredKey = `{"MISTRAL_OCR_API_KEY": "sk-env", "MISTRAL_OCR_BASE_URL": "https://api.mistral.ai/v1"}`

// seedStoredMistralOCRProvider seeds a tenant whose provider row carries the
// "Mistral OCR" name, with mistral-ocr-latest enrolled as an ocr model.
// mistral-ocr-2512 is left unenrolled so composite references to it resolve
// through the catalog.
func seedStoredMistralOCRProvider(t *testing.T, db *gorm.DB) {
	t.Helper()
	activeStatus := "1"
	rows := []interface{}{
		&entity.UserTenant{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: "owner", InvitedBy: "user-1", Status: &activeStatus},
		&entity.TenantModelProvider{ID: "provider-mistral-ocr", UserID: "user-1", TenantID: "user-1", ProviderName: "Mistral OCR"},
		&entity.TenantModelInstance{ID: "instance-mistral-ocr", ProviderID: "provider-mistral-ocr", InstanceName: "default", APIKey: mistralOCRStoredKey, Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-mistral-ocr", ProviderID: "provider-mistral-ocr", InstanceID: "instance-mistral-ocr", ModelName: "mistral-ocr-latest", ModelType: int(entity.ModelTypeOCR), Status: "active"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("failed to seed %T: %v", row, err)
		}
	}
}

// Model references stored under the "Mistral OCR" provider name resolve to the
// Mistral driver and catalog entry, whether they name the tenant model by id
// or by composite, enrolled or catalog-only. The metadata the main service is
// given keeps the stored provider name; the stored key stays at the gateway.
func TestModelFactoryResolvesStoredMistralOCRProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedStoredMistralOCRProvider(t, db)

	for _, tc := range []struct {
		name      string
		modelRef  string
		wantModel string
	}{
		{name: "tenant model id", modelRef: "model-mistral-ocr", wantModel: "mistral-ocr-latest"},
		{name: "enrolled composite", modelRef: "mistral-ocr-latest@default@Mistral OCR", wantModel: "mistral-ocr-latest"},
		{name: "catalog composite", modelRef: "mistral-ocr-2512@default@Mistral OCR", wantModel: "mistral-ocr-2512"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver, err := client.NewFactory().Driver(serviceTestContext(t, "user-1", "user-1"), entity.ModelTypeOCR, tc.modelRef)
			if err != nil {
				t.Fatalf("Driver(%q): %v", tc.modelRef, err)
			}
			if driver.Name() != "mistral" {
				t.Fatalf("driver = %q, want the mistral driver", driver.Name())
			}
			info := driver.Resolution().Info
			if info.Name != tc.wantModel || info.Catalog == nil || !info.Catalog.ModelTypeMap["ocr"] {
				t.Fatalf("model = %q / %+v, want %s from the catalog", info.Name, info.Catalog, tc.wantModel)
			}
			if info.ProviderName != "Mistral OCR" {
				t.Fatalf("provider name = %q, want the stored name", info.ProviderName)
			}
		})
	}
}

// ResolveModelType reads the catalog types of a composite reference that is
// not enrolled under the "Mistral OCR" provider row.
func TestModelFactoryResolveModelTypeForStoredMistralOCRProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedStoredMistralOCRProvider(t, db)

	types, err := client.NewFactory().ResolveModelType(permission.WithTenantID(serviceTestContext(t, "user-1", "user-1"), "user-1"), "mistral-ocr-2512@default@Mistral OCR")
	if err != nil {
		t.Fatalf("ResolveModelType: %v", err)
	}
	if len(types) != 1 || types[0] != entity.ModelTypeOCR {
		t.Fatalf("types = %v, want [ocr]", types)
	}
}

// ModelFactory preserves the stored OCR capability for the Mistral OCR provider.
func TestModelFactoryResolvesStoredMistralOCRCapability(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedStoredMistralOCRProvider(t, db)

	factory := client.NewFactory()
	for _, modelRef := range []string{"model-mistral-ocr", "mistral-ocr-latest@default@Mistral OCR"} {
		t.Run(modelRef, func(t *testing.T) {
			driver, err := factory.Driver(permission.WithTenantID(serviceTestContext(t, "user-1", "user-1"), "user-1"), 0, modelRef)
			if err != nil {
				t.Fatalf("resolve model %q: %v", modelRef, err)
			}
			info := driver.Resolution().Info
			if info.ProviderName != "Mistral OCR" {
				t.Fatalf("provider name = %q, want the stored provider row", info.ProviderName)
			}
			if info.Catalog == nil || info.Catalog.Name != "mistral-ocr-latest" {
				t.Fatalf("model info = %+v, want mistral-ocr-latest", info.Catalog)
			}
			if !info.Catalog.ModelTypeMap["ocr"] || info.Catalog.ModelTypeMap["doc_parse"] {
				t.Fatalf("model info = %+v, want OCR capability without unsupported document-parse capability", info.Catalog)
			}
		})
	}
}

// The mapping is limited to model resolution: the provider list still skips a
// "Mistral OCR" row, as it does for any name the catalog does not serve.
func TestListProvidersOfTenantSkipsStoredMistralOCRProvider(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedStoredMistralOCRProvider(t, db)
	if err := db.Create(&entity.TenantModelProvider{ID: "provider-openai", UserID: "user-1", TenantID: "user-1", ProviderName: "OpenAI"}).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}

	providers, code, err := NewModelProviderService().ListProvidersOfTenant(serviceTestContext(t, "user-1", "user-1"))
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ListProvidersOfTenant = (%v, %v)", code, err)
	}
	var names []string
	for _, provider := range providers {
		names = append(names, provider["name"].(string))
	}
	if len(names) != 1 || names[0] != "OpenAI" {
		t.Fatalf("providers = %v, want only OpenAI", names)
	}
}
