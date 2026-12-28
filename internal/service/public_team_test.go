package service

import (
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/ingestion/testutil"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/publicteam"
)

// newPublicTeamDB is a store with the public team, which the administrator owns
// next to their own team and whose chat model is its default. The model gateway
// runs over the same store, so a model is had the way the server has one.
func newPublicTeamDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testutil.SetupTestDB(t,
		&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}, &entity.File{},
		&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{},
	)
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	name := publicteam.Name
	superuser, active, joined := true, "1", entity.TenantMembershipStatusJoined
	for _, row := range []any{
		&entity.User{ID: "admin-1", Email: "admin@example.com", Nickname: "admin", Status: &active, IsSuperuser: &superuser},
		&entity.User{ID: "member", Email: "member@example.com", Nickname: "member", Status: &active},
		&entity.Tenant{ID: publicteam.TeamID, Name: &name},
		&entity.UserTenant{ID: "admin-owner", UserID: "admin-1", TenantID: "admin-1", Role: "owner", InvitedBy: "admin-1", Status: &joined},
		&entity.UserTenant{ID: "admin-public", UserID: "admin-1", TenantID: publicteam.TeamID, Role: "owner", InvitedBy: "admin-1", Status: &joined, LLMID: "gpt-public@default@OpenAI"},
		&entity.UserTenant{ID: "member-owner", UserID: "member", TenantID: "member", Role: "owner", InvitedBy: "member", Status: &joined},
		&entity.TenantModelProvider{ID: "public-provider", UserID: "admin-1", TenantID: publicteam.TeamID, ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "public-instance", ProviderID: "public-provider", InstanceName: "default", APIKey: "sk-public", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "public-chat", ProviderID: "public-provider", InstanceID: "public-instance", ModelName: "gpt-public", ModelType: int(entity.ModelTypeChat), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	return db
}

// joinPublicTeam makes the user a member of the public team.
func joinPublicTeam(t *testing.T, db *gorm.DB, userID string) {
	t.Helper()
	if err := publicteam.JoinPublic(t.Context(), db, userID); err != nil {
		t.Fatalf("join the public team: %v", err)
	}
}

// The team list marks the public team, for a member and for its owner alike.
// The administrator has it next to their own team and owns both; the public
// team is called by its name, and a team that is a user's own by the user.
func TestTheTeamListNamesThePublicTeam(t *testing.T) {
	db := newPublicTeamDB(t)
	joinPublicTeam(t, db, "member")
	ctx := t.Context()
	svc := &TenantService{userTenantDAO: dao.NewUserTenantDAO()}

	items, err := svc.GetTenantList(permission.WithIdentity(ctx, "member", ""))
	if err != nil {
		t.Fatalf("team list of a member: %v", err)
	}
	public := map[string]bool{}
	for _, item := range items {
		public[item.TenantID] = item.Public
	}
	if len(items) != 2 || !public[publicteam.TeamID] || public["member"] {
		t.Fatalf("teams of a member = %+v, want only the public team marked public", items)
	}

	items, err = svc.GetTenantList(permission.WithIdentity(ctx, "admin-1", ""))
	if err != nil {
		t.Fatalf("team list of the administrator: %v", err)
	}
	public, roles, names := map[string]bool{}, map[string]string{}, map[string]string{}
	for _, item := range items {
		public[item.TenantID], roles[item.TenantID], names[item.TenantID] = item.Public, item.Role, item.Nickname
	}
	if len(items) != 2 || !public[publicteam.TeamID] || public["admin-1"] || roles[publicteam.TeamID] != TenantRoleOwner || roles["admin-1"] != TenantRoleOwner {
		t.Fatalf("teams of the administrator = %+v, want their own team and the public team, both owned", items)
	}
	if names[publicteam.TeamID] != publicteam.Name || names["admin-1"] != "admin" {
		t.Fatalf("team names = %v, want %q for the public team and the administrator's nickname for their own", names, publicteam.Name)
	}
}

// A member whose team sets no default is told the public team's, as the
// team's default: the page then knows a model answers, and nobody has to set
// one. Before joining there is nothing to tell.
func TestAMemberIsToldThePublicTeamsDefaultModels(t *testing.T) {
	db := newPublicTeamDB(t)
	ctx := permission.WithIdentity(t.Context(), "member", "")
	svc := NewUserTenantService()

	items, err := svc.ListDefaultModels(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("defaults before joining = (%+v, %v), want none", items, err)
	}

	joinPublicTeam(t, db, "member")
	items, err = svc.ListDefaultModels(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("defaults of a member = (%+v, %v), want the public team's chat model", items, err)
	}
	if item := items[0]; item.ModelType != "chat" || item.ModelID != "public-chat" || *item.ModelName != "gpt-public" || item.Source != DefaultModelSourceTeam {
		t.Fatalf("default of a member = %+v, want the public team's chat model as the team's default", item)
	}
}

// signUp makes a user's workspace the way signing up does: the user, their own
// team and their root folder in one transaction, which ends by joining the
// public team.
func signUp(t *testing.T, db *gorm.DB, id string) {
	t.Helper()
	status, joined := "1", entity.TenantMembershipStatusJoined
	user := &entity.User{ID: id, Email: id + "@example.com", Nickname: id, Status: &status, IsActive: "1"}
	team := &entity.Tenant{ID: id, Name: &id, Status: &status}
	membership := &entity.UserTenant{ID: id + "-owner", UserID: id, TenantID: id, Role: "owner", InvitedBy: id, Status: &joined}
	root := &entity.File{ID: id + "-root", ParentID: id + "-root", UserID: id, TenantID: id, CreatedBy: id, Name: "/", Type: "folder"}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return createWorkspace(t.Context(), tx, dao.NewTenantDAO(), user, team, membership, root)
	}); err != nil {
		t.Fatalf("sign up %s: %v", id, err)
	}
}

