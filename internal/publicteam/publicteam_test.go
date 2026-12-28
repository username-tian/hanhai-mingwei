package publicteam_test

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/publicteam"
)

// openTeamDB is a store of users, teams and memberships.
func openTeamDB(t *testing.T) *gorm.DB {
	t.Helper()
	// Team membership requires only SQL. Keep it independent of ingestion,
	// document parsers and the model gateway, including their native libraries.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func createRows(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
}

// seedUser gives a user an account and their own team.
func seedUser(t *testing.T, db *gorm.DB, id string) {
	t.Helper()
	active, joined := "1", entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.User{ID: id, Email: id + "@example.com", Nickname: id, Status: &active},
		&entity.UserTenant{ID: id + "-owner", UserID: id, TenantID: id, Role: "owner", InvitedBy: id, Status: &joined},
	)
}

// seedAdministrator gives the administrator an account and their own team.
func seedAdministrator(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedUser(t, db, "admin-1")
}

// ensurePublicTeam makes the public team and gives it to the administrator.
func ensurePublicTeam(t *testing.T, db *gorm.DB, administratorID string) {
	t.Helper()
	if err := publicteam.Ensure(t.Context(), db, administratorID); err != nil {
		t.Fatalf("ensure the public team: %v", err)
	}
}

func membershipOf(t *testing.T, db *gorm.DB, userID, teamID string) entity.UserTenant {
	t.Helper()
	var membership entity.UserTenant
	// The primary key is bound by a condition: a bare id would be read as SQL.
	if err := db.Where("user_id = ? AND tenant_id = ?", userID, teamID).Take(&membership).Error; err != nil {
		t.Fatalf("load the membership of %s in %s: %v", userID, teamID, err)
	}
	return membership
}

func statusOf(membership entity.UserTenant) string {
	if membership.Status == nil {
		return ""
	}
	return *membership.Status
}

// membersInTeam is how many memberships the public team has, of any status.
func membersInTeam(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&entity.UserTenant{}).Where("tenant_id = ?", publicteam.TeamID).Count(&count).Error; err != nil {
		t.Fatalf("count the memberships of the public team: %v", err)
	}
	return count
}

// Until the public team is made there is none, and a user joins nothing.
func TestThereIsNoPublicTeamUntilItIsMade(t *testing.T) {
	db := openTeamDB(t)
	ctx := t.Context()
	seedUser(t, db, "worker")

	if exists, err := publicteam.Exists(ctx, db); err != nil || exists {
		t.Fatalf("a public team without an administrator = (%v, %v), want none", exists, err)
	}
	if err := publicteam.JoinPublic(ctx, db, "worker"); err != nil {
		t.Fatalf("join without a public team: %v", err)
	}
	if count := membersInTeam(t, db); count != 0 {
		t.Fatalf("memberships in a team that is not there = %d, want none", count)
	}
}

// The public team has one identity that nothing changes: it is the same team
// whoever administers it, and making it again makes nothing new. Its
// administrator owns it next to their own team.
func TestThePublicTeamHasAFixedIdentity(t *testing.T) {
	db := openTeamDB(t)
	ctx := t.Context()
	seedAdministrator(t, db)
	ensurePublicTeam(t, db, "admin-1")

	var team entity.Tenant
	// The primary key is bound by a condition: a bare id would be read as SQL.
	if err := db.Where("id = ?", publicteam.TeamID).Take(&team).Error; err != nil || team.Name == nil || *team.Name != publicteam.Name {
		t.Fatalf("the public team = %+v (%v), want the team named %q", team, err, publicteam.Name)
	}
	if exists, err := publicteam.Exists(ctx, db); err != nil || !exists {
		t.Fatalf("Exists after the team was made = (%v, %v), want true", exists, err)
	}
	owner := membershipOf(t, db, "admin-1", publicteam.TeamID)
	if owner.Role != "owner" || statusOf(owner) != entity.TenantMembershipStatusJoined || owner.InvitedBy != "admin-1" {
		t.Fatalf("the administrator in the public team = role %q status %q, want its owner", owner.Role, statusOf(owner))
	}
	// Their own team stays theirs alone.
	if own := membershipOf(t, db, "admin-1", "admin-1"); own.Role != "owner" {
		t.Fatalf("the administrator's role in their own team = %q, want owner", own.Role)
	}

	// Made again by the same administrator, it is the same team with the same
	// members.
	ensurePublicTeam(t, db, "admin-1")
	if count := membersInTeam(t, db); count != 1 {
		t.Fatalf("memberships in the public team after it was made again = %d, want 1", count)
	}
}

