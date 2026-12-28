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

package dataset

// K4：旧知识库的无损补齐。用户已上传的制度不应要求重新上传：负责人打开旧库，
// 看到"已解析 N 份，M 份缺少知识整理"，确认一次后只补缺项（数字为交互示例）。
//
// 本接口绝不清理重建（RebuildDataset 是清库重建，禁止接到补齐入口）：它只为
// 缺失的 (文档 × 类型) 创建计划任务并唤醒现有队列；真正的补齐推理由消费者
// 的计划执行器完成（复用源分块，不重新解析）。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	knowledgecompile "hanhai-mingwei/internal/ingestion/knowledge_compile"
	"hanhai-mingwei/internal/ingestion/task"
	"hanhai-mingwei/internal/permission"
	permissionresponse "hanhai-mingwei/internal/permission/response"
)

// Backfill modes. "missing" schedules what is absent; "retry_failed" re-queues
// the dataset's failed and blocked jobs after an operator fixed the cause.
const (
	BackfillModeMissing     = "missing"
	BackfillModeRetryFailed = "retry_failed"
)

// CreateCompilationJobsRequest is the POST /datasets/{id}/compilation/jobs body.
type CreateCompilationJobsRequest struct {
	// Mode is required: missing or retry_failed.
	Mode string `json:"mode"`
	// Kinds optionally narrows the arrangement to canonical compile kinds
	// (wiki/tree/page_index/graph/mind_map).
	Kinds []string `json:"kinds"`
	// DocumentIDs optionally narrows the enumeration to specific documents of
	// this dataset (each must actually belong to it).
	DocumentIDs []string `json:"document_ids"`
	// RequestID echoes a client-generated batch id; a retry of the same
	// request carries the same id so the caller can correlate responses.
	RequestID string `json:"request_id"`
}

// CompilationJobsResult reports what one backfill request did. accepted =
// newly scheduled (or re-queued) jobs; skipped = eligible documents whose
// kinds already have a done job for the current content; blocked = arranged
// kinds whose configuration is broken (visible in the status, retried by
// retry_failed after the fix); requeued = retry_failed's count.
type CompilationJobsResult struct {
	BatchID  string `json:"batch_id"`
	Mode     string `json:"mode"`
	Docs     int    `json:"docs"`
	Accepted int    `json:"accepted"`
	Skipped  int    `json:"skipped"`
	Blocked  int    `json:"blocked"`
	Requeued int    `json:"requeued"`
}

// CreateCompilationJobs runs one backfill request over one dataset.
func (d *DatasetService) CreateCompilationJobs(ctx context.Context, datasetID string, req CreateCompilationJobsRequest) (*CompilationJobsResult, common.ErrorCode, error) {
	if datasetID == "" {
		return nil, common.CodeDataError, errors.New("dataset_id is required")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != BackfillModeMissing && mode != BackfillModeRetryFailed {
		return nil, common.CodeDataError, errors.New("mode must be missing or retry_failed")
	}
	// 补齐是一次写操作（产生任务与推理计费）：维护权才可发起，读权限不够。
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationUpdate); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return nil, code, permissionErr
	}
	db := dao.GetDB()
	if db == nil {
		return nil, common.CodeServerError, errors.New("metadata database is unavailable")
	}

	result := &CompilationJobsResult{Mode: mode}
	if id := strings.TrimSpace(req.RequestID); id != "" {
		result.BatchID = id
	} else {
		result.BatchID = common.GenerateUUID()
	}

	req.Mode = mode
	return d.scheduleMissingJobs(ctx, db, datasetID, req, result)
}

