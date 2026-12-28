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

// ResolveCompilationPlan decides, for one parsed document, which knowledge
// compile kinds are arranged automatically and under which compilation
// template (工单 K2). Priority per kind, highest first:
//
//  1. explicit compiler configuration — the document's pipeline carries a
//     compiler component: its kinds run inline during the parse and are never
//     re-arranged here (原有自定义流程继续使用，系统仅补齐未覆盖的类型);
//  2. the team's own defaults row, where a kind can also be explicitly
//     disabled (明确关闭);
//  3. the public team's defaults row, which is the same table read for a
//     dataset that belongs to the public team itself (被授权的公共默认; a
//     default is never resolved against another team's templates).
//
// Templates are resolved in the document's own tenant at plan time. A template
// that no longer resolves marks the kind blocked (the job is created blocked,
// the status API shows what is missing, and the backfill API re-queues it once
// an administrator fixes the configuration) — it never borrows another team's
// template and never treats a template file name as a database id.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"

	appcommon "hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/engine/types"
	"hanhai-mingwei/internal/entity"
	kccommon "hanhai-mingwei/internal/ingestion/component/knowledge_compiler/common"
	"hanhai-mingwei/internal/publicteam"
)

// Plan sources, surfaced by the status API so the page can explain where a
// kind's configuration came from.
const (
	PlanSourceExplicit = "explicit"       // the document's own pipeline compiles it
	PlanSourceTeam     = "team_default"   // this team's defaults row
	PlanSourcePublic   = "public_default" // the public team's row for its own datasets
)

// PlannedKind is one compile kind's effective arrangement for a document.
type PlannedKind struct {
	// Kind is the canonical compile kind (wiki / tree / page_index / graph /
	// mind_map — matching engine/types.CanonicalCompilationKind).
	Kind string
	// TemplateID is the compilation template resolved in the document's team.
	// Empty when Disabled or Blocked.
	TemplateID string
	// Source explains where the arrangement came from.
	Source string
	// Disabled marks an explicit off in the defaults row: the kind is never
	// arranged for this team until an administrator re-enables it.
	Disabled bool
	// BlockedReason is non-empty when the kind was arranged but its template
	// no longer resolves: missing_template, template_kind_mismatch.
	BlockedReason string
}

// PlanRevisionOf returns the defaults revision the plan was resolved under
// (1 for the built-in plan).
type CompilationPlan struct {
	Kinds        []PlannedKind
	PlanRevision int64
}

// parseCompileDefaults decodes a stored defaults payload. A payload that no
// longer parses reads as "no defaults" for the plan (the team-settings GET
// surfaces the parse error to the administrator separately).
func parseCompileDefaults(raw string) (map[string]entity.CompileDefaultSlot, error) {
	return entity.ParseCompileDefaultsPayload(raw)
}

// taskTypeToCompileKind maps the pipeline's CompiledTaskTypes categories back
// onto canonical compile kinds, so "what the parse produced inline" and "what
// the defaults arrange" speak the same vocabulary.
func taskTypeToCompileKind(taskType string) (string, bool) {
	switch taskType {
	case kccommon.TaskTypeWiki:
		return entity.CompileKindWiki, true
	case kccommon.TaskTypeTree:
		return entity.CompileKindTree, true
	case kccommon.TaskTypePageIndex:
		return entity.CompileKindPageIndex, true
	case kccommon.TaskTypeGraph:
		return entity.CompileKindGraph, true
	case kccommon.TaskTypeMindmap:
		return entity.CompileKindMindMap, true
	}
	return "", false
}

