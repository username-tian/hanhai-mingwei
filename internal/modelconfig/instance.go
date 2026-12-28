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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/dao"
	modelModule "hanhai-mingwei/internal/entity/models"
)

// credentialConfigFields are the fields of a provider instance's credential
// configuration that say how a provider is reached rather than what opens it,
// such as a region, an API version or a server address. They are the ones an
// owner may change for one run against a saved instance; the secrets among the
// credentials are never replaced that way.
var credentialConfigFields = map[string]struct{}{
	"api_version":              {},
	"auth_mode":                {},
	"aws_role_arn":             {},
	"bedrock_region":           {},
	"fish_audio_refid":         {},
	"google_project_id":        {},
	"google_region":            {},
	"group_id":                 {},
	"mineru_apiserver":         {},
	"mineru_backend":           {},
	"mineru_delete_output":     {},
	"mineru_output_dir":        {},
	"mineru_server_url":        {},
	"opendataloader_apiserver": {},
	"paddleocr_api_url":        {},
	"provider_order":           {},
	"unlimited_ocr_apiserver":  {},
	"unlimited_ocr_server_url": {},
}

// InstanceSettings is what the owner of a provider instance may change for one
// run of a provider's operation against it. Nothing here is stored.
type InstanceSettings struct {
	// APIKeyConfig holds the fields of the instance's credential configuration
	// that are not secrets, and replaces the saved values of those fields for
	// the run. Null, or a value that names none of them, changes nothing.
	APIKeyConfig json.RawMessage
	// BaseURL and Region, when set, replace the endpoint the instance saved.
	BaseURL *string
	Region  *string
}

// ResolveInstance is the target of a saved provider instance, for a provider's
// management operation or for a verification of one of its models: the
// provider's driver, the instance's endpoint and its credential.
//
// Nothing is looked up beyond the instance and its provider, and nobody is
// held from the result. Who may use an instance's credential is settled by the
// service that asks, before it asks. modelName names the model a verification
// is made of; a provider's own operations leave it empty.
func ResolveInstance(ctx context.Context, db *gorm.DB, instanceID, modelName string, settings InstanceSettings) (*Target, error) {
	if db == nil {
		return nil, storeUnavailable()
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return nil, fmt.Errorf("%w: an instance id is required", ErrConfigUnavailable)
	}
	instance, err := modelInstanceDAO.GetByID(ctx, db, instanceID)
	if err != nil {
		return nil, fmt.Errorf("%w: instance id=%s lookup failed: %w", ErrConfigUnavailable, instanceID, err)
	}
	provider, err := modelProviderDAO.GetByID(ctx, db, instance.ProviderID)
	if err != nil {
		return nil, fmt.Errorf("%w: provider id=%s lookup failed: %w", ErrConfigUnavailable, instance.ProviderID, err)
	}
	providerInfo := dao.GetModelProviderManager().FindProvider(modelModule.CatalogProviderName(provider.ProviderName))
	if providerInfo == nil {
		return nil, fmt.Errorf("%w: provider %q driver not found", ErrConfigUnavailable, provider.ProviderName)
	}
	extra, err := decodeModelInstanceExtra(instance.Extra)
	if err != nil {
		return nil, fmt.Errorf("%w: decode model instance configuration: %v", ErrConfigUnavailable, err)
	}
	apiKey := instance.APIKey
	if hasCredentialConfig(settings.APIKeyConfig) {
		if apiKey, err = mergeCredentialConfig(apiKey, settings.APIKeyConfig); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfigUnavailable, err)
		}
	}
	region, baseURL := extra.Region, extra.BaseURL
	if settings.Region != nil {
		region = strings.TrimSpace(*settings.Region)
	}
	if settings.BaseURL != nil {
		baseURL = strings.TrimSpace(*settings.BaseURL)
	}
	if region == "" {
		region = "default"
	}
	target := &Target{
		ModelName:    strings.TrimSpace(modelName),
		ProviderName: provider.ProviderName,
		InstanceID:   instance.ID,
		InstanceName: instance.InstanceName,
		TenantID:     provider.TenantID,
	}
	return completeTarget(target, provider.ProviderName, apiKey, region, baseURL)
}

// hasCredentialConfig reports whether a submission carries a configuration to
// overlay: something other than empty and null.
func hasCredentialConfig(submitted json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(submitted))
	return trimmed != "" && trimmed != "null"
}

// mergeCredentialConfig overlays the submitted configuration on the credential
// an instance saved, for one run. Only the fields that say how a provider is
// reached are taken from the submission: one set to null or to an empty string
// is removed, and every secret stays the saved one.
func mergeCredentialConfig(saved string, submitted json.RawMessage) (string, error) {
	var submittedConfig map[string]json.RawMessage
	if err := json.Unmarshal(submitted, &submittedConfig); err != nil || submittedConfig == nil {
		return "", errors.New("saved credential requests must include a provider configuration object")
	}

	var merged map[string]json.RawMessage
	if err := json.Unmarshal([]byte(saved), &merged); err != nil || merged == nil {
		merged = make(map[string]json.RawMessage)
		if strings.TrimSpace(saved) != "" {
			plainKey, _ := json.Marshal(saved)
			merged["api_key"] = plainKey
		}
	}
	updated := false
	for key, value := range submittedConfig {
		if _, safe := credentialConfigFields[key]; !safe {
			continue
		}
		updated = true
		trimmed := strings.TrimSpace(string(value))
		if trimmed == "null" {
			delete(merged, key)
			continue
		}
		var textValue string
		if err := json.Unmarshal([]byte(trimmed), &textValue); err == nil && strings.TrimSpace(textValue) == "" {
			delete(merged, key)
			continue
		}
		merged[key] = value
	}
	if !updated {
		return saved, nil
	}
	if len(merged) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(merged)
	if err != nil {
		return "", fmt.Errorf("marshal provider configuration: %w", err)
	}
	return string(encoded), nil
}
