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
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/publicteam"
)

const datasetKind = "dataset"

// newPublicFixture creates the database of the public team tests:
//
//	boss      owner of the public team, which is theirs next to their own team
//	admin     administrator of the public team
//	reader    ordinary member of the public team
//	stranger  a user who belongs to no team
//	lead      owner of the small team crew, where author is a member
//
// author owns the dataset "kb" in crew, and is a member of the public team too.
func newPublicFixture(t *testing.T) fixture {
	t.Helper()
	valid := string(entity.StatusValid)
	account := func(id, nickname string) entity.User {
		return entity.User{ID: id, Nickname: nickname, IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"}
	}
	member := func(id, userID, teamID, role string) entity.UserTenant {
		return entity.UserTenant{ID: id, UserID: userID, TenantID: teamID, Role: role, Status: &valid}
	}
	name := publicteam.Name
	db := openSharingDB(t,
		[]entity.User{
			account("boss", "Boss"), account("admin", "Admin"), account("reader", "Reader"),
			account("stranger", "Stranger"), account("lead", "Lead"), account("author", "Author"),
		},
		[]entity.Tenant{{ID: "boss"}, {ID: publicteam.TeamID, Name: &name}, {ID: "crew"}},
		[]entity.UserTenant{
			member("m-boss-own", "boss", "boss", string(permission.RoleOwner)),
			member("m-boss-public", "boss", publicteam.TeamID, string(permission.RoleOwner)),
			member("m-admin", "admin", publicteam.TeamID, string(permission.RoleAdmin)),
			member("m-reader", "reader", publicteam.TeamID, string(permission.RoleNormal)),
			member("m-author-public", "author", publicteam.TeamID, string(permission.RoleNormal)),
			member("m-lead", "lead", "crew", string(permission.RoleOwner)),
			member("m-author-crew", "author", "crew", string(permission.RoleNormal)),
		},
	)
	dataset := entity.Knowledgebase{
		ID: kbRef.ID, UserID: "author", TenantID: "crew", CreatedBy: "author",
		Name: "Crew knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	return fixture{db: db, service: NewService(db), checker: permission.NewDatabaseChecker(db)}
}

// grantToTheTeam loads the grant that gives the public team the dataset, or
// nil where there is none.
func grantToTheTeam(t *testing.T, f fixture) *entity.ResourceGrant {
	t.Helper()
	var grant entity.ResourceGrant
	err := f.db.Where("resource_kind = ? AND resource_id = ? AND grantee_type = ? AND grantee_id = ?",
		datasetKind, kbRef.ID, entity.GranteeTypeTenant, publicteam.TeamID).Take(&grant).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		t.Fatalf("load the grant to the public team: %v", err)
	}
	return &grant
}

// inbox is the number of applications waiting for the user's decision.
func inbox(t *testing.T, f fixture, userID, scope string) int {
	t.Helper()
	items, err := f.service.Pending(as(context.Background(), userID), scope)
	if err != nil {
		t.Fatalf("pending applications for %s: %v", userID, err)
	}
	return len(items)
}

// A member submits their own dataset to the public team. The administrator
// reviews it, and from then on every member uses it while only its creator
// goes on changing it.
func TestSharingPublicationToThePublicTeam(t *testing.T) {
	f := newPublicFixture(t)
	ctx := context.Background()

	// The public team is never granted by hand: what reaches it is reviewed.
	if _, err := f.service.SetGrant(as(ctx, "author"), datasetKind, kbRef.ID, entity.GranteeTypeTenant, publicteam.TeamID, entity.GrantPermissionUse); !errors.Is(err, ErrPublicTeamGrant) {
		t.Fatalf("a hand-made grant to the public team: error = %v, want %v", err, ErrPublicTeamGrant)
	}

	publication, err := f.service.Apply(as(ctx, "author"), datasetKind, kbRef.ID, entity.PublicationScopePublic, "for everyone")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if publication.Status != entity.PublicationPendingPublic || publication.Scope != entity.PublicationScopePublic {
		t.Fatalf("publication = %+v, want one waiting for the public team's review", publication)
	}

	// Under review nothing is shared yet, and the applicant does not change
	// the dataset the reviewer is about to judge.
	if f.may(ctx, "reader", permission.OperationRead) || f.may(ctx, "author", permission.OperationUpdate) {
		t.Fatalf("a dataset under review is readable by a member or changeable by its creator")
	}
	// The reviewer reads what they judge, and changes nothing of it.
	for _, user := range []string{"boss", "admin"} {
		if !f.may(ctx, user, permission.OperationRead) || f.may(ctx, user, permission.OperationUpdate) {
			t.Fatalf("the reviewer %s wants to read the application and not to change it", user)
		}
	}

	// Its inbox belongs to the owner and the administrators of the public team,
	// and to nobody else.
	for _, tc := range []struct {
		user, scope string
		want        int
	}{
		{"boss", "", 1}, {"boss", entity.PublicationScopePublic, 1}, {"admin", entity.PublicationScopePublic, 1},
		{"boss", entity.PublicationScopeTeam, 0},
		{"reader", "", 0}, {"author", "", 0}, {"lead", "", 0}, {"stranger", "", 0},
	} {
		if got := inbox(t, f, tc.user, tc.scope); got != tc.want {
			t.Fatalf("pending applications for %s in scope %q = %d, want %d", tc.user, tc.scope, got, tc.want)
		}
	}
	// The applicant and the administrator of the applicant's own team do not
	// decide, and a member of the public team does not even reach the dataset.
	// The applicant is answered by name: it is their own application.
	if _, err := f.service.Decide(as(ctx, "author"), publication.ID, true, ""); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("approve as author: error = %v, want %v", err, ErrSelfApproval)
	}
	// P0-2: 来源团队的负责人没有公共审批权——他连这个数据集都够不到。
	if _, err := f.service.Decide(as(ctx, "lead"), publication.ID, true, ""); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("approve as lead: error = %v, want permission denied", err)
	}
	for _, user := range []string{"reader", "stranger"} {
		if _, err := f.service.Decide(as(ctx, user), publication.ID, true, ""); !errors.Is(err, permission.ErrPermissionDenied) {
			t.Fatalf("approve as %s: error = %v, want permission denied", user, err)
		}
	}

	decided, err := f.service.Decide(as(ctx, "admin"), publication.ID, true, "welcome")
	if err != nil {
		t.Fatalf("approve as an administrator of the public team: %v", err)
	}
	if decided.Status != entity.PublicationPublishedPublic || decided.ApprovedByName != "Admin" || decided.ResourceTitle != "Crew knowledge" {
		t.Fatalf("decided = %+v, want published to the public team by Admin", decided)
	}
	grant := grantToTheTeam(t, f)
	if grant == nil || grant.Permission != entity.GrantPermissionUse || grant.GrantedBy != "admin" {
		t.Fatalf("grant to the public team = %+v, want the use the approval gave", grant)
	}

	// Every member uses the dataset. Nobody but its creator changes it: not an
	// ordinary member, and not the owner or the administrator who reviewed it.
	for _, user := range []string{"reader", "admin", "boss"} {
		if !f.may(ctx, user, permission.OperationRead) || !f.may(ctx, user, permission.OperationUse) {
			t.Fatalf("%s wants to read and use a dataset published to the public team", user)
		}
		for _, operation := range []permission.Operation{
			permission.OperationUpdate, permission.OperationDelete, permission.OperationDeleteContent, permission.OperationShare,
		} {
			if f.may(ctx, user, operation) {
				t.Fatalf("%s performs %q on a dataset someone else published to the public team", user, operation)
			}
		}
	}
	if !f.may(ctx, "author", permission.OperationUpdate) {
		t.Fatalf("the creator no longer maintains what they published")
	}
	// Whoever is no member of the public team is left out.
	if f.may(ctx, "stranger", permission.OperationRead) {
		t.Fatalf("a stranger reads a dataset published to the public team")
	}

	// The grant an approval gave stays with the publication: it is neither
	// raised nor taken away by hand.
	// 发布产生的授权被锁死：任何手工改/撤都被拒（新授权校验先拦下协作者规则）。
	if _, err := f.service.SetGrant(as(ctx, "author"), datasetKind, kbRef.ID, entity.GranteeTypeTenant, publicteam.TeamID, entity.GrantPermissionEdit); err == nil {
		t.Fatalf("raise the grant of the publication must be refused")
	}
	if _, err := f.service.RevokeGrant(as(ctx, "author"), datasetKind, kbRef.ID, entity.GranteeTypeTenant, publicteam.TeamID); err == nil {
		t.Fatalf("revoke the grant of the publication must be refused")
	}
	if grant := grantToTheTeam(t, f); grant == nil || grant.Permission != entity.GrantPermissionUse {
		t.Fatalf("grant to the public team = %+v, want the use the approval gave, unchanged", grant)
	}

	mine, err := f.service.Mine(as(ctx, "author"))
	if err != nil || len(mine) != 1 || mine[0].Status != entity.PublicationPublishedPublic {
		t.Fatalf("mine = (%+v, %v), want the application published to the public team", mine, err)
	}

	// Withdrawing takes the use back with the publication.
	if _, err := f.service.Withdraw(as(ctx, "boss"), datasetKind, kbRef.ID); !errors.Is(err, ErrNotApplicant) {
		t.Fatalf("withdraw as the owner of the public team: error = %v, want %v", err, ErrNotApplicant)
	}
	if _, err := f.service.Withdraw(as(ctx, "author"), datasetKind, kbRef.ID); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if grantToTheTeam(t, f) != nil {
		t.Fatalf("the grant to the public team outlived the publication")
	}
	if f.may(ctx, "reader", permission.OperationRead) || f.may(ctx, "admin", permission.OperationRead) || !f.may(ctx, "author", permission.OperationUpdate) {
		t.Fatalf("after the withdrawal members want no access and the creator wants edit back")
	}
	if _, err := f.service.SetGrant(as(ctx, "author"), datasetKind, kbRef.ID, entity.GranteeTypeTenant, publicteam.TeamID, entity.GrantPermissionUse); !errors.Is(err, ErrPublicTeamGrant) {
		t.Fatalf("a hand-made grant after a withdrawal: error = %v, want %v", err, ErrPublicTeamGrant)
	}
}

