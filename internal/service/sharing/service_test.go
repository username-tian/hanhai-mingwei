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

package sharing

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

type fixture struct {
	db      *gorm.DB
	service *Service
	checker *permission.Checker
}

// newFixture creates the database of the sharing tests:
//
//	owner-1   owner  of tenant-1    admin-1   admin  of tenant-1
//	member-1  normal member of tenant-1       creator-1 user in tenant-1
//	outsider-1 owner of tenant-2
//
// creator-1 owns the dataset "kb" in tenant-1.
func newFixture(t *testing.T) fixture {
	t.Helper()
	valid := string(entity.StatusValid)
	db := openSharingDB(t,
		[]entity.User{
			{ID: "owner-1", Nickname: "Owner", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"},
			{ID: "admin-1", Nickname: "Admin", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"},
			{ID: "member-1", Nickname: "Member", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"},
			{ID: "creator-1", Nickname: "Creator", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"},
			{ID: "outsider-1", Nickname: "Outsider", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"},
		},
		[]entity.Tenant{{ID: "tenant-1"}, {ID: "tenant-2"}},
		[]entity.UserTenant{
			{ID: "m-owner", UserID: "owner-1", TenantID: "tenant-1", Role: string(permission.RoleOwner), Status: &valid},
			{ID: "m-admin", UserID: "admin-1", TenantID: "tenant-1", Role: string(permission.RoleAdmin), Status: &valid},
			{ID: "m-member", UserID: "member-1", TenantID: "tenant-1", Role: string(permission.RoleNormal), Status: &valid},
			{ID: "m-creator", UserID: "creator-1", TenantID: "tenant-1", Role: string(permission.RoleNormal), Status: &valid},
			{ID: "m-outsider", UserID: "outsider-1", TenantID: "tenant-2", Role: string(permission.RoleOwner), Status: &valid},
		},
	)
	dataset := entity.Knowledgebase{
		ID: "kb", UserID: "creator-1", TenantID: "tenant-1", CreatedBy: "creator-1",
		Name: "Team knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	return fixture{db: db, service: NewService(db), checker: permission.NewDatabaseChecker(db)}
}

// openSharingDB creates an in-memory database with the tables of the sharing
// tests and stores the given users, teams and memberships.
func openSharingDB(t *testing.T, users []entity.User, tenants []entity.Tenant, memberships []entity.UserTenant) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	models := []interface{}{
		&entity.Knowledgebase{}, &entity.UserTenant{}, &entity.User{}, &entity.Tenant{},
		&entity.ResourceGrant{}, &entity.ResourcePublication{},
		&entity.Document{}, &entity.File{}, &entity.File2Document{},
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}
	for _, user := range users {
		if err := db.Create(&user).Error; err != nil {
			t.Fatalf("create user %q: %v", user.ID, err)
		}
	}
	for _, tenant := range tenants {
		if err := db.Create(&tenant).Error; err != nil {
			t.Fatalf("create team %q: %v", tenant.ID, err)
		}
	}
	for _, membership := range memberships {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	return db
}

func as(ctx context.Context, userID string) context.Context {
	return permission.WithIdentity(ctx, userID, "")
}

var kbRef = permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: "kb"}

// may reports whether the user may perform the operation on the dataset.
func (f fixture) may(ctx context.Context, userID string, operation permission.Operation) bool {
	return f.checker.CheckResource(as(ctx, userID), kbRef, operation) == nil
}

// TestSharingPublicationLifecycle walks a dataset through the whole cycle and
// checks the access of everyone concerned at each step.
func TestSharingPublicationLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// A private dataset is the creator's alone: nobody else even reaches it.
	if f.may(ctx, "member-1", permission.OperationRead) {
		t.Fatalf("a private dataset is readable by a team member")
	}
	if _, err := f.service.Apply(as(ctx, "admin-1"), "dataset", "kb", entity.PublicationScopeTeam, ""); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("apply by an administrator on a private dataset: error = %v, want permission denied", err)
	}

	publication, err := f.service.Apply(as(ctx, "creator-1"), "dataset", "kb", entity.PublicationScopeTeam, "for the project")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if publication.Status != entity.PublicationPendingTeam || publication.AppliedByName != "Creator" {
		t.Fatalf("publication = %+v, want pending to the team applied by Creator", publication)
	}
	if _, err := f.service.Apply(as(ctx, "creator-1"), "dataset", "kb", entity.PublicationScopeGlobal, ""); !errors.Is(err, ErrAlreadyReleased) {
		t.Fatalf("apply while pending: error = %v, want %v", err, ErrAlreadyReleased)
	}

	// Pending means frozen: the creator no longer changes the content.
	if f.may(ctx, "creator-1", permission.OperationUpdate) {
		t.Fatalf("the creator changed a dataset under review")
	}

	// The inbox shows it to the administrator and the owner, not to the applicant.
	for _, tc := range []struct {
		user string
		want int
	}{
		{"admin-1", 1}, {"owner-1", 1}, {"member-1", 0}, {"creator-1", 0},
	} {
		items, err := f.service.Pending(as(ctx, tc.user), "")
		if err != nil {
			t.Fatalf("pending for %s: %v", tc.user, err)
		}
		if len(items) != tc.want {
			t.Fatalf("pending for %s = %+v, want %d items", tc.user, items, tc.want)
		}
	}

	// Only an administrator of the resource's team decides, never the applicant.
	if _, err := f.service.Decide(as(ctx, "creator-1"), publication.ID, true, ""); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("decide by the applicant: error = %v, want %v", err, ErrSelfApproval)
	}
	// Another team's owner does not even reach the dataset.
	if _, err := f.service.Decide(as(ctx, "outsider-1"), publication.ID, true, ""); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("decide by another team's owner: error = %v, want permission denied", err)
	}
	if _, err := f.service.Decide(as(ctx, "member-1"), publication.ID, true, ""); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("decide by a member: error = %v, want permission denied", err)
	}
	decided, err := f.service.Decide(as(ctx, "admin-1"), publication.ID, true, "fine")
	if err != nil {
		t.Fatalf("decide: %v", err)
	}
	if decided.Status != entity.PublicationPublishedTeam || decided.ApprovedByName != "Admin" || decided.ResourceTitle != "Team knowledge" {
		t.Fatalf("decided = %+v, want published to the team by Admin", decided)
	}
	if f.may(ctx, "member-1", permission.OperationRead) != true || f.may(ctx, "member-1", permission.OperationUpdate) {
		t.Fatalf("after publication a member wants read and use, not change")
	}
	if f.may(ctx, "outsider-1", permission.OperationRead) {
		t.Fatalf("a team publication is readable outside the team")
	}
	// Sharing of a published resource is managed by its creator and its team's
	// administrators: the creator alone applies, and a reader never grants.
	if _, err := f.service.Apply(as(ctx, "admin-1"), "dataset", "kb", entity.PublicationScopeGlobal, ""); !errors.Is(err, ErrAlreadyReleased) && !errors.Is(err, ErrNotApplicant) {
		t.Fatalf("apply by an administrator: error = %v, want released or not applicant", err)
	}
	if _, err := f.service.SetGrant(as(ctx, "member-1"), "dataset", "kb", entity.GranteeTypeUser, "outsider-1", entity.GrantPermissionView); !errors.Is(err, ErrNotManager) {
		t.Fatalf("grant by a reader: error = %v, want %v", err, ErrNotManager)
	}
	if _, err := f.service.Decide(as(ctx, "admin-1"), publication.ID, true, ""); !errors.Is(err, ErrNothingToReview) {
		t.Fatalf("decide twice: error = %v, want %v", err, ErrNothingToReview)
	}

	// Withdraw hands the content back and closes the audience out.
	if _, err := f.service.Withdraw(as(ctx, "admin-1"), "dataset", "kb"); !errors.Is(err, ErrNotApplicant) {
		t.Fatalf("withdraw by an administrator: error = %v, want %v", err, ErrNotApplicant)
	}
	withdrawn, err := f.service.Withdraw(as(ctx, "creator-1"), "dataset", "kb")
	if err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if withdrawn.Status != entity.PublicationPrivate {
		t.Fatalf("withdrawn = %+v, want private", withdrawn)
	}
	if f.may(ctx, "member-1", permission.OperationRead) || !f.may(ctx, "creator-1", permission.OperationUpdate) {
		t.Fatalf("after withdrawal the member wants no access and the creator wants edit back")
	}
	if _, err := f.service.Withdraw(as(ctx, "creator-1"), "dataset", "kb"); !errors.Is(err, ErrNotReleased) {
		t.Fatalf("withdraw twice: error = %v, want %v", err, ErrNotReleased)
	}

	// A rejected application leaves the dataset private.
	reApplied, err := f.service.Apply(as(ctx, "creator-1"), "dataset", "kb", entity.PublicationScopeTeam, "")
	if err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	rejected, err := f.service.Decide(as(ctx, "owner-1"), reApplied.ID, false, "not yet")
	if err != nil || rejected.Status != entity.PublicationRejected || rejected.ReviewComment != "not yet" {
		t.Fatalf("reject = (%+v, %v), want rejected with the reviewer's note", rejected, err)
	}
	if f.may(ctx, "member-1", permission.OperationRead) || !f.may(ctx, "creator-1", permission.OperationUpdate) {
		t.Fatalf("after rejection the dataset wants to be private and editable")
	}
}

