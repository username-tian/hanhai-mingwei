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
	"errors"
	"net/url"
	"reflect"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// TestModuleAccessGateIsTheMenu verifies the role matrix: every module is
// open until the team owner closes it to a role, the owner is never closed
// out, only the owner changes the matrix, and a request without a team
// identity passes to the route's own access rules.
func TestModuleAccessGateIsTheMenu(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.TenantModuleAccess{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}
	valid := string(entity.StatusValid)
	for _, membership := range []entity.UserTenant{
		{ID: "m-owner", UserID: "owner-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), Status: &valid},
		{ID: "m-admin", UserID: "admin-1", TenantID: "tenant-1", Role: string(permission.RoleAdmin), Status: &valid},
		{ID: "m-member", UserID: "member-1", TenantID: "tenant-1", Role: string(permission.RoleNormal), Status: &valid},
		{ID: "m-role", UserID: "role-1", TenantID: "tenant-1", Role: "17", Status: &valid},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	service := NewModuleAccessService(db)
	as := func(user string) context.Context { return permission.WithIdentity(t.Context(), user, "tenant-1") }

	open := map[string][]string{
		"chat": {"owner", "admin", "normal"}, "dataset": {"owner", "admin", "normal"}, "search": {"owner", "admin", "normal"},
		"file": {"owner", "admin", "normal"}, "memory": {"owner", "admin", "normal"}, "model": {"owner", "admin", "normal"},
	}
	rules, err := service.Rules(t.Context(), "tenant-1")
	if err != nil || !reflect.DeepEqual(rules, open) {
		t.Fatalf("default rules = (%v, %v), want every module open to every role", rules, err)
	}

	// Only the owner changes the matrix, and only with known modules and roles.
	matrix := map[string][]string{"model": {"admin"}, "dataset": {"normal", " NoRmAl ", "owner"}}
	if err := service.SetRules(as("admin-1"), "tenant-1", matrix); !errors.Is(err, permission.ErrMembershipNotFound) {
		t.Fatalf("set as an administrator: error = %v, want membership not found", err)
	}
	if err := service.SetRules(as("owner-1"), "tenant-1", map[string][]string{"billing": {"normal"}}); !errors.Is(err, ErrModuleRuleInvalid) {
		t.Fatalf("set an unknown module: error = %v, want %v", err, ErrModuleRuleInvalid)
	}
	if err := service.SetRules(as("owner-1"), "tenant-1", map[string][]string{"model": {"guest"}}); !errors.Is(err, ErrModuleRuleInvalid) {
		t.Fatalf("set an unknown role: error = %v, want %v", err, ErrModuleRuleInvalid)
	}
	if err := service.SetRules(as("owner-1"), "tenant-1", matrix); err != nil {
		t.Fatalf("set as the owner: %v", err)
	}

	// The owner keeps everything; the owner role in a rule is dropped, not stored.
	rules, err = service.Rules(t.Context(), "tenant-1")
	if err != nil || !reflect.DeepEqual(rules["model"], []string{"owner", "admin"}) || !reflect.DeepEqual(rules["dataset"], []string{"owner", "normal"}) {
		t.Fatalf("rules = (%v, %v), want model for owner and admin, dataset for owner and normal", rules, err)
	}
	if !reflect.DeepEqual(rules["chat"], []string{"owner", "admin", "normal"}) {
		t.Fatalf("a module without a rule = %v, want open to every role", rules["chat"])
	}

	for _, tc := range []struct {
		user, module string
		closed       bool
	}{
		{"owner-1", "model", false},
		{"owner-1", "dataset", false},
		{"admin-1", "model", false},
		{"admin-1", "dataset", true},
		{"member-1", "model", true},
		{"member-1", "dataset", false},
		{"member-1", "chat", false},
		// A feature role is an ordinary member.
		{"role-1", "model", true},
	} {
		err := service.Allowed(as(tc.user), tc.module)
		if tc.closed && !errors.Is(err, ErrModuleClosed) {
			t.Fatalf("%s on %s: error = %v, want module closed", tc.user, tc.module, err)
		}
		if !tc.closed && err != nil {
			t.Fatalf("%s on %s: error = %v, want allowed", tc.user, tc.module, err)
		}
	}

	// A user's personal team is their own.
	if err := service.Allowed(permission.WithIdentity(t.Context(), "owner-1", "owner-1"), "model"); err != nil {
		t.Fatalf("personal team: error = %v, want allowed", err)
	}
	// No team identity: the route's own access rules decide.
	if err := service.Allowed(permission.WithIdentity(t.Context(), "end-user", ""), "chat"); err != nil {
		t.Fatalf("request without a team: error = %v, want allowed", err)
	}
	if err := service.Allowed(as("owner-1"), "unknown"); !errors.Is(err, ErrModuleRuleInvalid) {
		t.Fatalf("unknown module: error = %v, want %v", err, ErrModuleRuleInvalid)
	}
	// The agent module is always open: it is not a module the matrix can name,
	// even for a member whose team closed every other module.
	if err := service.SetRules(as("owner-1"), "tenant-1", map[string][]string{"agent": {"normal"}}); !errors.Is(err, ErrModuleRuleInvalid) {
		t.Fatalf("set the agent module: error = %v, want %v", err, ErrModuleRuleInvalid)
	}
	if _, governed := rules["agent"]; governed {
		t.Fatal("the agent module appears in the role matrix, want it always open")
	}
}
