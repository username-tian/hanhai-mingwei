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
	"errors"
	"net/url"
	"slices"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

type sharingFixture struct {
	db      *gorm.DB
	checker *Checker
}

// newSharingFixture creates a database whose sharing tables exist, with the
// memberships the sharing tests act as:
//
//	owner-1   owner  of tenant-1
//	admin-1   admin  of tenant-1
//	member-1  normal member of tenant-1
//	outsider-1 owner of tenant-2
func newSharingFixture(t *testing.T) sharingFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.UserTenant{}, &entity.ResourceGrant{}, &entity.ResourcePublication{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}
	valid := string(entity.StatusValid)
	for _, membership := range []entity.UserTenant{
		{ID: "owner-membership", UserID: "owner-1", TenantID: "tenant-1", Role: string(RoleOwner), Status: &valid},
		{ID: "admin-membership", UserID: "admin-1", TenantID: "tenant-1", Role: string(RoleAdmin), Status: &valid},
		{ID: "member-membership", UserID: "member-1", TenantID: "tenant-1", Role: string(RoleNormal), Status: &valid},
		{ID: "outsider-membership", UserID: "outsider-1", TenantID: "tenant-2", Role: string(RoleOwner), Status: &valid},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	return sharingFixture{db: db, checker: newCommunityDatabaseChecker(db)}
}

func (f sharingFixture) createDataset(t *testing.T, id, permission string) ResourceRef {
	t.Helper()
	valid := string(entity.StatusValid)
	dataset := entity.Knowledgebase{
		ID: id, UserID: "creator-1", TenantID: "tenant-1", CreatedBy: "creator-1",
		Permission: permission, Status: &valid,
	}
	if err := f.db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset %q: %v", id, err)
	}
	return ResourceRef{Kind: ResourceKindDataset, ID: id}
}

func (f sharingFixture) publish(t *testing.T, ref ResourceRef, status string) {
	t.Helper()
	// The scope the status belongs to, as the sharing service writes it.
	scope, _ := entity.PublicationScope(status)
	publication := entity.ResourcePublication{
		ID: "pub-" + ref.ID, ResourceKind: string(ref.Kind), ResourceID: ref.ID,
		TenantID: "tenant-1", Status: status, Scope: scope, AppliedBy: "creator-1",
	}
	if err := f.db.Create(&publication).Error; err != nil {
		t.Fatalf("create publication for %q: %v", ref.ID, err)
	}
}

func (f sharingFixture) grant(t *testing.T, ref ResourceRef, granteeType, granteeID, permission string) {
	t.Helper()
	grant := entity.ResourceGrant{
		ID: "grant-" + ref.ID + "-" + granteeID, ResourceKind: string(ref.Kind), ResourceID: ref.ID,
		GranteeType: granteeType, GranteeID: granteeID, Permission: permission, GrantedBy: "creator-1",
	}
	if err := f.db.Create(&grant).Error; err != nil {
		t.Fatalf("create grant on %q for %q: %v", ref.ID, granteeID, err)
	}
}

func (f sharingFixture) withdraw(t *testing.T, ref ResourceRef) {
	t.Helper()
	result := f.db.Model(&entity.ResourcePublication{}).
		Where("resource_kind = ? AND resource_id = ?", string(ref.Kind), ref.ID).
		Updates(map[string]interface{}{"status": entity.PublicationPrivate, "approved_by": ""})
	if result.Error != nil {
		t.Fatalf("withdraw %q: %v", ref.ID, result.Error)
	}
}

// assertAccess checks one line of the decision table. A subject who reaches the
// resource but lacks the operation is held to the same answer as one who is
// denied outright: the operation is not allowed.
func (f sharingFixture) assertAccess(t *testing.T, userID string, ref ResourceRef, operation Operation, allowed bool, source AccessSource) {
	t.Helper()
	ctx := WithIdentity(context.Background(), userID, "")
	access, err := f.checker.ResolveAccess(ctx, ref)
	if allowed {
		if err != nil {
			t.Fatalf("%s on %s: error = %v, want access", userID, ref.ID, err)
		}
	} else if err != nil {
		if !errors.Is(err, ErrPermissionDenied) {
			t.Fatalf("%s on %s: error = %v, want permission denied", userID, ref.ID, err)
		}
		return
	}
	if got := access.Allows(operation); got != allowed {
		t.Fatalf("%s on %s: %s allowed = %v, operations %+v", userID, ref.ID, operation, got, access.Operations)
	}
	if access.Source != source {
		t.Fatalf("%s on %s: source = %q, want %q", userID, ref.ID, access.Source, source)
	}
}

