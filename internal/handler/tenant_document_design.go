package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	docgenstore "hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// DocumentDesign is owner-only. The server, not the request body, selects
// the team. Members receive a snapshot through document generation.
func (h *TenantHandler) DocumentDesign(c *gin.Context) {
	ctx := c.Request.Context()
	team := permission.TenantIDFromContext(ctx)
	if team == "" {
		team = permission.UserIDFromContext(ctx)
	}
	if team == "" || team != c.Param("tenant_id") || !matchesActiveTenant(c, team) {
		common.RespondError(c, common.CodeForbidden, "当前团队已切换，请刷新后重试")
		return
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckTenant(ctx, team, permission.TenantOwner); err != nil {
		respondPermissionError(c, err, false)
		return
	}
	if c.Request.Method == http.MethodPut {
		common.StartOperationLog(c, "update_document_design")
		defer common.FinishOperationLog(c)
		var input struct {
			Theme   *string `json:"theme"`
			Fonts   *string `json:"fonts"`
			Primary *string `json:"primary"`
			Accent  *string `json:"accent"`
		}
		if err := c.ShouldBindJSON(&input); err != nil || input.Theme == nil || input.Fonts == nil || input.Primary == nil || input.Accent == nil {
			common.RespondError(c, common.CodeBadRequest, "请完整提交文档样式")
			return
		}
		row := &entity.TenantDocumentDesign{TenantID: team, Theme: *input.Theme, Fonts: *input.Fonts, Primary: *input.Primary, Accent: *input.Accent}
		if !docgenstore.ValidTeamDesign(row) {
			common.RespondError(c, common.CodeBadRequest, "请选择内置主题、字体及两种不同的颜色")
			return
		}
		if err := dao.PutTeamDocumentDesign(ctx, dao.DB, row); err != nil {
			jsonInternalError(c, err)
			return
		}
		common.RespondSuccess(c, row, "saved")
		return
	}
	row, err := dao.TeamDocumentDesign(ctx, dao.DB, team)
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	common.RespondSuccess(c, row, "success")
}