// A public team made after the accounts exist takes every user in at once, as
// ordinary members. A user who is in it already is left as they are, and
// whoever comes without a membership is taken in the next time.
func TestThePublicTeamTakesEveryoneInWhenItIsMade(t *testing.T) {
	db := openTeamDB(t)
	seedAdministrator(t, db)
	seedUser(t, db, "worker")
	seedUser(t, db, "other")
	left := entity.TenantMembershipStatusLeft
	// A membership that ended before the team was made is not taken up again.
	createRows(t, db, &entity.UserTenant{ID: "gone-row", UserID: "gone", TenantID: publicteam.TeamID, InvitedBy: "someone", Role: "", Status: &left})

	ensurePublicTeam(t, db, "admin-1")

	for _, user := range []string{"worker", "other"} {
		membership := membershipOf(t, db, user, publicteam.TeamID)
		if membership.Role != publicteam.RoleMember || statusOf(membership) != entity.TenantMembershipStatusJoined || membership.InvitedBy != publicteam.TeamID {
			t.Fatalf("%s in the public team = role %q status %q invited by %q, want an ordinary member who joined", user, membership.Role, statusOf(membership), membership.InvitedBy)
		}
		if joined, err := publicteam.Joined(t.Context(), db, user, publicteam.TeamID); err != nil || !joined {
			t.Fatalf("Joined(%s) = (%v, %v), want true", user, joined, err)
		}
		// Their own team stays theirs.
		if own := membershipOf(t, db, user, user); own.Role != "owner" {
			t.Fatalf("%s's role in their own team = %q, want owner", user, own.Role)
		}
	}
	if gone := membershipOf(t, db, "gone", publicteam.TeamID); statusOf(gone) != entity.TenantMembershipStatusLeft {
		t.Fatalf("a membership that ended was taken up again: status %q", statusOf(gone))
	}
	// The administrator, two members and the one who left.
	if count := membersInTeam(t, db); count != 4 {
		t.Fatalf("memberships in the public team = %d, want 4", count)
	}

	// A user made after the team joins it as an account is made, and making the
	// team again takes in whoever was missed.
	seedUser(t, db, "late")
	if err := publicteam.JoinPublic(t.Context(), db, "late"); err != nil {
		t.Fatalf("join the public team: %v", err)
	}
	if late := membershipOf(t, db, "late", publicteam.TeamID); late.Role != publicteam.RoleMember {
		t.Fatalf("late in the public team = role %q, want an ordinary member", late.Role)
	}
	seedUser(t, db, "missed")
	ensurePublicTeam(t, db, "admin-1")
	if joined, err := publicteam.Joined(t.Context(), db, "missed", publicteam.TeamID); err != nil || !joined {
		t.Fatalf("a user with no membership after the team was ensured again = (%v, %v), want joined", joined, err)
	}
}

