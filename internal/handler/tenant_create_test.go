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
	"bytes"
	"context"
	"encoding/json"
	"net/http"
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
	"hanhai-mingwei/internal/publicteam"
	"hanhai-mingwei/internal/service"
)

// newTenantCreateHandler is the create handler over teams and memberships.
func newTenantCreateHandler(t *testing.T) (*TenantHandler, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Tenant{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate teams and memberships: %v", err)
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })
	return &TenantHandler{tenantService: service.NewTenantService()}, db
}

type createTeamAnswer struct {
	Code    common.ErrorCode       `json:"code"`
	Message string                 `json:"message"`
	Data    service.TenantListItem `json:"data"`
}

// createTeam posts a body the way the auth middleware leaves the request: the
// caller is identified in the context.
func createTeam(t *testing.T, h *TenantHandler, ctx context.Context, body string) createTeamAnswer {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants", bytes.NewReader([]byte(body))).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")

	h.CreateTenant(c)

	var answer createTeamAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode the answer: %v; body = %s", err, recorder.Body.String())
	}
	return answer
}

// The route makes a team of the caller's own and answers with it: the caller
// owns it, and it is neither their own workspace nor the public team.
func TestCreateTenantMakesATeamOfTheCaller(t *testing.T) {
	h, db := newTenantCreateHandler(t)

	answer := createTeam(t, h, permission.WithIdentity(t.Context(), "owner", ""), `{"name":"市场组"}`)

	team := answer.Data
	if answer.Code != common.CodeSuccess || team.TenantID == "" || team.TenantID == "owner" || team.TenantID == publicteam.TeamID {
		t.Fatalf("create a team: code = %v (%s), team = %+v", answer.Code, answer.Message, team)
	}
	if team.Role != service.TenantRoleOwner || team.Status != entity.TenantMembershipStatusJoined || team.Public {
		t.Fatalf("the team answered = %+v, want the caller's own team", team)
	}
	var stored entity.Tenant
	// The primary key is bound by a condition: a bare id would be read as SQL.
	if err := db.Where("id = ?", team.TenantID).Take(&stored).Error; err != nil || stored.Name == nil || *stored.Name != "市场组" {
		t.Fatalf("the stored team = %+v (%v), want the name sent", stored, err)
	}
	var owner entity.UserTenant
	if err := db.Where("user_id = ? AND tenant_id = ?", "owner", team.TenantID).Take(&owner).Error; err != nil ||
		owner.Role != service.TenantRoleOwner || owner.Status == nil || *owner.Status != entity.TenantMembershipStatusJoined {
		t.Fatalf("the caller in the team = %+v (%v), want its owner from the start", owner, err)
	}
}

// What makes no team is refused with a code, and nothing is made.
func TestCreateTenantRefusesWhatMakesNoTeam(t *testing.T) {
	h, db := newTenantCreateHandler(t)
	var before int64
	if err := db.Model(&entity.Tenant{}).Count(&before).Error; err != nil {
		t.Fatalf("count the teams: %v", err)
	}
	signedIn := permission.WithIdentity(t.Context(), "owner", "")
	for _, tc := range []struct {
		name, body string
		ctx        context.Context
		want       common.ErrorCode
	}{
		{"no name", `{"name":"  "}`, signedIn, common.CodeArgumentError},
		{"no body", ``, signedIn, common.CodeBadRequest},
		{"not JSON", `{`, signedIn, common.CodeBadRequest},
		{"nobody signed in", `{"name":"市场组"}`, t.Context(), common.CodeUnauthorized},
	} {
		answer := createTeam(t, h, tc.ctx, tc.body)
		if answer.Code != tc.want {
			t.Errorf("%s: code = %v (%s), want %v", tc.name, answer.Code, answer.Message, tc.want)
		}
	}
	var after int64
	if err := db.Model(&entity.Tenant{}).Count(&after).Error; err != nil || after != before {
		t.Fatalf("teams after what was refused = %d of %d, want none made", after, before)
	}
}
