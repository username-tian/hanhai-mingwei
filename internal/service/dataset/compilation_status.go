package dataset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/ingestion/task"
	"hanhai-mingwei/internal/permission"
	permissionresponse "hanhai-mingwei/internal/permission/response"
)

// CompilationStatus is the dataset-level knowledge-compile lifecycle state
// surfaced by GET /datasets/:id/compilation/status.
//
// State only takes one of idle/pending/running/completed. Error is NOT a fifth
// state: it is a diagnostic attached to a pending/running batch left for retry,
// so the frontend should test `error != ""` on its own (and hide the counts)
// rather than treating it as a peer of state.
type CompilationStatus struct {
	Kind            string     `json:"kind"`                        // normalized requested compile kind
	State           string     `json:"state"`                       // idle | pending | running | completed
	Error           string     `json:"error,omitempty"`             // most recent batch diagnostic (empty when none)
	Progress        float64    `json:"progress"`                    // current claimed batch progress
	CurrentPhase    string     `json:"current_phase,omitempty"`     // current compiler phase
	ProgressMsg     string     `json:"progress_msg,omitempty"`      // bounded phase log for the UI
	Inflight        int        `json:"inflight"`                    // entries currently claimed (in-flight batch)
	Backlog         int        `json:"backlog"`                     // entries still waiting to be claimed
	LastCompletedAt *time.Time `json:"last_completed_at,omitempty"` // last backlog drain
	UpdatedAt       time.Time  `json:"updated_at"`                  // last scheduling-row activity
	// Items carries the per-kind view (工单 K5): arrangement, per-kind job
	// lifecycle and readability for the four pages. The four UI tabs map onto
	// the five canonical kinds with Tree and PageIndex displayed together.
	Items []CompilationStatusItem `json:"items,omitempty"`
}

// CompilationStatusItem is one compile kind's arrangement and outcome for one
// dataset. State is a display hint, not a lifecycle: unconfigured means the
// team never arranged the kind (补齐/团队设置 can change that), disabled means
// the team explicitly closed it, blocked means arranged but the configuration
// is broken (error_code says what is missing), failed means transient
// failures are waiting out their backoff, running/pending mean work is queued
// or in a claimed batch, completed means all current documents have products
// merged and readable, and empty means compiled but genuinely nothing to
// show (never re-run automatically).
type CompilationStatusItem struct {
	Kind            string     `json:"kind"`
	State           string     `json:"state"`
	Configured      bool       `json:"configured"`
	Disabled        bool       `json:"disabled"`
	TemplateID      string     `json:"template_id,omitempty"`
	Source          string     `json:"source,omitempty"` // team_default | public_default
	PlanRevision    int64      `json:"plan_revision"`
	DocsTotal       int        `json:"docs_total"` // valid documents with parsed content
	DocsDone        int        `json:"docs_done"`  // documents with a done job (this kind)
	Pending         int        `json:"pending"`
	Failed          int        `json:"failed"`
	Blocked         int        `json:"blocked"`
	LastMergedAt    *time.Time `json:"last_merged_at,omitempty"`
	LastCompletedAt *time.Time `json:"last_completed_at,omitempty"`
	ErrorCode       string     `json:"error_code,omitempty"`
	Missing         int        `json:"missing"`
	Merging         int        `json:"merging"`
	EmptyDocs       int        `json:"empty_docs"`
	CanBackfill     bool       `json:"can_backfill"`
	CanRetry        bool       `json:"can_retry"`
}

