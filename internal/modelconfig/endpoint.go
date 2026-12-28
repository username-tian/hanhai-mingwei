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

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
)

// ResolveEndpoint resolves a reference to the endpoint and the credential of
// the provider instance that serves it, and builds no driver. It is for a
// request the gateway makes itself on the instance, for a caller: a relay,
// which needs where the instance is and what opens it, and not a driver's way
// of speaking. It is how a provider that has no driver at all is reached.
//
// The reference is held to everything a call holds it to. It is read among the
// models of the caller's team as a call would read it, the same ownership,
// relationship, status and permission rules apply, and the allow list is read,
// so that who may call the model is still decided from it.
func ResolveEndpoint(ctx context.Context, db *gorm.DB, caller Caller, modelType entity.ModelType, ref string) (*Target, error) {
	r, ref, err := prepare(ctx, db, caller, modelType, ref)
	if err != nil {
		return nil, err
	}
	idn, err := r.resolveIdentity(modelType, ref)
	if err != nil {
		return nil, err
	}
	target, err := r.targetFromIdentity(modelType, idn, true)
	if err != nil {
		return nil, err
	}
	instance := idn.instanceEntity
	extra, err := decodeModelInstanceExtra(instance.Extra)
	if err != nil {
		return nil, fmt.Errorf("%w: decode model instance configuration: %v", ErrConfigUnavailable, err)
	}
	apiKey, region, baseURL := instance.APIKey, extra.Region, extra.BaseURL
	target.APIConfig = &modelModule.APIConfig{ApiKey: &apiKey, Region: &region, BaseURL: &baseURL}
	return target, nil
}
