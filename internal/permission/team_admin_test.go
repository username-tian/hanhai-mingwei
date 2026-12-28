//go:build !enterprise

package permission

import (
	"errors"
	"net/url"
	"testing"

	"hanhai-mingwei/internal/entity"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestTeamAdmin(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserTenant{}); err != nil {
		t.Fatalf("migrate membership table: %v", err)
	}
	valid := string(entity.StatusValid)
	invited := entity.TenantMembershipStatusInvited
	memberships := []entity.UserTenant{
		{ID: "owner", UserID: "owner-1", TenantID: "team-1", Role: string(RoleOwner), Status: &valid},
		{ID: "admin", UserID: "admin-1", TenantID: "team-1", Role: string(RoleAdmin), Status: &valid},
		{ID: "normal", UserID: "member-1", TenantID: "team-1", Role: string(RoleNormal), Status: &valid},
		// An invitation is not a membership, whatever role it carries.
		{ID: "invited", UserID: "invitee-1", TenantID: "team-1", Role: string(RoleAdmin), Status: &invited},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create memberships: %v", err)
	}

	for _, tc := range []struct {
		name     string
		userID   string
		tenantID string
		want     bool
	}{
		{name: "the owner administers the team", userID: "owner-1", tenantID: "team-1", want: true},
		{name: "an admin administers the team", userID: "admin-1", tenantID: "team-1", want: true},
		{name: "an ordinary member does not", userID: "member-1", tenantID: "team-1"},
		{name: "an invitee does not, whatever the invitation says", userID: "invitee-1", tenantID: "team-1"},
		{name: "the owner of one team does not administer another", userID: "owner-1", tenantID: "team-2"},
		{name: "a stranger does not", userID: "stranger-1", tenantID: "team-1"},
		{name: "a user's personal team is their own, membership or not", userID: "user-9", tenantID: "user-9", want: true},
		{name: "the spelling around the ids is forgiven", userID: " owner-1 ", tenantID: " team-1 ", want: true},
		{name: "no user", tenantID: "team-1"},
		{name: "no team", userID: "owner-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := TeamAdmin(t.Context(), db, tc.userID, tc.tenantID)
			if err != nil || got != tc.want {
				t.Fatalf("TeamAdmin(%q, %q) = (%v, %v), want %v", tc.userID, tc.tenantID, got, err, tc.want)
			}
		})
	}

	// A membership that cannot be read is an error, never a "no".
	if _, err := TeamAdmin(t.Context(), nil, "owner-1", "team-1"); !errors.Is(err, ErrSourceUnavailable) {
		t.Errorf("TeamAdmin without a store: error = %v, want %v", err, ErrSourceUnavailable)
	}
	if err := db.Migrator().DropTable(&entity.UserTenant{}); err != nil {
		t.Fatalf("drop the memberships: %v", err)
	}
	if _, err := TeamAdmin(t.Context(), db, "owner-1", "team-1"); err == nil {
		t.Error("TeamAdmin without the membership table: error = nil, want the store's error")
	}
}