// TestSharingGlobalPublicationNeedsOwner verifies that only the owner of the
// resource's team decides a global publication, and that it reaches every team.
// TestSharingLegacyGlobalPublicationIsNotApprovable verifies the P0-2 rule
// set: a NEW global application is mapped to the public scope (and refused
// outright while no public team is configured), while a HISTORICAL pending
// global row stays readable but can never be approved: the applicant can
// withdraw it and re-apply under another scope.
func TestSharingLegacyGlobalPublicationIsNotApprovable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// 新申请：global 映射为 public；本夹具没有公共团队，直接被拒。
	if _, err := f.service.Apply(as(ctx, "creator-1"), "dataset", "kb", entity.PublicationScopeGlobal, ""); !errors.Is(err, ErrNoPublicTeam) {
		t.Fatalf("new global apply without a public team: error = %v, want %v", err, ErrNoPublicTeam)
	}

	// 预置一条历史 global 待审行（不能再通过新增 global 构造）。
	legacy := entity.ResourcePublication{
		ResourceKind: "dataset", ResourceID: "kb", TenantID: "tenant-1",
		Scope:     entity.PublicationScopeGlobal,
		Status:    entity.PublicationPendingGlobal,
		AppliedBy: "creator-1",
	}
	legacy.ID = "legacy-global-1"
	if err := f.db.Create(&legacy).Error; err != nil {
		t.Fatalf("preset the legacy global row: %v", err)
	}

	// 历史行保持可读：负责人的 global 待审箱能看到它。
	if items, err := f.service.Pending(as(ctx, "owner-1"), entity.PublicationScopeGlobal); err != nil || len(items) != 1 {
		t.Fatalf("the owner's legacy global inbox = (%+v, %v), want one item", items, err)
	}
	// 历史行禁止批准。
	if _, err := f.service.Decide(as(ctx, "owner-1"), "legacy-global-1", true, ""); !errors.Is(err, ErrLegacyApproval) {
		t.Fatalf("approve a legacy global row: error = %v, want %v", err, ErrLegacyApproval)
	}
	// 申请人退回后重提。
	if _, err := f.service.Withdraw(as(ctx, "creator-1"), "dataset", "kb"); err != nil {
		t.Fatalf("withdraw the legacy application: %v", err)
	}
	if _, err := f.service.Apply(as(ctx, "creator-1"), "dataset", "kb", entity.PublicationScopeTeam, ""); err != nil {
		t.Fatalf("re-apply after withdrawing the legacy row: %v", err)
	}
}