// memberships is how many team memberships the user holds.
func memberships(t *testing.T, db *gorm.DB, userID string) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
		t.Fatalf("count the memberships of %s: %v", userID, err)
	}
	return count
}

// A user who signs up is a member of the public team from the start: what the
// administrator shares there is theirs to use, with no invitation to wait for.
func TestAUserWhoSignsUpJoinsThePublicTeam(t *testing.T) {
	db := newPublicTeamDB(t)
	ctx := permission.WithIdentity(t.Context(), "newcomer", "")
	signUp(t, db, "newcomer")

	joined, err := publicteam.Joined(ctx, db, "newcomer", publicteam.TeamID)
	if err != nil || !joined || memberships(t, db, "newcomer") != 2 {
		t.Fatalf("member of the public team = (%v, %v) with %d memberships, want joined with 2", joined, err, memberships(t, db, "newcomer"))
	}
	items, err := NewUserTenantService().ListDefaultModels(ctx)
	if err != nil || len(items) != 1 || items[0].ModelID != "public-chat" {
		t.Fatalf("defaults of a new user = (%+v, %v), want the public team's chat model", items, err)
	}
}

// Where there is no public team, a user who signs up belongs to their own team
// alone.
func TestAUserWhoSignsUpWithoutAPublicTeamJoinsOnlyTheirOwnTeam(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.User{}, &entity.Tenant{}, &entity.UserTenant{}, &entity.File{})
	signUp(t, db, "newcomer")

	if count := memberships(t, db, "newcomer"); count != 1 {
		t.Fatalf("memberships of a new user = %d, want only their own team", count)
	}
}

// offersPublicChat says how many times a listing holds the public team's chat
// model, by its id and the team it belongs to.
func offersPublicChat(models []map[string]interface{}) int {
	count := 0
	for _, model := range models {
		if model["model_id"] == "public-chat" && model["tenant_id"] == publicteam.TeamID {
			count++
		}
	}
	return count
}

// The models of the public team are offered to its members next to those of
// their own team: a selector then shows the default model's name instead of
// its number, and a member may pick another of them. Before joining there is
// nothing of the public team to see, a listing made for another user carries
// none of it, and a listing of the public team itself holds each model once.
func TestAMemberIsOfferedThePublicTeamsModels(t *testing.T) {
	db := newPublicTeamDB(t)
	// The member's own team, which the listing is made in.
	memberTeam := "产品体验组"
	if err := db.Create(&entity.Tenant{ID: "member", Name: &memberTeam}).Error; err != nil {
		t.Fatalf("create the member's team: %v", err)
	}
	// What a listing reads besides the models.
	if err := db.AutoMigrate(&entity.ModelAllowedUser{}, &entity.ModelQuota{}, &entity.ModelUsage{}); err != nil {
		t.Fatalf("migrate the model tables: %v", err)
	}
	ctx := permission.WithIdentity(t.Context(), "member", "member")
	svc := NewModelProviderService()
	names := func(models []map[string]interface{}) string {
		found := make([]string, 0, len(models))
		for _, model := range models {
			found = append(found, fmt.Sprintf("%v", model["name"]))
		}
		return strings.Join(found, ",")
	}

	before, code, err := svc.ListModelsForUserInTenant(ctx, "", nil, "", "")
	if err != nil || code != common.CodeSuccess || offersPublicChat(before) != 0 {
		t.Fatalf("before joining: (%s, %v, %v), want no model of the public team", names(before), code, err)
	}

	joinPublicTeam(t, db, "member")
	models, code, err := svc.ListModelsForUserInTenant(ctx, "", nil, "", "")
	if err != nil || code != common.CodeSuccess || offersPublicChat(models) != 1 {
		t.Fatalf("as a member: (%s, %v, %v), want the public team's chat model once", names(models), code, err)
	}
	for _, model := range models {
		if model["model_id"] == "public-chat" && model["name"] != "gpt-public" {
			t.Fatalf("the public team's model is offered as %v, want gpt-public", model["name"])
		}
	}
	if chat, code, err := svc.ListModelsForUserInTenant(ctx, "", nil, "", "embedding"); err != nil || code != common.CodeSuccess || offersPublicChat(chat) != 0 {
		t.Fatalf("embedding models of a member: (%s, %v, %v), want the chat model left out", names(chat), code, err)
	}

	forOther, code, err := svc.ListModelsForUserInTenant(ctx, "", nil, "member", "")
	if err != nil || code != common.CodeSuccess || offersPublicChat(forOther) != 0 {
		t.Fatalf("a listing made for another user: (%s, %v, %v), want no model of the public team", names(forOther), code, err)
	}
	inPublic, code, err := svc.ListModelsForUserInTenant(permission.WithIdentity(t.Context(), "member", publicteam.TeamID), publicteam.TeamID, nil, "", "")
	if err != nil || code != common.CodeSuccess || offersPublicChat(inPublic) != 1 {
		t.Fatalf("a listing of the public team: (%s, %v, %v), want its chat model once", names(inPublic), code, err)
	}
}
