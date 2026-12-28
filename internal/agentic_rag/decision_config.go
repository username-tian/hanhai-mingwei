//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package agentic_rag

import (
	"context"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/permission"
)

// The judge used to be a process-wide singleton built from the environment.
// It is now resolved per run from what the operator configured in the UI:
//
//	chat.decision_id  ->  user_tenant.decision_id  ->  the env-configured backend
//
// The env backend stays as the last step so an existing deployment keeps its
// behaviour until it configures a model in the UI, and so a run that carries no
// tenant at all (tests, CLI) still has a judge.

// modelFactory is the one way from here to a saved decision model.
var modelFactory = client.NewFactory()

// decisionScope is the identity a judge decision is made for. It travels on the
// context for the same reason the intent does: the filter is called from deep
// inside the tool chain, and threading two more parameters through every
// signature would touch code that has nothing to do with the judge.
type decisionScope struct {
	tenantID string
	chatID   string
	userID   string
}

type decisionScopeContextKey struct{}

// withDecisionScope attaches the tenant/chat the run belongs to.
func withDecisionScope(ctx context.Context, tenantID, chatID string, userIDs ...string) context.Context {
	userID := ""
	if len(userIDs) > 0 {
		userID = strings.TrimSpace(userIDs[0])
	}
	return context.WithValue(ctx, decisionScopeContextKey{}, decisionScope{
		tenantID: strings.TrimSpace(tenantID),
		chatID:   strings.TrimSpace(chatID),
		userID:   userID,
	})
}

// decisionScopeFrom returns the run's scope, or the zero value when the caller
// published none.
func decisionScopeFrom(ctx context.Context) decisionScope {
	scope, _ := ctx.Value(decisionScopeContextKey{}).(decisionScope)
	return scope
}

// decisionConfigTTL bounds how long a resolved backend is reused.
//
// Short on purpose: an operator who just picked a decision model in the UI
// should not wait for a restart, but the filter runs once per result set, so an
// uncached resolution would ask the gateway what the model is for every
// judgement. Thirty seconds bounds the staleness to something a human does not
// notice while keeping that count negligible.
const decisionConfigTTL = 30 * time.Second

type decisionConfigEntry struct {
	backend   *decisionBackend
	expiresAt time.Time
}

var (
	decisionConfigMu    sync.Mutex
	decisionConfigCache = map[string]*decisionConfigEntry{}
)

// resolveDecisionBackend returns the judge for this run.
//
// A run that configures no decision model falls back to the env-configured
// backend, which is what every existing deployment uses. An unconfigured
// tenant is therefore not "a call that fails": it is exactly the run it was
// before the UI existed.
func resolveDecisionBackend(ctx context.Context) *decisionBackend {
	scope := decisionScopeFrom(ctx)

	modelID := decisionModelIDFor(ctx, scope)
	if modelID == "" {
		return decisionBackendFromEnv()
	}

	// The cache key carries the caller: a backend built for one caller is the
	// gateway's driver for that caller, and the gateway's ownership check only
	// runs on a miss. Keyed by model id alone, a second tenant that names the
	// same id within the TTL would receive the first tenant's backend without
	// the check ever running.
	cacheKey := scope.tenantID + "\x00" + scope.userID + "\x00" + modelID

	decisionConfigMu.Lock()
	entry := decisionConfigCache[cacheKey]
	decisionConfigMu.Unlock()
	if entry != nil && time.Now().Before(entry.expiresAt) {
		return entry.backend
	}

	backend := buildDecisionBackendFromModel(ctx, scope, modelID)
	if backend == nil {
		// An explicit selection must not send evidence to another provider.
		// Leave failures uncached so a repaired configuration takes effect.
		return nil
	}

	decisionConfigMu.Lock()
	decisionConfigCache[cacheKey] = &decisionConfigEntry{backend: backend, expiresAt: time.Now().Add(decisionConfigTTL)}
	decisionConfigMu.Unlock()
	return backend
}

// decisionModelIDFor resolves the configured model id: the chat's own override
// first, then the tenant default.
func decisionModelIDFor(ctx context.Context, scope decisionScope) string {
	if dao.DB == nil {
		// No database at all (CLI, unit tests): there is no configuration to
		// read, and dereferencing the nil handle would turn that into a panic
		// inside a tool call rather than into the env fallback.
		return ""
	}
	if scope.chatID != "" {
		var chat entity.Chat
		if err := dao.DB.Where("id = ?", scope.chatID).First(&chat).Error; err == nil {
			if id := resolvedDecisionID(chat.TenantDecisionID, chat.DecisionID); id != "" {
				return id
			}
		}
	}
	if scope.tenantID != "" {
		membershipDAO := dao.NewUserTenantDAO()
		var membership *entity.UserTenant
		var err error
		if scope.userID != "" {
			membership, err = membershipDAO.FilterByUserIDAndTenantID(ctx, dao.DB, scope.userID, scope.tenantID)
		} else {
			membership, err = membershipDAO.GetOwnerByTenantID(ctx, dao.DB, scope.tenantID)
		}
		if err == nil && membership != nil {
			if id := resolvedDecisionID(membership.TenantDecisionID, membership.DecisionID); id != "" {
				return id
			}
		}
	}
	return ""
}

// resolvedDecisionID prefers the resolved tenant_model row id over the value the
// operator typed.
//
// DecisionID holds whatever the caller sent — typically the composite
// "name@provider@type" string — while TenantDecisionID holds the row id that
// string resolved to at save time, which is what the model lookup keys on. Older
// rows stored the row id in DecisionID, so that stays the fallback rather than
// being ignored.
func resolvedDecisionID(rowID, requested *string) string {
	if rowID != nil {
		if id := strings.TrimSpace(*rowID); id != "" {
			return id
		}
	}
	if requested != nil {
		return strings.TrimSpace(*requested)
	}
	return ""
}

// buildDecisionBackendFromModel asks the model gateway for the decision model a
// configured reference names, as the run's own caller: whether the model exists,
// is a decision model and is the caller's to use is settled there, on every
// call the judge makes. Returns nil when the gateway refuses the model, which
// means "this configuration is not usable", not "the judge is down".
func buildDecisionBackendFromModel(ctx context.Context, scope decisionScope, modelID string) *decisionBackend {
	// The run's scope is the caller the model is asked for. A run that names
	// no user is the service acting for the run's team.
	ctx = permission.WithIdentity(ctx, scope.userID, scope.tenantID)
	driver, err := modelFactory.Driver(ctx, entity.ModelTypeDecision, modelID)
	if err != nil {
		common.WarnCtx(ctx, "agentic_rag: configured decision model cannot be used",
			zap.String("model_id", modelID),
			zap.String("chat_id", scope.chatID),
			zap.String("tenant_id", scope.tenantID),
			zap.Error(err))
		return nil
	}
	info := driver.Resolution().Info
	common.InfoCtx(ctx, "agentic_rag: decision model resolved from configuration",
		zap.String("model_id", modelID),
		zap.String("model_name", info.Name),
		zap.String("provider", info.ProviderName),
		zap.String("instance", info.InstanceName),
		zap.String("chat_id", scope.chatID),
		zap.String("tenant_id", scope.tenantID))
	return newConfiguredDecisionBackend(driver)
}