func TestSharingTeamPublicationByTheOwnerPublishesAtOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	valid := string(entity.StatusValid)
	owned := entity.Knowledgebase{
		ID: "kb-owner", UserID: "owner-1", TenantID: "tenant-1", CreatedBy: "owner-1",
		Name: "Owner knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	if err := f.db.Create(&owned).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	applied, err := f.service.Apply(as(ctx, "owner-1"), "dataset", "kb-owner", entity.PublicationScopeTeam, "")
	if err != nil {
		t.Fatalf("apply as the owner: %v", err)
	}
	if applied.Status != entity.PublicationPublishedTeam || applied.ApprovedBy != "owner-1" {
		t.Fatalf("the owner's team application = (%s, approved by %q), want published to the team at once", applied.Status, applied.ApprovedBy)
	}
	if err := f.checker.CheckResource(as(ctx, "member-1"), permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: "kb-owner"}, permission.OperationRead); err != nil {
		t.Fatalf("after the owner's application a member wants read: %v", err)
	}
	if err := f.checker.CheckResource(as(ctx, "outsider-1"), permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: "kb-owner"}, permission.OperationRead); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("another team reading the owner's published dataset: error = %v, want permission denied", err)
	}
	if items, err := f.service.Pending(as(ctx, "admin-1"), entity.PublicationScopeTeam); err != nil || len(items) != 0 {
		t.Fatalf("the admin inbox = (%+v, %v), want nothing to review", items, err)
	}
	if _, err := f.service.Withdraw(as(ctx, "owner-1"), "dataset", "kb-owner"); err != nil {
		t.Fatalf("withdraw: %v", err)
	}

	adminOwned := entity.Knowledgebase{
		ID: "kb-admin", UserID: "admin-1", TenantID: "tenant-1", CreatedBy: "admin-1",
		Name: "Admin knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	if err := f.db.Create(&adminOwned).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	pending, err := f.service.Apply(as(ctx, "admin-1"), "dataset", "kb-admin", entity.PublicationScopeTeam, "")
	if err != nil {
		t.Fatalf("apply as the admin: %v", err)
	}
	if pending.Status != entity.PublicationPendingTeam {
		t.Fatalf("an admin's own team application = %s, want pending", pending.Status)
	}
	if _, err := f.service.Decide(as(ctx, "admin-1"), pending.ID, true, ""); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("an admin approving their own application: error = %v, want %v", err, ErrSelfApproval)
	}
	if _, err := f.service.Decide(as(ctx, "owner-1"), pending.ID, true, ""); err != nil {
		t.Fatalf("the owner approving the admin's application: %v", err)
	}
}

