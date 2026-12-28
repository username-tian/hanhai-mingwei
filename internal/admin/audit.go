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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
)

// The audit endpoints sit behind the admin login like every other protected
// admin route: only a system administrator reaches them. Each call to them is
// itself recorded by the audit middleware on the admin engine.

// store answers with the audit store, or with an error response when it is
// not configured.
func auditStore(c *gin.Context) audit.Store {
	store := audit.DefaultStore()
	if store == nil {
		common.RespondError(c, common.CodeServerError, "the audit store is not configured")
		return nil
	}
	return store
}

// parseAuditFilter reads the search parameters of the audit list.
func parseAuditFilter(c *gin.Context) (audit.Filter, bool) {
	filter := audit.Filter{
		UserID:       strings.TrimSpace(c.Query("user_id")),
		TenantID:     strings.TrimSpace(c.Query("tenant_id")),
		Category:     strings.TrimSpace(c.Query("category")),
		Operation:    strings.TrimSpace(c.Query("operation")),
		ResourceKind: strings.TrimSpace(c.Query("resource_kind")),
		ResourceID:   strings.TrimSpace(c.Query("resource_id")),
		Keyword:      strings.TrimSpace(c.Query("keyword")),
	}
	for name, target := range map[string]*time.Time{"from": &filter.From, "to": &filter.To} {
		if raw := strings.TrimSpace(c.Query(name)); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				common.RespondError(c, common.CodeBadRequest, fmt.Sprintf("%s must be an RFC 3339 time", name))
				return filter, false
			}
			*target = parsed
		}
	}
	switch strings.ToLower(strings.TrimSpace(c.Query("result"))) {
	case "failed":
		failed := true
		filter.Failed = &failed
	case "success":
		failed := false
		filter.Failed = &failed
	}
	page, pageSize, err := common.ParsePagination(c.Request.URL.Query())
	if err != nil {
		common.RespondError(c, common.CodeBadRequest, err.Error())
		return filter, false
	}
	filter.Limit, filter.Offset = pageSize, (page-1)*pageSize
	return filter, true
}

// ListAuditEvents lists the audit events, newest first.
// @Summary List audit events
// @Tags audit
// @Router /api/v1/admin/audit/events [get]
func (h *Handler) ListAuditEvents(c *gin.Context) {
	store := auditStore(c)
	if store == nil {
		return
	}
	filter, ok := parseAuditFilter(c)
	if !ok {
		return
	}
	events, total, err := store.Search(c.Request.Context(), filter)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"items": summarizeEvents(events), "total": total}, "success")
}

// ShowAuditEvent returns one event with its detail.
// @Summary Show an audit event
// @Tags audit
// @Param seq path int true "Chain number"
// @Router /api/v1/admin/audit/events/{seq} [get]
func (h *Handler) ShowAuditEvent(c *gin.Context) {
	store := auditStore(c)
	if store == nil {
		return
	}
	seq, err := strconv.ParseUint(strings.TrimSpace(c.Param("seq")), 10, 64)
	if err != nil || seq == 0 {
		common.RespondError(c, common.CodeBadRequest, "seq must be a positive number")
		return
	}
	event, err := store.Get(c.Request.Context(), seq)
	if errors.Is(err, audit.ErrNotFound) {
		common.RespondError(c, common.CodeNotFound, "no audit event has this number")
		return
	}
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, summarizeEvent(*event), "success")
}

// AuditChainStatus reports the end of the chain and whether it is whole.
// @Summary Verify the audit chain
// @Tags audit
// @Router /api/v1/admin/audit/chain [get]
func (h *Handler) AuditChainStatus(c *gin.Context) {
	store := auditStore(c)
	if store == nil {
		return
	}
	head, hash, err := audit.ChainHead(c.Request.Context(), dao.DB)
	if err != nil && !errors.Is(err, audit.ErrChainEmpty) {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	result, err := audit.Verify(c.Request.Context(), store)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{
		"head_seq": head, "head_hash": hash, "checked": result.Checked,
		"whole": result.Seq == 0, "broken_seq": result.Seq, "reason": result.Reason,
	}, "success")
}

// ExportAuditEvents streams the matching events as JSON lines. The export is
// itself an audited call.
// @Summary Export audit events
// @Tags audit
// @Router /api/v1/admin/audit/export [get]
func (h *Handler) ExportAuditEvents(c *gin.Context) {
	store := auditStore(c)
	if store == nil {
		return
	}
	filter, ok := parseAuditFilter(c)
	if !ok {
		return
	}
	// The export walks the matching events in pages of a thousand, from the
	// oldest page to the newest, so a long result is streamed without holding
	// it all in memory and the file stays in chain order.
	filter.Limit, filter.Offset = 1000, 0
	_, total, err := store.Search(c.Request.Context(), filter)
	if err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	c.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="audit-events.jsonl"`)
	c.Status(http.StatusOK)
	encoder := json.NewEncoder(c.Writer)
	// 摘要导出注明脱敏：本文件不是可验证的完整原始链（校验走 /audit/chain）。
	_, _ = c.Writer.WriteString(auditExportNote + "\n")
	// Search returns the newest events first, so the walk starts at the last
	// page and every page is written backwards.
	for filter.Offset = (int(total) - 1) / filter.Limit * filter.Limit; filter.Offset >= 0; filter.Offset -= filter.Limit {
		events, _, err := store.Search(c.Request.Context(), filter)
		if err != nil {
			_, _ = c.Writer.WriteString(fmt.Sprintf("\n{\"export_error\":%q}\n", err.Error()))
			return
		}
		projected := summarizeEvents(events)
		for i := len(projected) - 1; i >= 0; i-- {
			if err := encoder.Encode(projected[i]); err != nil {
				return
			}
		}
		c.Writer.Flush()
	}
}

// ListAuditArchives lists the months copied to object storage.
// @Summary List audit archives
// @Tags audit
// @Router /api/v1/admin/audit/archives [get]
func (h *Handler) ListAuditArchives(c *gin.Context) {
	var archives []entity.AuditArchive
	if err := dao.DB.WithContext(c.Request.Context()).Order("month DESC").Find(&archives).Error; err != nil {
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	if archives == nil {
		archives = []entity.AuditArchive{}
	}
	common.RespondSuccess(c, gin.H{"items": archives, "total": len(archives)}, "success")
}
