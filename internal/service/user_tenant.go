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

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// SetModelSettingsRequest represents default model selections for a user in the current tenant.
type SetModelSettingsRequest struct {
	TenantID     *string                `json:"tenant_id"`
	ASRID        *string                `json:"asr_id"`
	EmbdID       *string                `json:"embd_id"`
	Img2TxtID    *string                `json:"img2txt_id"`
	LLMID        *string                `json:"llm_id"`
	RerankID     *string                `json:"rerank_id"`
	TTSID        *string                `json:"tts_id"`
	Raw          map[string]interface{} `json:"-"`
	DefaultModel *DefaultModelSelection `json:"-"`
}

// DefaultModelSelection is the single-model form used by the default-model endpoints.
type DefaultModelSelection struct {
	ModelProvider string
	ModelInstance string
	ModelName     string
	ModelType     string
	ModelID       string
}

// UserTenantService manages user settings scoped to a tenant membership.
type UserTenantService struct {
	userTenantDAO *dao.UserTenantDAO
	tenantDAO     *dao.TenantDAO
}

// NewUserTenantService creates a UserTenantService.
func NewUserTenantService() *UserTenantService {
	return &UserTenantService{
		userTenantDAO: dao.NewUserTenantDAO(),
		tenantDAO:     dao.NewTenantDAO(),
	}
}

// TenantInfoResponse contains the current tenant and effective model defaults.
type TenantInfoResponse struct {
	TenantID  string  `json:"tenant_id"`
	Name      *string `json:"name,omitempty"`
	LLMID     string  `json:"llm_id"`
	EmbDID    string  `json:"embd_id"`
	RerankID  string  `json:"rerank_id"`
	ASRID     string  `json:"asr_id"`
	Img2TxtID string  `json:"img2txt_id"`
	TTSID     string  `json:"tts_id"`
	ParserIDs string  `json:"parser_ids"`
	Role      string  `json:"role"`
}

// GetCurrentTenantInfo returns the active tenant with the user's configured model selections.
func (s *UserTenantService) GetCurrentTenantInfo(ctx context.Context) (*TenantInfoResponse, error) {
	userID := permission.UserIDFromContext(ctx)
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	membership, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, userID, tenantID)
	if err != nil {
		return nil, err
	}
	tenant, err := s.tenantDAO.GetByID(ctx, dao.DB, tenantID)
	if err != nil {
		return nil, err
	}
	modelRefs := modelconfig.MemberReferences(membership)
	return &TenantInfoResponse{
		TenantID:  tenant.ID,
		Name:      tenant.Name,
		LLMID:     modelRefs[entity.ModelTypeChat],
		EmbDID:    modelRefs[entity.ModelTypeEmbedding],
		RerankID:  modelRefs[entity.ModelTypeRerank],
		ASRID:     modelRefs[entity.ModelTypeSpeech2Text],
		Img2TxtID: modelRefs[entity.ModelTypeImage2Text],
		TTSID:     modelRefs[entity.ModelTypeTTS],
		ParserIDs: tenant.ParserIDs,
		Role:      membership.Role,
	}, nil
}

// UserTenantRelation represents a user-tenant relationship response.
type UserTenantRelation struct {
	ID       string `json:"id"`
	UserID   string `json:"user_id"`
	TenantID string `json:"tenant_id"`
	Role     string `json:"role"`
}

// GetUserTenantRelationByUserIDWithContext retrieves a user's active tenant relationships.
func (s *UserTenantService) GetUserTenantRelationByUserIDWithContext(ctx context.Context, userID string) ([]*UserTenantRelation, error) {
	relations, err := s.userTenantDAO.GetByUserID(ctx, dao.DB, userID)
	if err != nil {
		return nil, err
	}

	result := make([]*UserTenantRelation, len(relations))
	for i, relation := range relations {
		result[i] = &UserTenantRelation{
			ID:       relation.ID,
			UserID:   relation.UserID,
			TenantID: relation.TenantID,
			Role:     relation.Role,
		}
	}
	return result, nil
}

