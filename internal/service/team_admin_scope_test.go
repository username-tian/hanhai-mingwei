//go:build !ee

package service

import (
	"context"
	"errors"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// TestTeamWideSettingsAreForTeamAdmins verifies that what belongs to a team as
// a whole is out of reach for an ordinary member working in it: the keys of the
// service it is traced with, its default skills and its conversation figures.
// In the community edition such a team is one user's own, and those are that
// user's private settings, which a teammate must not read or change.
func TestTeamWideSettingsAreForTeamAdmins(t *testing.T) {
	db := newTeamSwitchDB(t)
	if err := db.AutoMigrate(&entity.TenantLangfuse{}); err != nil {
		t.Fatalf("migrate Langfuse keys: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	admin := entity.UserTenant{ID: "admin-in-a", UserID: "admin", TenantID: "team-a", Role: string(permission.RoleAdmin), Status: &joined}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatalf("create the administrator: %v", err)
	}
	inTeamA := func(userID string) context.Context {
		return permission.WithIdentity(t.Context(), userID, "team-a")
	}
	refused := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, permission.ErrPermissionDenied) {
			t.Fatalf("%s: error = %v, want permission denied", name, err)
		}
	}

	langfuse := newLangfuseServiceForTest(stubLangfuseVerifier{authOK: true, projID: "proj-1", projName: "Project"})
	_, _, _, err := langfuse.GetAPIKey(inTeamA("member"))
	refused("a member read the team's Langfuse keys", err)
	_, _, err = langfuse.SetAPIKey(inTeamA("member"), "sk", "pk", "https://langfuse.example.com")
	refused("a member set the team's Langfuse keys", err)
	_, _, _, err = langfuse.DeleteAPIKey(inTeamA("member"))
	refused("a member deleted the team's Langfuse keys", err)
	if row, err := dao.NewLangfuse().GetByTenantID(t.Context(), dao.DB, "team-a"); err != nil || row != nil {
		t.Fatalf("the team's Langfuse keys = (%v, %v), want none", row, err)
	}

	// The owner and an administrator of the team have them.
	if _, code, err := langfuse.SetAPIKey(inTeamA("owner-a"), "sk", "pk", "https://langfuse.example.com"); err != nil || code != common.CodeSuccess {
		t.Fatalf("the owner set the team's Langfuse keys: (%v, %v)", code, err)
	}
	keys, code, _, err := langfuse.GetAPIKey(inTeamA("admin"))
	if err != nil || code != common.CodeSuccess || keys.SecretKey != "sk" {
		t.Fatalf("an administrator read the team's Langfuse keys: (%+v, %v, %v)", keys, code, err)
	}

	_, err = resolveSkillSpaceTenantID(inTeamA("member"), "default", permission.OperationUse)
	refused("a member reached the team's default skills", err)
	for _, userID := range []string{"owner-a", "admin"} {
		if team, err := resolveSkillSpaceTenantID(inTeamA(userID), "default", permission.OperationUse); err != nil || team != "team-a" {
			t.Fatalf("%s reached the team's default skills: (%q, %v), want team-a", userID, team, err)
		}
	}

	_, err = NewStatsService().GetChatStats(inTeamA("member"), "", "", nil)
	refused("a member read the team's conversation figures", err)
}

// TestChatChannelsAreAddedByTeamAdministrators verifies that connecting a team
// to an outside platform, which runs on a key of the team, is left to the
// owner of the team and its administrators.
func TestChatChannelsAreAddedByTeamAdministrators(t *testing.T) {
	db := setupChatChannelServiceTestDB(t)
	createChatChannelTestAPIKey(t, db, "owner-a")
	joined := entity.TenantMembershipStatusJoined
	admin := entity.UserTenant{ID: "admin-in-a", UserID: "admin", TenantID: "owner-a", Role: string(permission.RoleAdmin), Status: &joined}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatalf("create the administrator: %v", err)
	}
	svc := NewChatChannelService()

	if _, err := svc.CreateChatChannel(serviceTestContext(t, "member", "owner-a", "owner-a"), "channel", "telegram", entity.JSONMap{}, nil, nil); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("a member added a channel to the team: %v, want permission denied", err)
	}
	var count int64
	if err := db.Model(&entity.ChatChannel{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("channels of the team after the member's attempt = %d, %v, want none", count, err)
	}

	for _, userID := range []string{"owner-a", "admin"} {
		channel, err := svc.CreateChatChannel(serviceTestContext(t, userID, "owner-a", "owner-a"), "channel-"+userID, "telegram", entity.JSONMap{}, nil, nil)
		if err != nil {
			t.Fatalf("%s added a channel to the team: %v", userID, err)
		}
		if channel.TenantID != "owner-a" || channel.UserID != userID {
			t.Fatalf("the channel of %s = (%s, %s), want it in owner-a under their name", userID, channel.TenantID, channel.UserID)
		}
	}
}
