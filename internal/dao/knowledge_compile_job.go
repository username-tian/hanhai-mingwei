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

package dao

import (
	"context"
	"errors"
	"fmt"
	"hanhai-mingwei/internal/ingestion/knowledge_compile/templates"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

// KnowledgeCompileJobDAO owns the durable execution records for planned
// document-level compilation. The unique key
// (tenant, dataset, document, source_revision, kind, plan_revision) is what
// makes scheduling idempotent: double clicks, queue redeliveries and restarts
// collapse into the same row, so one source revision is billed once per kind.
type KnowledgeCompileJobDAO struct{}

// NewKnowledgeCompileJobDAO creates the DAO.
func NewKnowledgeCompileJobDAO() *KnowledgeCompileJobDAO { return &KnowledgeCompileJobDAO{} }

// SchedulePending inserts one pending job per planned kind. Rows that already
// exist for the same unique key are left untouched (DoNothing): a duplicate
// event for the same source revision never re-bills a completed compile, and a
// still-pending row simply stays pending. It returns the kinds that were newly
// inserted (the ones the caller must wake the queue for).
func (d *KnowledgeCompileJobDAO) SchedulePending(ctx context.Context, db *gorm.DB, jobs []entity.KnowledgeCompileJob) ([]string, error) {
	if len(jobs) == 0 {
		return nil, nil
	}
	for i := range jobs {
		if jobs[i].ID == "" {
			jobs[i].ID = common.GenerateUUID()
		}
		if jobs[i].State == "" {
			jobs[i].State = entity.CompileJobPending
		}
	}
	res := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&jobs)
	if res.Error != nil {
		return nil, res.Error
	}
	inserted := make([]string, 0, len(jobs))
	// Classify per kind: re-read the rows we intended to create and keep the
	// ones that are pending (freshly inserted or still pending from an earlier
	// event for the same revision). A done row for the same revision is NOT
	// returned: it was already compiled once and must not re-notify.
	for _, job := range jobs {
		var existing entity.KnowledgeCompileJob
		err := db.WithContext(ctx).
			Where("tenant_id = ? AND dataset_id = ? AND document_id = ? AND source_revision = ? AND kind = ? AND plan_revision = ?",
				job.TenantID, job.DatasetID, job.DocumentID, job.SourceRevision, job.Kind, job.PlanRevision).
			Take(&existing).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return nil, err
		}
		if existing.State == entity.CompileJobPending || existing.State == entity.CompileJobRunning {
			inserted = append(inserted, job.Kind)
		}
	}
	return inserted, nil
}

// ListByDataset returns every job of one dataset (all states, all documents).
func (d *KnowledgeCompileJobDAO) ListByDataset(ctx context.Context, db *gorm.DB, tenantID, datasetID string) ([]entity.KnowledgeCompileJob, error) {
	var jobs []entity.KnowledgeCompileJob
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND dataset_id = ?", tenantID, datasetID).
		Find(&jobs).Error
	return jobs, err
}

// ListByDocs returns EVERY job of the given documents in one dataset (all
// states) — the backfill API's done/in-flight check reads it.
func (d *KnowledgeCompileJobDAO) ListByDocs(ctx context.Context, db *gorm.DB, tenantID, datasetID string, docIDs []string) ([]entity.KnowledgeCompileJob, error) {
	if len(docIDs) == 0 {
		return nil, nil
	}
	var jobs []entity.KnowledgeCompileJob
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND dataset_id = ? AND document_id IN ?", tenantID, datasetID, docIDs).
		Find(&jobs).Error
	return jobs, err
}

// ListActiveByDocs returns the non-terminal jobs of the given documents in one
// dataset: pending, running (whose lease may or may not have expired), and
// failed/blocked rows are included so the consumer and the status API see the
// full picture; the caller filters by state.
func (d *KnowledgeCompileJobDAO) ListActiveByDocs(ctx context.Context, db *gorm.DB, tenantID, datasetID string, docIDs []string) ([]entity.KnowledgeCompileJob, error) {
	if len(docIDs) == 0 {
		return nil, nil
	}
	var jobs []entity.KnowledgeCompileJob
	err := db.WithContext(ctx).
		Where("tenant_id = ? AND dataset_id = ? AND document_id IN ? AND state IN ?",
			tenantID, datasetID, docIDs,
			[]string{entity.CompileJobPending, entity.CompileJobRunning, entity.CompileJobFailed, entity.CompileJobBlocked}).
		Order("create_time asc").
		Find(&jobs).Error
	return jobs, err
}

