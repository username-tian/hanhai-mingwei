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

// Package modelconfig resolves a model reference to everything a call needs.
//
// A reference is a saved tenant model id, a composite "model@instance@provider"
// name, a model group reference, a built-in embedding model, or nothing at all
// for the caller's default model of a type. Resolution reads the team's model
// rows and the provider catalog, applies the ownership, status and permission
// rules, and returns a Target. This is the one place that reads model
// configuration; nothing here calls a model.
//
// The model gateway is who asks: a target carries a provider's driver and
// credential, and stays there. The main service is handed a target of its own
// only for a model that runs in its own process, by ResolveLocal.
package modelconfig

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
)

// ErrNoDefaultModel reports that no user, team role or system role model is
// configured for the requested capability.
var ErrNoDefaultModel = errors.New("no default model configured")

// ErrConfigUnavailable marks model configuration failures that cannot be
// repaired by retrying the same task: a missing or disabled row, a reference
// outside the caller's reach, a malformed capability tag.
var ErrConfigUnavailable = errors.New("model configuration unavailable")

// Caller is who the model is resolved for. TenantID empty means a system
// (no-team) caller.
//
// A caller without a user is a service acting for a resource's team. It is
// held to the team's rules and never to a user's.
type Caller struct {
	UserID   string
	TenantID string
}

// Target is everything needed to call a model. It carries credentials, so it
// stays with the gateway: the one a caller outside it is handed, by
// ResolveLocal, is a model that runs in the caller's own process and carries
// none.
type Target struct {
	ModelID      string
	ModelName    string
	InstanceID   string
	InstanceName string
	ProviderName string
	// GroupID is the model group a "gp-<id>" reference resolved through; it is
	// empty for a reference that names a single model.
	GroupID string
	// TenantID is the team that owns the configuration. It is empty for a model
	// served by a system-wide provider or built into the server.
	TenantID  string
	ModelType entity.ModelType
	Driver    modelModule.ModelDriver
	APIConfig *modelModule.APIConfig
	// Catalog is the provider catalog entry with the team's own settings
	// applied; it is nil when the catalog does not know the model.
	Catalog      *modelModule.Model
	Capabilities Capabilities
	// AllowUsers lists the users allowed to use the model, as read from
	// model_allowed_user. Empty means everyone.
	AllowUsers []string
	// Options are the settings saved with the model and with the instance
	// that are not secrets, for a caller that makes the provider's request
	// itself: which engine to ask for, how long to wait. Only what
	// readableOptions names is here, and nothing that opens anything is.
	Options map[string]string
}

// Info returns the model's metadata. It carries neither the driver and the
// credentials nor the allow list.
func (t *Target) Info() *modelModule.ModelInfo {
	if t == nil {
		return nil
	}
	modelTypes := []string{t.ModelType.String()}
	if t.Catalog != nil && len(t.Catalog.ModelTypes) > 0 {
		modelTypes = append([]string(nil), t.Catalog.ModelTypes...)
	}
	info := &modelModule.ModelInfo{
		ID:            t.ModelID,
		Name:          t.ModelName,
		ProviderName:  t.ProviderName,
		InstanceID:    t.InstanceID,
		InstanceName:  t.InstanceName,
		GroupID:       t.GroupID,
		ModelTypes:    modelTypes,
		ContextLength: t.Capabilities.ContextLength,
		MaxOutput:     maxOutputFromCatalog(t.Catalog),
		SupportsTools: t.Capabilities.Tools,
		Catalog:       t.Catalog,
	}
	if t.Catalog != nil {
		if t.Catalog.Class != nil {
			info.ModelClass = *t.Catalog.Class
		}
		if t.Catalog.Thinking != nil {
			thinking := *t.Catalog.Thinking
			info.Thinking = &thinking
		}
	}
	return info
}

// Resolve finds the model a reference names. ref may be a tenant_model id, a
// composite name, a group reference, or empty for the caller's configured
// default of that type.
func Resolve(ctx context.Context, db *gorm.DB, caller Caller, modelType entity.ModelType, ref string) (*Target, error) {
	r, ref, err := prepare(ctx, db, caller, modelType, ref)
	if err != nil {
		return nil, err
	}
	target, idn, err := describeServing(ctx, db, r, modelType, ref, false)
	if err != nil {
		return nil, err
	}
	if idn == nil {
		return target, nil
	}
	return r.attachDriver(target, idn)
}

// describeServing is a reference described for the caller and, where the
// caller's own team cannot serve it, for the caller as a member of the public
// team: a model of the public team is usable by its members wherever they
// work. The caller's own failure is what is reported when neither serves it.
func describeServing(ctx context.Context, db *gorm.DB, r *resolver, modelType entity.ModelType, ref string, readMetadata bool) (*Target, *identity, error) {
	target, idn, err := r.describe(modelType, ref, readMetadata)
	if err == nil {
		return target, idn, nil
	}
	public, ok := publicCaller(ctx, db, r.caller)
	if !ok {
		return nil, nil, err
	}
	if other, otherIDn, publicErr := newResolver(ctx, db, public).describe(modelType, ref, readMetadata); publicErr == nil {
		return other, otherIDn, nil
	}
	return nil, nil, err
}

