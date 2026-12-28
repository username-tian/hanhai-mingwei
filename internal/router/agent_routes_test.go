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

package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/handler"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/permission/testsupport"
	"hanhai-mingwei/internal/service"
)

// TestAgentRoutesRegistered exercises the ordinary Agent route set
// endpoints via the public RegisterAgentRoutes helper, proving that the
// route table defined in agent_routes.go is actually wired when called
// from a real router. This guards against the regression captured in
// the post-Phase-7 code review: the helper was defined but never
// invoked from Router.Setup, so 10 of the 11 endpoints returned 404 in
// production even though the helper "looked correct".
func TestAgentRoutesRegistered(t *testing.T) {
	eng := gin.New()
	g := eng.Group("/api/v1/agents")
	g.Use(func(c *gin.Context) {
		c.AbortWithStatus(http.StatusUnauthorized)
	})
	RegisterAgentRoutes(g, &handler.AgentHandler{})

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/agents"},
		{http.MethodPost, "/api/v1/agents"},
		{http.MethodGet, "/api/v1/agents/abc"},
		{http.MethodPut, "/api/v1/agents/abc"},
		{http.MethodDelete, "/api/v1/agents/abc"},
		{http.MethodPost, "/api/v1/agents/abc/run"},
		{http.MethodPost, "/api/v1/agents/abc/publish"},
		{http.MethodGet, "/api/v1/agents/versions?category=dataflow"},
		{http.MethodGet, "/api/v1/agents/builtin/home"},
		{http.MethodGet, "/api/v1/agents/builtin/apps"},
		{http.MethodGet, "/api/v1/agents/abc/versions"},
		{http.MethodGet, "/api/v1/agents/abc/versions/v1"},
		{http.MethodDelete, "/api/v1/agents/abc/versions/v1"},
		{http.MethodPost, "/api/v1/agents/abc/versions/v1/apply"},
		{http.MethodPost, "/api/v1/agents/abc/reset"},
		{http.MethodPost, "/api/v1/agents/abc/webhook/credentials"},
		{http.MethodDelete, "/api/v1/agents/abc/webhook/credentials"},
	}
	foundCatalog := false
	foundBuiltinHome := false
	foundBuiltinApps := false
	for _, route := range eng.Routes() {
		if route.Method == http.MethodGet && route.Path == "/api/v1/agents/versions" && strings.HasSuffix(route.Handler, ".ListVersionCatalog-fm") {
			foundCatalog = true
		}
		if route.Method == http.MethodGet && route.Path == "/api/v1/agents/builtin/home" && strings.HasSuffix(route.Handler, ".GetBuiltinHomeAgent-fm") {
			foundBuiltinHome = true
		}
		if route.Method == http.MethodGet && route.Path == "/api/v1/agents/builtin/apps" && strings.HasSuffix(route.Handler, ".ListBuiltinApps-fm") {
			foundBuiltinApps = true
		}
	}
	if !foundCatalog {
		t.Fatal("static version catalog route missing")
	}
	if !foundBuiltinHome {
		t.Fatal("static built-in home assistant route missing")
	}
	if !foundBuiltinApps {
		t.Fatal("static built-in apps route missing")
	}
	if len(cases) != 17 {
		t.Fatalf("expected 17 routes, listed %d", len(cases))
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(c.method, c.path, nil)
		eng.ServeHTTP(w, req)
		// The auth middleware stops the request before handler dependencies
		// are reached. Registered routes return 401; unmatched routes return 404.
		if w.Code != http.StatusUnauthorized {
			t.Errorf("route %s %s returned %d, want %d", c.method, c.path, w.Code, http.StatusUnauthorized)
		}
	}
}

func TestPublicAgentWebhookRouteRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterPublicAgentWebhookRoutes(engine.Group("/api/v1/agents"), &handler.AgentHandler{})

	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/v1/agents/agent-1/webhook", nil)
		engine.ServeHTTP(response, request)
		if response.Code == http.StatusNotFound {
			t.Errorf("%s production webhook route was not registered", method)
		}
	}
}

// TestAgentRoutes_NilSafety makes sure the helper tolerates the "no
// handler yet" wiring case. A nil group or nil handler is a no-op so
// upstream config bugs surface as missing routes, not nil-deref panics.
func TestAgentRoutes_NilSafety(t *testing.T) {
	RegisterAgentRoutes(nil, nil)
	eng := gin.New()
	RegisterAgentRoutes(eng.Group("/agents"), nil)
	// Reaching here without panicking is the assertion.
}

func TestAgentSessionCancelRouteRegistered(t *testing.T) {
	eng := gin.New()
	RegisterAgentCancelRoutes(eng.Group("/api/v1/tasks"), &handler.AgentHandler{})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/session-1/cancel", nil)
	eng.ServeHTTP(w, req)
	if w.Code == http.StatusNotFound {
		t.Fatal("POST /api/v1/tasks/:session_id/cancel was not registered")
	}
}

