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

package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway"
)

// The model usage and quota endpoints sit behind the admin login like every
// other protected admin route: only a system administrator reaches them. Each
// call to them is itself recorded by the audit middleware on the admin engine.
// They read and set what the model gateway counted and what it holds a caller
// to, in the metadata store.

// modelGateway answers with the gateway over the metadata store, or with an
// error response when the store is not connected.
func modelGateway(c *gin.Context) *gateway.Service {
	if dao.DB == nil {
		common.RespondError(c, common.CodeServerError, "the metadata store is not connected")
		return nil
	}
	return gateway.New(dao.DB)
}

// parseUsageReportQuery reads the search parameters of the usage report: which
// calls, over which days, summed by what. A team, a user or a model left empty
// matches every one, and so does a day: the report then covers the last thirty.
func parseUsageReportQuery(c *gin.Context) (gateway.UsageReportQuery, bool) {
	query := gateway.UsageReportQuery{
		TenantID: strings.TrimSpace(c.Query("tenant_id")),
		UserID:   strings.TrimSpace(c.Query("user_id")),
		ModelID:  strings.TrimSpace(c.Query("model_id")),
		GroupBy:  strings.TrimSpace(c.Query("group_by")),
	}
	for _, name := range []string{"from", "to"} {
		raw := strings.TrimSpace(c.Query(name))
		if raw == "" {
			continue
		}
		// A day of the server's calendar, the one the gateway counts on.
		parsed, err := time.ParseInLocation(time.DateOnly, raw, time.Local)
		if err != nil {
			common.RespondError(c, common.CodeBadRequest, fmt.Sprintf("%s must be a date, YYYY-MM-DD", name))
			return query, false
		}
		if name == "from" {
			query.From = parsed
		} else {
			query.To = parsed
		}
	}
	return query, true
}

// ShowModelUsage sums the model usage by a grouping: a day, a team, a user, a
// model, a provider or a model type. The report says which days it covers and
// totals the rows.
// @Summary Model usage report
// @Tags model-usage
// @Param tenant_id query string false "One team"
// @Param user_id query string false "One user"
// @Param model_id query string false "One model"
// @Param from query string false "First day counted, YYYY-MM-DD"
// @Param to query string false "Last day counted, YYYY-MM-DD"
// @Param group_by query string false "day | team | user | model | provider | type"
// @Router /api/v1/admin/model-usage [get]
func (h *Handler) ShowModelUsage(c *gin.Context) {
	svc := modelGateway(c)
	if svc == nil {
		return
	}
	query, ok := parseUsageReportQuery(c)
	if !ok {
		return
	}
	report, err := svc.UsageReport(c.Request.Context(), query)
	if errors.Is(err, gateway.ErrInvalidUsageReport) {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return
	}
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, report, "success")
}

// ListModelQuotas lists the quotas, each with the scope it holds and with what
// that scope has used of it in the period the quota is in.
// @Summary List model quotas
// @Tags model-usage
// @Router /api/v1/admin/model-quotas [get]
func (h *Handler) ListModelQuotas(c *gin.Context) {
	svc := modelGateway(c)
	if svc == nil {
		return
	}
	quotas, err := svc.Quotas(c.Request.Context())
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	items, err := quotaUsage(c.Request.Context(), svc, quotas)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"items": items, "total": len(items)}, "success")
}

// quotaView is a quota as the list answers with it: what it holds, and how much
// of that its scope has used in the period the quota is in.
type quotaView struct {
	entity.ModelQuota
	// PeriodStart is when the quota's current period began on the server's
	// calendar. It is absent for a period the gateway cannot count, whose
	// usage is not summed either.
	PeriodStart *time.Time `json:"period_start"`
	// UsedTokens and UsedCalls are what the quota's scope spent since its
	// period began, counted the way the quota check counts a call: a poll of a
	// task is not a call.
	UsedTokens int64 `json:"used_tokens"`
	UsedCalls  int64 `json:"used_calls"`
}

// quotaUsage says of every quota how much of it its scope has used in the
// period the quota is in, as the gateway's quota check counts it. The window
// and the counting are the gateway's own, so the list never falls from what
// the check holds a call to.
func quotaUsage(ctx context.Context, svc *gateway.Service, quotas []entity.ModelQuota) ([]quotaView, error) {
	usages, err := svc.QuotaUsages(ctx, quotas)
	if err != nil {
		return nil, err
	}
	items := make([]quotaView, len(usages))
	for i, usage := range usages {
		items[i] = quotaView{ModelQuota: quotas[i], UsedTokens: usage.Tokens, UsedCalls: usage.Calls}
		if !usage.From.IsZero() {
			start := usage.From
			items[i].PeriodStart = &start
		}
	}
	return items, nil
}

// SetModelQuota stores a quota and replaces the one already on its scope: the
// team, the user, the model and the period it names. The scope is free. A
// quota left empty is how one that should stop applying is removed; this call
// refuses a quota that limits nothing and answers with the quota as stored.
// @Summary Set a model quota
// @Tags model-usage
// @Accept json
// @Router /api/v1/admin/model-quotas [put]
func (h *Handler) SetModelQuota(c *gin.Context) {
	svc := modelGateway(c)
	if svc == nil {
		return
	}
	var quota entity.ModelQuota
	if err := c.ShouldBindJSON(&quota); err != nil {
		common.RespondError(c, common.CodeBadRequest, "the quota must be the JSON of one: "+err.Error())
		return
	}
	// A quota is told by what it holds, never by the id of a row: the one on
	// the scope it names is the one it replaces.
	quota.ID = ""
	if err := svc.SetQuota(c.Request.Context(), &quota); err != nil {
		if errors.Is(err, gateway.ErrInvalidQuota) {
			common.RespondError(c, common.CodeBadRequest, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, quota, "success")
}

// DeleteModelQuota removes a quota.
// @Summary Delete a model quota
// @Tags model-usage
// @Param id path string true "Quota id"
// @Router /api/v1/admin/model-quotas/{id} [delete]
func (h *Handler) DeleteModelQuota(c *gin.Context) {
	svc := modelGateway(c)
	if svc == nil {
		return
	}
	err := svc.DeleteQuota(c.Request.Context(), c.Param("id"))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		common.RespondError(c, common.CodeNotFound, "no model quota has this id")
	case err != nil:
		common.RespondError(c, common.CodeServerError, err.Error())
	default:
		common.RespondSuccess(c, nil, "success")
	}
}
