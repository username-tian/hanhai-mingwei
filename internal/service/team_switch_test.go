//go:build !ee

package service

import (
	"errors"
	"net/url"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// newTeamSwitchDB is the membership table of the team switch tests:
//
//	owner-a  owns team-a   owner-b owns team-b
//	member   joined team-a and team-b
//	invitee  was invited to team-a and has not accepted
func newTeamSwitchDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserTenant{}); err != nil {
		t.Fatalf("migrate memberships: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	invited := entity.TenantMembershipStatusInvited
	for _, membership := range []entity.UserTenant{
		{ID: "owner-in-a", UserID: "owner-a", TenantID: "team-a", Role: string(permission.RoleOwner), Status: &joined},
		{ID: "owner-in-b", UserID: "owner-b", TenantID: "team-b", Role: string(permission.RoleOwner), Status: &joined},
		{ID: "member-in-a", UserID: "member", TenantID: "team-a", Role: string(permission.RoleNormal), Status: &joined},
		{ID: "member-in-b", UserID: "member", TenantID: "team-b", Role: string(permission.RoleNormal), Status: &joined},
		{ID: "invitee-in-a", UserID: "invitee", TenantID: "team-a", Status: &invited},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	return db
}

// TestSignedTeamIsKeptOnlyWhileTheMembershipIsJoined verifies what a session
// signed for a team resolves to: the team while the user is a joined member,
// and the user's own team the moment that membership is gone.
func TestSignedTeamIsKeptOnlyWhileTheMembershipIsJoined(t *testing.T) {
	newTeamSwitchDB(t)
	ctx := t.Context()
	member := &entity.User{ID: "member"}

	for _, tc := range []struct {
		name     string
		user     *entity.User
		tenantID string
		want     string
	}{
		{name: "a session signed for no team", user: member, tenantID: "  ", want: ""},
		{name: "a team the user joined", user: member, tenantID: " team-a ", want: "team-a"},
		{name: "the user's own team", user: &entity.User{ID: "owner-a"}, tenantID: "owner-a", want: "owner-a"},
		{name: "a team that only invited the user", user: &entity.User{ID: "invitee"}, tenantID: "team-a", want: ""},
		{name: "a team the user has nothing to do with", user: member, tenantID: "team-c", want: ""},
	} {
		got, err := resolveUserAuthTenant(ctx, tc.user, tc.tenantID)
		if err != nil || got != tc.want {
			t.Fatalf("%s: team = (%q, %v), want %q", tc.name, got, err, tc.want)
		}
	}

	// The team of a request is checked again when it is used.
	inTeamA := permission.WithIdentity(ctx, "member", "team-a")
	if got, err := requireCurrentTenantID(inTeamA); err != nil || got != "team-a" {
		t.Fatalf("current team of a member = (%q, %v), want team-a", got, err)
	}
	if got, err := requireCurrentTenantID(permission.WithIdentity(ctx, "member", "")); err != nil || got != "member" {
		t.Fatalf("current team signed for none = (%q, %v), want the user's own", got, err)
	}

	// The owner removes the member: the session still names team-a, and from
	// the next request on it is the user's own team.
	svc := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}
	if code, err := svc.RemoveMember(permission.WithIdentity(ctx, "owner-a", "team-a"), "team-a", "member"); err != nil || code != common.CodeSuccess {
		t.Fatalf("remove the member: (%v, %v)", code, err)
	}
	if got, err := resolveUserAuthTenant(ctx, member, "team-a"); err != nil || got != "" {
		t.Fatalf("team after removal = (%q, %v), want the user's own", got, err)
	}
	if _, err := requireCurrentTenantID(inTeamA); !errors.Is(err, permission.ErrMembershipNotFound) {
		t.Fatalf("current team after removal: error = %v, want membership not found", err)
	}
	// The other team of the same user is untouched.
	if got, err := resolveUserAuthTenant(ctx, member, "team-b"); err != nil || got != "team-b" {
		t.Fatalf("team-b after leaving team-a = (%q, %v), want team-b", got, err)
	}
}

// TestSwitchTeamAdmitsJoinedMembersOnly verifies whom a team switch admits:
// a joined member and the owner of the team, nobody else.
func TestSwitchTeamAdmitsJoinedMembersOnly(t *testing.T) {
	newTeamSwitchDB(t)
	svc := &TenantService{}
	ctx := t.Context()

	for _, tc := range []struct {
		name   string
		userID string
		teamID string
		want   error
	}{
		{name: "a team the user joined", userID: "member", teamID: "team-a"},
		{name: "the user's own team", userID: "owner-a", teamID: "owner-a"},
		{name: "a team that only invited the user", userID: "invitee", teamID: "team-a", want: permission.ErrMembershipNotFound},
		{name: "another user's team", userID: "member", teamID: "owner-b", want: permission.ErrMembershipNotFound},
		{name: "no team", userID: "member", teamID: " ", want: permission.ErrInvalidPermission},
		{name: "nobody", teamID: "team-a", want: permission.ErrUnauthenticated},
	} {
		if err := svc.SwitchTeam(permission.WithIdentity(ctx, tc.userID, ""), tc.teamID); !errors.Is(err, tc.want) {
			t.Fatalf("%s: error = %v, want %v", tc.name, err, tc.want)
		}
	}
}