// GetDatasetCompilationStatus returns the scheduling-row lifecycle state for a
// dataset after verifying the caller can read it. When no row exists the
// dataset has never had any compile work, so the state is idle.
func (d *DatasetService) GetDatasetCompilationStatus(ctx context.Context, datasetID, kind string) (CompilationStatus, common.ErrorCode, error) {
	if datasetID == "" {
		return CompilationStatus{}, common.CodeDataError, errors.New("dataset_id is required")
	}
	if err := permission.NewDatabaseChecker(dao.DB).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationRead); err != nil {
		code, permissionErr := permissionresponse.Normalize(err)
		return CompilationStatus{}, code, permissionErr
	}
	requestedKind := strings.ToLower(strings.TrimSpace(kind))
	normalizedKind := normalizeCompilationKind(requestedKind)
	if requestedKind != "" && normalizedKind == "" {
		return CompilationStatus{}, common.CodeDataError, errors.New("unsupported compilation kind")
	}
	st := CompilationStatus{Kind: requestedKind, State: entity.DatasetStateIdle}
	db := dao.GetDB()
	if db == nil {
		return st, common.CodeSuccess, nil
	}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row entity.KnowledgeCompileDataset
		if err := tx.Where("dataset_id = ?", datasetID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil // never compiled -> idle
			}
			return err
		}
		st.State = row.State
		if st.State == "" {
			st.State = entity.DatasetStateIdle
		}
		st.Error = row.ErrorMsg
		st.Progress = row.Progress
		st.CurrentPhase = row.CurrentPhase
		st.ProgressMsg = row.ProgressMsg
		var err error
		st.Inflight, err = countCompilationStatusEntries(ctx, tx, (entity.KnowledgeCompileInflight{}).TableName(), datasetID, normalizedKind)
		if err != nil {
			return err
		}
		st.Backlog, err = countCompilationStatusEntries(ctx, tx, (entity.KnowledgeCompileBacklog{}).TableName(), datasetID, normalizedKind)
		if err != nil {
			return err
		}
		if requestedKind != "" && st.Inflight == 0 && st.Backlog == 0 {
			st.State = entity.DatasetStateIdle
			st.Error = ""
			st.Progress = 0
			st.CurrentPhase = ""
			st.ProgressMsg = ""
		}
		st.LastCompletedAt = row.LastCompletedAt
		st.UpdatedAt = row.UpdatedAt
		return nil
	})
	if err != nil {
		return CompilationStatus{}, common.CodeServerError, err
	}
	if err := d.fillCompilationStatusItems(ctx, db, datasetID, &st); err != nil {
		// items enrich the response; a failure here must not break the
		// lifecycle state the page already renders.
		common.Logger.Warn(fmt.Sprintf("compilation status items for %s: %v", datasetID, err))
	}
	return st, common.CodeSuccess, nil
}

// fillCompilationStatusItems assembles the per-kind items from the team's
// defaults row, the dataset's valid parsed documents, and the jobs of the
// current content revisions.
func (d *DatasetService) fillCompilationStatusItems(ctx context.Context, db *gorm.DB, datasetID string, st *CompilationStatus) error {
	var kb entity.Knowledgebase
	if err := db.WithContext(ctx).Where("id = ?", datasetID).Take(&kb).Error; err != nil {
		return err
	}
	tenantID := kb.TenantID
	plan, err := task.ResolveCompilationPlan(ctx, db, tenantID, &entity.Document{ID: "", KbID: datasetID})
	if err != nil {
		return err
	}
	var docs []entity.Document
	if err := db.WithContext(ctx).
		Where("kb_id = ? AND status = ? AND chunk_num > 0", datasetID, string(entity.StatusValid)).
		Find(&docs).Error; err != nil {
		return err
	}
	revisions := make(map[string]string, len(docs))
	for i := range docs {
		if rev := task.CompileSourceRevision(&docs[i]); rev != "" {
			revisions[docs[i].ID] = rev
		}
	}
	var jobs []entity.KnowledgeCompileJob
	if len(revisions) > 0 {
		jobs, err = dao.NewKnowledgeCompileJobDAO().ListByDataset(ctx, db, tenantID, datasetID)
		if err != nil {
			return err
		}
	}
	canManage := permission.NewDatabaseChecker(db).CheckResource(ctx, permission.ResourceRef{Kind: permission.ResourceKindDataset, ID: datasetID}, permission.OperationUpdate) == nil
	st.Items = currentCompilationItems(plan, revisions, jobs, canManage)
	return nil
}

type compileKey struct{ doc, kind, source string }

// Select once per input. Only the newest applicable version can represent it.
// Never resurrect stale failures or running leases from an older plan.
func latestCompileJobs(jobs []entity.KnowledgeCompileJob, revision int64) map[compileKey]entity.KnowledgeCompileJob {
	out := make(map[compileKey]entity.KnowledgeCompileJob, len(jobs))
	for _, job := range jobs {
		if job.PlanRevision > revision {
			continue
		}
		k := compileKey{job.DocumentID, job.Kind, job.SourceRevision}
		if prior, ok := out[k]; !ok || prior.PlanRevision < job.PlanRevision {
			out[k] = job
		}
	}
	return out
}
func applicableCompile(job entity.KnowledgeCompileJob, planRev int64, template string) bool {
	if job.PlanRevision == planRev {
		return true
	}
	return job.PlanRevision < planRev && template != "" && job.TemplateID == template && job.State == entity.CompileJobDone && job.MergedAt != nil && job.ResultRevision == job.SourceRevision
}

