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

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
)

// The DAOs are stateless; one instance serves every resolution.
var (
	userTenantDAO    = dao.NewUserTenantDAO()
	modelProviderDAO = dao.NewTenantModelProviderDAO()
	modelInstanceDAO = dao.NewTenantModelInstanceDAO()
	modelDAO         = dao.NewTenantModelDAO()
	allowedUserDAO   = dao.NewModelAllowedUserDAO()
)

// identity is a reference once its saved rows are loaded and before any rule
// has been applied to it.
type identity struct {
	modelName      string
	modelEntity    *entity.TenantModel
	providerEntity *entity.TenantModelProvider
	instanceEntity *entity.TenantModelInstance
	modelType      entity.ModelType
	groupID        string
}

// resolver resolves references for one caller. ctx carries the caller's
// identity, which the permission checker reads.
type resolver struct {
	ctx    context.Context
	db     *gorm.DB
	caller Caller
}

func newResolver(ctx context.Context, db *gorm.DB, caller Caller) *resolver {
	caller.UserID = strings.TrimSpace(caller.UserID)
	caller.TenantID = strings.TrimSpace(caller.TenantID)
	return &resolver{
		ctx:    permission.WithIdentity(ctx, caller.UserID, caller.TenantID),
		db:     db,
		caller: caller,
	}
}

// describe resolves a reference to a target that carries no driver. The
// identity is nil for the built-in embedding models, which come with theirs.
// readMetadata adds the edition's rule for reading a model's metadata, which a
// call does not go through, and spares the allow list, which only a call and
// team management have a use for.
func (r *resolver) describe(modelType entity.ModelType, ref string, readMetadata bool) (*Target, *identity, error) {
	if name, ok := BuiltinEmbeddingName(ref); ok && modelType == entity.ModelTypeEmbedding {
		target, err := builtinTargetOf(modelType, name)
		return target, nil, err
	}
	idn, err := r.resolveIdentity(modelType, ref)
	if err != nil {
		return nil, nil, err
	}
	if readMetadata {
		if err := authorizeModelMetadataReadEE(r.ctx, idn); err != nil {
			return nil, nil, err
		}
	}
	target, err := r.targetFromIdentity(modelType, idn, !readMetadata)
	if err != nil {
		return nil, nil, err
	}
	return target, idn, nil
}

// attachDriver completes a target with the provider's driver and the
// endpoint and credentials of the provider instance.
func (r *resolver) attachDriver(target *Target, idn *identity) (*Target, error) {
	provider, instance := idn.providerEntity, idn.instanceEntity
	extra, err := decodeModelInstanceExtra(instance.Extra)
	if err != nil {
		return nil, fmt.Errorf("%w: decode model instance configuration: %v", ErrConfigUnavailable, err)
	}
	return completeTarget(target, provider.ProviderName, instance.APIKey, extra.Region, extra.BaseURL)
}

// completeTarget finishes a target with the driver of the provider
// providerName and the endpoint and credential a call to the instance is made
// with. An endpoint saved on the instance replaces the driver's own.
func completeTarget(target *Target, providerName, apiKey, region, baseURL string) (*Target, error) {
	providerInfo := dao.GetModelProviderManager().FindProvider(modelModule.CatalogProviderName(providerName))
	if providerInfo == nil {
		return nil, fmt.Errorf("%w: provider %q driver not found", ErrConfigUnavailable, providerName)
	}
	driver, err := NewDriverForBaseURL(providerInfo.ModelDriver, providerName, region, baseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: create model driver: %v", ErrConfigUnavailable, err)
	}
	target.Driver = driver
	target.APIConfig = &modelModule.APIConfig{ApiKey: &apiKey, Region: &region, BaseURL: &baseURL}
	target.Options = withBasePath(target.Options, driver, target.APIConfig, providerInfo.URL)
	return target, nil
}