// TestSharingGrants verifies who may grant, what may be granted, and what a
// grant lets its recipient do.
func TestSharingGrants(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const dataset = "dataset"

	// A private dataset cannot be shared by someone who does not reach it.
	if _, err := f.service.SetGrant(as(ctx, "member-1"), dataset, "kb", entity.GranteeTypeUser, "outsider-1", entity.GrantPermissionView); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("grant by a member on a private dataset: error = %v, want permission denied", err)
	}

	// Bad requests are rejected before anything is written.
	for _, tc := range []struct {
		granteeType, granteeID, level string
		want                          error
	}{
		{entity.GranteeTypeUser, "outsider-1", "own", ErrInvalidInput},
		{entity.GranteeTypeUser, "nobody", entity.GrantPermissionView, ErrUnknownGrantee},
		{entity.GranteeTypeTenant, "tenant-x", entity.GrantPermissionView, ErrUnknownGrantee},
		{entity.GranteeTypeTenant, "tenant-1", entity.GrantPermissionView, ErrOwnTeamGrant},
		{entity.GranteeTypeUser, "creator-1", entity.GrantPermissionView, ErrSelfGrant},
		{"role", "owner-1", entity.GrantPermissionView, ErrInvalidInput},
	} {
		if _, err := f.service.SetGrant(as(ctx, "creator-1"), dataset, "kb", tc.granteeType, tc.granteeID, tc.level); !errors.Is(err, tc.want) {
			t.Fatalf("grant %s %s %s: error = %v, want %v", tc.granteeType, tc.granteeID, tc.level, err, tc.want)
		}
	}

	// 具名查看授权可以给别的团队的用户（展示授权名单，不给管理权）。
	if _, err := f.service.SetGrant(as(ctx, "creator-1"), dataset, "kb", entity.GranteeTypeUser, "outsider-1", entity.GrantPermissionView); err != nil {
		t.Fatalf("grant view to an outside reader: %v", err)
	}
	if !f.may(ctx, "outsider-1", permission.OperationRead) || f.may(ctx, "outsider-1", permission.OperationUpdate) {
		t.Fatalf("a view grant wants reading only")
	}
	// P0-2/P0-3: 协作者（collaborate）必须是本团队的在职成员——跨团队协作者被拒。
	if _, err := f.service.SetGrant(as(ctx, "creator-1"), dataset, "kb", entity.GranteeTypeUser, "outsider-1", entity.GrantPermissionCollaborate); err == nil {
		t.Fatalf("a cross-team collaborator grant must be refused")
	}
	// 本团队成员可以成为协作者。
	review, err := f.service.SetGrant(as(ctx, "creator-1"), dataset, "kb", entity.GranteeTypeUser, "member-1", entity.GrantPermissionView)
	if err != nil {
		t.Fatalf("grant view: %v", err)
	}
	if len(review.Grants) < 1 {
		t.Fatalf("grants = %+v, want at least the view grant to Member", review.Grants)
	}
	if !f.may(ctx, "member-1", permission.OperationRead) || f.may(ctx, "member-1", permission.OperationUpdate) {
		t.Fatalf("a view grant wants reading only")
	}

	// 个人范围（P0-2）：一般管理员无权查看/管理负责人的私人库——提权被拒。
	if _, err := f.service.SetGrant(as(ctx, "admin-1"), dataset, "kb", entity.GranteeTypeUser, "outsider-1", entity.GrantPermissionEdit); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("raise the grant as an administrator: error = %v, want permission denied", err)
	}
	// 负责人把本团队成员提为协作者（collaborate；旧 edit 已冻结）。
	if _, err := f.service.SetGrant(as(ctx, "creator-1"), dataset, "kb", entity.GranteeTypeUser, "member-1", entity.GrantPermissionCollaborate); err != nil {
		t.Fatalf("raise the grant as the creator: %v", err)
	}
	if !f.may(ctx, "member-1", permission.OperationUpdate) {
		t.Fatalf("a collaborator grant wants changing allowed")
	}
	// 团队授权保持跨团队可用：tenant-2 的成员获得 use。
	if _, err := f.service.SetGrant(as(ctx, "creator-1"), dataset, "kb", entity.GranteeTypeTenant, "tenant-2", entity.GrantPermissionUse); err != nil {
		t.Fatalf("grant to a team: %v", err)
	}
	if !f.may(ctx, "outsider-1", permission.OperationUse) {
		t.Fatalf("a team use grant wants use allowed")
	}

	// Readers who are not managers see the publication but not the grants.
	granteeReview, err := f.service.Review(as(ctx, "member-1"), dataset, "kb")
	if err != nil {
		t.Fatalf("review as the grantee: %v", err)
	}
	if granteeReview.Manager || len(granteeReview.Grants) != 0 || granteeReview.MyAccess.Source != string(permission.AccessSourceGrant) {
		t.Fatalf("grantee review = %+v, want no grants, not a manager, access through a grant", granteeReview)
	}

	// Revoking closes the recipient out again.
	if _, err := f.service.RevokeGrant(as(ctx, "creator-1"), dataset, "kb", entity.GranteeTypeUser, "member-1"); err != nil {
		t.Fatalf("revoke the collaborator grant: %v", err)
	}
	if f.may(ctx, "member-1", permission.OperationRead) {
		t.Fatalf("the grantee still reads the dataset after revocation")
	}
	if !f.may(ctx, "outsider-1", permission.OperationRead) {
		t.Fatalf("the outside reader keeps the view the named grant gave")
	}

	// The applicant's list holds the applications they filed.
	if _, err := f.service.Apply(as(ctx, "creator-1"), dataset, "kb", entity.PublicationScopeTeam, ""); err != nil {
		t.Fatalf("apply: %v", err)
	}
	mine, err := f.service.Mine(as(ctx, "creator-1"))
	if err != nil || len(mine) != 1 || mine[0].Status != entity.PublicationPendingTeam {
		t.Fatalf("mine = (%+v, %v), want one pending application", mine, err)
	}
}

// TestSharingUnsupportedKind verifies that a kind outside the sharing model
// is refused rather than falling through to a table lookup.
func TestSharingUnsupportedKind(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.service.Review(as(ctx, "creator-1"), "document", "kb"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("review a document: error = %v, want %v", err, ErrInvalidInput)
	}
	if _, err := f.service.Review(as(ctx, "creator-1"), "dataset", "missing"); !errors.Is(err, permission.ErrPermissionDenied) && !errors.Is(err, permission.ErrResourceNotFound) {
		t.Fatalf("review a missing dataset: error = %v, want not found or denied", err)
	}
}
