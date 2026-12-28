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
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/publicteam"
)

// DefaultModelTypeNames lists the default-model slots of a team membership,
// in the order the settings are written.
var DefaultModelTypeNames = [...]string{"chat", "embedding", "rerank", "asr", "vision", "tts", "ocr", "decision", "scoring"}

// DefaultModelFields maps the name of a default-model slot to the two columns
// that store it and to the model type it selects. legacyField holds the
// composite "model@instance@provider" name; idField holds the tenant_model id
// and wins when both are set.
func DefaultModelFields(modelType string) (string, string, entity.ModelType, error) {
	switch modelType {
	case "chat":
		return "llm_id", "tenant_llm_id", entity.ModelTypeChat, nil
	case "embedding":
		return "embd_id", "tenant_embd_id", entity.ModelTypeEmbedding, nil
	case "rerank":
		return "rerank_id", "tenant_rerank_id", entity.ModelTypeRerank, nil
	case "asr", "speech2text":
		return "asr_id", "tenant_asr_id", entity.ModelTypeSpeech2Text, nil
	case "vlm", "vision", "image2text":
		return "img2txt_id", "tenant_img2txt_id", entity.ModelTypeImage2Text, nil
	case "tts":
		return "tts_id", "tenant_tts_id", entity.ModelTypeTTS, nil
	case "ocr":
		return "ocr_id", "tenant_ocr_id", entity.ModelTypeOCR, nil
	case "decision":
		return "decision_id", "tenant_decision_id", entity.ModelTypeDecision, nil
	case "scoring":
		return "scoring_id", "tenant_scoring_id", entity.ModelTypeScoring, nil
	default:
		return "", "", 0, fmt.Errorf("model type %s is invalid", modelType)
	}
}

// SlotRefs returns the two references a membership stores for one
// default-model slot: the legacy composite name and the tenant_model id.
func SlotRefs(membership *entity.UserTenant, modelType entity.ModelType) (name, id string) {
	if membership == nil {
		return "", ""
	}
	switch modelType {
	case entity.ModelTypeChat:
		return membership.LLMID, stored(membership.TenantLLMID)
	case entity.ModelTypeEmbedding:
		return membership.EmbdID, stored(membership.TenantEmbdID)
	case entity.ModelTypeRerank:
		return membership.RerankID, stored(membership.TenantRerankID)
	case entity.ModelTypeSpeech2Text:
		return membership.ASRID, stored(membership.TenantASRID)
	case entity.ModelTypeImage2Text:
		return membership.Img2TxtID, stored(membership.TenantImg2TxtID)
	case entity.ModelTypeTTS:
		return stored(membership.TTSID), stored(membership.TenantTTSID)
	case entity.ModelTypeOCR:
		return stored(membership.OCRID), stored(membership.TenantOCRID)
	case entity.ModelTypeDecision:
		return stored(membership.DecisionID), stored(membership.TenantDecisionID)
	case entity.ModelTypeScoring:
		return stored(membership.ScoringID), stored(membership.TenantScoringID)
	default:
		return "", ""
	}
}

// MemberReferences returns the default models a member chose themselves: one
// reference per slot that is set, the saved id where there is one and the
// composite name otherwise.
func MemberReferences(membership *entity.UserTenant) map[entity.ModelType]string {
	refs := make(map[entity.ModelType]string, len(DefaultModelTypeNames))
	for _, modelTypeName := range DefaultModelTypeNames {
		_, _, modelType, err := DefaultModelFields(modelTypeName)
		if err != nil {
			continue
		}
		modelName, modelID := SlotRefs(membership, modelType)
		ref := strings.TrimSpace(modelID)
		if ref == "" {
			ref = strings.TrimSpace(modelName)
		}
		if ref != "" {
			refs[modelType] = ref
		}
	}
	return refs
}

// EffectiveReferences completes MemberReferences with the defaults of the
// member's team role, which fill every slot the member left unset.
func EffectiveReferences(ctx context.Context, membership *entity.UserTenant) (map[entity.ModelType]string, error) {
	refs := MemberReferences(membership)
	if err := applyRoleDefaultModelReferences(ctx, membership, refs); err != nil {
		return nil, err
	}
	return refs, nil
}

// DefaultReference returns the reference in the caller's slot for a model
// type, before anything is picked from it: a streaming call site keeps a group
// reference intact so a stream can still fail over across the group. The
// error wraps ErrNoDefaultModel when no default is configured.
func DefaultReference(ctx context.Context, db *gorm.DB, caller Caller, modelType entity.ModelType) (string, error) {
	ref, _, err := defaultOf(ctx, db, caller, modelType)
	return ref, err
}

// ChatDefaultScope describes the same fallback path as DefaultReference.
// It returns no model configuration or credentials.
func ChatDefaultScope(ctx context.Context, db *gorm.DB, caller Caller) (string, error) {
	_, provider, err := defaultOf(ctx, db, caller, entity.ModelTypeChat)
	if err != nil {
		return "", err
	}
	if provider.TenantID == publicteam.TeamID {
		return "public", nil
	}
	if provider.TenantID == caller.UserID {
		return "personal", nil
	}
	return "team", nil
}

