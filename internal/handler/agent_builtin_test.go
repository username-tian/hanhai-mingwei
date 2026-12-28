package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"
)

// runScopeRecordingRunner records the knowledge bases and the model override
// the chat handler put into the run context before delegating to the stubbed
// runner.
type runScopeRecordingRunner struct {
	stubChatRunner
	kbIDs []string
	llmID string
}

func (r *runScopeRecordingRunner) RunAgent(ctx context.Context, canvasID, sessionID, version string, userInput any, files []map[string]interface{}) (<-chan canvas.RunEvent, error) {
	r.kbIDs = service.AgentKbIDsFromContext(ctx)
	r.llmID = service.AgentLlmIDFromContext(ctx)
	return r.stubChatRunner.RunAgent(ctx, canvasID, sessionID, version, userInput, files)
}

func TestAgentChatCompletionsPassesKbIDsToRunContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want []string
	}{
		{"selected", `{"agent_id":"a1","stream":true,"query":"hi","kb_ids":["kb-1","kb-2"]}`, []string{"kb-1", "kb-2"}},
		{"none", `{"agent_id":"a1","stream":true,"query":"hi","kb_ids":[]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("user", &entity.User{ID: "u1"})
			c.Set("user_id", "u1")

			runner := &runScopeRecordingRunner{}
			runner.events = []canvas.RunEvent{{Type: "done"}}
			(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)

			if !reflect.DeepEqual(runner.kbIDs, tc.want) {
				t.Fatalf("run context kb ids = %v, want %v", runner.kbIDs, tc.want)
			}
		})
	}
}

func TestAgentChatCompletionsPassesLlmIDToRunContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"selected", `{"agent_id":"a1","stream":true,"query":"hi","llm_id":"qwen72b@OpenAI"}`, "qwen72b@OpenAI"},
		{"omitted", `{"agent_id":"a1","stream":true,"query":"hi"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("user", &entity.User{ID: "u1"})
			c.Set("user_id", "u1")

			runner := &runScopeRecordingRunner{}
			runner.events = []canvas.RunEvent{{Type: "done"}}
			(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)

			if runner.llmID != tc.want {
				t.Fatalf("run context llm id = %q, want %q", runner.llmID, tc.want)
			}
		})
	}
}

// builtinHomeRequest builds an authenticated GET request for the built-in
// home assistant on top of the dao.DB installed by
// setupGinContextWithUserAndDB.
func builtinHomeRequest() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/agents/builtin/home", nil)
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("user_id", "user-1")
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "user-1"))
	return c, w
}

func TestGetBuiltinHomeAgentCreatesOnceAndReturnsDetail(t *testing.T) {
	_, _, db := setupGinContextWithUserAndDB(t, http.MethodGet, "/api/v1/agents/builtin/home")
	// The auth middleware guarantees an active tenant membership; the handler
	// test DB only creates the table, so add the requester's row by hand.
	status := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{
		ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &status,
	}).Error; err != nil {
		t.Fatalf("create tenant membership: %v", err)
	}
	h := NewAgentHandler(t.Context(), service.NewAgentService(), nil)

	type detail struct {
		Code int `json:"code"`
		Data struct {
			ID             string  `json:"id"`
			Title          *string `json:"title"`
			CanvasCategory string  `json:"canvas_category"`
			Permission     string  `json:"permission"`
		} `json:"data"`
	}
	get := func() detail {
		c, w := builtinHomeRequest()
		h.GetBuiltinHomeAgent(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
		var resp detail
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.Code != int(common.CodeSuccess) {
			t.Fatalf("response code = %d: %s", resp.Code, w.Body.String())
		}
		return resp
	}

	first := get()
	if len(first.Data.ID) != 32 || first.Data.Title == nil || *first.Data.Title != "智能助手" {
		t.Fatalf("built-in detail = id %q, title %v", first.Data.ID, first.Data.Title)
	}
	if first.Data.CanvasCategory != entity.CanvasCategoryBuiltinHome || first.Data.Permission != string(entity.TenantPermissionTeam) {
		t.Fatalf("built-in category/permission = %q/%q", first.Data.CanvasCategory, first.Data.Permission)
	}
	var count int64
	if err := db.Model(&entity.UserCanvas{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("stored canvases = %d, %v; want 1", count, err)
	}
	if second := get(); second.Data.ID != first.Data.ID {
		t.Fatalf("second GET returned canvas %q, want %q", second.Data.ID, first.Data.ID)
	}
}

func TestMapAgentErrorBuiltinAgentReadOnly(t *testing.T) {
	code, _ := mapAgentError(service.ErrBuiltinAgentReadOnly)
	if code != common.CodeArgumentError {
		t.Fatalf("code = %d, want %d", code, common.CodeArgumentError)
	}
}

func TestMapAgentErrorBuiltinAgentRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want common.ErrorCode
	}{
		{"not a team administrator", service.ErrBuiltinAgentNotAdmin, common.CodeForbidden},
		{"request carries a definition", service.ErrBuiltinAgentDefinition, common.CodeArgumentError},
		{"the active version of a built-in app", service.ErrBuiltinAppVersionActive, common.CodeArgumentError},
		{"a snapshot that was not released", service.ErrBuiltinAppVersionNotReleased, common.CodeArgumentError},
	} {
		if code, _ := mapAgentError(tc.err); code != tc.want {
			t.Fatalf("%s: code = %d, want %d", tc.name, code, tc.want)
		}
	}
}