// TestSharingDecisionOrder is the decision table of resolveGrantedAccess: one
// row per subject and resource state, for reading and for changing content.
func TestSharingDecisionOrder(t *testing.T) {
	f := newSharingFixture(t)
	const me = string(entity.TenantPermissionMe)

	legacy := f.createDataset(t, "legacy-team", string(entity.TenantPermissionTeam))
	pending := f.createDataset(t, "pending-team", me)
	f.publish(t, pending, entity.PublicationPendingTeam)
	team := f.createDataset(t, "published-team", me)
	f.publish(t, team, entity.PublicationPublishedTeam)
	global := f.createDataset(t, "published-global", me)
	f.publish(t, global, entity.PublicationPublishedGlobal)
	rejected := f.createDataset(t, "rejected", me)
	f.publish(t, rejected, entity.PublicationRejected)
	private := f.createDataset(t, "private", me)
	viewOnly := f.createDataset(t, "granted-view", me)
	f.grant(t, viewOnly, entity.GranteeTypeUser, "alice", entity.GrantPermissionView)
	editable := f.createDataset(t, "granted-edit", me)
	f.grant(t, editable, entity.GranteeTypeUser, "bob", entity.GrantPermissionEdit)
	tenantUse := f.createDataset(t, "granted-tenant", me)
	f.grant(t, tenantUse, entity.GranteeTypeTenant, "tenant-2", entity.GrantPermissionUse)

	for _, tc := range []struct {
		user   string
		ref    ResourceRef
		read   bool
		source AccessSource
		change bool
	}{
		// A resource without records stays readable by the team, but writing
		// takes a grant: 只有使用权的成员不能写 (工单 GLM复核-1223 P0-2).
		{"member-1", legacy, true, AccessSourceTenant, false},
		{"outsider-1", legacy, false, "", false},

		// A pending application freezes the content for the creator too.
		{"creator-1", pending, true, AccessSourceOwner, false},
		{"member-1", pending, false, "", false},

		// Released to the team. The creator keeps maintaining an approved
		// dataset; the audience reads it; review grants nobody an edit.
		{"creator-1", team, true, AccessSourceOwner, true},
		{"member-1", team, true, AccessSourcePublication, false},
		{"admin-1", team, true, AccessSourceTenantAdmin, false},
		{"outsider-1", team, false, "", false},

		// Released to every team.
		{"outsider-1", global, true, AccessSourcePublication, false},

		// A rejected application leaves the resource private.
		{"member-1", rejected, false, "", false},
		{"member-1", private, false, "", false},

		// Explicit grants.
		{"alice", private, false, "", false},
		{"alice", viewOnly, true, AccessSourceGrant, false},
		{"bob", editable, true, AccessSourceGrant, true},
		{"member-1", editable, false, "", false},
		{"outsider-1", tenantUse, true, AccessSourceGrant, false},
	} {
		f.assertAccess(t, tc.user, tc.ref, OperationRead, tc.read, tc.source)
		f.assertAccess(t, tc.user, tc.ref, OperationUpdate, tc.change, tc.source)
	}
}

// TestSharingFreezeLiftsOnWithdraw verifies that withdrawing a release hands
// the content back to the creator, and that sharing stays with the creator
// throughout.
func TestSharingFreezeLiftsOnWithdraw(t *testing.T) {
	f := newSharingFixture(t)
	ref := f.createDataset(t, "released", string(entity.TenantPermissionMe))
	f.grant(t, ref, entity.GranteeTypeUser, "bob", entity.GrantPermissionEdit)
	f.publish(t, ref, entity.PublicationPublishedGlobal)

	f.assertAccess(t, "creator-1", ref, OperationShare, true, AccessSourceOwner)
	f.assertAccess(t, "creator-1", ref, OperationDelete, false, AccessSourceOwner)
	f.assertAccess(t, "bob", ref, OperationUpdate, false, AccessSourceGrant)

	f.withdraw(t, ref)
	f.assertAccess(t, "creator-1", ref, OperationUpdate, true, AccessSourceOwner)
	f.assertAccess(t, "creator-1", ref, OperationDelete, true, AccessSourceOwner)
	f.assertAccess(t, "bob", ref, OperationUpdate, true, AccessSourceGrant)
	f.assertAccess(t, "member-1", ref, OperationRead, false, "")
}

