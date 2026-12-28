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
	"fmt"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
)

// Inline is a model that has no saved configuration: a provider's driver, a
// model name, the endpoint the model is served at and the credential to use
// it there.
//
// It is how a caller reaches a local service that needs no key, a model the
// deployment configured outside the model records, or a provider an
// administrator is trying out with credentials they just typed.
type Inline struct {
	// Provider is the name of a provider in the catalog, or the name of its
	// driver.
	Provider string
	// ModelName is the model as the provider knows it. It is empty for a
	// provider's own operation, which asks about the provider and not about
	// one of its models.
	ModelName string
	// BaseURL is where the model is served. Empty keeps the driver's own
	// endpoints for the provider.
	BaseURL string
	// Region is the provider's region the model is served in. Empty is the
	// provider's default one.
	Region string
	// APIKey is the credential the provider is given. Empty for a service
	// that needs none.
	APIKey string
	// ModelType is what the model is asked to be. Zero asks for no type in
	// particular.
	ModelType entity.ModelType
}

// ResolveInline is the target of a model given inline: the driver of
// provider, a provider of the catalog by its name or by its driver's name,
// serving modelName at baseURL with apiKey. A call names the model; a
// provider's own operation may leave it out.
//
// An inline model has no record, so nothing is looked up and no rule of
// ownership or membership applies to it: it belongs to no team, and whoever
// may reach the caller may use it. What the catalog knows about the model
// completes its capabilities as it does for a saved one.
func ResolveInline(inline Inline) (*Target, error) {
	provider, name := strings.TrimSpace(inline.Provider), strings.TrimSpace(inline.ModelName)
	if provider == "" {
		return nil, fmt.Errorf("%w: an inline model names a provider", ErrConfigUnavailable)
	}
	catalog := dao.GetModelProviderManager()
	found := catalog.FindProvider(provider)
	if found == nil {
		// Some drivers are named differently from the provider that serves
		// them, as the Zhipu driver is against the ZHIPU-AI provider.
		for i := range catalog.Providers {
			if candidate := &catalog.Providers[i]; candidate.ModelDriver != nil && strings.EqualFold(candidate.ModelDriver.Name(), provider) {
				found = candidate
				break
			}
		}
	}
	if found == nil || found.ModelDriver == nil {
		return nil, fmt.Errorf("%w: no provider is called %q", ErrConfigUnavailable, provider)
	}
	baseURL := strings.TrimSpace(inline.BaseURL)
	region := strings.TrimSpace(inline.Region)
	driver, err := NewDriverForBaseURL(found.ModelDriver, found.Name, region, baseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfigUnavailable, err)
	}
	apiKey := inline.APIKey
	target := &Target{
		ModelName:    name,
		ProviderName: provider,
		ModelType:    inline.ModelType,
		Driver:       driver,
		// The endpoint is set even when it is empty, as a saved instance's is:
		// the driver then falls back to its own.
		APIConfig: &modelModule.APIConfig{ApiKey: &apiKey, Region: &region, BaseURL: &baseURL},
	}
	if name != "" {
		target.Catalog, _ = catalog.GetModelByName(found.Name, name)
	}
	target.Capabilities = capabilitiesOf("", target.Catalog, apiKey)
	return target, nil
}

// DeepDocModelRef names the built-in document parser where an OCR model
// reference is expected. It has no configuration row and no driver of its
// own: the server runs it in its own process.
const DeepDocModelRef = "deepdoc@default@infiniflow"

// DeepDocInfo describes the built-in document parser for a caller, who has to
// be able to have models resolved as they are for any other model. There is
// no target for it: nothing in this package can call it.
func DeepDocInfo(ctx context.Context, db *gorm.DB, caller Caller) (*modelModule.ModelInfo, error) {
	if err := CheckCaller(ctx, db, caller); err != nil {
		return nil, err
	}
	return deepDocTarget(entity.ModelTypeOCR).Info(), nil
}

// deepDocTarget is the built-in document parser as a target: what it is, and
// no driver, since nothing calls it through one.
func deepDocTarget(modelType entity.ModelType) *Target {
	return &Target{
		ModelName: "deepdoc", ProviderName: "infiniflow", InstanceName: "default", ModelType: modelType,
	}
}

// ResolveLocal resolves a model that runs in the main service's own process,
// and no other: a built-in embedding model by its name, or the built-in
// document parser by DeepDocModelRef. Everything else is refused, whatever it
// names. A saved model is resolved by the gateway, which keeps its driver and
// its credential to itself, and this is the one way left into a driver from
// outside it.
//
// The built-in embedding model comes with its driver, which the main service
// calls itself. The document parser comes with none: there is nothing to call
// it through a driver, and its target says what it is and no more.
func ResolveLocal(ctx context.Context, db *gorm.DB, caller Caller, modelType entity.ModelType, ref string) (*Target, error) {
	if err := CheckCaller(ctx, db, caller); err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if name, ok := BuiltinEmbeddingName(ref); ok && modelType == entity.ModelTypeEmbedding {
		return builtinTargetOf(modelType, name)
	}
	if ref == DeepDocModelRef && modelType == entity.ModelTypeOCR {
		return deepDocTarget(modelType), nil
	}
	return nil, fmt.Errorf("%w: %q is not a model that runs in this process", ErrConfigUnavailable, ref)
}
