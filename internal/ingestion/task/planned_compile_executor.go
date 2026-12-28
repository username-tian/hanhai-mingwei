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

package task

// PlannedCompileExecutor implements knowledge_compile.PlannedCompileExecutor:
// it produces the document-level products one planned job asks for, from the
// SAME parsed chunks the pipeline wrote (工单 K3 第二步：复用源分块，按类型独立
// 生成). One invocation runs exactly one template — the one the job pinned —
// so a template error fails its own kind and never takes the other kinds down
// (component.go 的 Invoke 遇到模板错误可能直接返回，四项不共用一次不可拆分的调用).

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	appcommon "hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/engine"
	"hanhai-mingwei/internal/engine/types"
	"hanhai-mingwei/internal/entity"
	knowledgecompiler "hanhai-mingwei/internal/ingestion/component/knowledge_compiler"
	"hanhai-mingwei/internal/ingestion/task/indexdoc"
)

// PlannedCompileExecutor executes planned (default-arranged) compiles.
type PlannedCompileExecutor struct {
	db     *gorm.DB
	engine engine.DocEngine
}

// NewPlannedCompileExecutor builds the executor. Both handles come from the
// ingestor's Deps bundle at the assembly point.
func NewPlannedCompileExecutor(db *gorm.DB, eng engine.DocEngine) *PlannedCompileExecutor {
	return &PlannedCompileExecutor{db: db, engine: eng}
}

// Blocked reason codes recorded on the job row (stable, machine-readable).
const (
	plannedBlockedMissingTemplate = "missing_template"
	plannedBlockedKindMismatch    = "template_kind_mismatch"
	plannedBlockedNoSourceChunks  = "missing_source_chunks"
)