// TestSharingListScopeMatchesDecision verifies that the dataset list predicate
// shows a user exactly the datasets the decision entry lets them read.
func TestSharingListScopeMatchesDecision(t *testing.T) {
	f := newSharingFixture(t)
	const me = string(entity.TenantPermissionMe)
	datasets := make(map[string]ResourceRef)
	datasets["legacy-team"] = f.createDataset(t, "legacy-team", string(entity.TenantPermissionTeam))
	for _, id := range []string{"published-team", "published-global", "pending-team", "private", "granted-view", "granted-tenant"} {
		datasets[id] = f.createDataset(t, id, me)
	}
	f.publish(t, datasets["published-team"], entity.PublicationPublishedTeam)
	f.publish(t, datasets["published-global"], entity.PublicationPublishedGlobal)
	f.publish(t, datasets["pending-team"], entity.PublicationPendingTeam)
	f.grant(t, datasets["granted-view"], entity.GranteeTypeUser, "alice", entity.GrantPermissionView)
	f.grant(t, datasets["granted-tenant"], entity.GranteeTypeTenant, "tenant-2", entity.GrantPermissionUse)

	for _, tc := range []struct {
		user string
		want []string
	}{
		{"creator-1", []string{"granted-tenant", "granted-view", "legacy-team", "pending-team", "private", "published-global", "published-team"}},
		{"member-1", []string{"legacy-team", "published-global", "published-team"}},
		// granted 私有库对管理员不可见：决策与列表一致（私有内容不入管理视野）。
		{"admin-1", []string{"legacy-team", "pending-team", "published-global", "published-team"}},
		{"alice", []string{"granted-view", "published-global"}},
		{"outsider-1", []string{"granted-tenant", "published-global"}},
	} {
		ctx := WithIdentity(context.Background(), tc.user, "")
		scope, err := f.checker.QueryScope(ctx, ScopeQuery{Kind: ResourceKindDataset, Operation: OperationRead})
		if err != nil {
			t.Fatalf("%s: QueryScope(datasets) error = %v", tc.user, err)
		}
		var listed []entity.Knowledgebase
		if err := scope.Apply(f.db.WithContext(ctx)).Order("id ASC").Find(&listed).Error; err != nil {
			t.Fatalf("%s: list datasets: %v", tc.user, err)
		}
		got := make([]string, 0, len(listed))
		for _, dataset := range listed {
			got = append(got, dataset.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("%s: list = %v, want %v", tc.user, got, tc.want)
		}
		// Every listed dataset opens, and nothing hidden is listed.
		for id, ref := range datasets {
			err := f.checker.CheckResource(ctx, ref, OperationRead)
			if listed := slices.Contains(got, id); listed != (err == nil) {
				t.Fatalf("%s: %s listed = %v but CheckResource(read) error = %v", tc.user, id, listed, err)
			}
		}
	}
}

// TestSharingDocumentInheritsDataset verifies that a document is reachable
// exactly by those who can reach its dataset.
func TestSharingDocumentInheritsDataset(t *testing.T) {
	f := newSharingFixture(t)
	dataset := f.createDataset(t, "released-dataset", string(entity.TenantPermissionMe))
	f.publish(t, dataset, entity.PublicationPublishedGlobal)
	if err := f.db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatalf("migrate documents: %v", err)
	}
	disabled := "0"
	document := entity.Document{ID: "doc-1", KbID: dataset.ID, UserID: "creator-1", CreatedBy: "creator-1", Status: &disabled, ParserConfig: entity.JSONMap{}}
	if err := f.db.Create(&document).Error; err != nil {
		t.Fatalf("create document: %v", err)
	}
	ref := ResourceRef{Kind: ResourceKindDocument, ID: document.ID}
	f.assertAccess(t, "outsider-1", ref, OperationRead, true, AccessSourcePublication)
	f.assertAccess(t, "outsider-1", ref, OperationDeleteContent, false, AccessSourcePublication)
}

func TestPrivateDatasetCollaboratorDocumentScope(t *testing.T) {
	f := newSharingFixture(t)
	if err := f.db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	kb := f.createDataset(t, "source-kb", string(entity.TenantPermissionMe))
	other := f.createDataset(t, "unshared-kb", string(entity.TenantPermissionMe))
	valid := string(entity.StatusValid)
	for _, id := range []string{kb.ID, other.ID} {
		if err := f.db.Create(&entity.Document{ID: id + "-note", KbID: id, UserID: "creator-1", CreatedBy: "creator-1", Status: &valid, ParserConfig: entity.JSONMap{}}).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := WithIdentity(context.Background(), "member-1", "tenant-1")
	query := ScopeQuery{Kind: ResourceKindDocument, Parent: kb, Operation: OperationRead}
	denied := func() {
		t.Helper()
		if _, err := f.checker.QueryScope(ctx, query); !errors.Is(err, ErrPermissionDenied) {
			t.Fatalf("expected no access to private files, got %v", err)
		}
	}
	denied()
	f.grant(t, kb, entity.GranteeTypeUser, "member-1", entity.GrantPermissionCollaborate)
	scope, err := f.checker.QueryScope(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := scope.Apply(f.db.Model(&entity.Document{})).Pluck("document.id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{kb.ID + "-note"}) {
		t.Fatalf("unexpected listing %v", ids)
	}
	found, err := ListReadableDocumentIDs(ctx, f.db, []string{kb.ID}, []string{kb.ID + "-note", other.ID + "-note"})
	if err != nil || !slices.Equal(found, ids) {
		t.Fatalf("listing %v search %v err %v", ids, found, err)
	}
	if err := f.db.Where("resource_id = ?", kb.ID).Delete(&entity.ResourceGrant{}).Error; err != nil {
		t.Fatal(err)
	}
	denied()
}
