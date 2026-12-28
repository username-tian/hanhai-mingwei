package service

import (
	"strings"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/publicteam"
)

// A user creates a team of their own besides the one every user has. They own
// it from the start, it is listed under its name, they may switch into it, and
// nobody else is in it until invited.
func TestAUserCreatesATeamOfTheirOwn(t *testing.T) {
	db := newPublicTeamDB(t)
	ctx := permission.WithIdentity(t.Context(), "member", "")
	svc := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}
	checker := permission.NewDatabaseChecker(db)

	team, code, err := svc.CreateTeam(ctx, "  市场组  ")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("create a team: code %d, %v", code, err)
	}
	if team.TenantID == "" || team.TenantID == "member" || team.TenantID == publicteam.TeamID || team.Role != TenantRoleOwner || team.Status != entity.TenantMembershipStatusJoined || team.Public {
		t.Fatalf("the team made = %+v, want a team of the user's own that nobody else is in", team)
	}
	var stored entity.Tenant
	// The primary key is bound by a condition: a bare id would be read as SQL.
	if err := db.Where("id = ?", team.TenantID).Take(&stored).Error; err != nil || stored.Name == nil || *stored.Name != "市场组" {
		t.Fatalf("the stored team = %+v (%v), want the name as the user gave it, trimmed", stored, err)
	}
	var owner entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "member", team.TenantID).Take(&owner).Error; err != nil ||
		owner.Role != TenantRoleOwner || membershipStatusOf(owner) != entity.TenantMembershipStatusJoined || owner.InvitedBy != "member" {
		t.Fatalf("the creator in the team = %+v (%v), want its owner from the start", owner, err)
	}
	// Nobody else is in it, and the creator's other teams are as they were.
	if count := membersOfTeam(t, db, team.TenantID); count != 1 {
		t.Fatalf("members of the new team = %d, want the creator alone", count)
	}
	if joined, err := publicteam.Joined(t.Context(), db, "member", publicteam.TeamID); err != nil || joined {
		t.Fatalf("creating a team changed the creator's public team membership = (%v, %v)", joined, err)
	}

	// The team is listed under its name, as the user's own to administer.
	items, err := svc.GetTenantList(ctx)
	if err != nil {
		t.Fatalf("team list: %v", err)
	}
	var listed *TenantListItem
	for _, item := range items {
		if item.TenantID == team.TenantID {
			listed = item
		}
	}
	if listed == nil || listed.Nickname != "市场组" || listed.Role != TenantRoleOwner || listed.Public || listed.UpdateDate != "" || listed.DeltaSeconds != 0 {
		t.Fatalf("the new team in the list = %+v (of %+v), want it under its name", listed, items)
	}
	// The creator may work in it; another user may not.
	if err := svc.SwitchTeam(ctx, team.TenantID); err != nil {
		t.Fatalf("the creator switches into their team: %v", err)
	}
	if err := checker.CheckTenant(ctx, team.TenantID, permission.TenantOwner); err != nil {
		t.Fatalf("the creator does not own their team: %v", err)
	}
	stranger := permission.WithIdentity(t.Context(), "admin-1", "")
	if err := svc.SwitchTeam(stranger, team.TenantID); err == nil {
		t.Fatal("another user switched into a team they are not a member of")
	}
	if err := checker.CheckTenant(stranger, team.TenantID, permission.TenantMember); err == nil {
		t.Fatal("another user is a member of the team")
	}
}