// Where the public team has no owner, the administrator is made its owner,
// whether they held a membership in it or none.
func TestAnOwnerlessPublicTeamIsGivenToTheAdministrator(t *testing.T) {
	db := openTeamDB(t)
	seedAdministrator(t, db)
	seedUser(t, db, "admin-2")
	ensurePublicTeam(t, db, "admin-1")
	// The owner's account is gone, with their memberships.
	if err := db.Where("user_id = ?", "admin-1").Delete(&entity.UserTenant{}).Error; err != nil {
		t.Fatalf("remove the owner: %v", err)
	}

	// An administrator who is a member already is promoted.
	if err := publicteam.JoinPublic(t.Context(), db, "admin-2"); err != nil {
		t.Fatalf("join the public team: %v", err)
	}
	ensurePublicTeam(t, db, "admin-2")
	if owner := membershipOf(t, db, "admin-2", publicteam.TeamID); owner.Role != "owner" || statusOf(owner) != entity.TenantMembershipStatusJoined {
		t.Fatalf("the administrator in the public team = role %q status %q, want its owner", owner.Role, statusOf(owner))
	}

	// An administrator with no membership in it is given the owner's.
	if err := db.Where("user_id = ?", "admin-2").Delete(&entity.UserTenant{}).Error; err != nil {
		t.Fatalf("remove the owner: %v", err)
	}
	seedUser(t, db, "admin-3")
	ensurePublicTeam(t, db, "admin-3")
	if owner := membershipOf(t, db, "admin-3", publicteam.TeamID); owner.Role != "owner" {
		t.Fatalf("the administrator in the public team = role %q, want its owner", owner.Role)
	}
	// Where the team has an owner, another administrator takes nothing.
	ensurePublicTeam(t, db, "admin-1")
	if owner := membershipOf(t, db, "admin-3", publicteam.TeamID); owner.Role != "owner" {
		t.Fatalf("the owner changed although the team had one: %+v", owner)
	}
}

// A user joins the public team as an ordinary member at once: no invitation,
// nothing to accept. Joining again changes nothing, and a membership that
// ended is taken up again.
func TestAUserJoinsThePublicTeamAtOnce(t *testing.T) {
	db := openTeamDB(t)
	seedAdministrator(t, db)
	ensurePublicTeam(t, db, "admin-1")
	ctx := t.Context()
	seedUser(t, db, "worker")

	if err := publicteam.JoinPublic(ctx, db, "worker"); err != nil {
		t.Fatalf("join the public team: %v", err)
	}
	membership := membershipOf(t, db, "worker", publicteam.TeamID)
	if membership.Role != publicteam.RoleMember || statusOf(membership) != entity.TenantMembershipStatusJoined || membership.InvitedBy != publicteam.TeamID {
		t.Fatalf("membership = role %q status %q invited by %q, want an ordinary member who joined", membership.Role, statusOf(membership), membership.InvitedBy)
	}
	if joined, err := publicteam.Joined(ctx, db, "worker", publicteam.TeamID); err != nil || !joined {
		t.Fatalf("Joined = (%v, %v), want true", joined, err)
	}

	if err := publicteam.JoinPublic(ctx, db, "worker"); err != nil {
		t.Fatalf("join again: %v", err)
	}
	if count := membersInTeam(t, db); count != 2 {
		t.Fatalf("memberships in the public team = %d, want the owner and the user", count)
	}

	// Removed from the team, the user is a member again on the next join.
	if err := db.Model(&entity.UserTenant{}).Where("id = ?", membership.ID).Updates(map[string]any{"status": entity.TenantMembershipStatusRemoved, "role": ""}).Error; err != nil {
		t.Fatalf("end the membership: %v", err)
	}
	if err := publicteam.JoinPublic(ctx, db, "worker"); err != nil {
		t.Fatalf("rejoin the public team: %v", err)
	}
	membership = membershipOf(t, db, "worker", publicteam.TeamID)
	if membership.Role != publicteam.RoleMember || statusOf(membership) != entity.TenantMembershipStatusJoined {
		t.Fatalf("membership after rejoining = role %q status %q, want an ordinary member who joined", membership.Role, statusOf(membership))
	}
	// The administrator of the public team keeps owning it.
	if err := publicteam.JoinPublic(ctx, db, "admin-1"); err != nil {
		t.Fatalf("the administrator joins the team they own: %v", err)
	}
	if owner := membershipOf(t, db, "admin-1", publicteam.TeamID); owner.Role != "owner" {
		t.Fatalf("the administrator's role = %q, want owner", owner.Role)
	}
}