// scheduleMissingJobs enumerates the dataset's valid, parsed documents and
// schedules every arranged kind whose current content has no done job yet.
// 缺少源分块的文档（从未解析成功）直接计入 skipped——它们需要重新解析，不是
// 一次可以补齐的推理。
func (d *DatasetService) scheduleMissingJobs(ctx context.Context, db *gorm.DB, datasetID string, req CreateCompilationJobsRequest, result *CompilationJobsResult) (*CompilationJobsResult, common.ErrorCode, error) {
	var kb entity.Knowledgebase
	if err := db.WithContext(ctx).Where("id = ?", datasetID).Take(&kb).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.CodeDataError, errors.New("dataset not found")
		}
		return nil, common.CodeServerError, err
	}
	tenantID := kb.TenantID

	// ① 仅枚举当前团队、当前知识库中已启用且有正文的有效文档。
	query := db.WithContext(ctx).
		Where("kb_id = ? AND status = ?", datasetID, string(entity.StatusValid)).
		Where("chunk_num > 0")
	if len(req.DocumentIDs) > 0 {
		query = query.Where("id IN ?", req.DocumentIDs)
	}
	var docs []entity.Document
	if err := query.Find(&docs).Error; err != nil {
		return nil, common.CodeServerError, err
	}
	// A document_ids filter that names unknown documents must be visible: the
	// difference counts as skipped (they cannot be backfilled).
	result.Docs = len(docs)
	if len(req.DocumentIDs) > 0 {
		result.Skipped += len(req.DocumentIDs) - len(docs)
	}
	if len(docs) == 0 {
		return result, common.CodeSuccess, nil
	}

	wanted := map[string]struct{}{}
	for _, kind := range req.Kinds {
		kind = strings.ToLower(strings.TrimSpace(kind))
		if entity.ValidCompileKind(kind) {
			wanted[kind] = struct{}{}
		} else if strings.TrimSpace(kind) != "" {
			return nil, common.CodeDataError, fmt.Errorf("unknown compile kind %q", kind)
		}
	}

	// Existing jobs of these documents, keyed for the done/in-flight check.
	existing, err := dao.NewKnowledgeCompileJobDAO().ListByDocs(ctx, db, tenantID, datasetID, documentIDsOf(docs))
	if err != nil {
		return nil, common.CodeServerError, err
	}
	var byDocKind map[compileKey]entity.KnowledgeCompileJob
	var indexedRevision int64
	wake := make(map[string][]string)
	for i := range docs {
		doc := &docs[i]
		revision := task.CompileSourceRevision(doc)
		if revision == "" {
			result.Skipped++
			continue
		}
		plan, err := task.ResolveCompilationPlan(ctx, db, tenantID, doc)
		if err != nil {
			return nil, common.CodeServerError, err
		}
		docAccepted := make([]string, 0)
		for _, planned := range task.PlannedKindsForJobs(plan) {
			if len(wanted) > 0 {
				if _, keep := wanted[planned.Kind]; !keep {
					continue
				}
			}
			if byDocKind == nil || indexedRevision != plan.PlanRevision {
				indexedRevision = plan.PlanRevision
				byDocKind = latestCompileJobs(existing, indexedRevision)
			}
			job, exists := byDocKind[compileKey{doc.ID, planned.Kind, revision}]
			exists = exists && applicableCompile(job, plan.PlanRevision, planned.TemplateID)
			if req.Mode == BackfillModeRetryFailed {
				if !exists || (job.State != entity.CompileJobFailed && job.State != entity.CompileJobBlocked) {
					result.Skipped++
					continue
				}
				if planned.BlockedReason != "" || planned.TemplateID == "" {
					result.Blocked++
					continue
				}
				changed := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
					Where("id = ? AND state = ?", job.ID, job.State).
					Updates(map[string]any{"state": entity.CompileJobPending, "attempt": 0, "template_id": planned.TemplateID, "next_retry_at": nil, "lease_owner": "", "lease_until": nil, "last_error_code": "", "last_error_msg": ""})
				if changed.Error != nil {
					return nil, common.CodeServerError, changed.Error
				}
				if changed.RowsAffected == 0 {
					result.Skipped++
					continue
				}
				result.Requeued++
				variant, err := task.CompileKindVariant(planned.Kind)
				if err != nil {
					return nil, common.CodeServerError, err
				}
				docAccepted = append(docAccepted, string(variant))
				continue
			}
			if exists {
				// ① 跳过已成功的项（以及同键的任何在途/关闭记录——它们会被
				// 消费者或补齐语义接手，不该重复计费）。
				result.Skipped++
				continue
			}
			state := entity.CompileJobPending
			if planned.BlockedReason != "" {
				state = entity.CompileJobBlocked
				result.Blocked++
			} else {
				result.Accepted++
				variant, verr := task.CompileKindVariant(planned.Kind)
				if verr == nil {
					docAccepted = append(docAccepted, string(variant))
				}
			}
			if _, err := dao.NewKnowledgeCompileJobDAO().SchedulePending(ctx, db, []entity.KnowledgeCompileJob{{
				TenantID:       tenantID,
				DatasetID:      datasetID,
				DocumentID:     doc.ID,
				SourceRevision: revision,
				Kind:           planned.Kind,
				PlanRevision:   plan.PlanRevision,
				TemplateID:     planned.TemplateID,
				State:          state,
				LastErrorCode:  planned.BlockedReason,
			}}); err != nil {
				return nil, common.CodeServerError, err
			}
		}
		if len(docAccepted) > 0 {
			wake[doc.ID] = append(wake[doc.ID], docAccepted...)
		}
	}
	for docID, variants := range wake {
		if err := knowledgecompile.PublishCompleted(ctx, tenantID, datasetID, docID, variants, nil); err != nil {
			// 任务已落库；下一次该库的任何事件也会把消费者带过来。
			common.Logger.Warn(fmt.Sprintf("compilation backfill: wake %s/%s failed: %v", datasetID, docID, err))
		}
	}
	return result, common.CodeSuccess, nil
}

func documentIDsOf(docs []entity.Document) []string {
	ids := make([]string, 0, len(docs))
	for i := range docs {
		ids = append(ids, docs[i].ID)
	}
	return ids
}
