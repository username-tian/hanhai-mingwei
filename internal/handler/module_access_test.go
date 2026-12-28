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

// TestModuleAccessMatrixIsReadByTeamMembersOnly verifies that the role matrix
// of a team is read by its joined members only. Every case asks from the
// personal workspace, which is allowed; from within another team the matrix of
// this team is refused. A user is always in their own team, while a pending
// invitation or no relation at all admits nobody.
func TestModuleAccessMatrixIsReadByTeamMembersOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.TenantModuleAccess{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}
	valid := string(entity.StatusValid)
	invited := entity.TenantMembershipStatusInvited
	for _, membership := range []entity.UserTenant{
		{ID: "owner-in-team", UserID: "owner-1", TenantID: "team-1", Role: string(permission.RoleOwner), Status: &valid},
		{ID: "member-in-team", UserID: "member-1", TenantID: "team-1", Role: string(permission.RoleNormal), Status: &valid},
		{ID: "invitee-in-team", UserID: "invitee-1", TenantID: "team-1", Status: &invited},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatalf("create membership %q: %v", membership.ID, err)
		}
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })

	h := NewModuleAccessHandler(service.NewModuleAccessService(db))
	for _, tc := range []struct {
		name     string
		userID   string
		tenantID string
		want     common.ErrorCode
	}{
		{"the owner of the team", "owner-1", "team-1", common.CodeSuccess},
		{"a member of the team", "member-1", "team-1", common.CodeSuccess},
		{"a user only invited to the team", "invitee-1", "team-1", common.CodeForbidden},
		{"a user of another team", "stranger-1", "team-1", common.CodeForbidden},
		{"the user's own team, membership row or not", "solo-1", "solo-1", common.CodeSuccess},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest("GET", "/api/v1/tenants/"+tc.tenantID+"/module-access", nil)
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), tc.userID, ""))
		c.Set("user_id", tc.userID)
		c.Params = gin.Params{{Key: "tenant_id", Value: tc.tenantID}}

		h.Get(c)

		var answer struct {
			Code common.ErrorCode `json:"code"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
			t.Fatalf("%s: decode the answer: %v; body = %s", tc.name, err, recorder.Body.String())
		}
		if answer.Code != tc.want {
			t.Fatalf("%s: code = %v, want %v; body = %s", tc.name, answer.Code, tc.want, recorder.Body.String())
		}
	}
}