// A rejected application to the public team leaves the dataset private and
// gives the team nothing.
func TestSharingRejectionToThePublicTeam(t *testing.T) {
	f := newPublicFixture(t)
	ctx := context.Background()
	publication, err := f.service.Apply(as(ctx, "author"), datasetKind, kbRef.ID, entity.PublicationScopePublic, "")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	rejected, err := f.service.Decide(as(ctx, "boss"), publication.ID, false, "not yet")
	if err != nil || rejected.Status != entity.PublicationRejected || rejected.ReviewComment != "not yet" {
		t.Fatalf("reject = (%+v, %v), want rejected with the reviewer's note", rejected, err)
	}
	if grantToTheTeam(t, f) != nil {
		t.Fatalf("a rejected application gave the public team a grant")
	}
	if f.may(ctx, "reader", permission.OperationRead) || !f.may(ctx, "author", permission.OperationUpdate) {
		t.Fatalf("after a rejection the dataset wants to be private and editable again")
	}
	if got := inbox(t, f, "boss", entity.PublicationScopePublic); got != 0 {
		t.Fatalf("pending applications after a rejection = %d, want none", got)
	}
}

// Where there is no public team, nothing is submitted to it.
func TestSharingPublicationNeedsAPublicTeam(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Apply(as(context.Background(), "creator-1"), datasetKind, kbRef.ID, entity.PublicationScopePublic, ""); !errors.Is(err, ErrNoPublicTeam) {
		t.Fatalf("apply without a public team: error = %v, want %v", err, ErrNoPublicTeam)
	}
	if got := inbox(t, f, "admin-1", entity.PublicationScopePublic); got != 0 {
		t.Fatalf("applications to the public team without one = %d, want none", got)
	}
}

