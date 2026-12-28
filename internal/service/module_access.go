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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"

	"gorm.io/gorm"
)

// ModuleFeatures are the product modules a team can close to a role. Each one
// is the unit the menu shows and the API gate checks. The agent module is not
// among them: it is always open, because the built-in home assistant runs on
// an agent canvas and is where every signed-in user lands.
var ModuleFeatures = []string{"chat", "dataset", "search", "file", "memory", "model"}

// moduleRoles are the roles a rule can name. The owner is not among them: the
// owner holds every module, so a team can never lock itself out.
var moduleRoles = []permission.TenantRole{permission.RoleAdmin, permission.RoleNormal}

// Rule violations of the role matrix. The handler maps them to HTTP codes.
var (
	ErrModuleRuleInvalid = errors.New("module access rules name an unknown module or role")
	ErrModuleClosed      = errors.New("this module is not open to your role in this team")
)

// ModuleAccessService keeps the role matrix of each team and answers whether
// the caller may use a module.
type ModuleAccessService struct {
	db *gorm.DB
}

// NewModuleAccessService creates the service. A nil db selects the metadata
// database.
func NewModuleAccessService(db *gorm.DB) *ModuleAccessService {
	if db == nil {
		db = dao.DB
	}
	return &ModuleAccessService{db: db}
}

// Rules returns the effective role matrix of a team: every module mapped to
// the roles that may use it. A team without a record has every module open to
// every role.
func (s *ModuleAccessService) Rules(ctx context.Context, tenantID string) (map[string][]string, error) {
	rules := make(map[string][]string, len(ModuleFeatures))
	for _, feature := range ModuleFeatures {
		rules[feature] = []string{string(permission.RoleOwner), string(permission.RoleAdmin), string(permission.RoleNormal)}
	}
	stored, err := s.storedRules(ctx, tenantID)
	if err != nil || stored == nil {
		return rules, err
	}
	for feature, roles := range stored {
		if slices.Contains(ModuleFeatures, feature) {
			rules[feature] = append([]string{string(permission.RoleOwner)}, roles...)
		}
	}
	return rules, nil
}

// storedRules returns the matrix a team owner saved, or nil when none exists.
func (s *ModuleAccessService) storedRules(ctx context.Context, tenantID string) (map[string][]string, error) {
	if !s.db.Migrator().HasTable(&entity.TenantModuleAccess{}) {
		return nil, nil
	}
	var record entity.TenantModuleAccess
	err := s.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rules map[string][]string
	if strings.TrimSpace(record.Rules) == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(record.Rules), &rules); err != nil {
		return nil, fmt.Errorf("read the module access rules of team %s: %w", tenantID, err)
	}
	return rules, nil
}

// SetRules replaces the role matrix of a team. Only the team owner sets it.
// A rule lists the roles that may use a module; the owner is implicit.
func (s *ModuleAccessService) SetRules(ctx context.Context, tenantID string, rules map[string][]string) error {
	if len(rules) == 0 {
		return ErrModuleRuleInvalid
	}
	stored := make(map[string][]string, len(rules))
	for feature, roles := range rules {
		if !slices.Contains(ModuleFeatures, feature) {
			return fmt.Errorf("%w: module %q", ErrModuleRuleInvalid, feature)
		}
		cleaned := make([]string, 0, len(roles))
		for _, name := range roles {
			role := permission.TenantRole(strings.ToLower(strings.TrimSpace(name)))
			if role == permission.RoleOwner {
				continue
			}
			if !slices.Contains(moduleRoles, role) {
				return fmt.Errorf("%w: role %q", ErrModuleRuleInvalid, role)
			}
			if !slices.Contains(cleaned, string(role)) {
				cleaned = append(cleaned, string(role))
			}
		}
		stored[feature] = cleaned
	}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	if err := permission.NewDatabaseChecker(s.db).CheckTenant(ctx, tenantID, permission.TenantOwner); err != nil {
		return err
	}
	before, err := s.storedRules(ctx, tenantID)
	if err != nil {
		return err
	}
	recordModuleChange(ctx, tenantID, before, stored)
	record := entity.TenantModuleAccess{TenantID: tenantID, Rules: string(encoded)}
	return s.db.WithContext(ctx).Save(&record).Error
}

// recordModuleChange writes the role matrix change as an audit event, with
// the matrix before and after.
func recordModuleChange(ctx context.Context, tenantID string, before, after map[string][]string) {
	audit.Record(audit.Event{
		Category:     audit.CategoryAuthorization,
		Operation:    "module_access.set",
		UserID:       permission.UserIDFromContext(ctx),
		TenantID:     tenantID,
		ResourceKind: "tenant",
		ResourceID:   tenantID,
		Detail:       audit.DetailOf(map[string]any{"before": before, "after": after}),
	})
}

// Allowed reports whether the caller may use a module. A request that carries
// no team identity (a shared assistant reached by an end user, an SDK token)
// is not a team member and is judged by the route's own access rules.
func (s *ModuleAccessService) Allowed(ctx context.Context, feature string) error {
	if !slices.Contains(ModuleFeatures, feature) {
		return fmt.Errorf("%w: module %q", ErrModuleRuleInvalid, feature)
	}
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	tenantID := strings.TrimSpace(permission.TenantIDFromContext(ctx))
	if userID == "" || tenantID == "" {
		return nil
	}
	// A user's personal team is their own: they are its owner.
	if userID == tenantID {
		return nil
	}
	var membership entity.UserTenant
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND tenant_id = ? AND status = ?", userID, tenantID, string(entity.StatusValid)).
		Take(&membership).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	role := permission.TenantRole(membership.Role)
	switch role {
	case permission.RoleOwner:
		return nil
	case permission.RoleAdmin:
	default:
		// Any other membership, including a feature role, is an ordinary member.
		role = permission.RoleNormal
	}
	rules, err := s.storedRules(ctx, tenantID)
	if err != nil {
		return err
	}
	allowed, governed := rules[feature]
	if !governed || slices.Contains(allowed, string(role)) {
		return nil
	}
	return ErrModuleClosed
}