// TestAgentUploadAndAttachmentDownloadOnBetaAuth pins the auth wiring of
// the agent file upload and attachment-download routes: the embedded
// agent page holds only a share (beta) token, so both must sit on the
// beta-auth group. Unauthenticated, its middleware answers HTTP 200 +
// code 102 instead of the bare 401 the JWT-only AuthMiddleware would
// return, which is what bounced the embedded page to /login.
func TestAgentUploadAndAttachmentDownloadOnBetaAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler:  handler.NewAuthHandler(),
		agentHandler: &handler.AgentHandler{},
	}
	r.Setup(engine)

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{"agent file upload", http.MethodPost, "/api/v1/agents/canvas-1/upload"},
		{"agent attachment download", http.MethodGet, "/api/v1/agents/attachments/att-1/download"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			resp := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(context.Background(), tt.method, tt.path, nil)
			engine.ServeHTTP(resp, req)

			if resp.Code == http.StatusNotFound {
				t.Fatalf("%s %s returned 404; route is not registered", tt.method, tt.path)
			}
			var body struct {
				Code common.ErrorCode `json:"code"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
				t.Fatalf("failed to decode response body: %v", err)
			}
			if resp.Code != http.StatusOK || body.Code != common.CodeDataError {
				t.Fatalf("status=%d body=%s; want beta auth middleware to handle the route (HTTP 200 + code %d)", resp.Code, resp.Body.String(), common.CodeDataError)
			}
		})
	}

	t.Run("agent attachment preview stays JWT-only", func(t *testing.T) {
		resp := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/agents/attachments/att-1/preview", nil)
		engine.ServeHTTP(resp, req)

		if resp.Code == http.StatusNotFound {
			t.Fatal("GET /api/v1/agents/attachments/:attachment_id/preview was not registered")
		}
		if resp.Code != http.StatusUnauthorized {
			t.Fatalf("status=%d body=%s; want the JWT-only AuthMiddleware to keep guarding the preview route", resp.Code, resp.Body.String())
		}
	})
}

// TestAgentRollbackRouteStaysJWTOnly pins the auth wiring of the route a team
// administrator rolls a built-in app back on. It sits on the agents group
// behind the JWT-only AuthMiddleware: a request without a login is refused
// before the rollback runs, and a registered route must not answer 404.
func TestAgentRollbackRouteStaysJWTOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler:  handler.NewAuthHandler(),
		agentHandler: &handler.AgentHandler{},
	}
	r.Setup(engine)

	resp := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/agents/abc/versions/v1/apply", nil)
	engine.ServeHTTP(resp, req)

	if resp.Code == http.StatusNotFound {
		t.Fatal("POST /api/v1/agents/:canvas_id/versions/:version_id/apply was not registered")
	}
	var body struct {
		Code common.ErrorCode `json:"code"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if resp.Code != http.StatusUnauthorized || body.Code != common.CodeUnauthorized {
		t.Fatalf("status=%d body=%s; want the JWT-only AuthMiddleware to keep guarding the rollback route", resp.Code, resp.Body.String())
	}
}

// TestAgentRollbackRouteRollsABuiltinAppBackForTeamAdministrators sends the
// rollback through the registered route to the handler that guards it, with
// the version list and the catalogue beside it. A member of the team reads
// what the app released and which version it runs, and is refused a rollback;
// an administrator of the team switches the app to the snapshot it names, and
// the catalogue says so.
func TestAgentRollbackRouteRollsABuiltinAppBackForTeamAdministrators(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	// An in-memory SQLite database is a separate database per connection, so
	// every query of the test has to reuse the migrated one.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("access the database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.User{}, &entity.UserCanvas{}, &entity.UserCanvasVersion{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	origDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = origDB })

	// The auth middleware guarantees an active tenant membership; this
	// database only has the table, so add the memberships by hand.
	status := entity.TenantMembershipStatusJoined
	memberships := []entity.UserTenant{
		{ID: "user-tenant-1", UserID: "user-1", TenantID: "user-1", Role: string(permission.RoleOwner), Status: &status},
		{ID: "user-tenant-2", UserID: "user-2", TenantID: "user-1", Role: string(permission.RoleAdmin), Status: &status},
		{ID: "user-tenant-3", UserID: "user-3", TenantID: "user-1", Role: string(permission.RoleNormal), Status: &status},
	}
	if err := db.Create(&memberships).Error; err != nil {
		t.Fatalf("create tenant memberships: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "user-1", "user-1", "user-2", "user-3"); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}
	svc := service.NewAgentService()
	apps, err := svc.EnsureBuiltinApps(permission.WithIdentity(t.Context(), "user-1", "user-1"))
	if err != nil {
		t.Fatalf("EnsureBuiltinApps: %v", err)
	}
	appID := apps[0].ID
	// The app holds two released snapshots, and has the second one active.
	older, newer := int64(1000), int64(2000)
	versions := []entity.UserCanvasVersion{
		{ID: "snapshot-first", UserCanvasID: appID, Release: true, DSL: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &older}},
		{ID: "snapshot-second", UserCanvasID: appID, Release: true, DSL: entity.JSONMap{}, BaseModel: entity.BaseModel{CreateTime: &newer}},
	}
	if err := db.Create(&versions).Error; err != nil {
		t.Fatalf("create app versions: %v", err)
	}
	if err := db.Model(&entity.UserCanvas{}).Where("id = ?", appID).Update("active_version_id", "snapshot-second").Error; err != nil {
		t.Fatalf("make the second snapshot active: %v", err)
	}

	// signIn stands where AuthMiddleware stands: the user a request names in
	// its header is the one it is signed in as, of the team that owns the app.
	signIn := func(c *gin.Context) {
		userID := c.GetHeader("X-Test-User")
		c.Set("user", &entity.User{ID: userID})
		c.Set("user_id", userID)
		c.Set("tenant_id", "user-1")
		c.Request = c.Request.WithContext(permission.WithSession(c.Request.Context(), userID, "user-1"))
		c.Next()
	}
	eng := gin.New()
	RegisterAgentRoutes(eng.Group("/api/v1/agents", signIn), handler.NewAgentHandler(t.Context(), svc, nil))

	// apply posts the rollback of the app to versionID as userID, and reports
	// the code answered.
	apply := func(userID, versionID string) common.ErrorCode {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/"+appID+"/versions/"+versionID+"/apply", nil)
		req.Header.Set("X-Test-User", userID)
		eng.ServeHTTP(w, req)
		var resp struct {
			Code common.ErrorCode `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s applies %s: decode response of status %d: %v", userID, versionID, w.Code, err)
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

	// get sends a GET to the mounted routes as userID and decodes the data
	// they answer.
	get := func(userID, path string, data any) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Test-User", userID)
		eng.ServeHTTP(w, req)
		var resp struct {
			Code common.ErrorCode `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s gets %s: decode response of status %d: %v", userID, path, w.Code, err)
		}
		if resp.Code != common.CodeSuccess {
			t.Fatalf("%s gets %s: code = %d, want %d", userID, path, resp.Code, common.CodeSuccess)
		}
		if err := json.Unmarshal(resp.Data, data); err != nil {
			t.Fatalf("%s gets %s: decode data: %v", userID, path, err)
		}
	}
	// catalogueActive reports which version the catalogue says the app runs,
	// as userID reads it.
	catalogueActive := func(userID string) string {
		t.Helper()
		var apps []struct {
			ID              string  `json:"id"`
			ActiveVersionID *string `json:"active_version_id"`
		}
		get(userID, "/api/v1/agents/builtin/apps", &apps)
		for _, app := range apps {
			if app.ID == appID {
				if app.ActiveVersionID == nil {
					return ""
				}
				return *app.ActiveVersionID
			}
		}
		t.Fatalf("%s: the catalogue does not list the app %q", userID, appID)
		return ""
	}

	// A member of the team reads what the app released and which version it runs.
	var listed []struct {
		ID      string `json:"id"`
		Release bool   `json:"release"`
	}
	get("user-3", "/api/v1/agents/"+appID+"/versions", &listed)
	released := make(map[string]bool, len(listed))
	for _, version := range listed {
		released[version.ID] = version.Release
	}
	if len(released) != 2 || !released["snapshot-first"] || !released["snapshot-second"] {
		t.Fatalf("versions listed for the app = %v, want the two released snapshots", listed)
	}
	if got := catalogueActive("user-3"); got != "snapshot-second" {
		t.Fatalf("the catalogue says the app runs %q, want the second snapshot", got)
	}

	// A member of the team is refused a rollback, and the app keeps its snapshot.
	if code := apply("user-3", "snapshot-first"); code != common.CodeForbidden {
		t.Fatalf("member applies the first snapshot: code = %d, want %d", code, common.CodeForbidden)
	}
	if got := active(); got != "snapshot-second" {
		t.Fatalf("after the member's attempt the active snapshot is %q, want the second one kept", got)
	}
	// An administrator of the team rolls the app back through the route.
	if code := apply("user-2", "snapshot-first"); code != common.CodeSuccess {
		t.Fatalf("administrator applies the first snapshot: code = %d, want %d", code, common.CodeSuccess)
	}
	if got := active(); got != "snapshot-first" {
		t.Fatalf("after the administrator's rollback the active snapshot is %q, want the first one", got)
	}
	// The catalogue tells the team, a member included, which version runs now.
	if got := catalogueActive("user-3"); got != "snapshot-first" {
		t.Fatalf("after the rollback the catalogue says the app runs %q, want the first snapshot", got)
	}
}
