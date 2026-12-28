//go:build !ee

package service

import (
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// TestAPIKeyStopsWithItsTeam verifies that an API key is good for the team it
// was issued for and for nothing else: while its user is a member of that team
// it acts there, and once the membership ends it is refused. A session may fall
// back to the personal workspace; a key handed out for one team must not open
// another.
func TestAPIKeyStopsWithItsTeam(t *testing.T) {
	db := newTeamSwitchDB(t)
	if err := db.AutoMigrate(&entity.User{}); err != nil {
		t.Fatalf("migrate users: %v", err)
	}
	accessToken := "member-access-token-0123456789abcdef"
	member := entity.User{ID: "member", Email: "member@example.com", Nickname: "member", AccessToken: &accessToken}
	if err := db.Create(&member).Error; err != nil {
		t.Fatalf("create the user: %v", err)
	}
	invited := entity.TenantMembershipStatusInvited
	invitation := entity.UserTenant{ID: "member-invited-to-c", UserID: "member", TenantID: "team-c", Status: &invited}
	if err := db.Create(&invitation).Error; err != nil {
		t.Fatalf("invite the user to team-c: %v", err)
	}

	ctx := t.Context()
	userID := member.ID
	users := NewUserService()

	// An empty want means the key is refused.
	assertKeyActsIn := func(name, teamID, want string) {
		t.Helper()
		key := &entity.APIToken{UserID: &userID, TenantID: teamID}
		identity, code, err := users.resolveAPITokenIdentity(ctx, key)
		if want == "" {
			if err == nil || code != common.CodeUnauthorized || identity != nil {
				t.Fatalf("%s: the key answered (%v, %v, %v), want it refused", name, identity, code, err)
			}
			return
		}
		if err != nil || code != common.CodeSuccess || identity == nil || identity.TenantID != want {
			t.Fatalf("%s: team = (%v, %v, %v), want %q", name, identity, code, err, want)
		}
	}

	assertKeyActsIn("the team the key was issued for", "team-a", "team-a")
	assertKeyActsIn("another team the user joined", "team-b", "team-b")
	assertKeyActsIn("the user's own team", "member", "member")
	assertKeyActsIn("a team that only invited the user", "team-c", "")
	assertKeyActsIn("a team the user has nothing to do with", "team-d", "")

	// The owner removes the member from team-a: a session would act in the
	// personal workspace from now on, the key for team-a is refused.
	svc := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}
	if code, err := svc.RemoveMember(permission.WithIdentity(ctx, "owner-a", "team-a"), "team-a", "member"); err != nil || code != common.CodeSuccess {
		t.Fatalf("remove the member: (%v, %v)", code, err)
	}
	assertKeyActsIn("the team the user was removed from", "team-a", "")
	assertKeyActsIn("the team the user is still in", "team-b", "team-b")
}
