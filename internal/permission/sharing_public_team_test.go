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

package permission

import (
	"context"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/publicteam"
)

// withPublicTeam adds the public team to a sharing fixture and returns a
// private dataset its creator offers to it:
//
//	boss        owner of the public team, an administrator of the system
//	team-admin  administrator of the public team
//	reader-1    ordinary member of the public team
//	creator-1   the dataset's creator, an ordinary member of the public team
func withPublicTeam(t *testing.T, f sharingFixture) ResourceRef {
	t.Helper()
	if err := f.db.AutoMigrate(&entity.User{}); err != nil {
		t.Fatalf("migrate users: %v", err)
	}
	valid, superuser := string(entity.StatusValid), true
	boss := entity.User{ID: "boss", Email: "team@example.com", Status: &valid, IsSuperuser: &superuser}
	if err := f.db.Create(&boss).Error; err != nil {
		t.Fatalf("create the administrator: %v", err)
	}
	for _, membership := range []entity.UserTenant{
		{ID: "boss-own-membership", UserID: "boss", TenantID: "boss", Role: string(RoleOwner), Status: &valid},
		{ID: "boss-membership", UserID: "boss", TenantID: publicteam.TeamID, Role: string(RoleOwner), Status: &valid},
		{ID: "team-admin-membership", UserID: "team-admin", TenantID: publicteam.TeamID, Role: string(RoleAdmin), Status: &valid},
		{ID: "reader-membership", UserID: "reader-1", TenantID: publicteam.TeamID, Role: string(RoleNormal), Status: &valid},
		{ID: "creator-membership", UserID: "creator-1", TenantID: publicteam.TeamID, Role: string(RoleNormal), Status: &valid},
	} {
		if err := f.db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	return f.createDataset(t, "offered", string(entity.TenantPermissionMe))
}

// TestSharingPublicationToThePublicTeam is the decision for a dataset its
// creator submitted to the public team. While it waits, it is frozen and only
// the team's reviewers read it. Once approved, every member reads and uses it,
// nobody but its creator changes it, and whoever is no member is left out.
func TestSharingPublicationToThePublicTeam(t *testing.T) {
	f := newSharingFixture(t)
	ref := withPublicTeam(t, f)

	f.publish(t, ref, entity.PublicationPendingPublic)
	f.assertAccess(t, "creator-1", ref, OperationRead, true, AccessSourceOwner)
	f.assertAccess(t, "creator-1", ref, OperationUpdate, false, AccessSourceOwner)
	for _, reviewer := range []string{"boss", "team-admin"} {
		f.assertAccess(t, reviewer, ref, OperationRead, true, AccessSourcePublication)
		f.assertAccess(t, reviewer, ref, OperationUpdate, false, AccessSourcePublication)
	}
	for _, leftOut := range []string{"reader-1", "member-1", "outsider-1"} {
		f.assertAccess(t, leftOut, ref, OperationRead, false, "")
	}

	// Approved: the team holds the use of the dataset, and nothing more.
	f.grant(t, ref, entity.GranteeTypeTenant, publicteam.TeamID, entity.GrantPermissionUse)
	if err := f.db.Model(&entity.ResourcePublication{}).Where("id = ?", "pub-"+ref.ID).
		Update("status", entity.PublicationPublishedPublic).Error; err != nil {
		t.Fatalf("approve the publication: %v", err)
	}
	// The creator goes on maintaining what they published.
	f.assertAccess(t, "creator-1", ref, OperationUpdate, true, AccessSourceOwner)
	f.assertAccess(t, "creator-1", ref, OperationDelete, true, AccessSourceOwner)
	// The reviewers gained no right to change it, and neither did a member.
	for _, member := range []string{"reader-1", "boss", "team-admin"} {
		f.assertAccess(t, member, ref, OperationRead, true, AccessSourceGrant)
		f.assertAccess(t, member, ref, OperationUse, true, AccessSourceGrant)
		for _, operation := range []Operation{OperationUpdate, OperationDelete, OperationDeleteContent, OperationShare} {
			f.assertAccess(t, member, ref, operation, false, AccessSourceGrant)
		}
	}
	for _, leftOut := range []string{"member-1", "outsider-1"} {
		f.assertAccess(t, leftOut, ref, OperationRead, false, "")
	}

	// The list shows the dataset exactly to those who may read it.
	for _, tc := range []struct {
		user   string
		listed bool
	}{
		{"creator-1", true}, {"reader-1", true}, {"boss", true}, {"team-admin", true},
		{"member-1", false}, {"outsider-1", false},
	} {
		ctx := WithIdentity(context.Background(), tc.user, "")
		scope, err := f.checker.QueryScope(ctx, ScopeQuery{Kind: ResourceKindDataset, Operation: OperationRead})
		if err != nil {
			t.Fatalf("%s: QueryScope(datasets) error = %v", tc.user, err)
		}
		var count int64
		if err := scope.Apply(f.db.WithContext(ctx).Model(&entity.Knowledgebase{})).Where("id = ?", ref.ID).Count(&count).Error; err != nil {
			t.Fatalf("%s: list the dataset: %v", tc.user, err)
		}
		if (count == 1) != tc.listed {
			t.Fatalf("%s: the dataset is listed %d times, want listed = %v", tc.user, count, tc.listed)
		}
	}
}

// Membership changes must take effect in the next request, even if the
// publication and the team's use grant both remain live.
func TestPublicTeamMembershipLossHidesPublishedDataset(t *testing.T) {
	f := newSharingFixture(t)
	ref := withPublicTeam(t, f)
	f.publish(t, ref, entity.PublicationPublishedPublic)
	f.grant(t, ref, entity.GranteeTypeTenant, publicteam.TeamID, entity.GrantPermissionUse)
	for _, active := range []bool{true, false, true} {
		status := string(entity.StatusInvalid)
		if active {
			status = string(entity.StatusValid)
		}
		update := f.db.Model(&entity.UserTenant{}).Where("id = ?", "reader-membership").Update("status", status)
		if update.Error != nil || update.RowsAffected != 1 {
			t.Fatalf("update membership: %d rows, %v", update.RowsAffected, update.Error)
		}
		ctx := WithIdentity(context.Background(), "reader-1", "")
		for _, op := range []Operation{OperationRead, OperationUse} {
			source := AccessSourceGrant
			if !active {
				source = ""
			}
			f.assertAccess(t, "reader-1", ref, op, active, source)
			allowed, err := f.checker.FilterResources(ctx, []ResourceRef{ref}, op)
			if err != nil || (len(allowed) == 1) != active {
				t.Fatalf("active=%t op=%v filtered=%v err=%v", active, op, allowed, err)
			}
		}
		scope, err := f.checker.QueryScope(ctx, ScopeQuery{Kind: ResourceKindDataset, Operation: OperationRead})
		if err != nil {
			t.Fatal(err)
		}
		var count int64
		if err := scope.Apply(f.db.WithContext(ctx).Model(&entity.Knowledgebase{})).Where("id = ?", ref.ID).Count(&count).Error; err != nil || (count == 1) != active {
			t.Fatalf("active=%t list count=%d err=%v", active, count, err)
		}
	}
}
