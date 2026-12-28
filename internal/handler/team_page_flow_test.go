//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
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

type teamPageAnswer struct {
	Code    common.ErrorCode `json:"code"`
	Message string           `json:"message"`
}

type membersAnswer struct {
	teamPageAnswer
	Data []service.TenantMemberResponse `json:"data"`
}

// teamPageContext is a request of the team page the way the auth middleware
// leaves it: the caller is identified in the context, and the session is signed
// for sessionTeam.
func teamPageContext(method, body, sessionTeam, teamID string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, "/api/v1/tenants/team/users", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "tenant_id", Value: teamID}}
	setAuthIdentity(c, &service.AuthIdentity{
		User: &entity.User{ID: "owner", Email: "owner@example.com", Nickname: "maker"}, TenantID: sessionTeam,
	})
	return c, recorder
}

func decodeTeamPageAnswer(t *testing.T, recorder *httptest.ResponseRecorder) teamPageAnswer {
	t.Helper()
	var answer teamPageAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the answer: %v; body = %s", err, recorder.Body.String())
	}
	return answer
}

// membersAs lists the members of teamID under the session signed for
// sessionTeam.
func membersAs(t *testing.T, h *TenantHandler, sessionTeam, teamID string) membersAnswer {
	t.Helper()
	c, recorder := teamPageContext(http.MethodGet, "", sessionTeam, teamID)

	h.ListTenantMembers(c)

	var answer membersAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the members: %v; body = %s", err, recorder.Body.String())
	}
	return answer
}

// inviteAs invites email to teamID under the session signed for sessionTeam.
func inviteAs(t *testing.T, h *TenantHandler, sessionTeam, teamID, email string) teamPageAnswer {
	t.Helper()
	c, recorder := teamPageContext(http.MethodPost, `{"email":`+strconv.Quote(email)+`}`, sessionTeam, teamID)

	h.AddTenantMember(c)

	return decodeTeamPageAnswer(t, recorder)
}

// A user makes a team, is switched into it and goes on from the team page:
// under the session the switch answered with, the members listed and the
// invitation made belong to the team that was made, not to the team the user
// was in, and that session reaches no other team.
func TestATeamMadeIsTheTeamItsSessionListsAndInvitesIn(t *testing.T) {
	if _, usable := tenantSMTPConfig(); usable {
		t.Skip("inviting would mail someone here, and this test invites nobody")
	}
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate users, teams and memberships: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	for _, row := range []any{
		&entity.User{ID: "owner", Email: "owner@example.com", Nickname: "maker"},
		&entity.User{ID: "colleague", Email: "colleague@example.com", Nickname: "colleague"},
		&entity.User{ID: "invitee", Email: "invitee@example.com", Nickname: "invitee"},
		&entity.UserTenant{ID: "owner-in-own", UserID: "owner", TenantID: "owner", Role: service.TenantRoleOwner, Status: &joined},
		&entity.UserTenant{ID: "colleague-in-own", UserID: "colleague", TenantID: "owner", Role: service.TenantRoleNormal, Status: &joined},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	h := &TenantHandler{
		tenantService: service.NewTenantService(),
		sessionKey:    func(context.Context) (string, error) { return switchTestSigningKey, nil },
	}

	made := createTeam(t, h, permission.WithIdentity(t.Context(), "owner", ""), `{"name":"市场组"}`)
	teamID := made.Data.TenantID
	if made.Code != common.CodeSuccess || teamID == "" || teamID == "owner" {
		t.Fatalf("make a team: code = %v (%s), team = %+v", made.Code, made.Message, made.Data)
	}
	answer, authorization := switchTenant(t, h, "owner", "owner-access-token-0123456789abcdef", teamID)
	signed, err := common.ExtractAccessTokenContext(authorization, switchTestSigningKey)
	if answer.Code != common.CodeSuccess || err != nil || signed.TenantID != teamID {
		t.Fatalf("switch into the team made: code = %v (%s), session = (%+v, %v), want it signed for %q", answer.Code, answer.Message, signed, err, teamID)
	}

	// The new team has nobody in it but its owner: the colleague of the team
	// the user was in is not listed in it.
	if members := membersAs(t, h, signed.TenantID, teamID); members.Code != common.CodeSuccess || len(members.Data) != 0 {
		t.Fatalf("members of the team made = %+v (code %v), want none yet", members.Data, members.Code)
	}

	if invited := inviteAs(t, h, signed.TenantID, teamID, "invitee@example.com"); invited.Code != common.CodeSuccess {
		t.Fatalf("invite into the team made under its session: code = %v (%s)", invited.Code, invited.Message)
	}
	var invitation entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "invitee", teamID).Take(&invitation).Error; err != nil ||
		invitation.Status == nil || *invitation.Status != entity.TenantMembershipStatusInvited || invitation.InvitedBy != "owner" {
		t.Fatalf("the invitation = %+v (%v), want one into the team that was made", invitation, err)
	}
	members := membersAs(t, h, signed.TenantID, teamID)
	if members.Code != common.CodeSuccess || len(members.Data) != 1 || members.Data[0].UserID != "invitee" ||
		members.Data[0].Email != "invitee@example.com" || members.Data[0].Status != entity.TenantMembershipStatusInvited {
		t.Fatalf("members of the team made after inviting = %+v (code %v), want the one invited", members.Data, members.Code)
	}

	// The session signed for the new team reaches no other team.
	for _, reach := range []struct{ name, method string }{
		{"list", http.MethodGet},
		{"invite", http.MethodPost},
	} {
		c, recorder := teamPageContext(reach.method, `{"email":"invitee@example.com"}`, signed.TenantID, "owner")
		if reach.method == http.MethodGet {
			h.ListTenantMembers(c)
		} else {
			h.AddTenantMember(c)
		}
		if reached := decodeTeamPageAnswer(t, recorder); reached.Code != common.CodeForbidden {
			t.Fatalf("%s another team under the new team's session: code = %v (%s), want %v", reach.name, reached.Code, reached.Message, common.CodeForbidden)
		}
	}
	var invitations int64
	if err := db.Model(&entity.UserTenant{}).Where("user_id = ?", "invitee").Count(&invitations).Error; err != nil || invitations != 1 {
		t.Fatalf("the invited user's invitations = %d (%v), want the one into the team made", invitations, err)
	}
}