// resolveIdentity resolves saved ids, provider references and composite names
// before applying the same ownership, relationship, status and resource
// permission checks.
func (r *resolver) resolveIdentity(requestedType entity.ModelType, modelRef string) (*identity, error) {
	var model *entity.TenantModel
	var err error
	idn := &identity{}
	if provider, ok := ParseProviderRef(modelRef); ok {
		// A provider: reference is the first of the team's active models of
		// the requested type under the provider, and is a saved row from here
		// on: checked, allowed and counted as any other.
		if model, err = r.providerModel(requestedType, provider); err != nil {
			return nil, err
		}
	} else if groupID, ok := common.ParseGroupModelRef(modelRef); ok {
		// A gp-<group_id> reference resolves through the group's failover
		// picker instead of a single saved row. The group is carried into the
		// resolved target so usage records can tell group-mediated calls from
		// direct model calls.
		idn.groupID = groupID
		model, err = pickGroupModel(r.ctx, r.db, r.caller.TenantID, groupID, requestedType)
		if err != nil {
			return nil, err
		}
		if model == nil {
			return nil, fmt.Errorf("%w: model group %q has no available model", ErrConfigUnavailable, modelRef)
		}
	} else {
		model, err = modelDAO.GetByID(r.ctx, r.db, modelRef)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	idn.modelEntity = model
	return r.resolveRecords(requestedType, modelRef, idn)
}

// resolveRecords loads the remaining configuration and applies the same
// provider, instance and model checks to all resolved references.
func (r *resolver) resolveRecords(requestedType entity.ModelType, modelRef string, idn *identity) (*identity, error) {
	ctx, db := r.ctx, r.db
	tenantID, userID := r.caller.TenantID, r.caller.UserID
	owner, err := tenantOwner(ctx, db, tenantID)
	if err != nil {
		return nil, err
	}
	var candidates []*entity.TenantModel
	model := idn.modelEntity
	if model != nil {
		idn.modelName = model.ModelName
		idn.modelType = entity.ModelType(model.ModelType)
		if idn.providerEntity == nil {
			idn.providerEntity, err = modelProviderDAO.GetByID(ctx, db, model.ProviderID)
			if err != nil {
				return nil, fmt.Errorf("%w: provider id=%s lookup failed: %w", ErrConfigUnavailable, model.ProviderID, err)
			}
		}
		idn.instanceEntity, err = modelInstanceDAO.GetByID(ctx, db, model.InstanceID)
		if err != nil {
			return nil, fmt.Errorf("%w: instance id=%s lookup failed: %w", ErrConfigUnavailable, model.InstanceID, err)
		}
	} else {
		name, instanceName, providerName, parseErr := common.ParseCompositeModelName(modelRef)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: model %q has no saved model row or valid composite name: %v", ErrConfigUnavailable, modelRef, parseErr)
		}
		idn.modelName = name
		idn.providerEntity, err = modelProviderDAO.GetByTenantIDAndUserIDAndProviderName(ctx, db, tenantID, owner.UserID, providerName)
		if err != nil {
			return nil, fmt.Errorf("%w: provider %q lookup failed: %w", ErrConfigUnavailable, providerName, err)
		}
		idn.instanceEntity, err = modelInstanceDAO.GetByProviderIDAndInstanceName(ctx, db, idn.providerEntity.ID, instanceName)
		if err != nil {
			return nil, fmt.Errorf("%w: instance %q lookup failed: %w", ErrConfigUnavailable, instanceName, err)
		}
		candidates, err = modelDAO.GetModelsByProviderIDAndInstanceIDAndModelName(ctx, db, idn.providerEntity.ID, idn.instanceEntity.ID, name)
		if err != nil {
			return nil, fmt.Errorf("model %q lookup failed: %w", modelRef, err)
		}
		for _, candidate := range candidates {
			if !strings.EqualFold(candidate.Status, "active") {
				continue
			}
			idn.modelType |= entity.ModelType(candidate.ModelType)
			if idn.modelEntity == nil && (requestedType == 0 || entity.ModelType(candidate.ModelType).Has(requestedType)) {
				idn.modelEntity = candidate
			}
		}
		if len(candidates) == 0 {
			catalog, catalogErr := dao.GetModelProviderManager().GetModelByName(modelModule.CatalogProviderName(providerName), name)
			if catalogErr == nil && catalog != nil {
				idn.modelType = entity.ModelTypeFromStrings(catalog.ModelTypes)
			}
		}
		if requestedType != 0 && idn.modelType != 0 && !idn.modelType.Has(requestedType) {
			return nil, fmt.Errorf("%w: model %q cannot be used as %s model", ErrConfigUnavailable, modelRef, requestedType.String())
		}
		if idn.modelEntity == nil && (len(candidates) > 0 || idn.modelType == 0) {
			return nil, fmt.Errorf("%w: model %q is disabled or unavailable", ErrConfigUnavailable, modelRef)
		}
	}
	provider, instance := idn.providerEntity, idn.instanceEntity
	if provider.TenantID != tenantID && !allowSystemModelProviderForRoleDefault(ctx, provider, owner.UserID, tenantID) {
		return nil, fmt.Errorf("%w: tenant %s can use only its owner's model configuration", ErrConfigUnavailable, tenantID)
	}
	if instance.ProviderID != provider.ID {
		return nil, fmt.Errorf("%w: instance id=%s does not belong to provider id=%s", ErrConfigUnavailable, instance.ID, provider.ID)
	}
	if !strings.EqualFold(instance.Status, "active") {
		return nil, fmt.Errorf("%w: model instance %q is disabled", ErrConfigUnavailable, instance.InstanceName)
	}
	if idn.modelEntity != nil && !strings.EqualFold(idn.modelEntity.Status, "active") {
		return nil, fmt.Errorf("%w: tenant model %q is disabled", ErrConfigUnavailable, modelRef)
	}
	checkedModels := candidates
	if requestedType != 0 || model != nil {
		checkedModels = nil
		if idn.modelEntity != nil {
			checkedModels = []*entity.TenantModel{idn.modelEntity}
		}
	}
	nonOwnerPermissionsChecked := false
	if provider.UserID != owner.UserID {
		permissionCtx := ctx
		if userID == "" && provider.TenantID == "" && provider.UserID == "" {
			permissionCtx = permission.WithIdentity(ctx, owner.UserID, tenantID)
		}
		if err := authorizeNonOwnerModelConfiguration(permissionCtx, provider, instance, checkedModels); err != nil {
			return nil, fmt.Errorf("%w: user %s cannot use model configuration owned by %s: %w", ErrConfigUnavailable, userID, provider.UserID, err)
		}
		nonOwnerPermissionsChecked = true
	}
	if userID != "" && !nonOwnerPermissionsChecked {
		checker := permission.NewDatabaseChecker(db)
		resourceRefs := []permission.ResourceRef{
			{Kind: permission.ResourceKindModelProvider, ID: provider.ID},
			{Kind: permission.ResourceKindModelInstance, ID: instance.ID},
		}
		for _, candidate := range checkedModels {
			if strings.EqualFold(candidate.Status, "active") {
				resourceRefs = append(resourceRefs, permission.ResourceRef{Kind: permission.ResourceKindModel, ID: candidate.ID})
			}
		}
		checkResource := func(ref permission.ResourceRef) error {
			operation := permission.OperationUse
			if ref.Kind == permission.ResourceKindModelProvider {
				operation = permission.OperationRead
			}
			if err := checker.CheckResource(ctx, ref, operation); err != nil {
				switch ref.Kind {
				case permission.ResourceKindModelProvider:
					return fmt.Errorf("%w: user %s cannot read model provider %q: %w", ErrConfigUnavailable, userID, provider.ProviderName, err)
				case permission.ResourceKindModelInstance:
					return fmt.Errorf("%w: user %s cannot use model instance %q: %w", ErrConfigUnavailable, userID, instance.InstanceName, err)
				default:
					return fmt.Errorf("%w: user %s cannot use model %q: %w", ErrConfigUnavailable, userID, modelRef, err)
				}
			}
			return nil
		}
		accesses, accessErr := checker.ResolveAccesses(ctx, resourceRefs)
		for _, ref := range resourceRefs {
			operation := permission.OperationUse
			if ref.Kind == permission.ResourceKindModelProvider {
				operation = permission.OperationRead
			}
			if accessErr == nil {
				if access, ok := accesses[ref]; ok && access.Allows(operation) {
					continue
				}
			}
			if err := checkResource(ref); err != nil {
				return nil, err
			}
		}
	}
	if requestedType != 0 && !idn.modelType.Has(requestedType) {
		return nil, fmt.Errorf("%w: model %q cannot be used as %s model", ErrConfigUnavailable, modelRef, requestedType.String())
	}
	return idn, nil
}