// builtinAppIDsOf lists the tenant's built-in apps as their owner and returns
// their ids, in order.
func builtinAppIDsOf(t *testing.T, h *AgentHandler) []string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/agents/builtin/apps", nil)
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("user_id", "user-1")
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), "user-1", "user-1"))
	h.ListBuiltinApps(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Code common.ErrorCode `json:"code"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Code != common.CodeSuccess || len(resp.Data) == 0 {
		t.Fatalf("response code = %d over %d apps: %s", resp.Code, len(resp.Data), w.Body.String())
	}
	ids := make([]string, 0, len(resp.Data))
	for _, app := range resp.Data {
		ids = append(ids, app.ID)
	}
	return ids
}

func TestPublishBuiltinAgentRefusesWhatIsNotItsToRelease(t *testing.T) {
	_, _, db := setupGinContextWithUserAndDB(t, http.MethodPost, "/api/v1/agents/app/publish")
	// The auth middleware guarantees an active tenant membership; the handler
	// test DB only creates the table, so add the owner's and a member's rows
	// by hand.
	status := entity.TenantMembershipStatusJoined
	memberships := []entity.UserTenant{
		{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &status},
		{ID: "user-tenant-2", UserID: "user-2", TenantID: "user-1", Role: string(permission.RoleNormal), Status: &status},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create tenant memberships: %v", err)
	}
	h := NewAgentHandler(t.Context(), service.NewAgentService(), nil)
	appID := builtinAppIDsOf(t, h)[0]

	publish := func(userID, body string) common.ErrorCode {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/app/publish", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "canvas_id", Value: appID}}
		c.Set("user", &entity.User{ID: userID})
		c.Set("user_id", userID)
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, "user-1"))
		h.PublishAgent(c)
		var resp struct {
			Code common.ErrorCode `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: decode response: %v", userID, err)
		}
		return resp.Code
	}

	for _, tc := range []struct {
		name string
		userID, body string
		want        common.ErrorCode
	}{
		{"member", "user-2", `{}`, common.CodeForbidden},
		{"owner carrying a definition", "user-1", `{"dsl":{"components":{}}}`, common.CodeArgumentError},
		{"owner carrying a title", "user-1", `{"title":"renamed"}`, common.CodeArgumentError},
	} {
		if code := publish(tc.userID, tc.body); code != tc.want {
			t.Fatalf("%s: code = %d, want %d", tc.name, code, tc.want)
		}
	}

	// Nothing of the app the whole team shares was released or changed.
	var versions, released int64
	if err := db.Model(&entity.UserCanvasVersion{}).Count(&versions).Error; err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if err := db.Model(&entity.UserCanvas{}).Where("release = ?", true).Count(&released).Error; err != nil {
		t.Fatalf("count released canvases: %v", err)
	}
	if versions != 0 || released != 0 {
		t.Fatalf("versions = %d and released canvases = %d, want none", versions, released)
	}
	var app entity.UserCanvas
	if err := db.Where("id = ?", appID).Take(&app).Error; err != nil {
		t.Fatalf("reload the app: %v", err)
	}
	if app.Title == nil || *app.Title != "制度问答" {
		t.Fatalf("app title = %v, want the built-in one", app.Title)
	}
}

// builtinAppReleaseAccess is the id, release right and active version of one
// listed app.
type builtinAppReleaseAccess struct {
	ID              string  `json:"id"`
	CanRelease      bool    `json:"can_release"`
	ActiveVersionID *string `json:"active_version_id"`
}

