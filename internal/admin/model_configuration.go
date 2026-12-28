package admin

import (
	"context"
	"net/http"
	"strings"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/handler"
	"hanhai-mingwei/internal/permission"

	"github.com/gin-gonic/gin"
)

// adminModelTenant takes its scope only from the validated admin session.
func adminModelTenant(check func(context.Context, string) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := strings.TrimSpace(c.GetString("user_id"))
		tenantID := strings.TrimSpace(c.GetString("tenant_id"))
		if userID == "" {
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "An active administrator workspace is required")
			c.Abort()
			return
		}
		// Community admin tokens carry no workspace claim. Their default
		// workspace is the authenticated user’s own ID, not a request value.
		if tenantID == "" {
			tenantID = userID
		}
		ctx := permission.WithIdentity(c.Request.Context(), userID, tenantID)
		if err := check(ctx, tenantID); err != nil {
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "Model configuration requires workspace administrator permission")
			c.Abort()
			return
		}
		if c.Request.Method != http.MethodGet && c.GetHeader("X-Expected-Model-Workspace") != tenantID {
			common.Respond(c, http.StatusConflict, common.CodeBadRequest, nil, "Workspace changed; reload model configuration before saving")
			c.Abort()
			return
		}
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func (r *Router) registerModelConfiguration(protected *gin.RouterGroup) {
	config := protected.Group("/model-configuration", adminModelTenant(func(ctx context.Context, tenantID string) error {
		return permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, tenantID, permission.TenantAdmin)
	}))
	providers := handler.NewProviderHandler(nil, r.handler.service.modelProviderService, nil)

	config.GET("/scope", func(c *gin.Context) {
		ctx := c.Request.Context()
		tenant, err := r.handler.service.tenantDAO.GetByID(ctx, dao.DB, permission.TenantIDFromContext(ctx))
		if err != nil || tenant == nil {
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "The active workspace is unavailable")
			return
		}
		common.RespondSuccess(c, gin.H{"id": tenant.ID, "name": tenant.Name}, "")
	})
	providers.RegisterChatModels(config)
	config.GET("/providers", providers.ListProviders)
	config.PUT("/providers", providers.AddProvider)
	config.GET("/providers/:provider_id_or_name/instances", providers.ListProviderInstances)
	// The credentials path opts this write out of audit body recording.
	config.POST("/providers/:provider_id_or_name/instances/credentials", providers.CreateProviderInstance)
}