// targetFromIdentity applies the team's settings to the catalog entry and
// reads the capability tags and, for a call, the allow list. No credential is
// read.
//
// withAllowList is false for a reader of the model's metadata, which has no
// use for the list.
func (r *resolver) targetFromIdentity(modelType entity.ModelType, idn *identity, withAllowList bool) (*Target, error) {
	modelEntity, providerEntity, instanceEntity := idn.modelEntity, idn.providerEntity, idn.instanceEntity
	catalogName := modelModule.CatalogProviderName(providerEntity.ProviderName)
	catalog, _ := dao.GetModelProviderManager().GetModelByName(catalogName, idn.modelName)
	catalog, err := modelInfoWithTenantExtra(catalog, modelEntity)
	if err != nil {
		return nil, fmt.Errorf("%w: read model metadata: %v", ErrConfigUnavailable, err)
	}

	if modelEntity != nil && idn.modelType != 0 {
		documentParseSupported := catalog.ModelTypeMap["doc_parse"]
		setModelInfoTypes(catalog, idn.modelType)
		if documentParseSupported {
			catalog.ModelTypeMap["doc_parse"] = true
		}
	}

	modelID, modelExtra := "", ""
	if modelEntity != nil {
		modelID, modelExtra = modelEntity.ID, modelEntity.Extra
	}
	target := &Target{
		ModelID:      modelID,
		ModelName:    idn.modelName,
		ModelType:    modelType,
		ProviderName: providerEntity.ProviderName,
		InstanceID:   instanceEntity.ID,
		InstanceName: instanceEntity.InstanceName,
		GroupID:      idn.groupID,
		TenantID:     providerEntity.TenantID,
		Catalog:      catalog,
		Capabilities: capabilitiesOf(modelExtra, catalog, instanceEntity.APIKey),
		Options:      readableOptions(modelEntity, instanceEntity),
	}
	if withAllowList && target.ModelID != "" {
		// The list decides who may call the model, so one that cannot be read
		// is not read as empty.
		lists, err := allowedUserDAO.UserIDsByModelIDs(r.ctx, r.db, []string{target.ModelID})
		if err != nil {
			return nil, fmt.Errorf("%w: read the allow list of model %s: %w", ErrConfigUnavailable, target.ModelID, err)
		}
		target.AllowUsers = lists[target.ModelID]
	}
	return target, nil
}

