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

//go:build !ee

package service

import (
	"context"
	"errors"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

func TestListSavedGroupsForAccessUserRequiresTenantMembership(t *testing.T) {
	db := setupCompilationGroupTestDB(t)
	if err := db.AutoMigrate(&entity.UserTenant{}); err != nil {
		t.Fatalf("migrate user tenant: %v", err)
	}
	svc := NewCompilationTemplateGroupService()
	ctx := permission.WithIdentity(t.Context(), "member-user", "current-tenant")

	valid := string(entity.StatusValid)
	if err := db.Create(&entity.CompilationTemplateGroup{
		ID: "group-1", UserID: "owner-user", TenantID: "owner-tenant", Name: "Owner group", Scope: groupScopeDataset, Status: &valid,
	}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}

	if _, _, err := svc.listSavedGroupsForAccessUser(ctx, "owner-tenant", "", "", nil); !errors.Is(err, permission.ErrMembershipNotFound) {
		t.Fatalf("list without membership error = %v, want %v", err, permission.ErrMembershipNotFound)
	}

	if err := db.Create(&entity.UserTenant{
		ID: "membership-1", UserID: "member-user", TenantID: "owner-tenant", Role: "normal", Status: &valid,
	}).Error; err != nil {
		t.Fatalf("seed membership: %v", err)
	}
	_, groups, err := svc.listSavedGroupsForAccessUser(ctx, "owner-tenant", "", "", nil)
	if err != nil {
		t.Fatalf("list with membership: %v", err)
	}
	if len(groups) != 1 || groups[0].ID != "group-1" {
		t.Fatalf("groups = %#v, want group-1", groups)
	}
}

// In a team the template groups are the team's: they are listed where they are
// made, the ones a member made at home stay reachable by ID, and nobody changes
// or removes the groups of somebody else.
func TestTemplateGroupsFollowTheTeamOfTheSession(t *testing.T) {
	db := setupCompilationGroupTestDB(t)
	if err := db.AutoMigrate(&entity.UserTenant{}); err != nil {
		t.Fatalf("migrate memberships: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	for _, membership := range []entity.UserTenant{
		{ID: "member-in-team", UserID: "member", TenantID: "owner", Role: string(permission.RoleNormal), Status: &joined},
		{ID: "mate-in-team", UserID: "mate", TenantID: "owner", Role: string(permission.RoleNormal), Status: &joined},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	svc := NewCompilationTemplateGroupService()
	inTeam := func(userID string) context.Context {
		return permission.WithSession(t.Context(), userID, "owner")
	}
	atHome := permission.WithSession(t.Context(), "member", "")
	newGroup := func(ctx context.Context, name string) *GroupListItem {
		t.Helper()
		group, err := svc.CreateGroup(ctx, &GroupRequest{Name: name, Templates: []*GroupTemplate{{Name: "tpl", Kind: "text", Config: entity.JSONMap{}}}})
		if err != nil {
			t.Fatalf("create the group %s: %v", name, err)
		}
		return group
	}
	teamGroup := newGroup(inTeam("member"), "Team")
	ownGroup := newGroup(atHome, "Own")

	for _, listed := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{name: "at home", ctx: atHome, want: ownGroup.ID},
		{name: "in the team", ctx: inTeam("member"), want: teamGroup.ID},
	} {
		groups, err := svc.ListSaved(listed.ctx, "", "", "", nil)
		if err != nil || len(groups) != 1 || groups[0].ID != listed.want {
			t.Fatalf("groups listed %s = (%+v, %v), want only %s", listed.name, groups, err, listed.want)
		}
	}
	if group, err := svc.GetSaved(inTeam("member"), ownGroup.ID); err != nil || group == nil || group.ID != ownGroup.ID {
		t.Fatalf("the member's own group read from the team = (%+v, %v), want it found", group, err)
	}

	if _, err := svc.UpdateGroup(inTeam("mate"), teamGroup.ID, &GroupRequest{Name: "Taken"}); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("a teammate changed the member's group: %v, want permission denied", err)
	}
	if _, err := svc.DeleteGroup(inTeam("mate"), teamGroup.ID); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("a teammate removed the member's group: %v, want permission denied", err)
	}
	if updated, err := svc.UpdateGroup(inTeam("member"), ownGroup.ID, &GroupRequest{Name: "Own, revised"}); err != nil || updated.Name != "Own, revised" {
		t.Fatalf("the member changed their own group from the team: (%+v, %v)", updated, err)
	}
	if deleted, err := svc.DeleteGroup(inTeam("member"), ownGroup.ID); err != nil || !deleted {
		t.Fatalf("the member removed their own group from the team: (%v, %v)", deleted, err)
	}
}
