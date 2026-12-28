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

package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"
)

const switchTestSigningKey = "team-switch-test-signing-key"

type switchTenantAnswer struct {
	Code    common.ErrorCode `json:"code"`
	Message string           `json:"message"`
	Data    struct {
		TenantID string `json:"tenant_id"`
	} `json:"data"`
}

// newTenantSwitchHandler is the switch handler over the memberships
//
//	owner-a owns team-a   owner-b owns team-b
//	member   joined team-a   invitee was invited to team-a and has not accepted
//
// with a fixed signing key, so the answered session can be read back.
func newTenantSwitchHandler(t *testing.T) *TenantHandler {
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
		{ID: "invitee-in-a", UserID: "invitee", TenantID: "team-a", Status: &invited},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	return &TenantHandler{
		tenantService: service.NewTenantService(),
		sessionKey: func(context.Context) (string, error) {
			return switchTestSigningKey, nil
		},
	}
}

// switchTenantRequest is a switch request the way the auth middleware leaves
// it: the caller is identified in the context, and the path names the team.
func switchTenantRequest(userID, accessToken, tenantID string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("POST", "/api/v1/tenants/team/switch", nil)
	c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), userID, ""))
	c.Set("user", &entity.User{ID: userID, AccessToken: sptr(accessToken)})
	c.Params = gin.Params{{Key: "tenant_id", Value: tenantID}}
	return c, recorder
}

// switchTenantAnswerOf decodes what the handler answered, with the session it
// put in the Authorization header.
func switchTenantAnswerOf(t *testing.T, recorder *httptest.ResponseRecorder) (switchTenantAnswer, string) {
	t.Helper()
	var answer switchTenantAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the answer: %v; body = %s", err, recorder.Body.String())
	}
	return answer, recorder.Header().Get("Authorization")
}

func switchTenant(t *testing.T, h *TenantHandler, userID, accessToken, tenantID string) (switchTenantAnswer, string) {
	t.Helper()
	c, recorder := switchTenantRequest(userID, accessToken, tenantID)

	h.SwitchTenant(c)

	return switchTenantAnswerOf(t, recorder)
}

// TestSwitchTenantGivesAnAPIKeyNoSession verifies that a call made with an API
// key is refused, even for the user's own team: a session would outlive the
// key and skip the checks every key passes.
func TestSwitchTenantGivesAnAPIKeyNoSession(t *testing.T) {
	h := newTenantSwitchHandler(t)

	for _, tenantID := range []string{"team-a", "member"} {
		c, recorder := switchTenantRequest("member", "member-access-token-0123456789abcdef", tenantID)
		c.Set("auth_via_api_token", true)

		h.SwitchTenant(c)

		answer, authorization := switchTenantAnswerOf(t, recorder)
		if answer.Code != common.CodeForbidden || authorization != "" {
			t.Fatalf("switch to %s with an API key: code = %v (%s) with session %q, want forbidden and no session", tenantID, answer.Code, answer.Message, authorization)
		}
	}
}

// TestSwitchTenantSignsTheSessionForAJoinedTeamOnly verifies the switch
// endpoint: a joined team gets a session signed for it, the user's own team
// gets the default session, and nobody is signed into a team they are not in.
func TestSwitchTenantSignsTheSessionForAJoinedTeamOnly(t *testing.T) {
	h := newTenantSwitchHandler(t)
	const accessToken = "member-access-token-0123456789abcdef"

	answer, authorization := switchTenant(t, h, "member", accessToken, "team-a")
	if answer.Code != common.CodeSuccess || answer.Data.TenantID != "team-a" {
		t.Fatalf("switch to a joined team: code = %v (%s), team = %q", answer.Code, answer.Message, answer.Data.TenantID)
	}
	signed, err := common.ExtractAccessTokenContext(authorization, switchTestSigningKey)
	if err != nil {
		t.Fatalf("the answered session is not signed with the server's key: %v", err)
	}
	if signed.AccessToken != accessToken || signed.TenantID != "team-a" {
		t.Fatalf("answered session = (%q, %q), want the caller's token signed for team-a", signed.AccessToken, signed.TenantID)
	}

	// A user's own team is the default workspace: its session names no team.
	answer, authorization = switchTenant(t, h, "member", accessToken, "member")
	if answer.Code != common.CodeSuccess || answer.Data.TenantID != "member" {
		t.Fatalf("switch to the user's own team: code = %v (%s), team = %q", answer.Code, answer.Message, answer.Data.TenantID)
	}
	if signed, err = common.ExtractAccessTokenContext(authorization, switchTestSigningKey); err != nil || signed.TenantID != "" {
		t.Fatalf("own-team session = (%+v, %v), want the caller's token signed for no team", signed, err)
	}

	for _, tc := range []struct{ name, userID, tenantID string }{
		{"a team that only invited the caller", "invitee", "team-a"},
		{"a team the caller has nothing to do with", "member", "team-b"},
	} {
		answer, authorization = switchTenant(t, h, tc.userID, accessToken, tc.tenantID)
		if answer.Code != common.CodeForbidden || authorization != "" {
			t.Fatalf("%s: code = %v with session %q, want forbidden and no session", tc.name, answer.Code, authorization)
		}
	}

	answer, authorization = switchTenant(t, h, "member", accessToken, "")
	if answer.Code != common.CodeBadRequest || authorization != "" {
		t.Fatalf("no team named: code = %v with session %q, want a bad request and no session", answer.Code, authorization)
	}
}