// builtinTargetOf is the built-in embedding model name, with its driver. The
// deployment's own TEI model is served where the deployment runs it.
func builtinTargetOf(modelType entity.ModelType, modelName string) (*Target, error) {
	driver := modelModule.GetBuiltinEmbeddingModel(modelName)
	if driver == nil {
		return nil, fmt.Errorf("%w: builtin embedding model %q not found", ErrConfigUnavailable, modelName)
	}
	catalog, _ := dao.GetModelProviderManager().GetModelByName("Builtin", modelName)
	config := &modelModule.APIConfig{}
	if strings.Contains(common.GetEnv(common.EnvComposeProfiles), "tei-") && modelName == common.GetEnv(common.EnvTEIModel) {
		baseURL := common.GetEnv(common.EnvTEIBaseURL)
		config.BaseURL = &baseURL
	}
	return builtinTarget(modelType, modelName, driver, config, catalog)
}

func builtinTarget(modelType entity.ModelType, modelName string, driver modelModule.ModelDriver, apiConfig *modelModule.APIConfig, catalog *modelModule.Model) (*Target, error) {
	var apiKey string
	if apiConfig != nil && apiConfig.ApiKey != nil {
		apiKey = *apiConfig.ApiKey
	}
	// A built-in model has no row of its own and so no allow list: it is
	// everyone's.
	return &Target{
		ModelName:    modelName,
		ModelType:    modelType,
		ProviderName: "Builtin",
		Driver:       driver,
		APIConfig:    apiConfig,
		Catalog:      catalog,
		Capabilities: capabilitiesOf("", catalog, apiKey),
	}, nil
}

