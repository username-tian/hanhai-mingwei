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
	"fmt"
	"strings"

	"hanhai-mingwei/internal/entity"
)

// ProviderRefPrefix starts a reference that names a provider of the caller's
// team in place of one saved model. "provider:MinerU" is the first of the
// team's active models of the requested type under MinerU: it is how a caller
// asks for "the team's MinerU model" without knowing which row it is, as a
// document parser does. The model it names is then resolved as any other, and
// held to everything a call holds it to.
const ProviderRefPrefix = "provider:"

// ProviderRef is the reference to the first of the caller's team's active
// models of a type under the provider.
func ProviderRef(provider string) string {
	return ProviderRefPrefix + strings.TrimSpace(provider)
}

// ParseProviderRef reads a provider reference: the provider it names, or that
// the reference names none.
func ParseProviderRef(ref string) (string, bool) {
	_, provider, found := strings.Cut(strings.TrimSpace(ref), ProviderRefPrefix)
	if !found || strings.TrimSpace(provider) == "" {
		return "", false
	}
	return strings.TrimSpace(provider), true
}

// ProviderAliases are the registered provider names that stand for the same
// provider as providerName: the cloud "PaddleOCR" and the local
// "PaddleOCR.local", the local "MinerU" and the remote "MinerU.Net", and the
// spellings of Unlimited-OCR-2. A team configured with either name is asked
// for the other when the first names no provider of its own.
func ProviderAliases(providerName string) []string {
	switch providerName {
	case "PaddleOCR", "PaddleOCR.local":
		return []string{"PaddleOCR", "PaddleOCR.local"}
	case "MinerU", "MinerU.Net":
		return []string{"MinerU", "MinerU.Net"}
	case "Unlimited-OCR-2", "Unlimited-OCR", "unlimited_ocr":
		return []string{"Unlimited-OCR-2", "Unlimited-OCR", "unlimited_ocr"}
	default:
		return []string{providerName}
	}
}

// providerModel is the first of the team's active models of a type under the
// provider, provider by provider through the provider's aliases until one is
// found. The provider is looked up among the team owner's, so another team's
// provider of the same name is not seen. The models of a disabled instance
// are not passed over: the first of them is returned, and whether its instance
// may be used is settled where every other model's is.
func (r *resolver) providerModel(modelType entity.ModelType, providerName string) (*entity.TenantModel, error) {
	if modelType == 0 {
		return nil, fmt.Errorf("%w: a provider reference names no one model, so it is resolved for one model type", ErrConfigUnavailable)
	}
	owner, err := tenantOwner(r.ctx, r.db, r.caller.TenantID)
	if err != nil {
		return nil, err
	}
	var provider *entity.TenantModelProvider
	for _, alias := range ProviderAliases(providerName) {
		if provider, err = modelProviderDAO.GetByTenantIDAndUserIDAndProviderName(r.ctx, r.db, r.caller.TenantID, owner.UserID, alias); err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: tenant %s has no %s provider", ErrConfigUnavailable, r.caller.TenantID, providerName)
	}
	instances, err := modelInstanceDAO.GetAllInstancesByProviderID(r.ctx, r.db, provider.ID)
	if err != nil {
		return nil, err
	}
	for _, instance := range instances {
		models, err := modelDAO.GetModelsByInstanceID(r.ctx, r.db, instance.ID)
		if err != nil {
			return nil, err
		}
		for _, model := range models {
			if model.Status != "active" || !entity.ModelType(model.ModelType).Has(modelType) {
				continue
			}
			return model, nil
		}
	}
	return nil, fmt.Errorf("%w: tenant %s has no active %s model of type %s", ErrConfigUnavailable, r.caller.TenantID, providerName, modelType)
}
