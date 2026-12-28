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
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

func TestResolveInstance(t *testing.T) {
	db := openTestDB(t)
	seedPersonalTeam(t, db)
	ctx := t.Context()

	// A provider's own operation names the instance and nothing else: the
	// provider's driver, the stored credential and the endpoint it saved.
	target, err := ResolveInstance(ctx, db, "instance-1", "", InstanceSettings{})
	if err != nil {
		t.Fatalf("ResolveInstance: %v", err)
	}
	if target.Driver == nil || target.Driver.Name() != "openai" {
		t.Errorf("driver = %v, want the openai driver", target.Driver)
	}
	config := target.APIConfig
	if config == nil || config.ApiKey == nil || *config.ApiKey != "sk-test" || config.Region == nil || *config.Region != "default" || config.BaseURL == nil || *config.BaseURL != "" {
		t.Errorf("api config = %+v, want the stored key and no endpoint override", config)
	}
	if target.ProviderName != "OpenAI" || target.InstanceID != "instance-1" || target.InstanceName != "default" || target.TenantID != "user-1" {
		t.Errorf("target = %+v, want the instance and its provider", target)
	}

	// What the owner changes for one run: the endpoint, and the fields of the
	// credential configuration that say how the provider is reached. A secret
	// in the submission is not one of them, and the stored key stays.
	target, err = ResolveInstance(ctx, db, "instance-1", "gpt-test", InstanceSettings{
		APIKeyConfig: json.RawMessage(`{"api_version":"2024-01","group_id":"owner-group","api_key":"sk-typed-in"}`),
		BaseURL:      ref("https://models.example.com"),
		Region:       ref("eu-west-1"),
	})
	if err != nil {
		t.Fatalf("ResolveInstance with the owner's changes: %v", err)
	}
	config = target.APIConfig
	if config.Region == nil || *config.Region != "eu-west-1" || config.BaseURL == nil || *config.BaseURL != "https://models.example.com" {
		t.Errorf("api config = %+v, want the endpoint sent for the run", config)
	}
	var key map[string]string
	if config.ApiKey == nil || json.Unmarshal([]byte(*config.ApiKey), &key) != nil {
		t.Fatalf("api key = %v, want a credential configuration", config.ApiKey)
	}
	if want := map[string]string{"api_key": "sk-test", "api_version": "2024-01", "group_id": "owner-group"}; len(key) != len(want) {
		t.Errorf("credential configuration = %v, want %v", key, want)
	} else {
		for name, value := range want {
			if key[name] != value {
				t.Errorf("credential configuration %s = %q, want %q", name, key[name], value)
			}
		}
	}
	if target.ModelName != "gpt-test" {
		t.Errorf("model name = %q, want the model the verification is made of", target.ModelName)
	}

	// A submission that is empty or null changes nothing, and one that is not
	// a configuration object is refused.
	for name, submitted := range map[string]json.RawMessage{"empty": nil, "null": json.RawMessage(`null`)} {
		if target, err = ResolveInstance(ctx, db, "instance-1", "", InstanceSettings{APIKeyConfig: submitted}); err != nil || target.APIConfig.ApiKey == nil || *target.APIConfig.ApiKey != "sk-test" {
			t.Errorf("ResolveInstance with a %s submission = (%+v, %v), want the stored key", name, target, err)
		}
	}
	if target, err = ResolveInstance(ctx, db, "instance-1", "", InstanceSettings{APIKeyConfig: json.RawMessage(`"sk-typed-in"`)}); !errors.Is(err, ErrConfigUnavailable) || target != nil {
		t.Errorf("ResolveInstance with a submitted secret = (%+v, %v), want ErrConfigUnavailable and nothing", target, err)
	}

	// The instance has to be saved, and there has to be a store.
	if target, err = ResolveInstance(ctx, db, "instance-none", "", InstanceSettings{}); !errors.Is(err, ErrConfigUnavailable) || !errors.Is(err, gorm.ErrRecordNotFound) || target != nil {
		t.Errorf("ResolveInstance of an unknown instance = (%+v, %v), want the lookup failure", target, err)
	}
	if target, err = ResolveInstance(ctx, db, "", "", InstanceSettings{}); !errors.Is(err, ErrConfigUnavailable) || target != nil {
		t.Errorf("ResolveInstance without an instance = (%+v, %v), want ErrConfigUnavailable and nothing", target, err)
	}
	if target, err = ResolveInstance(ctx, nil, "instance-1", "", InstanceSettings{}); !errors.Is(err, ErrConfigUnavailable) || target != nil {
		t.Errorf("ResolveInstance without a store = (%+v, %v), want ErrConfigUnavailable and nothing", target, err)
	}
}

// TestResolveDecodesCompatibleInstanceExtra verifies that both reference shapes
// accept an instance configuration that is empty and one carrying unrelated
// typed fields.
func TestResolveDecodesCompatibleInstanceExtra(t *testing.T) {
	for _, config := range []struct {
		name        string
		raw         string
		wantRegion  string
		wantBaseURL string
	}{
		{name: "empty", raw: ""},
		{
			name:        "unrelated typed fields",
			raw:         `{"region":"us-east-1","base_url":"https://models.example.com","enabled":true,"retries":3,"options":{"mode":"custom"}}`,
			wantRegion:  "us-east-1",
			wantBaseURL: "https://models.example.com",
		},
	} {
		t.Run(config.name, func(t *testing.T) {
			db := openTestDB(t)
			seedPersonalTeam(t, db)
			if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-1").
				Update("extra", config.raw).Error; err != nil {
				t.Fatalf("update instance extra: %v", err)
			}
			for _, ref := range []string{"model-1", "gpt-test@default@OpenAI"} {
				target, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeChat, ref)
				if err != nil {
					t.Fatalf("Resolve %s: %v", ref, err)
				}
				apiConfig := target.APIConfig
				if target.Driver == nil || apiConfig == nil || apiConfig.Region == nil || *apiConfig.Region != config.wantRegion || apiConfig.BaseURL == nil || *apiConfig.BaseURL != config.wantBaseURL {
					t.Errorf("Resolve %s = driver %v, config %+v, want region %q and base URL %q", ref, target.Driver, apiConfig, config.wantRegion, config.wantBaseURL)
				}
			}
		})
	}
}

func ref[T any](value T) *T { return &value }