// ExecutePlannedCompile compiles one document under one compilation template
// and persists the kind's doc-level products (available_int=0). It returns the
// number of rows persisted (0 is a legitimate, recorded outcome — 关系图谱
// "未找到明确关系" counts as done), blocked=true when the configuration or the
// source makes the kind unrunnable until an operator intervenes, and err for
// transient failures (LLM/storage) which the job retries with backoff.
func (x *PlannedCompileExecutor) ExecutePlannedCompile(ctx context.Context, job entity.KnowledgeCompileJob, commit func(func() error) error) (int, bool, error) {
	tenant, kb, docID, kind, templateID := job.TenantID, job.DatasetID, job.DocumentID, job.Kind, job.TemplateID
	if x == nil || x.db == nil || x.engine == nil {
		return 0, true, fmt.Errorf("planned compile executor is not wired (db/engine missing)")
	}
	if !entity.ValidCompileKind(kind) {
		return 0, true, fmt.Errorf("unknown compile kind %q", kind)
	}
	templateID = strings.TrimSpace(templateID)
	if templateID == "" {
		return 0, true, fmt.Errorf("%s: no template id on job", plannedBlockedMissingTemplate)
	}

	// 1. The job's template must exist in THIS team and be valid. A template
	// from another team is never borrowed (不得跨团队取凭据) — it simply reads
	// as missing here.
	template, err := dao.NewCompilationTemplateDAO().GetTemplate(ctx, x.db, tenant, templateID)
	if err != nil {
		return 0, true, fmt.Errorf("%s: %v", plannedBlockedMissingTemplate, err)
	}
	// 2. The template's kind must still match the slot it was planned under.
	templateKind := template.Kind
	if configured, ok := template.Config["kind"].(string); ok && strings.TrimSpace(configured) != "" {
		templateKind = configured
	}
	if types.CanonicalCompilationKind(templateKind) != kind {
		return 0, true, fmt.Errorf("%s: template %s now compiles %q, job asks for %q", plannedBlockedKindMismatch, template.ID, templateKind, kind)
	}

	current := func() error {
		var doc entity.Document
		if err := x.db.WithContext(ctx).Where("id = ? AND kb_id = ? AND status = ? AND chunk_num > 0", docID, kb, string(entity.StatusValid)).Take(&doc).Error; err != nil {
			return err
		}
		if CompileSourceRevision(&doc) != job.SourceRevision {
			return fmt.Errorf("document changed during compilation")
		}
		plan, err := ResolveCompilationPlan(ctx, x.db, tenant, &doc)
		if err != nil {
			return err
		}
		for _, slot := range PlannedKindsForJobs(plan) {
			if plan.PlanRevision == job.PlanRevision && slot.Kind == kind && slot.TemplateID == templateID && slot.BlockedReason == "" {
				return nil
			}
		}
		return fmt.Errorf("compilation plan changed")
	}
	if err := current(); err != nil {
		return 0, true, err
	}
	// 3. Source chunks: the same active chunks the pipeline parsed, WITHOUT the
	// derived compile rows (排除带 compile_kwd 的派生块，避免把摘要再次当原文).
	chunks, err := loadDocSourceChunks(ctx, x.engine, tenant, kb, docID)
	if err != nil {
		return 0, false, fmt.Errorf("load source chunks: %w", err)
	}
	if len(chunks) == 0 {
		// 缺少源分块：该文件需要重新解析，不是一次可以自动重试的失败。
		return 0, true, fmt.Errorf("%s: document has no active source chunks; re-parse it first", plannedBlockedNoSourceChunks)
	}

	// 4. Invoke the component with the single pinned template.
	component, err := knowledgecompiler.NewKnowledgeCompilerComponent("PlannedCompiler", map[string]any{
		"compilation_template_id": template.ID,
	})
	if err != nil {
		return 0, true, fmt.Errorf("%s: %v", plannedBlockedMissingTemplate, err)
	}
	output, err := component.Invoke(ctx, x.db, map[string]any{
		"chunks":           chunks,
		"tenant_id":        tenant,
		"dataset_id":       kb,
		"kb_id":            kb,
		"doc_id":           docID,
		"wiki_incremental": true,
	})
	if err != nil {
		// Template/LLM/storage failures surface as transient: the job backs off
		// (30s/2min/10min) and the same template is retried — 修复依赖后重试.
		return 0, false, fmt.Errorf("invoke %s compiler: %w", kind, err)
	}

	// 5. Collect this kind's rows from the output.
	rows := plannedRowsForKind(output, kind)

	// Write first. Failed indexing must never be preceded by removal of
	// the last usable products. Preserve IDs shared by both generations.
	err = commit(func() error {
		if err := current(); err != nil {
			return err
		}
		held, err := dao.NewKnowledgeCompileJobDAO().LeaseHeld(ctx, x.db, job.ID, job.LeaseOwner)
		if err != nil {
			return err
		}
		if !held {
			return fmt.Errorf("compile lease expired before write")
		}
		keep := make(map[string]bool, len(rows))
		for _, row := range rows {
			id := anyString(row["id"])
			if id == "" {
				return fmt.Errorf("missing product id")
			}
			keep[id] = true
			row["available_int"] = 0
			indexdoc.RenameTextToContentWithWeight(row)
		}
		if len(rows) > 0 {
			if _, err := x.engine.InsertChunks(ctx, rows, fmt.Sprintf("ragflow_%s", tenant), kb, ""); err != nil {
				return fmt.Errorf("persist %s products: %w", kind, err)
			}
		}
		if err := current(); err != nil {
			return err
		}
		held, err = dao.NewKnowledgeCompileJobDAO().LeaseHeld(ctx, x.db, job.ID, job.LeaseOwner)
		if err != nil {
			return err
		}
		if !held {
			return fmt.Errorf("compile lease expired before cleanup")
		}
		if err := deleteDocLevelRowsOfKind(ctx, x.engine, tenant, kb, docID, kind, keep); err != nil {
			return err
		}
		// 7. Wiki-only extra: persist the active MAP plan so a later incremental
		// wiki compile (dirty path) can plan from it, and record the versions
		// best effort like the pipeline does.
		if kind == entity.CompileKindWiki {
			if states, serr := wikiActiveStates(output); serr == nil && len(states) > 0 {
				if perr := putWikiActiveStates(ctx, x.engine, states); perr != nil {
					appcommon.Warn("planned wiki compile: persist active MAP state failed",
						zap.String("document_id", docID), zap.Error(perr))
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, false, err
	}

	appcommon.Info("planned compile: products persisted",
		zap.String("dataset_id", kb),
		zap.String("document_id", docID),
		zap.String("kind", kind),
		zap.Int("rows", len(rows)))
	return len(rows), false, nil
}

// plannedRowsForKind extracts the output chunk rows belonging to one compile
// kind. Wiki keeps its row-type filter (pages and sections only — entities and
// relations are dataset-merge concerns); every other kind matches on the
// canonical compile kind of the row.
func plannedRowsForKind(output map[string]any, kind string) []map[string]any {
	rows := make([]map[string]any, 0)
	items, _ := output["chunks"].([]any)
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if types.IsNavigationRow(row) {
			continue
		}
		if kind == entity.CompileKindWiki {
			role := types.CompilationRowType(row)
			if role == "wiki_page" || role == "wiki_section" {
				rows = append(rows, row)
			}
			continue
		}
		if types.CanonicalCompilationKind(types.CompilationKind(row)) == kind {
			rows = append(rows, row)
		}
	}
	return rows
}

// deleteDocLevelRowsOfKind removes the doc-level (available_int=0) rows of one
// compile kind for one document, by id. It is a bounded search-then-delete so
// each kind only ever replaces its own rows.
func deleteDocLevelRowsOfKind(ctx context.Context, docEngine engine.DocEngine, tenant, kb, docID, kind string, keep map[string]bool) error {
	indexName := fmt.Sprintf("ragflow_%s", tenant)
	staleIDs := make([]string, 0, 16)
	for offset := 0; ; offset += 1000 {
		result, err := docEngine.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{indexName},
			KbIDs:        []string{kb},
			Offset:       offset,
			Limit:        1000,
			SelectFields: []string{"id", "doc_id", "compile_kwd", "compilation_template_kind_kwd", "type_kwd"},
			Filter: map[string]any{
				"doc_id":        []string{docID},
				"available_int": 0,
			},
		})
		if err != nil {
			return err
		}
		if result == nil {
			break
		}
		for _, row := range result.Chunks {
			rowKind := ""
			if kind == entity.CompileKindWiki {
				role := types.CompilationRowType(row)
				if role == "wiki_page" || role == "wiki_section" {
					rowKind = entity.CompileKindWiki
				}
			} else {
				if canonical := types.CanonicalCompilationKind(types.CompilationKind(row)); canonical == kind {
					rowKind = canonical
				}
			}
			if rowKind != kind {
				continue
			}
			if id := anyString(row["id"]); id != "" && !keep[id] {
				staleIDs = append(staleIDs, id)
			}
		}
		if len(result.Chunks) == 0 || int64(offset+len(result.Chunks)) >= result.Total {
			break
		}
	}
	if len(staleIDs) == 0 {
		return nil
	}
	_, err := docEngine.DeleteChunks(ctx, map[string]any{"id": staleIDs}, indexName, kb)
	return err
}
