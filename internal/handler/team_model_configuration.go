package handler

import (
	"net/http"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"

	"github.com/gin-gonic/gin"
)

// RegisterTeamModelConfiguration uses only the current workspace session.
// The system console retains its own separate superuser gate.
func (h *ProviderHandler) RegisterTeamModelConfiguration(models *gin.RouterGroup) {
	config := models.Group("/configuration", func(c *gin.Context) {
		ctx := c.Request.Context()
		id, err := service.ModelAdminWorkspace(ctx)
		if err != nil || id == "" {
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "Team administrator required")
			c.Abort()
			return
		}
		if c.Request.Method != http.MethodGet && c.GetHeader("X-Expected-Model-Workspace") != id {
			common.Respond(c, http.StatusConflict, common.CodeBadRequest, nil, "Workspace changed")
			c.Abort()
			return
		}
		c.Request = c.Request.WithContext(permission.WithIdentity(ctx, permission.UserIDFromContext(ctx), id))
		c.Next()
	})
	config.GET("/scope", func(c *gin.Context) {
		ctx := c.Request.Context()
		tenant, err := dao.NewTenantDAO().GetByID(ctx, dao.DB, permission.TenantIDFromContext(ctx))
		if err != nil || tenant == nil {
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "Workspace unavailable")
			return
		}
		common.RespondSuccess(c, gin.H{"id": tenant.ID, "name": tenant.Name}, "")
	})
	h.RegisterChatModels(config)
}

func (h *ProviderHandler) RegisterChatModels(config *gin.RouterGroup) {
	config.PUT("/models/:id/default", func(c *gin.Context) {
		if err := h.modelProviderService.SelectTeamChatModel(c.Request.Context(), c.Param("id")); err != nil {
			common.Respond(c, http.StatusConflict, common.CodeBadRequest, nil, "Model unavailable; refresh the list")
			return
		}
		common.RespondSuccess(c, true, "")
	})
	config.GET("/models", func(c *gin.Context) {
		models, err := h.modelProviderService.ListAdminCustomModels(c.Request.Context())
		if err != nil {
			common.Respond(c, http.StatusInternalServerError, 500, nil, "load")
			return
		}
		common.RespondSuccess(c, models, "")
	})
	save := func(c *gin.Context) {
		var in service.AdminCustomModelInput
		if c.ShouldBindJSON(&in) != nil {
			common.Respond(c, http.StatusBadRequest, 400, nil, "invalid-form")
			return
		}
		model, issue := h.modelProviderService.SaveAdminCustomModel(c.Request.Context(), c.Param("id"), in)
		if issue != "" {
			common.Respond(c, http.StatusOK, 400, gin.H{"issue": issue}, "Model configuration failed")
			return
		}
		common.RespondSuccess(c, model, "")
	}
	config.POST("/models/credentials", save)
	config.PUT("/models/:id/credentials", save)
}