// ResolveInfo resolves the metadata of the model a reference names, or of the
// caller's default when ref is empty. It applies every rule Resolve applies
// and the edition's rule for reading a model's metadata on top, but it neither
// builds the driver nor reads the endpoint configuration, so a broken instance
// does not hide what the model is.
func ResolveInfo(ctx context.Context, db *gorm.DB, caller Caller, modelType entity.ModelType, ref string) (*modelModule.ModelInfo, error) {
	r, ref, err := prepare(ctx, db, caller, modelType, ref)
	if err != nil {
		return nil, err
	}
	target, _, err := describeServing(ctx, db, r, modelType, ref, true)
	if err != nil {
		return nil, err
	}
	return target.Info(), nil
}

// ResolveTypes returns every model category a reference supports. A model may
// expose several, such as chat and vision.
func ResolveTypes(ctx context.Context, db *gorm.DB, caller Caller, ref string) ([]entity.ModelType, error) {
	r, err := newCheckedResolver(ctx, db, caller)
	if err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("%w: model ref is required", ErrConfigUnavailable)
	}
	if _, ok := BuiltinEmbeddingName(ref); ok {
		return []entity.ModelType{entity.ModelTypeEmbedding}, nil
	}
	if ref == DeepDocModelRef {
		return []entity.ModelType{entity.ModelTypeOCR}, nil
	}
	idn, ownErr := r.resolveIdentity(0, ref)
	if ownErr != nil {
		// A model of the public team is read as a member of it, as a call is.
		public, ok := publicCaller(ctx, db, r.caller)
		if !ok {
			return nil, ownErr
		}
		served := newResolver(ctx, db, public)
		publicIDn, publicErr := served.resolveIdentity(0, ref)
		if publicErr != nil {
			return nil, ownErr
		}
		if err := authorizeModelMetadataReadEE(served.ctx, publicIDn); err != nil {
			return nil, ownErr
		}
		return ModelTypesOf(publicIDn.modelType), nil
	}
	if err := authorizeModelMetadataReadEE(r.ctx, idn); err != nil {
		return nil, err
	}
	return ModelTypesOf(idn.modelType), nil
}

// ResolveForOwningTeam resolves a saved tenant model id as the team that owns
// its configuration, without a user. It serves a caller that was already
// authorized to a resource, such as a dataset published to other teams, and
// needs the model that resource was built with, whoever configured it.
func ResolveForOwningTeam(ctx context.Context, db *gorm.DB, modelID string, modelType entity.ModelType) (*Target, error) {
	if db == nil {
		return nil, storeUnavailable()
	}
	model, err := modelDAO.GetByID(ctx, db, modelID)
	if err != nil {
		return nil, fmt.Errorf("%w: model lookup failed: %w", ErrConfigUnavailable, err)
	}
	provider, err := modelProviderDAO.GetByID(ctx, db, model.ProviderID)
	if err != nil {
		return nil, fmt.Errorf("%w: provider lookup failed: %w", ErrConfigUnavailable, err)
	}
	r, err := newCheckedResolver(ctx, db, Caller{TenantID: provider.TenantID})
	if err != nil {
		return nil, err
	}
	idn, err := r.resolveRecords(modelType, modelID, &identity{modelEntity: model, providerEntity: provider})
	if err != nil {
		return nil, err
	}
	target, err := r.targetFromIdentity(modelType, idn, true)
	if err != nil {
		return nil, err
	}
	return r.attachDriver(target, idn)
}

// CheckCaller reports whether models may be resolved for a caller. The caller
// needs a team, and a user who is not in their own personal team has to be a
// member of it.
func CheckCaller(ctx context.Context, db *gorm.DB, caller Caller) error {
	tenantID, userID := strings.TrimSpace(caller.TenantID), strings.TrimSpace(caller.UserID)
	if tenantID == "" {
		return fmt.Errorf("%w: tenant id is required", ErrConfigUnavailable)
	}
	// A user's personal team uses the user ID as its team ID. The owner needs
	// no user_tenant membership row for that team.
	if userID == "" || userID == tenantID {
		return nil
	}
	if err := permission.NewDatabaseChecker(db).CheckTenant(permission.WithIdentity(ctx, userID, tenantID), tenantID, permission.TenantMember); err != nil {
		return fmt.Errorf("%w: user %s has no access to tenant %s: %w", ErrConfigUnavailable, userID, tenantID, err)
	}
	return nil
}

// prepare checks the caller and settles the reference: an empty one names the
// caller's default model of the type.
func prepare(ctx context.Context, db *gorm.DB, caller Caller, modelType entity.ModelType, ref string) (*resolver, string, error) {
	if err := CheckCaller(ctx, db, caller); err != nil {
		return nil, "", err
	}
	if db == nil {
		return nil, "", storeUnavailable()
	}
	if ref = strings.TrimSpace(ref); ref == "" {
		// The default may be the public team's; the model is then resolved
		// among that team's, as the caller is its member.
		settled, served, err := defaultOf(ctx, db, caller, modelType)
		if err != nil {
			return nil, "", err
		}
		return newResolver(ctx, db, served), settled, nil
	}
	return newResolver(ctx, db, caller), ref, nil
}

func newCheckedResolver(ctx context.Context, db *gorm.DB, caller Caller) (*resolver, error) {
	if err := CheckCaller(ctx, db, caller); err != nil {
		return nil, err
	}
	if db == nil {
		return nil, storeUnavailable()
	}
	return newResolver(ctx, db, caller), nil
}

func storeUnavailable() error {
	return fmt.Errorf("%w: the model store is not connected", ErrConfigUnavailable)
}