// CompileKindVariant maps a canonical compile kind onto the compiler's
// execution variant (the consumer and the planned executor dispatch on it).
func CompileKindVariant(kind string) (kccommon.Variant, error) {
	switch kind {
	case entity.CompileKindWiki:
		return kccommon.VariantWiki, nil
	case entity.CompileKindTree:
		return kccommon.VariantTree, nil
	case entity.CompileKindPageIndex, entity.CompileKindGraph:
		return kccommon.VariantStructure, nil
	case entity.CompileKindMindMap:
		return kccommon.VariantMindmap, nil
	}
	return "", fmt.Errorf("%w: %q", kccommon.ErrUnknownVariant, kind)
}

// CompileKindToTaskType maps a canonical compile kind to the display task type.
func CompileKindToTaskType(kind string) (string, error) {
	switch kind {
	case entity.CompileKindWiki:
		return kccommon.TaskTypeWiki, nil
	case entity.CompileKindTree:
		return kccommon.TaskTypeTree, nil
	case entity.CompileKindPageIndex:
		return kccommon.TaskTypePageIndex, nil
	case entity.CompileKindGraph:
		return kccommon.TaskTypeGraph, nil
	case entity.CompileKindMindMap:
		return kccommon.TaskTypeMindmap, nil
	}
	return "", fmt.Errorf("%w: %q", kccommon.ErrUnknownVariant, kind)
}

// TaskTypeToCompileKind is the inverse of CompileKindToTaskType (exported for
// the ingestion service and the status API).
func TaskTypeToCompileKind(taskType string) (string, bool) {
	return taskTypeToCompileKind(taskType)
}

// resolveExplicitCompilerKinds reads the compiler configuration the document
// or its pipeline carries and resolves every template it names to its compile
// kind. The result maps kind → one of the template ids that covers it (a
// template group may cover several kinds). Configured templates that no longer
// resolve are skipped: the inline pipeline reports their failure with its own
// semantics, and the default arrangement must not silently duplicate them.
func resolveExplicitCompilerKinds(ctx context.Context, db *gorm.DB, tenantID string, doc *entity.Document) (map[string]string, error) {
	covered := make(map[string]string)
	params, perr := loadWikiCompilerParams(ctx, doc)
	if perr != nil {
		return nil, perr
	}
	if len(params) == 0 {
		return covered, nil
	}
	ids := make([]string, 0)
	if templateID, ok := params["compilation_template_id"].(string); ok && strings.TrimSpace(templateID) != "" {
		ids = append(ids, strings.TrimSpace(templateID))
	}
	groupIDs := stringValues(params["compilation_template_group_id"])
	groupIDs = append(groupIDs, stringValues(params["compilation_template_group_ids"])...)
	if len(groupIDs) > 0 {
		resolved, err := dao.NewCompilationTemplateDAO().ResolveGroupTemplateIDs(ctx, db, tenantID, appcommon.DeduplicateTrimmed(groupIDs))
		if err != nil {
			return nil, err
		}
		ids = append(ids, resolved...)
	}
	ids = appcommon.DeduplicateTrimmed(ids)
	if len(ids) == 0 {
		return covered, nil
	}
	var templates []entity.CompilationTemplate
	if err := db.WithContext(ctx).
		Where("id IN ? AND status = ?", ids, string(entity.StatusValid)).
		Find(&templates).Error; err != nil {
		return nil, err
	}
	for _, template := range templates {
		kind := template.Kind
		if configured, ok := template.Config["kind"].(string); ok && strings.TrimSpace(configured) != "" {
			kind = configured
		}
		canonical := types.CanonicalCompilationKind(kind)
		if !entity.ValidCompileKind(canonical) {
			continue
		}
		if _, seen := covered[canonical]; !seen {
			covered[canonical] = template.ID
		}
	}
	return covered, nil
}