// MarkRunning claims one job: it flips pending / failed(due) → running under a
// lease, and retakes a running job whose lease has already expired (a crashed
// executor's claim). The claim only lands while the row is in one of those
// states, so a lease that is still held can never be silently overtaken.
func (d *KnowledgeCompileJobDAO) MarkRunning(ctx context.Context, db *gorm.DB, jobID, leaseOwner string, leaseUntil time.Time) (bool, error) {
	now := time.Now().Local()
	res := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
		Where("id = ? AND (state = ? OR (state = ? AND attempt < 4 AND (next_retry_at IS NULL OR next_retry_at <= ?)) OR (state = ? AND (lease_until IS NOT NULL AND lease_until < ?)))",
			jobID, entity.CompileJobPending, entity.CompileJobFailed, now, entity.CompileJobRunning, now).
		Updates(map[string]any{
			"state":         entity.CompileJobRunning,
			"lease_owner":   leaseOwner,
			"lease_until":   leaseUntil,
			"attempt":       gorm.Expr("attempt + 1"),
			"next_retry_at": nil,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// LeaseHeld reports whether the job row still belongs to leaseOwner within its
// lease window. An executor must re-check this right before submitting results.
func (d *KnowledgeCompileJobDAO) LeaseHeld(ctx context.Context, db *gorm.DB, jobID, leaseOwner string) (bool, error) {
	var job entity.KnowledgeCompileJob
	err := db.WithContext(ctx).
		Where("id = ? AND lease_owner = ? AND state = ? AND lease_until > ?",
			jobID, leaseOwner, entity.CompileJobRunning, time.Now().Local()).
		Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// MarkDone records a successful execution under a still-valid lease. resultCount
// may be 0 (a genuinely empty result — recorded, never re-run). mergedAt is
// left unset here; the consumer sets it after the dataset-level merge accepted
// the products (SetMergedAt).
func (d *KnowledgeCompileJobDAO) MarkDone(ctx context.Context, db *gorm.DB, jobID, leaseOwner string, resultRevision string, resultCount int) error {
	res := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
		Where("id = ? AND lease_owner = ? AND state = ? AND lease_until > ?", jobID, leaseOwner, entity.CompileJobRunning, time.Now().Local()).
		Updates(map[string]any{
			"state":           entity.CompileJobDone,
			"result_revision": resultRevision,
			"result_count":    resultCount,
			"lease_until":     nil,
			"last_error_code": "",
			"last_error_msg":  "",
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("knowledge compile job %s: lease lost before completion", jobID)
	}
	return nil
}

// SetMergedAt stamps the moment the dataset-level merge consumed the job's
// products. Best effort: the products are already written and the job is done.
func (d *KnowledgeCompileJobDAO) SetMergedAt(ctx context.Context, db *gorm.DB, jobID string) {
	now := time.Now().Local()
	db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
		Where("id = ? AND state = ?", jobID, entity.CompileJobDone).
		UpdateColumn("merged_at", now)
}

// MarkFailedWithBackoff records a retriable failure and schedules the next
// attempt at one of the workorder's backoffs (30s, 2min, 10min). The lease is
// released so another worker can retake the job when it falls due.
func (d *KnowledgeCompileJobDAO) MarkFailedWithBackoff(ctx context.Context, db *gorm.DB, jobID, leaseOwner, errorCode, errorMsg string, attempt int) error {
	next := time.Now().Local().Add(BackoffForAttempt(attempt))
	res := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
		Where("id = ? AND lease_owner = ? AND state = ?", jobID, leaseOwner, entity.CompileJobRunning).
		Updates(map[string]any{
			"state":           entity.CompileJobFailed,
			"next_retry_at":   next,
			"lease_owner":     "",
			"lease_until":     nil,
			"last_error_code": errorCode,
			"last_error_msg":  errorMsg,
		})
	return res.Error
}

// BackoffForAttempt maps the attempt number to the next retry delay:
// 30s, 2min, then 10min for every later attempt.
func BackoffForAttempt(attempt int) time.Duration {
	switch {
	case attempt <= 1:
		return 30 * time.Second
	case attempt == 2:
		return 2 * time.Minute
	default:
		return 10 * time.Minute
	}
}

// MarkBlocked moves a job to blocked: a missing template/config, a permission
// gap, or an unsupported format. Blocked jobs never retry on their own; the
// backfill API re-queues them after an admin fixes the configuration.
func (d *KnowledgeCompileJobDAO) MarkBlocked(ctx context.Context, db *gorm.DB, jobID, leaseOwner, errorCode, errorMsg string) error {
	res := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
		Where("id = ? AND lease_owner = ? AND state = ?", jobID, leaseOwner, entity.CompileJobRunning).
		Updates(map[string]any{
			"state":           entity.CompileJobBlocked,
			"lease_owner":     "",
			"lease_until":     nil,
			"last_error_code": errorCode,
			"last_error_msg":  errorMsg,
		})
	return res.Error
}

// CancelForDocs drops every non-terminal job of the given documents — the
// disable/delete paths call this so a retracted document stops compiling. The
// rows are DELETED rather than marked cancelled: a same-key terminal row would
// block the unique index from ever re-scheduling the work if the document comes
// back (re-enable + 补齐), and these rows are operational records, not audit.
func (d *KnowledgeCompileJobDAO) CancelForDocs(ctx context.Context, db *gorm.DB, datasetID string, docIDs []string) error {
	if len(docIDs) == 0 {
		return nil
	}
	return db.WithContext(ctx).
		Where("dataset_id = ? AND document_id IN ? AND state IN ?",
			datasetID, docIDs,
			[]string{entity.CompileJobPending, entity.CompileJobRunning, entity.CompileJobFailed}).
		Delete(&entity.KnowledgeCompileJob{}).Error
}

// RequeueRetryableForDataset re-queues a dataset's blocked and failed jobs
// (the backfill API's retry_failed mode) and returns them so the caller can
// wake their documents. attempt keeps its history; only the retry gate clears.
func (d *KnowledgeCompileJobDAO) RequeueRetryableForDataset(ctx context.Context, db *gorm.DB, tenantID, datasetID string) ([]entity.KnowledgeCompileJob, error) {
	var jobs []entity.KnowledgeCompileJob
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND dataset_id = ? AND state IN ?", tenantID, datasetID,
			[]string{entity.CompileJobBlocked, entity.CompileJobFailed}).
		Find(&jobs).Error; err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return nil, nil
	}
	err := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
		Where("tenant_id = ? AND dataset_id = ? AND state IN ?", tenantID, datasetID,
			[]string{entity.CompileJobBlocked, entity.CompileJobFailed}).
		Updates(map[string]any{
			"state":           entity.CompileJobPending,
			"next_retry_at":   nil,
			"lease_owner":     "",
			"lease_until":     nil,
			"last_error_code": "",
			"last_error_msg":  "",
		}).Error
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

// compileDefaultsEquivalent reports whether two defaults payloads describe
// the same configuration: parsed, re-encoded in a canonical kind order and
// compared semantically, so JSON key order and equivalent spellings do not
// count as a change (工单 F03 问题一).
func compileDefaultsEquivalent(stored, incoming string) bool {
	// 工单 F03/P1-2: 用 ParseCompileDefaultsPayload 规范化后比较——省略
	// disabled 与显式 disabled=false 是同一配置，JSON 键序与写法不影响结果。
	storedParsed, storedErr := entity.ParseCompileDefaultsPayload(stored)
	incomingParsed, incomingErr := entity.ParseCompileDefaultsPayload(incoming)
	if storedErr != nil || incomingErr != nil {
		return false
	}
	if len(storedParsed) != len(incomingParsed) {
		return false
	}
	for kind, inSlot := range incomingParsed {
		stSlot, ok := storedParsed[kind]
		if !ok {
			return false
		}
		if stSlot.Disabled != inSlot.Disabled {
			return false
		}
		if stSlot.TemplateID != inSlot.TemplateID {
			return false
		}
	}
	return true
}

// RequeueBlocked re-queues a team's blocked planned jobs after an admin fixed
// the configuration (team defaults saved, or the backfill API's retry mode).
// Blocked is a team-level condition, so the whole team re-validates at once.
func (d *KnowledgeCompileJobDAO) RequeueBlocked(ctx context.Context, db *gorm.DB, tenantID string) (int64, error) {
	res := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).
		Where("tenant_id = ? AND state = ?", tenantID, entity.CompileJobBlocked).
		Updates(map[string]any{
			"state":           entity.CompileJobPending,
			"next_retry_at":   nil,
			"lease_owner":     "",
			"attempt":         0,
			"last_error_code": "",
			"last_error_msg":  "",
		})
	return res.RowsAffected, res.Error
}

// TenantKnowledgeCompileDefaultDAO reads and writes one team's default
// arrangement per compile kind.
type TenantKnowledgeCompileDefaultDAO struct{}

// NewTenantKnowledgeCompileDefaultDAO creates the DAO.
func NewTenantKnowledgeCompileDefaultDAO() *TenantKnowledgeCompileDefaultDAO {
	return &TenantKnowledgeCompileDefaultDAO{}
}

// Get returns the team's defaults row, or nil when the team never configured
// one (an absent row inherits nothing and is not an error).
func (d *TenantKnowledgeCompileDefaultDAO) Get(ctx context.Context, db *gorm.DB, tenantID string) (*entity.TenantKnowledgeCompileDefault, error) {
	var record entity.TenantKnowledgeCompileDefault
	err := db.WithContext(ctx).Where("tenant_id = ?", tenantID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// Effective returns an initial plan without writing on a settings or status GET.
func (d *TenantKnowledgeCompileDefaultDAO) Effective(ctx context.Context, db *gorm.DB, tenantID string) (*entity.TenantKnowledgeCompileDefault, error) {
	row, err := d.Get(ctx, db, tenantID)
	if err != nil || row != nil || strings.TrimSpace(tenantID) == "" {
		return row, err
	}
	return templates.Defaults(tenantID)
}

// Save upserts the defaults row and bumps its plan revision. The revision read
// and the write happen in one transaction so two concurrent saves cannot reuse
// the same revision number.
// Save upserts the defaults row. 工单 F03 问题一: a payload that normalizes
// to the same semantic configuration as the stored one keeps the old plan
// revision (unchanged=true) — repeated saves of identical settings must not
// invalidate done jobs or reschedule them. The caller re-checks blocked jobs
// either way (fixing a missing template with an identical-looking payload is
// still an unblock event).
func (d *TenantKnowledgeCompileDefaultDAO) Save(ctx context.Context, db *gorm.DB, tenantID, defaults string) (revision int64, unchanged bool, err error) {
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var record entity.TenantKnowledgeCompileDefault
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ?", tenantID).Take(&record).Error
		switch {
		case err == nil:
			revision = record.PlanRevision
			if compileDefaultsEquivalent(record.Defaults, defaults) {
				unchanged = true
				return nil // 相同配置：不升版，done 任务不因重复保存失效
			}
			record.PlanRevision++
			record.Defaults = defaults
			revision = record.PlanRevision
			return tx.Save(&record).Error
		case errors.Is(err, gorm.ErrRecordNotFound):
			// Revision one may already have scheduled jobs for the implicit
			// plan. Never reuse their unique keys for a different template.
			initial, initialErr := templates.Defaults(tenantID)
			if initialErr != nil {
				return initialErr
			}
			revision = initial.PlanRevision
			if !compileDefaultsEquivalent(initial.Defaults, defaults) {
				revision++
			}
			return tx.Create(&entity.TenantKnowledgeCompileDefault{
				TenantID:     tenantID,
				Defaults:     defaults,
				PlanRevision: revision,
			}).Error
		default:
			return err
		}
	})
	return revision, unchanged, err
}
