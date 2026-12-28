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

// KnowledgeCompileDefaultsHandler exposes one team's default arrangement for
// the knowledge-compile pages (工单 K2). GET is for every team member (the
// files page explains what is arranged); PUT is owner-only and validated by
// the service (templates must resolve in this team and match their kind).

import (
	"encoding/json"
	"errors"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"
)

// KnowledgeCompileDefaultsHandler is the API half of the team defaults.
type KnowledgeCompileDefaultsHandler struct {
	service *service.KnowledgeCompileDefaultsService
}

// NewKnowledgeCompileDefaultsHandler creates the handler.
func NewKnowledgeCompileDefaultsHandler(service *service.KnowledgeCompileDefaultsService) *KnowledgeCompileDefaultsHandler {
	return &KnowledgeCompileDefaultsHandler{service: service}
}

// Get returns the team's default arrangement.
// @Summary Get the knowledge-compile defaults of a team
// @Tags tenants
// @Param tenant_id path string true "Tenant ID"
// @Router /api/v1/tenants/{tenant_id}/knowledge-compile-defaults [get]
func (h *KnowledgeCompileDefaultsHandler) Get(c *gin.Context) {
	tenantID := c.Param("tenant_id")
	if !matchesActiveTenant(c, tenantID) {
		common.RespondError(c, common.CodeForbidden, "Tenant does not match the active token context")
		return
	}
	// The arrangement belongs to the team: it is read for a team the caller is in.
	if tenantID != c.GetString("user_id") {
		if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(c.Request.Context(), tenantID, permission.TenantMember); err != nil {
			respondPermissionError(c, err, false)
			return
		}
	}
	view, err := h.service.Get(c.Request.Context(), tenantID)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, view, "success")
}

// Set replaces the team's default arrangement. Only the team owner may.
// @Summary Set the knowledge-compile defaults of a team
// @Tags tenants
// @Param tenant_id path string true "Tenant ID"
// @Router /api/v1/tenants/{tenant_id}/knowledge-compile-defaults [put]
func (h *KnowledgeCompileDefaultsHandler) Set(c *gin.Context) {
	tenantID := c.Param("tenant_id")
	if !matchesActiveTenant(c, tenantID) {
		common.RespondError(c, common.CodeForbidden, "Tenant does not match the active token context")
		return
	}
	var req struct {
		Defaults map[string]json.RawMessage `json:"defaults"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, "defaults is required")
		return
	}
	if err := h.service.Set(c.Request.Context(), tenantID, req.Defaults); err != nil {
		switch {
		case errors.Is(err, service.ErrCompileWake):
			common.RespondSuccess(c, gin.H{"recovery_pending": true}, "saved")
		case errors.Is(err, service.ErrCompileDefaultsInvalid):
			common.RespondError(c, common.CodeBadRequest, err.Error())
		default:
			respondPermissionError(c, err, false)
		}
		return
	}
	h.Get(c)
}
