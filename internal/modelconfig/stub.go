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

//go:build !ee

package modelconfig

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

// pickGroupModel is unsupported in the community edition: model groups are an
// enterprise feature, so every gp- model reference fails resolution.
func pickGroupModel(_ context.Context, _ *gorm.DB, _, _ string, _ entity.ModelType) (*entity.TenantModel, error) {
	return nil, fmt.Errorf("%w: model group references are not supported", ErrConfigUnavailable)
}

func applyRoleDefaultModelReferences(context.Context, *entity.UserTenant, map[entity.ModelType]string) error {
	return nil
}

func authorizeNonOwnerModelConfiguration(context.Context, *entity.TenantModelProvider, *entity.TenantModelInstance, []*entity.TenantModel) error {
	return ErrConfigUnavailable
}

func allowSystemModelProviderForRoleDefault(context.Context, *entity.TenantModelProvider, string, string) bool {
	return false
}

func authorizeModelMetadataReadEE(_ context.Context, identity *identity) error {
	if identity == nil || identity.providerEntity == nil {
		return ErrConfigUnavailable
	}
	return nil
}