// Once the maker works in the team they made, inviting as the team page does
// lands in that team and in no other. Someone who is not in the team cannot
// invite into it.
func TestTheMakerOfATeamInvitesIntoThatTeamAndNoOther(t *testing.T) {
	db := newPublicTeamDB(t)
	active := "1"
	if err := db.Create(&entity.User{ID: "invitee", Email: "invitee@example.com", Nickname: "invitee", Status: &active}).Error; err != nil {
		t.Fatalf("create the user to be invited: %v", err)
	}
	svc := &TenantService{userTenantDAO: dao.NewUserTenantDAO(), userDAO: dao.NewUserDAO()}
	team, code, err := svc.CreateTeam(permission.WithIdentity(t.Context(), "member", ""), "市场组")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("create a team: code %d, %v", code, err)
	}

	// The session a switch answers with is signed for the team.
	inTeam := permission.WithIdentity(t.Context(), "member", team.TenantID)
	if err := svc.SwitchTeam(inTeam, team.TenantID); err != nil {
		t.Fatalf("the maker switches into their team: %v", err)
	}
	invited, code, err := svc.AddMember(inTeam, team.TenantID, &AddMemberRequest{Email: "invitee@example.com"})
	if err != nil || code != common.CodeSuccess || invited == nil || invited.ID != "invitee" {
		t.Fatalf("the maker invites into their team: code %d, %+v, %v", code, invited, err)
	}
	var invitation entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "invitee", team.TenantID).Take(&invitation).Error; err != nil ||
		membershipStatusOf(invitation) != entity.TenantMembershipStatusInvited || invitation.InvitedBy != "member" || invitation.Role != "" {
		t.Fatalf("the invitation = %+v (%v), want one into the team that was made", invitation, err)
	}
	// Into that team alone: not into the maker's own team or the public team.
	var invitations int64
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ?", "invitee").Count(&invitations).Error; err != nil || invitations != 1 {
		t.Fatalf("the invited user's invitations = %d (%v), want the one", invitations, err)
	}
	if count := membersOfTeam(t, db, team.TenantID); count != 2 {
		t.Fatalf("members of the team after the invitation = %d, want the maker and the one invited", count)
	}

	// Someone who is not in the team cannot invite into it.
	_, code, err = svc.AddMember(permission.WithIdentity(t.Context(), "admin-1", team.TenantID), team.TenantID, &AddMemberRequest{Email: "member@example.com"})
	if err == nil || code != common.CodeForbidden {
		t.Fatalf("a user outside the team invites into it: code %d, %v; want %d", code, err, common.CodeForbidden)
	}
	if count := membersOfTeam(t, db, team.TenantID); count != 2 {
		t.Fatalf("members of the team after a refused invitation = %d, want them unchanged", count)
	}
}

// A team needs a name that fits, and a signed-in user to make it. What is
// refused makes nothing.
func TestATeamIsMadeOnlyOfANameThatFits(t *testing.T) {
	db := newPublicTeamDB(t)
	svc := &TenantService{}
	ctx := permission.WithIdentity(t.Context(), "member", "")
	var before int64
	if err := db.Model(&entity.Tenant{}).Count(&before).Error; err != nil {
		t.Fatalf("count the teams: %v", err)
	}
	for _, name := range []string{"", "   ", strings.Repeat("长", common.TenantNameLimit+1)} {
		if _, code, err := svc.CreateTeam(ctx, name); err == nil || code != common.CodeArgumentError {
			t.Fatalf("create a team named %q: code %d, %v; want %d", name, code, err, common.CodeArgumentError)
		}
	}
	if _, code, err := svc.CreateTeam(t.Context(), "市场组"); err == nil || code != common.CodeUnauthorized {
		t.Fatalf("create a team without a signed-in user: code %d, %v; want %d", code, err, common.CodeUnauthorized)
	}
	// The longest name that fits is taken as it is.
	if _, code, err := svc.CreateTeam(ctx, strings.Repeat("长", common.TenantNameLimit)); err != nil || code != common.CodeSuccess {
		t.Fatalf("create a team with the longest name that fits: code %d, %v", code, err)
	}
	var after int64
	if err := db.Model(&entity.Tenant{}).Count(&after).Error; err != nil || after != before+1 {
		t.Fatalf("teams after refused and taken names = %d of %d, want one more", after, before)
	}
}

// membersOfTeam is how many memberships the team has.
func membersOfTeam(t *testing.T, db *gorm.DB, teamID string) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&entity.UserTenant{}).Where("tenant_id = ?", teamID).Count(&count).Error; err != nil {
		t.Fatalf("count the memberships of the team: %v", err)
	}
	return count
}

func membershipStatusOf(membership entity.UserTenant) string {
	if membership.Status == nil {
		return ""
	}
	return *membership.Status
}