// SetModelSettings validates and updates default models on the user's active tenant membership.
func (s *UserTenantService) SetModelSettings(ctx context.Context, req *SetModelSettingsRequest) (common.ErrorCode, error) {
	if req == nil || (req.Raw != nil && req.DefaultModel != nil) {
		return common.CodeArgumentError, fmt.Errorf("provide either model settings or one default model selection")
	}
	raw := req.Raw
	if selection := req.DefaultModel; selection != nil {
		legacyField, idField, _, err := modelconfig.DefaultModelFields(selection.ModelType)
		if err != nil {
			return common.CodeArgumentError, err
		}
		provider := strings.TrimSpace(selection.ModelProvider)
		instance := strings.TrimSpace(selection.ModelInstance)
		name := strings.TrimSpace(selection.ModelName)
		modelID := strings.TrimSpace(selection.ModelID)
		anyNameField := provider != "" || instance != "" || name != ""
		if anyNameField && modelID == "" && (provider == "" || instance == "" || name == "") {
			return common.CodeArgumentError, fmt.Errorf("model provider, instance and name must be specified together")
		}
		modelRef := ""
		if anyNameField && provider != "" && instance != "" && name != "" {
			modelRef = fmt.Sprintf("%s@%s@%s", name, instance, provider)
		}
		var modelIDValue interface{}
		if modelID != "" {
			modelIDValue = modelID
		}
		raw = map[string]interface{}{legacyField: modelRef, idField: modelIDValue}
	}
	updates, err := modelSettingUpdates(raw)
	if err != nil {
		return common.CodeArgumentError, err
	}
	userID := permission.UserIDFromContext(ctx)
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return common.CodeForbidden, err
	}
	if req.TenantID != nil && strings.TrimSpace(*req.TenantID) != "" && strings.TrimSpace(*req.TenantID) != tenantID {
		return common.CodeForbidden, fmt.Errorf("tenant_id must match the active Tenant context")
	}
	if rawTenantID, ok := raw["tenant_id"].(string); ok && strings.TrimSpace(rawTenantID) != "" && strings.TrimSpace(rawTenantID) != tenantID {
		return common.CodeForbidden, fmt.Errorf("tenant_id must match the active Tenant context")
	}
	if s == nil || s.userTenantDAO == nil || dao.DB == nil {
		return common.CodeExceptionError, fmt.Errorf("User Tenant service is not initialized")
	}
	membership, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, userID, tenantID)
	if err != nil {
		if dao.IsNotFoundErr(err) {
			return common.CodeForbidden, err
		}
		return common.CodeExceptionError, err
	}

	factory := client.NewFactory()
	modelUpdates := make(map[string]interface{}, len(updates))
	for _, modelTypeName := range modelconfig.DefaultModelTypeNames {
		legacyField, idField, modelType, _ := modelconfig.DefaultModelFields(modelTypeName)
		legacyValue, hasLegacy := updates[legacyField]
		idValue, hasID := updates[idField]
		if !hasLegacy && !hasID {
			continue
		}
		legacyRef, _ := legacyValue.(string)
		idRef, _ := idValue.(string)
		legacyRef = strings.TrimSpace(legacyRef)
		idRef = strings.TrimSpace(idRef)
		modelRef := idRef
		if modelRef == "" {
			modelRef = legacyRef
		}
		if modelRef == "" {
			modelUpdates[legacyField] = ""
			modelUpdates[idField] = nil
			continue
		}

		info, err := factory.ResolveInfo(permission.WithTenantID(ctx, tenantID), modelType, modelRef)
		if err != nil {
			switch {
			case errors.Is(err, permission.ErrPermissionDenied), errors.Is(err, permission.ErrResourceNotFound), errors.Is(err, permission.ErrMembershipNotFound):
				return common.CodeForbidden, err
			case errors.Is(err, modelconfig.ErrConfigUnavailable):
				return common.CodeArgumentError, err
			default:
				return common.CodeExceptionError, err
			}
		}
		if info == nil {
			return common.CodeArgumentError, fmt.Errorf("model %q is unavailable", modelRef)
		}
		if groupID, isGroupRef := common.ParseGroupModelRef(modelRef); isGroupRef {
			// A gp- reference must round-trip unchanged: the id column keeps the
			// gp- ref so calls keep resolving through the group's failover
			// picker, and the legacy composite-name column carries the group's
			// display name instead of whichever model the group happened to
			// pick during validation.
			groupName, groupErr := modelGroupDisplayName(permission.WithTenantID(ctx, tenantID), tenantID, groupID)
			if groupErr != nil {
				switch {
				case errors.Is(groupErr, permission.ErrPermissionDenied), errors.Is(groupErr, permission.ErrResourceNotFound), errors.Is(groupErr, permission.ErrMembershipNotFound):
					return common.CodeForbidden, groupErr
				default:
					return common.CodeArgumentError, fmt.Errorf("model group %q is unavailable: %w", modelRef, groupErr)
				}
			}
			modelUpdates[legacyField] = groupName
			modelUpdates[idField] = modelRef
			continue
		}
		if info.InstanceName != "" {
			modelUpdates[legacyField] = fmt.Sprintf("%s@%s@%s", info.Name, info.InstanceName, info.ProviderName)
		} else if info.ProviderName != "" {
			modelUpdates[legacyField] = fmt.Sprintf("%s@%s", info.Name, info.ProviderName)
		} else {
			modelUpdates[legacyField] = info.Name
		}
		var resolvedModelID interface{}
		if info.ID != "" {
			resolvedModelID = info.ID
		}
		modelUpdates[idField] = resolvedModelID
	}
	if len(modelUpdates) == 0 {
		return common.CodeSuccess, nil
	}
	if err := dao.DB.WithContext(ctx).Model(&entity.UserTenant{}).Where("id = ?", membership.ID).Updates(modelUpdates).Error; err != nil {
		return common.CodeExceptionError, err
	}
	return common.CodeSuccess, nil
}

