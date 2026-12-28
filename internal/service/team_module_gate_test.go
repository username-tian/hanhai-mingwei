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

package service

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// TestModuleGateFollowsTheTeamOfTheSession verifies that the role matrix is
// applied by the team a session names: the same user is closed out of a module
// in one team, keeps it in another, and always keeps it in their own space.
func TestModuleGateFollowsTheTeamOfTheSession(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.TenantModuleAccess{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}
	valid := string(entity.StatusValid)
	for _, membership := range []entity.UserTenant{
		{ID: "owner-in-a", UserID: "owner-a", TenantID: "team-a", Role: string(permission.RoleOwner), Status: &valid},
		{ID: "owner-in-b", UserID: "owner-b", TenantID: "team-b", Role: string(permission.RoleOwner), Status: &valid},
		{ID: "member-in-a", UserID: "member", TenantID: "team-a", Role: string(permission.RoleNormal), Status: &valid},
		{ID: "member-in-b", UserID: "member", TenantID: "team-b", Role: string(permission.RoleNormal), Status: &valid},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	service := NewModuleAccessService(db)
	// team-a closed the dataset module to ordinary members; team-b set no rules.
	if err := service.SetRules(permission.WithIdentity(t.Context(), "owner-a", "team-a"), "team-a", map[string][]string{"dataset": {"admin"}}); err != nil {
		t.Fatalf("set the rules of team-a: %v", err)
	}

	for _, tc := range []struct {
		name   string
		ctx    context.Context
		module string
		closed bool
	}{
		{"a member in team-a loses the dataset module", permission.WithIdentity(t.Context(), "member", "team-a"), "dataset", true},
		{"a member in team-a keeps an open module", permission.WithIdentity(t.Context(), "member", "team-a"), "chat", false},
		{"the same member keeps the dataset module in team-b", permission.WithIdentity(t.Context(), "member", "team-b"), "dataset", false},
		{"the same member keeps it in their own space", permission.WithIdentity(t.Context(), "member", ""), "dataset", false},
		{"the owner of team-a is never closed out", permission.WithIdentity(t.Context(), "owner-a", "team-a"), "dataset", false},
	} {
		err := service.Allowed(tc.ctx, tc.module)
		if tc.closed && !errors.Is(err, ErrModuleClosed) {
			t.Fatalf("%s: error = %v, want the module closed", tc.name, err)
		}
		if !tc.closed && err != nil {
			t.Fatalf("%s: error = %v, want allowed", tc.name, err)
		}
	}
}