// modelInstanceExtra contains the instance fields consumed during model
// resolution. Other provider-specific fields remain valid and are ignored.
type modelInstanceExtra struct {
	Region  string `json:"region"`
	BaseURL string `json:"base_url"`
}

// decodeModelInstanceExtra reads only the endpoint fields used for model
// resolution, allowing existing rows to retain provider-specific JSON values.
func decodeModelInstanceExtra(raw string) (modelInstanceExtra, error) {
	if strings.TrimSpace(raw) == "" {
		return modelInstanceExtra{}, nil
	}

	var extra modelInstanceExtra
	if err := json.Unmarshal([]byte(raw), &extra); err != nil {
		return modelInstanceExtra{}, err
	}
	return extra, nil
}

// splitRightAnchoredModelName is a bare-name-tolerant variant of
// common.ParseCompositeModelName used by the Builtin / TEI short-circuit branches in
// model resolution.
//
// Those branches must accept a bare model name (no provider suffix) where
// common.ParseCompositeModelName would return an error, while still preserving any '@'
// characters embedded in the modelName portion of a multi-segment key.
// Returns the modelName, instanceName ("default" for the 2-segment form),
// and providerName ("" for the 1-segment form).
func splitRightAnchoredModelName(compositeName string) (modelName, instanceName, providerName string) {
	parts := strings.Split(compositeName, "@")
	switch len(parts) {
	case 3:
		return parts[0], parts[1], parts[2]
	case 2:
		// The 2-segment form "model@X" is ambiguous: X could be a provider
		// suffix (only "Builtin" is recognised by the TEI / Builtin
		// short-circuits that consume this helper) or part of the model
		// name itself (e.g. a quantization tag like "q8_0" in
		// "text-embedding-nomic-embed-text-v1.5@q8_0"). Treat the last
		// token as a provider only when it actually is one; otherwise
		// the whole string is the bare model name and the caller falls
		// through to its non-short-circuit path. The TEI short-circuit's
		// `modelName == teiModel` exact-match fast path already covers
		// the bare-default case where the embedded '@' happens to match
		// the TEI model identifier verbatim.
		if parts[1] == "Builtin" {
			return parts[0], "default", parts[1]
		}
		return compositeName, "", ""
	case 1:
		return parts[0], "", ""
	}
	n := len(parts)
	return strings.Join(parts[:n-2], "@"), parts[n-2], parts[n-1]
}

// BuiltinEmbeddingName reports whether a reference names a built-in embedding
// model and returns that model's name. The server's own TEI model, when the
// deployment runs one, counts as built in under its bare name too.
func BuiltinEmbeddingName(modelRef string) (string, bool) {
	if strings.Contains(common.GetEnv(common.EnvComposeProfiles), "tei-") {
		name := common.GetEnv(common.EnvTEIModel)
		pure, _, provider := splitRightAnchoredModelName(modelRef)
		if name != "" && pure == name && (provider == "Builtin" || provider == "") {
			return name, true
		}
	}
	name, _, provider, err := common.ParseCompositeModelName(modelRef)
	return name, err == nil && strings.EqualFold(provider, "Builtin")
}

// ModelTypesOf lists every model type a bitmask contains, in a fixed order.
// It is how the types of a reference are read back on both ends of the wire.
func ModelTypesOf(modelType entity.ModelType) []entity.ModelType {
	modelTypes := make([]entity.ModelType, 0, 8)
	for _, candidate := range []entity.ModelType{
		entity.ModelTypeChat,
		entity.ModelTypeEmbedding,
		entity.ModelTypeSpeech2Text,
		entity.ModelTypeImage2Text,
		entity.ModelTypeRerank,
		entity.ModelTypeTTS,
		entity.ModelTypeOCR,
		entity.ModelTypeDecision,
		entity.ModelTypeScoring,
	} {
		if modelType.Has(candidate) {
			modelTypes = append(modelTypes, candidate)
		}
	}
	return modelTypes
}