// ResolveCompilationPlan computes the effective arrangement for one document.
// An unconfigured team uses the embedded document templates.
func ResolveCompilationPlan(ctx context.Context, db *gorm.DB, tenantID string, doc *entity.Document) (*CompilationPlan, error) {
	plan := &CompilationPlan{}
	if doc == nil || db == nil {
		return plan, nil
	}

	// 1. Explicit pipeline coverage wins: those kinds compile inline.
	covered, err := resolveExplicitCompilerKinds(ctx, db, tenantID, doc)
	if err != nil {
		return nil, err
	}
	for kind, templateID := range covered {
		plan.Kinds = append(plan.Kinds, PlannedKind{Kind: kind, TemplateID: templateID, Source: PlanSourceExplicit})
	}

	// 2. The team's own defaults row; for a dataset that belongs to the public
	// team the same row is the authorized public default (step 3 of the
	// priority chain — never another team's row, because templates resolve
	// strictly inside one tenant).
	row, err := dao.NewTenantKnowledgeCompileDefaultDAO().Effective(ctx, db, tenantID)
	if err != nil {
		return nil, err
	}
	source := PlanSourceTeam
	if tenantID == publicteam.TeamID {
		source = PlanSourcePublic
	}
	if row != nil {
		plan.PlanRevision = row.PlanRevision
		slots, perr := parseCompileDefaults(row.Defaults)
		if perr != nil {
			// A stored payload that no longer parses arranges nothing; the
			// status API sees an empty default plan and the GET endpoint
			// surfaces the parse error to the administrator.
			return plan, nil
		}
		for _, kind := range entity.CompileKinds {
			if _, isExplicit := covered[kind]; isExplicit {
				continue
			}
			slot, has := slots[kind]
			if !has {
				continue
			}
			if slot.Disabled {
				plan.Kinds = append(plan.Kinds, PlannedKind{Kind: kind, Source: source, Disabled: true})
				continue
			}
			templateID := strings.TrimSpace(slot.TemplateID)
			template, terr := dao.NewCompilationTemplateDAO().GetTemplate(ctx, db, tenantID, templateID)
			if terr != nil {
				plan.Kinds = append(plan.Kinds, PlannedKind{Kind: kind, Source: source, BlockedReason: "missing_template"})
				continue
			}
			tmplKind := template.Kind
			if configured, ok := template.Config["kind"].(string); ok && strings.TrimSpace(configured) != "" {
				tmplKind = configured
			}
			if types.CanonicalCompilationKind(tmplKind) != kind {
				plan.Kinds = append(plan.Kinds, PlannedKind{Kind: kind, Source: source, BlockedReason: "template_kind_mismatch"})
				continue
			}
			plan.Kinds = append(plan.Kinds, PlannedKind{Kind: kind, TemplateID: template.ID, Source: source})
		}
	}
	sortPlanKinds(plan.Kinds)
	return plan, nil
}

func sortPlanKinds(kinds []PlannedKind) {
	sort.Slice(kinds, func(i, j int) bool { return kinds[i].Kind < kinds[j].Kind })
}

// CompileSourceRevision derives the per-content revision a planned job is
// keyed under: the document's content hash collapsed to 13 hex digits (52
// bits — collision-free for any realistic corpus). The community edition
// keeps no dataset-version history (ReserveVersion returns 0), so the hash is
// the revision that survives every build. Same content re-parsed keeps the
// revision and its done jobs; changed content takes a new hash. A document
// without a hash falls back to its content shape (token/chunk counts), which
// still changes when the content changes.
func CompileSourceRevision(doc *entity.Document) string {
	return entity.CompileSourceRevision(doc)
}

// PlannedKindsForJobs filters a plan down to the kinds that need a scheduled
// job: arranged (not explicit, not disabled), regardless of blocked state — a
// blocked kind still gets a job so its state is visible and the backfill API
// can re-queue it after the configuration is fixed.
func PlannedKindsForJobs(plan *CompilationPlan) []PlannedKind {
	out := make([]PlannedKind, 0, len(plan.Kinds))
	for _, kind := range plan.Kinds {
		if kind.Source == PlanSourceExplicit || kind.Disabled {
			continue
		}
		out = append(out, kind)
	}
	return out
}