// listBuiltinReleasableAppsAs lists the tenant's built-in apps as userID and
// reports, in order, which of them that user may release.
func listBuiltinReleasableAppsAs(t *testing.T, h *AgentHandler, userID string) []builtinAppReleaseAccess {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/agents/builtin/apps", nil)
	c.Set("user", &entity.User{ID: userID})
	c.Set("user_id", userID)
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, "user-1"))
	h.ListBuiltinApps(c)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: status = %d: %s", userID, w.Code, w.Body.String())
	}
	var resp struct {
		Code common.ErrorCode          `json:"code"`
		Data []builtinAppReleaseAccess `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%s: decode response: %v", userID, err)
	}
	if resp.Code != common.CodeSuccess {
		t.Fatalf("%s: response code = %d: %s", userID, resp.Code, w.Body.String())
	}
	return resp.Data
}

func TestListBuiltinAppsSaysWhoMayRelease(t *testing.T) {
	_, _, db := setupGinContextWithUserAndDB(t, http.MethodGet, "/api/v1/agents/builtin/apps")
	// The auth middleware guarantees an active tenant membership; the handler
	// test DB only creates the table, so add the memberships by hand.
	status := entity.TenantMembershipStatusJoined
	memberships := []entity.UserTenant{
		{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &status},
		{ID: "user-tenant-2", UserID: "user-2", TenantID: "user-1", Role: string(permission.RoleAdmin), Status: &status},
		{ID: "user-tenant-3", UserID: "user-3", TenantID: "user-1", Role: string(permission.RoleNormal), Status: &status},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create tenant memberships: %v", err)
	}
	h := NewAgentHandler(t.Context(), service.NewAgentService(), nil)

	owner := listBuiltinReleasableAppsAs(t, h, "user-1")
	admin := listBuiltinReleasableAppsAs(t, h, "user-2")
	member := listBuiltinReleasableAppsAs(t, h, "user-3")
	if len(owner) == 0 || len(admin) != len(owner) || len(member) != len(owner) {
		t.Fatalf("apps listed for owner/administrator/member = %d/%d/%d, want the same apps for all", len(owner), len(admin), len(member))
	}
	for i, app := range owner {
		if admin[i].ID != app.ID || member[i].ID != app.ID {
			t.Fatalf("app %d is %q, %q and %q for the three callers, want one app", i, app.ID, admin[i].ID, member[i].ID)
		}
		// The catalogue offers the release to the owner and to an administrator.
		if !app.CanRelease || !admin[i].CanRelease {
			t.Fatalf("app %q may be released by owner = %t and administrator = %t, want both", app.ID, app.CanRelease, admin[i].CanRelease)
		}
		// It offers none to an ordinary member.
		if member[i].CanRelease {
			t.Fatalf("app %q is listed as releasable by an ordinary member", app.ID)
		}
	}
}

func TestListBuiltinAppsReportsTheActiveVersion(t *testing.T) {
	_, _, db := setupGinContextWithUserAndDB(t, http.MethodGet, "/api/v1/agents/builtin/apps")
	// The auth middleware guarantees an active tenant membership; the handler
	// test DB only creates the table, so add the owner's and a member's rows
	// by hand.
	status := entity.TenantMembershipStatusJoined
	memberships := []entity.UserTenant{
		{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &status},
		{ID: "user-tenant-2", UserID: "user-2", TenantID: "user-1", Role: string(permission.RoleNormal), Status: &status},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create tenant memberships: %v", err)
	}
	h := NewAgentHandler(t.Context(), service.NewAgentService(), nil)
	apps := listBuiltinReleasableAppsAs(t, h, "user-1")
	if err := db.Create(&entity.UserCanvasVersion{ID: "snapshot-1", UserCanvasID: apps[0].ID, Release: true}).Error; err != nil {
		t.Fatalf("create active snapshot: %v", err)
	}
	// One app has a version the team's app runs; the others were never released.
	if err := db.Model(&entity.UserCanvas{}).Where("id = ?", apps[0].ID).Update("active_version_id", "snapshot-1").Error; err != nil {
		t.Fatalf("make a version active: %v", err)
	}

	// The owner and a member read alike which app runs which version.
	for _, userID := range []string{"user-1", "user-2"} {
		listed := listBuiltinReleasableAppsAs(t, h, userID)
		if len(listed) != len(apps) {
			t.Fatalf("%s: built-in apps = %d, want %d", userID, len(listed), len(apps))
		}
		for i, app := range listed {
			if app.ID != apps[i].ID {
				t.Fatalf("%s: app %d is %q, want %q", userID, i, app.ID, apps[i].ID)
			}
			active := ""
			if app.ActiveVersionID != nil {
				active = *app.ActiveVersionID
			}
			if i == 0 && active != "snapshot-1" {
				t.Fatalf("%s: the released app %q runs %q, want snapshot-1", userID, app.ID, active)
			}
			if i != 0 && active != "" {
				t.Fatalf("%s: the unreleased app %q runs %q, want no version", userID, app.ID, active)
			}
		}
	}
}

func TestListBuiltinAppsReportsGrantAndReleaseTime(t *testing.T) {
	_, _, db := setupGinContextWithUserAndDB(t, http.MethodGet, "/api/v1/agents/builtin/apps")
	// The auth middleware guarantees an active tenant membership; the handler
	// test DB only creates the table, so add the owner's and a member's rows
	// by hand.
	status := entity.TenantMembershipStatusJoined
	memberships := []entity.UserTenant{
		{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &status},
		{ID: "user-tenant-2", UserID: "user-2", TenantID: "user-1", Role: string(permission.RoleNormal), Status: &status},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create tenant memberships: %v", err)
	}
	h := NewAgentHandler(t.Context(), service.NewAgentService(), nil)

	type summary struct {
		ID          string `json:"id"`
		Permission  string `json:"permission"`
		ReleaseTime *int64 `json:"release_time"`
	}
	list := func(userID string) []summary {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/agents/builtin/apps", nil)
		c.Set("user", &entity.User{ID: userID})
		c.Set("user_id", userID)
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, "user-1"))
		h.ListBuiltinApps(c)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", userID, w.Code, w.Body.String())
		}
		var resp struct {
			Code common.ErrorCode `json:"code"`
			Data []summary        `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: decode response: %v", userID, err)
		}
		if resp.Code != common.CodeSuccess {
			t.Fatalf("%s: response code = %d: %s", userID, resp.Code, w.Body.String())
		}
		return resp.Data
	}

	fresh := list("user-1")
	if len(fresh) != 3 {
		t.Fatalf("built-in apps = %d, want 3", len(fresh))
	}
	for _, app := range fresh {
		if app.Permission != string(entity.TenantPermissionTeam) || app.ReleaseTime != nil {
			t.Fatalf("unpublished app %q permission/release time = %q/%v, want %q/nil", app.ID, app.Permission, app.ReleaseTime, entity.TenantPermissionTeam)
		}
	}

	// One app has a published version under a newer draft, one only a draft
	// newer than that publish, and one no version at all.
	published, newerDraft := int64(2), int64(3)
	versions := []entity.UserCanvasVersion{
		{ID: "released", UserCanvasID: fresh[0].ID, Release: true, BaseModel: entity.BaseModel{CreateTime: &published}},
		{ID: "newer-draft", UserCanvasID: fresh[0].ID, BaseModel: entity.BaseModel{CreateTime: &newerDraft}},
		{ID: "draft-only", UserCanvasID: fresh[1].ID, BaseModel: entity.BaseModel{CreateTime: &newerDraft}},
	}
	if err := db.Create(&versions).Error; err != nil {
		t.Fatalf("create app versions: %v", err)
	}

	// The owner and a plain member read the same grant and version facts.
	for _, userID := range []string{"user-1", "user-2"} {
		apps := list(userID)
		if len(apps) != len(fresh) {
			t.Fatalf("%s: built-in apps = %d, want %d", userID, len(apps), len(fresh))
		}
		for i, app := range apps {
			if app.ID != fresh[i].ID || app.Permission != string(entity.TenantPermissionTeam) {
				t.Fatalf("%s: app %d = %q with permission %q, want %q with %q", userID, i, app.ID, app.Permission, fresh[i].ID, entity.TenantPermissionTeam)
			}
		}
		// Only a published version dates an app; a draft never does.
		if apps[0].ReleaseTime == nil || *apps[0].ReleaseTime != published {
			t.Fatalf("%s: published app release time = %v, want %d", userID, apps[0].ReleaseTime, published)
		}
		if apps[1].ReleaseTime != nil || apps[2].ReleaseTime != nil {
			t.Fatalf("%s: unpublished apps report release times %v and %v, want none", userID, apps[1].ReleaseTime, apps[2].ReleaseTime)
		}
	}
}