// A dataset created inside the public team reaches it by the team publication:
// it waits for the team's owner or an administrator like any other team
// publication, and gives no grant.
func TestSharingAResourceOfThePublicTeamReachesItByTeamPublication(t *testing.T) {
	f := newPublicFixture(t)
	ctx := context.Background()
	valid := string(entity.StatusValid)
	inside := entity.Knowledgebase{
		ID: "kb-inside", UserID: "author", TenantID: publicteam.TeamID, CreatedBy: "author",
		Name: "Inside knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	if err := f.db.Create(&inside).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	// P0-2: 公共团队自己的申请也映射为 public（不跳过审核）。
	applied, err := f.service.Apply(as(ctx, "author"), datasetKind, inside.ID, entity.PublicationScopePublic, "")
	if err != nil || applied.Status != entity.PublicationPendingPublic || applied.Scope != entity.PublicationScopePublic {
		t.Fatalf("an application for a dataset of the public team = (%+v, %v), want one pending to the public team", applied, err)
	}
	if _, err := f.service.Decide(as(ctx, "admin"), applied.ID, true, ""); err != nil {
		t.Fatalf("approve as an administrator of the public team: %v", err)
	}
	ref := permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: inside.ID}
	if err := f.checker.CheckResource(as(ctx, "reader"), ref, permission.OperationRead); err != nil {
		t.Fatalf("a member wants to read a dataset published to the public team: %v", err)
	}
	// P0-2: 公共团队自身的申请映射为 public——批准后带一条对公共团队的 use 授权。
	var grants int64
	if err := f.db.Model(&entity.ResourceGrant{}).Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("grants after a public publication = %d (%v), want exactly the public-team use grant", grants, err)
	}
}