func modelSettingField(key string) (string, string, bool) {
	for _, modelType := range modelconfig.DefaultModelTypeNames {
		legacyField, idField, _, err := modelconfig.DefaultModelFields(modelType)
		if err != nil {
			continue
		}
		if key == legacyField || key == idField {
			nullable := key == idField || legacyField == "tts_id" || legacyField == "ocr_id" || legacyField == "decision_id" || legacyField == "scoring_id"
			return legacyField, idField, nullable
		}
	}
	return "", "", false
}

func modelSettingUpdates(raw map[string]interface{}) (map[string]interface{}, error) {
	updates := make(map[string]interface{}, len(raw))
	for key, value := range raw {
		if key == "tenant_id" {
			if _, ok := value.(string); !ok {
				return nil, fmt.Errorf("tenant_id must be a string")
			}
			continue
		}
		legacyField, _, nullable := modelSettingField(key)
		if legacyField == "" {
			return nil, fmt.Errorf("unsupported model setting %q", key)
		}
		if value == nil {
			if !nullable {
				return nil, fmt.Errorf("%s cannot be null", key)
			}
			updates[key] = nil
			continue
		}
		if _, ok := value.(string); !ok {
			return nil, fmt.Errorf("%s must be a string", key)
		}
		updates[key] = value
	}
	return updates, nil
}

// ModelItem describes one configured default model.
type ModelItem struct {
	ModelProvider *string `json:"model_provider"`
	ModelInstance *string `json:"model_instance"`
	ModelName     *string `json:"model_name"`
	ModelID       string  `json:"model_id"`
	ModelType     string  `json:"model_type"`
	Enable        bool    `json:"enable"`
	// Source says whose default it is: "personal" is the caller's own choice,
	// "team" is the team's, which the caller inherits for a slot left unset.
	Source string `json:"source"`
}

func ptrStringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ListDefaultModels returns the user's configured defaults with role defaults as fallbacks.
// A slot the caller left unset takes the team's default, which only the team's
// owner and admins set: a member inherits it and configures nothing.
func (s *UserTenantService) ListDefaultModels(ctx context.Context) ([]ModelItem, error) {
	userID := permission.UserIDFromContext(ctx)
	tenantID, err := requireCurrentTenantID(ctx)
	if err != nil {
		return nil, err
	}
	membership, err := s.userTenantDAO.FilterByUserIDAndTenantID(ctx, dao.DB, userID, tenantID)
	if err != nil {
		return nil, err
	}
	modelRefs, err := modelconfig.EffectiveReferences(ctx, membership)
	if err != nil {
		return nil, err
	}
	sources := make(map[entity.ModelType]string, len(modelRefs))
	for modelType := range modelRefs {
		sources[modelType] = DefaultModelSourcePersonal
	}
	if owner, ownerErr := s.userTenantDAO.GetOwnerByTenantID(ctx, dao.DB, tenantID); ownerErr == nil && owner.UserID != userID {
		for modelType, ref := range modelconfig.MemberReferences(owner) {
			if strings.TrimSpace(modelRefs[modelType]) == "" && strings.TrimSpace(ref) != "" {
				modelRefs[modelType] = ref
				sources[modelType] = DefaultModelSourceTeam
			}
		}
	}
	// Where the team sets no default, the public team's stands in: the
	// administrator configures a model once and every member uses it.
	public, _ := modelconfig.PublicDefaults(ctx, dao.DB, modelconfig.Caller{UserID: userID, TenantID: tenantID})
	for modelType, ref := range public {
		if strings.TrimSpace(modelRefs[modelType]) == "" && strings.TrimSpace(ref) != "" {
			modelRefs[modelType] = ref
			sources[modelType] = DefaultModelSourceTeam
		}
	}
	type defaultModel struct {
		modelType string
		modelBit  entity.ModelType
	}
	models := []defaultModel{
		{modelType: "chat", modelBit: entity.ModelTypeChat},
		{modelType: "embedding", modelBit: entity.ModelTypeEmbedding},
		{modelType: "rerank", modelBit: entity.ModelTypeRerank},
		{modelType: "asr", modelBit: entity.ModelTypeSpeech2Text},
		{modelType: "vlm", modelBit: entity.ModelTypeImage2Text},
		{modelType: "ocr", modelBit: entity.ModelTypeOCR},
		{modelType: "tts", modelBit: entity.ModelTypeTTS},
		{modelType: "decision", modelBit: entity.ModelTypeDecision},
		{modelType: "scoring", modelBit: entity.ModelTypeScoring},
	}
	factory := client.NewFactory()
	result := make([]ModelItem, 0, len(models))
	for _, model := range models {
		modelRef := strings.TrimSpace(modelRefs[model.modelBit])
		if strings.TrimSpace(modelRef) == "" {
			continue
		}
		modelType := model.modelBit
		if _, isGroupRef := common.ParseGroupModelRef(modelRef); isGroupRef {
			// A stored gp- reference echoes back as itself: the id stays the
			// gp- ref the caller saved, and the display name is the group's
			// name rather than whichever member model the group would pick.
			groupName, groupErr := modelGroupDisplayName(permission.WithTenantID(ctx, tenantID), tenantID, strings.TrimPrefix(modelRef, common.GroupModelRefPrefix))
			if groupErr != nil || strings.TrimSpace(groupName) == "" {
				continue
			}
			emptyProvider, emptyInstance := "", ""
			result = append(result, ModelItem{
				ModelProvider: &emptyProvider,
				ModelInstance: &emptyInstance,
				ModelName:     &groupName,
				ModelID:       modelRef,
				ModelType:     model.modelType,
				Enable:        true,
				Source:        sources[model.modelBit],
			})
			continue
		}
		info, err := factory.ResolveInfo(permission.WithTenantID(ctx, tenantID), modelType, modelRef)
		if err != nil || info == nil {
			continue
		}
		modelID := info.ID
		if modelID == "" {
			modelID = modelRef
		}
		result = append(result, ModelItem{
			ModelProvider: &info.ProviderName,
			ModelInstance: &info.InstanceName,
			ModelName:     &info.Name,
			ModelID:       modelID,
			ModelType:     model.modelType,
			Enable:        true,
			Source:        sources[model.modelBit],
		})
	}
	return result, nil
}

// Whose default a listed default model is.
const (
	DefaultModelSourcePersonal = "personal"
	DefaultModelSourceTeam     = "team"
)