func TestApplyVersionHandlerRollsABuiltinAppBackForItsTeamAdministrators(t *testing.T) {
	_, _, db := setupGinContextWithUserAndDB(t, http.MethodPost, "/api/v1/agents/app/versions/snapshot-first/apply")
	// The auth middleware guarantees an active tenant membership; the handler
	// test DB only creates the table, so add the memberships by hand.
	status := entity.TenantMembershipStatusJoined
	memberships := []entity.UserTenant{
		{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &status},
		{ID: "user-tenant-2", UserID: "user-2", TenantID: "user-1", Role: string(permission.RoleAdmin), Status: &status},
		{ID: "user-tenant-3", UserID: "user-3", TenantID: "user-1", Role: string(permission.RoleNormal), Status: &status},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create tenant memberships: %v", err)
	}
	h := NewAgentHandler(t.Context(), service.NewAgentService(), nil)
	appID := builtinAppIDsOf(t, h)[0]

	// The app holds two released snapshots and one that was not released, and
	// has the second snapshot active.
	older, newer := int64(1000), int64(2000)
	versions := []entity.UserCanvasVersion{
		{ID: "snapshot-first", UserCanvasID: appID, Release: true, DSL: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &older}},
		{ID: "snapshot-second", UserCanvasID: appID, Release: true, DSL: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &newer}},
		{ID: "snapshot-draft", UserCanvasID: appID, DSL: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &newer}},
	}
	if err := db.Create(&versions).Error; err != nil {
		t.Fatalf("create app versions: %v", err)
	}
	if err := db.Model(&entity.UserCanvas{}).Where("id = ?", appID).Update("active_version_id", "snapshot-second").Error; err != nil {
		t.Fatalf("make the second snapshot active: %v", err)
	}

	// apply calls the handler the way the route
	// POST /api/v1/agents/:canvas_id/versions/:version_id/apply does, and
	// reports the code it answered.
	apply := func(userID, versionID string) common.ErrorCode {
		t.Helper()
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/app/versions/"+versionID+"/apply", nil)
		c.Params = gin.Params{{Key: "canvas_id", Value: appID}, {Key: "version_id", Value: versionID}}
		c.Set("user", &entity.User{ID: userID})
		c.Set("user_id", userID)
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, "user-1"))
		h.ApplyVersion(c)
		var resp struct {
			Code common.ErrorCode `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s applies %s: decode response: %v", userID, versionID, err)
		}
		return resp.Code
	}
	active := func() string {
		t.Helper()
		var app entity.UserCanvas
		if err := db.Where("id = ?", appID).Take(&app).Error; err != nil {
			t.Fatalf("reload the app: %v", err)
		}
		if app.ActiveVersionID == nil {
			return ""
		}
		return *app.ActiveVersionID
	}

	// An ordinary member and a snapshot that was not released change nothing.
	for _, tc := range []struct {
		name string
		userID, versionID string
		want              common.ErrorCode
	}{
		{"member", "user-3", "snapshot-first", common.CodeForbidden},
		{"a snapshot that was not released", "user-1", "snapshot-draft", common.CodeArgumentError},
	} {
		if code := apply(tc.userID, tc.versionID); code != tc.want {
			t.Fatalf("%s: code = %d, want %d", tc.name, code, tc.want)
		}
		if active := active(); active != "snapshot-second" {
			t.Fatalf("%s: the active snapshot is %q, want the second one kept", tc.name, active)
		}
	}

	// An administrator of the team rolls the app back, and the owner rolls it on.
	if code := apply("user-2", "snapshot-first"); code != common.CodeSuccess {
		t.Fatalf("administrator applies the first snapshot: code = %d, want %d", code, common.CodeSuccess)
	}
	if active := active(); active != "snapshot-first" {
		t.Fatalf("after the administrator's rollback the active snapshot is %q, want the first one", active)
	}
	if code := apply("user-1", "snapshot-second"); code != common.CodeSuccess {
		t.Fatalf("owner applies the second snapshot: code = %d, want %d", code, common.CodeSuccess)
	}
	if active := active(); active != "snapshot-second" {
		t.Fatalf("after the owner's rollback the active snapshot is %q, want the second one", active)
	}
	// The snapshots are as they were: none was added, replaced or removed.
	var count int64
	if err := db.Model(&entity.UserCanvasVersion{}).Where("user_canvas_id = ?", appID).Count(&count).Error; err != nil || count != int64(len(versions)) {
		t.Fatalf("snapshots of the app = %d, %v, want the %d there were", count, err, len(versions))
	}
}