// Count only jobs for the active document and plan. A completed document
// is not a published result until the dataset merge has succeeded.
func currentCompilationItems(plan *task.CompilationPlan, revisions map[string]string, jobs []entity.KnowledgeCompileJob, canManage bool) []CompilationStatusItem {
	byKind := make(map[string]task.PlannedKind)
	for _, p := range plan.Kinds {
		byKind[p.Kind] = p
	}
	latest := latestCompileJobs(jobs, plan.PlanRevision)
	items := make([]CompilationStatusItem, 0, len(entity.CompileKinds))
	for _, kind := range entity.CompileKinds {
		p := byKind[kind]
		item := CompilationStatusItem{Kind: kind, PlanRevision: plan.PlanRevision, DocsTotal: len(revisions),
			TemplateID: p.TemplateID, Source: p.Source, Configured: !p.Disabled && p.TemplateID != "" && p.BlockedReason == "", Disabled: p.Disabled, ErrorCode: p.BlockedReason}
		for docID, rev := range revisions {
			job, ok := latest[compileKey{docID, kind, rev}]
			if !ok || !applicableCompile(job, plan.PlanRevision, p.TemplateID) {
				continue
			}
			switch job.State {
			case entity.CompileJobDone:
				if job.MergedAt == nil || job.ResultRevision != rev {
					item.Merging++
					continue
				}
				item.DocsDone++
				if job.ResultCount == 0 {
					item.EmptyDocs++
				}
				if item.LastMergedAt == nil || job.MergedAt.After(*item.LastMergedAt) {
					item.LastMergedAt = job.MergedAt
				}
			case entity.CompileJobPending, entity.CompileJobRunning:
				item.Pending++
			case entity.CompileJobBlocked:
				item.Blocked++
			case entity.CompileJobFailed:
				item.Failed++
			}
			if item.ErrorCode == "" && (job.State == entity.CompileJobBlocked || job.State == entity.CompileJobFailed) {
				item.ErrorCode = job.LastErrorCode
			}
		}
		item.Missing = max(0, item.DocsTotal-item.DocsDone-item.Pending-item.Merging-item.Blocked-item.Failed)
		switch {
		case item.Disabled:
			item.State = "disabled"
		case p.BlockedReason != "" || item.Blocked > 0:
			item.State = "blocked"
		case !item.Configured:
			item.State = "unconfigured"
		case item.Failed > 0:
			item.State = "failed"
		case item.Pending > 0:
			item.State = "running"
		case item.Merging > 0:
			item.State = "merging"
		case item.DocsTotal == 0:
			item.State = "idle"
		case item.Missing > 0:
			item.State = "missing"
		case item.EmptyDocs == item.DocsTotal:
			item.State = "empty"
		default:
			item.State = "completed"
		}
		item.CanRetry = canManage && item.Configured && (item.Failed > 0 || item.Blocked > 0)
		item.CanBackfill = canManage && item.Configured && item.Missing > 0
		items = append(items, item)
	}
	return items
}

func countCompilationStatusEntries(ctx context.Context, db *gorm.DB, table, datasetID, kind string) (int, error) {
	if kind == "" {
		return dao.CountKnowledgeCompileEntries(ctx, db, table, datasetID)
	}
	entries, err := dao.ListKnowledgeCompileEntries(ctx, db, table, datasetID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		if compilationStatusEntryMatches(entry, kind) {
			count++
		}
	}
	return count, nil
}

func compilationStatusEntryMatches(entry entity.KnowledgeCompileEntry, kind string) bool {
	for _, taskType := range entry.TaskTypes {
		if normalizeCompilationKind(taskType) == kind {
			return true
		}
	}
	if len(entry.TaskTypes) > 0 {
		return false
	}
	if len(entry.Variants) == 0 {
		// Legacy entries without routing metadata can affect every product kind.
		return true
	}
	for _, variant := range entry.Variants {
		if normalizeCompilationKind(variant) == kind {
			return true
		}
		if strings.EqualFold(strings.TrimSpace(variant), "structure") &&
			(kind == "Graph" || kind == "PageIndex" || (kind != "" && additionalStructureCompilationKinds[strings.ToLower(kind)] == kind)) {
			return true
		}
	}
	return false
}

func normalizeCompilationKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "wiki", "artifact":
		return "Wiki"
	case "tree", "raptor":
		return "Tree"
	case "graph", "knowledge_graph", "knowledgegraph":
		return "Graph"
	case "mindmap", "mind_map":
		return "Mindmap"
	case "pageindex", "page_index", "skill":
		return "PageIndex"
	default:
		return additionalStructureCompilationKinds[strings.ToLower(strings.TrimSpace(kind))]
	}
}