// defaultOf is DefaultReference with the caller whose default it is: the
// caller themself, or the public team for a caller whose own team sets no
// default of the type. Every user is a member of the public team, so what its
// administrator configured there is used without anyone configuring a thing.
func defaultOf(ctx context.Context, db *gorm.DB, caller Caller, modelType entity.ModelType) (string, Caller, error) {
	if modelType == 0 {
		return "", Caller{}, fmt.Errorf("%w: model type is required", ErrConfigUnavailable)
	}
	if db == nil {
		return "", Caller{}, storeUnavailable()
	}
	caller.UserID, caller.TenantID = strings.TrimSpace(caller.UserID), strings.TrimSpace(caller.TenantID)
	membership, err := callerMembership(ctx, db, caller)
	if err != nil {
		return "", Caller{}, fmt.Errorf("failed to get user tenant model settings: %s type %s: %w", caller.TenantID, modelType, err)
	}
	refs, err := EffectiveReferences(ctx, membership)
	if err != nil {
		return "", Caller{}, err
	}
	if ref := strings.TrimSpace(refs[modelType]); ref != "" {
		return ref, caller, nil
	}
	// Inherit the same team chat slot advertised to joined members by
	// ListDefaultModels. Resolution still checks the caller's resource access.
	if modelType == entity.ModelTypeChat && membership.UserID != "" && caller.UserID != "" {
		owner, err := tenantOwner(ctx, db, caller.TenantID)
		if err != nil {
			return "", Caller{}, err
		}
		if ref := MemberReferences(owner)[modelType]; ref != "" {
			return ref, caller, nil
		}
	}
	// The public team's default stands in for a caller whose team sets none,
	// for every model type: the administrator configures a model once and
	// nobody else has to. The caller is then served as a member of that team.
	if public, refs, ok := publicDefaults(ctx, db, caller); ok {
		if ref := strings.TrimSpace(refs[modelType]); ref != "" {
			return ref, public, nil
		}
	}
	return "", Caller{}, fmt.Errorf("no default %s model is set: %w", modelType, ErrNoDefaultModel)
}

// publicDefaults is the caller as a member of the public team, with every
// default that team holds: what the caller set there, and for a slot left
// unset, what its owner did. The last return is false when the caller is not
// served by the public team.
func publicDefaults(ctx context.Context, db *gorm.DB, caller Caller) (Caller, map[entity.ModelType]string, bool) {
	public, ok := publicCaller(ctx, db, caller)
	if !ok {
		return Caller{}, nil, false
	}
	membership, err := callerMembership(ctx, db, public)
	if err != nil {
		return Caller{}, nil, false
	}
	refs := MemberReferences(membership)
	owner, err := tenantOwner(ctx, db, public.TenantID)
	if err != nil {
		return Caller{}, nil, false
	}
	for modelType, ref := range MemberReferences(owner) {
		if strings.TrimSpace(refs[modelType]) == "" {
			refs[modelType] = ref
		}
	}
	return public, refs, true
}

// PublicDefaults is what the public team holds as defaults, for every model
// type its owner configured. The boolean is false when the caller is not
// served by the public team.
func PublicDefaults(ctx context.Context, db *gorm.DB, caller Caller) (map[entity.ModelType]string, bool) {
	_, refs, ok := publicDefaults(ctx, db, caller)
	return refs, ok
}

// publicCaller is the caller as a member of the public team, which every user
// belongs to. It is false when the caller already acts in it, or when the user
// behind the caller is not its member: where there is no public team nobody
// is. A caller without a user stands for a team; its owner is the user behind it.
func publicCaller(ctx context.Context, db *gorm.DB, caller Caller) (Caller, bool) {
	if strings.TrimSpace(caller.TenantID) == publicteam.TeamID {
		return Caller{}, false
	}
	userID := strings.TrimSpace(caller.UserID)
	if userID == "" {
		owner, err := tenantOwner(ctx, db, caller.TenantID)
		if err != nil {
			return Caller{}, false
		}
		userID = owner.UserID
	}
	joined, err := publicteam.Joined(ctx, db, userID, publicteam.TeamID)
	if err != nil || !joined {
		return Caller{}, false
	}
	return Caller{UserID: userID, TenantID: publicteam.TeamID}, true
}

// callerMembership loads the membership whose model slots serve the caller.
// Team configuration is what a caller without a user reads, so it gets the
// team owner's.
func callerMembership(ctx context.Context, db *gorm.DB, caller Caller) (*entity.UserTenant, error) {
	if caller.UserID == "" {
		return tenantOwner(ctx, db, caller.TenantID)
	}
	membership, err := userTenantDAO.FilterByUserIDAndTenantID(ctx, db, caller.UserID, caller.TenantID)
	if errors.Is(err, gorm.ErrRecordNotFound) && caller.UserID == caller.TenantID {
		return tenantOwner(ctx, db, caller.TenantID)
	}
	return membership, err
}

// tenantOwner returns the joined owner membership of a team. The DAO falls
// back to the personal team row identified by user_id == tenant_id.
func tenantOwner(ctx context.Context, db *gorm.DB, tenantID string) (*entity.UserTenant, error) {
	membership, err := userTenantDAO.GetOwnerByTenantID(ctx, db, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get tenant owner: %s: %w", tenantID, err)
	}
	return membership, nil
}

func stored(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
