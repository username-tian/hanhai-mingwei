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

package permission

import (
	"context"
	"net/url"
	"slices"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

type teamContextFixture struct {
	db      *gorm.DB
	checker *Checker
}

// newTeamContextFixture is two teams as a switched session meets them:
//
//	owner-a  owns team-a, keeps a private dataset there and configured its model
//	owner-b  owns team-b and keeps a private dataset there
//	member   ordinary member of team-a and of team-b, with a private dataset in team-a
//	outsider belongs to neither team
//
// Each owner published one dataset to their own team, and owner-b granted
// member a private one.
func newTeamContextFixture(t *testing.T) teamContextFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	models := []interface{}{
		&entity.Knowledgebase{}, &entity.UserTenant{}, &entity.ResourceGrant{}, &entity.ResourcePublication{},
		&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{},
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}
	valid := string(entity.StatusValid)
	for _, membership := range []entity.UserTenant{
		{ID: "owner-in-a", UserID: "owner-a", TenantID: "team-a", Role: string(RoleOwner), Status: &valid},
		{ID: "owner-in-b", UserID: "owner-b", TenantID: "team-b", Role: string(RoleOwner), Status: &valid},
		{ID: "member-in-a", UserID: "member", TenantID: "team-a", Role: string(RoleNormal), Status: &valid},
		{ID: "member-in-b", UserID: "member", TenantID: "team-b", Role: string(RoleNormal), Status: &valid},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	for _, dataset := range []entity.Knowledgebase{
		{ID: "owner-private", UserID: "owner-a", TenantID: "team-a", CreatedBy: "owner-a", Name: "Owner notes", Permission: string(entity.TenantPermissionMe), Status: &valid},
		{ID: "member-private", UserID: "member", TenantID: "team-a", CreatedBy: "member", Name: "Member notes", Permission: string(entity.TenantPermissionMe), Status: &valid},
		{ID: "shared-a", UserID: "owner-a", TenantID: "team-a", CreatedBy: "owner-a", Name: "Team A knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid},
		{ID: "shared-b", UserID: "owner-b", TenantID: "team-b", CreatedBy: "owner-b", Name: "Team B knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid},
		{ID: "granted-b", UserID: "owner-b", TenantID: "team-b", CreatedBy: "owner-b", Name: "Granted knowledge", Permission: string(entity.TenantPermissionMe), Status: &valid},
	} {
		if err := db.Create(&dataset).Error; err != nil {
			t.Fatalf("create dataset %q: %v", dataset.ID, err)
		}
	}
	for _, publication := range []entity.ResourcePublication{
		{ID: "publication-a", ResourceKind: string(ResourceKindDataset), ResourceID: "shared-a", TenantID: "team-a", Status: entity.PublicationPublishedTeam, AppliedBy: "owner-a"},
		{ID: "publication-b", ResourceKind: string(ResourceKindDataset), ResourceID: "shared-b", TenantID: "team-b", Status: entity.PublicationPublishedTeam, AppliedBy: "owner-b"},
	} {
		if err := db.Create(&publication).Error; err != nil {
			t.Fatalf("create publication %q: %v", publication.ID, err)
		}
	}
	grant := entity.ResourceGrant{
		ID: "grant-to-member", ResourceKind: string(ResourceKindDataset), ResourceID: "granted-b",
		GranteeType: entity.GranteeTypeUser, GranteeID: "member", Permission: entity.GrantPermissionView, GrantedBy: "owner-b",
	}
	if err := db.Create(&grant).Error; err != nil {
		t.Fatalf("create grant: %v", err)
	}
	// The model owner-a configured is team-a's: every member may call it.
	for _, row := range []interface{}{
		&entity.TenantModelProvider{ID: "provider-a", TenantID: "team-a", UserID: "owner-a", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-a", ProviderID: "provider-a", InstanceName: "team"},
		&entity.TenantModel{ID: "model-a", ModelName: "gpt-4o", ProviderID: "provider-a", InstanceID: "instance-a", ModelType: int(entity.ModelTypeChat), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	return teamContextFixture{db: db, checker: newCommunityDatabaseChecker(db)}
}

// inTeam is the context of a session signed for team.
func inTeam(userID, team string) context.Context {
	return WithSession(context.Background(), userID, team)
}

func datasetRef(id string) ResourceRef {
	return ResourceRef{Kind: ResourceKindDataset, ID: id}
}

// listedDatasets are the datasets the dataset list shows the caller.
func (f teamContextFixture) listedDatasets(t *testing.T, ctx context.Context) []string {
	t.Helper()
	scope, err := f.checker.QueryScope(ctx, ScopeQuery{Kind: ResourceKindDataset, Operation: OperationRead})
	if err != nil {
		t.Fatalf("dataset list scope: %v", err)
	}
	var listed []entity.Knowledgebase
	if err := scope.Apply(f.db.WithContext(ctx)).Order("id ASC").Find(&listed).Error; err != nil {
		t.Fatalf("list datasets: %v", err)
	}
	ids := make([]string, 0, len(listed))
	for _, dataset := range listed {
		ids = append(ids, dataset.ID)
	}
	return ids
}

// TestTeamContextSeparatesSharedModelsFromPrivateData is the access table of a
// session that names a team. The team decides whose models its user may call
// and which rules apply to them; it never decides which data they may read. A
// private dataset stays its owner's alone, be the reader a teammate or the
// owner of the whole team, and using a team's model is no way to reach the
// private data of whoever configured it.
func TestTeamContextSeparatesSharedModelsFromPrivateData(t *testing.T) {
	f := newTeamContextFixture(t)
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		ref       ResourceRef
		operation Operation
		allowed   bool
	}{
		// A member working in team-a.
		{name: "reads what the team published", ctx: inTeam("member", "team-a"), ref: datasetRef("shared-a"), operation: OperationRead, allowed: true},
		{name: "does not change what the team published", ctx: inTeam("member", "team-a"), ref: datasetRef("shared-a"), operation: OperationUpdate},
		{name: "keeps their own private dataset", ctx: inTeam("member", "team-a"), ref: datasetRef("member-private"), operation: OperationUpdate, allowed: true},
		{name: "reads what another team granted them", ctx: inTeam("member", "team-a"), ref: datasetRef("granted-b"), operation: OperationRead, allowed: true},
		{name: "uses the model the team configured", ctx: inTeam("member", "team-a"), ref: ResourceRef{Kind: ResourceKindModel, ID: "model-a"}, operation: OperationUse, allowed: true},
		{name: "reads the team's model configuration", ctx: inTeam("member", "team-a"), ref: ResourceRef{Kind: ResourceKindModelProvider, ID: "provider-a"}, operation: OperationRead, allowed: true},
		{name: "does not read the private dataset of the team's owner", ctx: inTeam("member", "team-a"), ref: datasetRef("owner-private"), operation: OperationRead},
		{name: "does not change the team's model configuration", ctx: inTeam("member", "team-a"), ref: ResourceRef{Kind: ResourceKindModelProvider, ID: "provider-a"}, operation: OperationUpdate},

		// The owner of team-a, in their own team: the model configuration is
		// theirs, a member's private dataset is not.
		{name: "owner reads their own private dataset", ctx: inTeam("owner-a", "team-a"), ref: datasetRef("owner-private"), operation: OperationRead, allowed: true},
		{name: "owner changes the model configuration", ctx: inTeam("owner-a", "team-a"), ref: ResourceRef{Kind: ResourceKindModelProvider, ID: "provider-a"}, operation: OperationUpdate, allowed: true},
		{name: "owner does not read a member's private dataset", ctx: inTeam("owner-a", "team-a"), ref: datasetRef("member-private"), operation: OperationRead},
		{name: "owner of team-a does not reach team-b", ctx: inTeam("owner-a", "team-a"), ref: datasetRef("shared-b"), operation: OperationRead},
		{name: "owner of team-b does not reach team-a", ctx: inTeam("owner-b", "team-b"), ref: datasetRef("shared-a"), operation: OperationRead},
		{name: "owner of team-b does not use team-a's model", ctx: inTeam("owner-b", "team-b"), ref: ResourceRef{Kind: ResourceKindModel, ID: "model-a"}, operation: OperationUse},

		// A session cannot widen anyone's reach: naming a team is no membership.
		{name: "a stranger naming team-a reads nothing", ctx: inTeam("outsider", "team-a"), ref: datasetRef("shared-a"), operation: OperationRead},
		{name: "a stranger naming team-a uses no model of it", ctx: inTeam("outsider", "team-a"), ref: ResourceRef{Kind: ResourceKindModel, ID: "model-a"}, operation: OperationUse},
		{name: "a member naming a team of their own changes nothing private", ctx: inTeam("member", "team-a"), ref: datasetRef("owner-private"), operation: OperationDelete},
	} {
		if got := f.checker.CheckResource(tc.ctx, tc.ref, tc.operation) == nil; got != tc.allowed {
			t.Fatalf("%s: allowed = %v, want %v", tc.name, got, tc.allowed)
		}
	}

	// The list shows a member what they may open, and nothing private of
	// anybody else, whichever team the session names.
	want := []string{"granted-b", "member-private", "shared-a", "shared-b"}
	if got := f.listedDatasets(t, inTeam("member", "team-a")); !slices.Equal(got, want) {
		t.Fatalf("member's list in team-a = %v, want %v", got, want)
	}
	if got := f.listedDatasets(t, inTeam("owner-a", "team-a")); slices.Contains(got, "member-private") {
		t.Fatalf("the team owner's list shows a member's private dataset: %v", got)
	}
}

// TestTeamAccessEndsWithTheMembership verifies that leaving a team ends the
// access it gave with the next request, session or no session, and that a
// revoked grant ends with the revoke.
func TestTeamAccessEndsWithTheMembership(t *testing.T) {
	f := newTeamContextFixture(t)
	memberInA := inTeam("member", "team-a")

	// The session still names team-a after the member left it.
	if err := f.db.Model(&entity.UserTenant{}).Where("id = ?", "member-in-a").
		Updates(map[string]interface{}{"status": entity.TenantMembershipStatusRemoved, "role": ""}).Error; err != nil {
		t.Fatalf("remove the membership: %v", err)
	}
	for _, tc := range []struct {
		name string
		ref  ResourceRef
	}{
		{"the team's publication", datasetRef("shared-a")},
		{"the team's model", ResourceRef{Kind: ResourceKindModel, ID: "model-a"}},
	} {
		if f.checker.CheckResource(memberInA, tc.ref, OperationRead) == nil || f.checker.CheckResource(memberInA, tc.ref, OperationUse) == nil {
			t.Fatalf("a former member still reaches %s", tc.name)
		}
	}
	// What is the member's own, and what other teams give them, stays.
	if f.checker.CheckResource(memberInA, datasetRef("member-private"), OperationUpdate) != nil {
		t.Fatal("a former member lost their own private dataset")
	}
	if f.checker.CheckResource(memberInA, datasetRef("shared-b"), OperationRead) != nil {
		t.Fatal("leaving team-a cost the member team-b")
	}
	want := []string{"granted-b", "member-private", "shared-b"}
	if got := f.listedDatasets(t, memberInA); !slices.Equal(got, want) {
		t.Fatalf("former member's list = %v, want %v", got, want)
	}

	// A revoked grant is gone with the revoke.
	if err := f.db.Where("id = ?", "grant-to-member").Delete(&entity.ResourceGrant{}).Error; err != nil {
		t.Fatalf("revoke the grant: %v", err)
	}
	if f.checker.CheckResource(memberInA, datasetRef("granted-b"), OperationRead) == nil {
		t.Fatal("a revoked grant still admits its former grantee")
	}
}