func TestSharingNamedCollaboratorTransfer(t *testing.T) {
	f := newPublicFixture(t)
	ctx := context.Background()
	owner := as(ctx, "author")
	transfer := func() error { return f.service.TransferDataset(owner, datasetKind, kbRef.ID, "lead") }
	if transfer() == nil {
		t.Fatal("transfer without named collaboration")
	}
	grant := func(id string) error {
		_, err := f.service.SetGrant(owner, datasetKind, kbRef.ID, entity.GranteeTypeUser, id, entity.GrantPermissionCollaborate)
		return err
	}
	if grant("stranger") == nil {
		t.Fatal("nonmember granted edit")
	}
	if err := grant("lead"); err != nil {
		t.Fatal(err)
	}
	if !f.may(ctx, "lead", permission.OperationUpdate) {
		t.Fatal("collaborator cannot update")
	}
	if err := transfer(); err != nil {
		t.Fatal(err)
	}
	if !f.may(ctx, "lead", permission.OperationUpdate) || f.may(ctx, "author", permission.OperationUpdate) {
		t.Fatal("ownership not moved")
	}
	if transfer() == nil {
		t.Fatal("old owner can still transfer")
	}
}

func TestTransferPrivateLibraryHistory(t *testing.T) {
	for _, other := range []bool{false, true} {
		name := "sole editor"
		if other {
			name = "last grant removed later"
		}
		t.Run(name, func(t *testing.T) {
			f := newPublicFixture(t)
			owner := as(context.Background(), "author")
			next := permission.WithIdentity(context.Background(), "lead", "crew")
			valid := string(entity.StatusValid)
			for _, d := range []entity.Document{
				{ID: "old", UserID: "author", CreatedBy: "lead", KbID: kbRef.ID},
				{ID: "legacy", CreatedBy: "author", KbID: kbRef.ID},
				{ID: "private", UserID: "reader", CreatedBy: "reader", KbID: kbRef.ID},
				{ID: "unrelated", UserID: "author", CreatedBy: "author", KbID: "other"},
			} {
				d.Status = &valid
				d.ParserConfig = entity.JSONMap{}
				if err := f.db.Create(&d).Error; err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range []string{"mirror", "manual", "shared"} {
				file := entity.File{ID: id, UserID: "author", CreatedBy: "lead", TenantID: "crew", SourceType: string(entity.FileSourceKnowledgebase)}
				if id == "manual" {
					file.SourceType = ""
				}
				if err := f.db.Create(&file).Error; err != nil {
					t.Fatal(err)
				}
				doc := "old"
				if err := f.db.Create(&entity.File2Document{ID: id, FileID: &id, DocumentID: &doc}).Error; err != nil {
					t.Fatal(err)
				}
				if id == "shared" {
					doc = "unrelated"
					if err := f.db.Create(&entity.File2Document{ID: "other", FileID: &id, DocumentID: &doc}).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := f.service.SetGrant(owner, datasetKind, kbRef.ID, entity.GranteeTypeUser, "lead", entity.GrantPermissionCollaborate); err != nil {
				t.Fatal(err)
			}
			if other {
				if _, err := f.service.SetGrant(owner, datasetKind, kbRef.ID, entity.GranteeTypeUser, "reader", entity.GrantPermissionUse); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.service.TransferDataset(owner, datasetKind, kbRef.ID, "lead"); err != nil {
				t.Fatal(err)
			}
			if other {
				if _, err := f.service.RevokeGrant(next, datasetKind, kbRef.ID, entity.GranteeTypeUser, "reader"); err != nil {
					t.Fatal(err)
				}
			}
			ids, err := permission.ListReadableDocumentIDs(next, f.db, []string{kbRef.ID}, []string{"old", "legacy", "private", "unrelated"})
			if err != nil || len(ids) != 2 {
				t.Fatalf("new owner document ids %v, err %v", ids, err)
			}
			for id, want := range map[string]string{"old": "lead", "legacy": "lead", "private": "reader", "unrelated": "author"} {
				var row entity.Document
				if err := f.db.Take(&row, "id = ?", id).Error; err != nil || row.UserID != want || id == "old" && row.CreatedBy != "lead" || id == "legacy" && row.CreatedBy != "author" {
					t.Fatalf("document %s owner %s created by %s error %v", id, row.UserID, row.CreatedBy, err)
				}
			}
			for id, want := range map[string]string{"mirror": "lead", "manual": "author", "shared": "author"} {
				var row entity.File
				if err := f.db.Take(&row, "id = ?", id).Error; err != nil || row.UserID != want || row.CreatedBy != "lead" {
					t.Fatalf("file %s owner %s: %v", id, row.UserID, err)
				}
			}
		})
	}
}

func TestTransferRollsBackOnDocumentError(t *testing.T) {
	f := newPublicFixture(t)
	ctx := as(context.Background(), "author")
	if _, err := f.service.SetGrant(ctx, datasetKind, kbRef.ID, entity.GranteeTypeUser, "lead", entity.GrantPermissionCollaborate); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Migrator().DropTable(&entity.Document{}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.TransferDataset(ctx, datasetKind, kbRef.ID, "lead"); err == nil {
		t.Fatal("transfer must fail if document storage fails")
	}
	var kb entity.Knowledgebase
	var count int64
	if f.db.Take(&kb, "id = ?", kbRef.ID).Error != nil || kb.UserID != "author" || f.db.Model(&entity.ResourceGrant{}).Where("grantee_id = ?", "lead").Count(&count).Error != nil || count != 1 {
		t.Fatal("partial ownership change")
	}
}
