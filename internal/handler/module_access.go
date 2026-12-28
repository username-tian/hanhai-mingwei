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
	"errors"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"
)

// ModuleGate is the API half of the role matrix: a module the caller's role
// may not use is refused here, whether the request comes from a menu the
// caller can see or from a direct call.
func ModuleGate(feature string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := service.NewModuleAccessService(nil).Allowed(c.Request.Context(), feature); err != nil {
			if errors.Is(err, service.ErrModuleClosed) {
				common.RespondError(c, common.CodeForbidden, err.Error())
			} else {
				common.RespondError(c, common.CodeServerError, err.Error())
			}
			c.Abort()
			return
		}
		c.Next()
	}
}

// ModuleAccessHandler exposes the role matrix of a team.
type ModuleAccessHandler struct {
	service *service.ModuleAccessService
}

// NewModuleAccessHandler create module access handler
func NewModuleAccessHandler(service *service.ModuleAccessService) *ModuleAccessHandler {
	return &ModuleAccessHandler{service: service}
}

// Get returns the role matrix of a team.
// @Summary Get the role matrix of a team
// @Tags tenants
// @Param tenant_id path string true "Tenant ID"
// @Router /api/v1/tenants/{tenant_id}/module-access [get]
func (h *ModuleAccessHandler) Get(c *gin.Context) {
	tenantID := c.Param("tenant_id")
	if !matchesActiveTenant(c, tenantID) {
		common.RespondError(c, common.CodeForbidden, "Tenant does not match the active token context")
		return
	}
	// The matrix belongs to the team: it is read for a team the caller is in.
	if tenantID != c.GetString("user_id") {
		if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(c.Request.Context(), tenantID, permission.TenantMember); err != nil {
			respondPermissionError(c, err, false)
			return
		}
	}
	rules, err := h.service.Rules(c.Request.Context(), tenantID)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"tenant_id": tenantID, "rules": rules}, "success")
}

// Set replaces the role matrix of a team. Only the team owner may.
// @Summary Set the role matrix of a team
// @Tags tenants
// @Param tenant_id path string true "Tenant ID"
// @Router /api/v1/tenants/{tenant_id}/module-access [put]
func (h *ModuleAccessHandler) Set(c *gin.Context) {
	tenantID := c.Param("tenant_id")
	if !matchesActiveTenant(c, tenantID) {
		common.RespondError(c, common.CodeForbidden, "Tenant does not match the active token context")
		return
	}
	var req struct {
		Rules map[string][]string `json:"rules"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, "rules is required")
		return
	}
	if err := h.service.SetRules(c.Request.Context(), tenantID, req.Rules); err != nil {
		switch {
		case errors.Is(err, service.ErrModuleRuleInvalid):
			common.RespondError(c, common.CodeBadRequest, err.Error())
		default:
			respondPermissionError(c, err, false)
		}
		return
	}
	h.Get(c)
}
