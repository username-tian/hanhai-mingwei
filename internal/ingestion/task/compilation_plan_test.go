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

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/publicteam"
)

func planTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.CompilationTemplate{}, &entity.TenantKnowledgeCompileDefault{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seedTemplate(t *testing.T, db *gorm.DB, id, tenant, kind string) {
	t.Helper()
	status := string(entity.StatusValid)
	if err := db.Create(&entity.CompilationTemplate{
		ID: id, TenantID: &tenant, Kind: kind, Config: entity.JSONMap{}, Status: &status,
	}).Error; err != nil {
		t.Fatalf("seed template %s: %v", id, err)
	}
}

func planKinds(plan *CompilationPlan) map[string]PlannedKind {
	out := map[string]PlannedKind{}
	for _, k := range plan.Kinds {
		out[k.Kind] = k
	}
	return out
}

// No visit to settings is needed before the first upload.
func TestResolveCompilationPlanWithoutDefaultsUsesEmbeddedTemplates(t *testing.T) {
	db := planTestDB(t)
	plan, err := ResolveCompilationPlan(t.Context(), db, "team-1", &entity.Document{ID: "doc1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(PlannedKindsForJobs(plan)) != 5 || plan.PlanRevision != 1 {
		t.Fatalf("initial plan: %+v", plan)
	}
	resolve := newKnowledgeCompilerTemplateResolver()
	for _, slot := range plan.Kinds {
		if slot.BlockedReason != "" || slot.TemplateID == "" {
			t.Fatalf("missing template: %+v", slot)
		}
		tmpl, err := resolve(t.Context(), db, "team-1", slot.TemplateID)
		if err != nil || len(tmpl.Config) < 2 || tmpl.Kind != tmpl.Config["kind"] {
			t.Fatalf("invalid %s: %v", slot.Kind, err)
		}
		if _, err = resolve(t.Context(), db, "team-2", slot.TemplateID); err == nil {
			t.Fatal("template crossed teams")
		}
		tmpl.Config["kind"] = "changed"
		fresh, err := resolve(t.Context(), db, "team-1", slot.TemplateID)
		if err != nil || fresh.Config["kind"] == "changed" {
			t.Fatal("template leaked mutable state")
		}
	}
	if err := db.Create(&entity.TenantKnowledgeCompileDefault{TenantID: "team-1", PlanRevision: 2, Defaults: `{"wiki":{"disabled":true}}`}).Error; err != nil {
		t.Fatal(err)
	}
	plan, err = ResolveCompilationPlan(t.Context(), db, "team-1", &entity.Document{ID: "doc1"})
	if err != nil || len(plan.Kinds) != 1 || !plan.Kinds[0].Disabled || len(PlannedKindsForJobs(plan)) != 0 {
		t.Fatalf("manual choices overridden: %+v %v", plan, err)
	}
}

// The full default chain: configured kinds get their templates, an explicit
// off stays off, a missing template blocks, and a wrong-kind template blocks.
func TestResolveCompilationPlanFromTeamDefaults(t *testing.T) {
	db := planTestDB(t)
	seedTemplate(t, db, "tpl-wiki", "team-1", "wiki")
	seedTemplate(t, db, "tpl-tree", "team-1", "tree")
	seedTemplate(t, db, "tpl-graph", "team-1", "knowledge_graph")
	seedTemplate(t, db, "tpl-mm", "team-1", "mind_map")
	seedTemplate(t, db, "tpl-wrong", "team-1", "tree") // placed in the wiki slot below

	defaults := `{
		"wiki": {"template_id": "tpl-wiki"},
		"tree": {"template_id": "tpl-tree"},
		"page_index": {"template_id": "tpl-nope"},
		"graph": {"template_id": "tpl-graph"},
		"mind_map": {"template_id": "tpl-mm"}
	}`
	if err := db.Create(&entity.TenantKnowledgeCompileDefault{
		TenantID: "team-1", Defaults: defaults, PlanRevision: 3,
	}).Error; err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	plan, err := ResolveCompilationPlan(t.Context(), db, "team-1", &entity.Document{ID: "doc1"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if plan.PlanRevision != 3 {
		t.Fatalf("plan revision = %d, want 3", plan.PlanRevision)
	}
	kinds := planKinds(plan)
	if len(kinds) != 5 {
		t.Fatalf("kinds = %+v, want all five", kinds)
	}
	if kinds[entity.CompileKindWiki].TemplateID != "tpl-wiki" || kinds[entity.CompileKindWiki].Source != PlanSourceTeam {
		t.Fatalf("wiki = %+v", kinds[entity.CompileKindWiki])
	}
	if kinds[entity.CompileKindGraph].TemplateID != "tpl-graph" {
		t.Fatalf("graph should resolve the knowledge_graph template, got %+v", kinds[entity.CompileKindGraph])
	}
	if kinds[entity.CompileKindPageIndex].BlockedReason != "missing_template" {
		t.Fatalf("page_index should be blocked on a missing template, got %+v", kinds[entity.CompileKindPageIndex])
	}

	// Wrong kind in a slot: blocked, never silently reinterpreted.
	if err := db.Model(&entity.TenantKnowledgeCompileDefault{}).Where("tenant_id = ?", "team-1").
		Update("defaults", `{"wiki": {"template_id": "tpl-wrong"}}`).Error; err != nil {
		t.Fatalf("update defaults: %v", err)
	}
	plan, err = ResolveCompilationPlan(t.Context(), db, "team-1", &entity.Document{ID: "doc1"})
	if err != nil {
		t.Fatalf("resolve after update: %v", err)
	}
	kinds = planKinds(plan)
	if kinds[entity.CompileKindWiki].BlockedReason != "template_kind_mismatch" {
		t.Fatalf("wiki with a tree template should be blocked, got %+v", kinds[entity.CompileKindWiki])
	}

	// Explicit off: the kind is closed for the team, not blocked.
	if err := db.Model(&entity.TenantKnowledgeCompileDefault{}).Where("tenant_id = ?", "team-1").
		Update("defaults", `{"wiki": {"disabled": true}}`).Error; err != nil {
		t.Fatalf("update defaults: %v", err)
	}
	plan, err = ResolveCompilationPlan(t.Context(), db, "team-1", &entity.Document{ID: "doc1"})
	if err != nil {
		t.Fatalf("resolve after disable: %v", err)
	}
	kinds = planKinds(plan)
	if !kinds[entity.CompileKindWiki].Disabled {
		t.Fatalf("wiki should be explicitly disabled, got %+v", kinds[entity.CompileKindWiki])
	}
	for _, planned := range PlannedKindsForJobs(plan) {
		if planned.Kind == entity.CompileKindWiki {
			t.Fatalf("disabled kind must not be scheduled")
		}
	}
}

// An explicit pipeline compiler covers its kinds: the defaults only fill in
// what the pipeline does not compile (系统仅补齐未覆盖的类型).
func TestResolveCompilationPlanExplicitCoverageWins(t *testing.T) {
	db := planTestDB(t)
	seedTemplate(t, db, "tpl-wiki", "team-1", "wiki")
	seedTemplate(t, db, "tpl-graph", "team-1", "knowledge_graph")
	if err := db.Create(&entity.TenantKnowledgeCompileDefault{
		TenantID: "team-1", Defaults: `{"wiki": {"template_id": "tpl-wiki"}, "graph": {"template_id": "tpl-graph"}}`, PlanRevision: 2,
	}).Error; err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	doc := &entity.Document{ID: "doc1", ParserConfig: entity.JSONMap{
		"compilation_template_id": "tpl-wiki",
	}}
	plan, err := ResolveCompilationPlan(t.Context(), db, "team-1", doc)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	kinds := planKinds(plan)
	if kinds[entity.CompileKindWiki].Source != PlanSourceExplicit {
		t.Fatalf("wiki covered by the pipeline must be explicit, got %+v", kinds[entity.CompileKindWiki])
	}
	if kinds[entity.CompileKindGraph].Source != PlanSourceTeam {
		t.Fatalf("graph not covered by the pipeline fills from defaults, got %+v", kinds[entity.CompileKindGraph])
	}
	// Only the explicit kind survives into scheduling.
	for _, planned := range PlannedKindsForJobs(plan) {
		if planned.Kind == entity.CompileKindWiki {
			t.Fatalf("explicitly covered kind must not be scheduled again")
		}
	}
}

// A template from ANOTHER team never resolves: it reads as missing (不得跨团队
// 取凭据), and a dataset of the public team reads its plan from the public
// team's own row.
func TestResolveCompilationPlanTeamIsolationAndPublicSource(t *testing.T) {
	db := planTestDB(t)
	seedTemplate(t, db, "tpl-pub", publicteam.TeamID, "wiki")
	if err := db.Create(&entity.TenantKnowledgeCompileDefault{
		TenantID: publicteam.TeamID, Defaults: `{"wiki": {"template_id": "tpl-pub"}}`, PlanRevision: 1,
	}).Error; err != nil {
		t.Fatalf("seed public defaults: %v", err)
	}
	if err := db.Create(&entity.TenantKnowledgeCompileDefault{
		TenantID: "team-2", Defaults: `{"wiki": {"template_id": "tpl-pub"}}`, PlanRevision: 1,
	}).Error; err != nil {
		t.Fatalf("seed team-2 defaults referencing another team's template: %v", err)
	}

	// team-2 cannot resolve the public team's template: blocked, not borrowed.
	plan, err := ResolveCompilationPlan(t.Context(), db, "team-2", &entity.Document{ID: "doc1"})
	if err != nil {
		t.Fatalf("resolve team-2: %v", err)
	}
	if kinds := planKinds(plan); kinds[entity.CompileKindWiki].BlockedReason != "missing_template" {
		t.Fatalf("cross-team template must be blocked, got %+v", kinds[entity.CompileKindWiki])
	}

	// The public team's own dataset uses the public row as its default source.
	plan, err = ResolveCompilationPlan(t.Context(), db, publicteam.TeamID, &entity.Document{ID: "doc2"})
	if err != nil {
		t.Fatalf("resolve public: %v", err)
	}
	if kinds := planKinds(plan); kinds[entity.CompileKindWiki].TemplateID != "tpl-pub" || kinds[entity.CompileKindWiki].Source != PlanSourcePublic {
		t.Fatalf("public dataset should resolve its own row, got %+v", kinds[entity.CompileKindWiki])
	}
}

// Kind ↔ variant ↔ task-type mappings stay round-trip stable: the consumer
// routes persisted products by variant while the pages speak task types.
func TestCompileKindMappingsRoundTrip(t *testing.T) {
	for _, kind := range entity.CompileKinds {
		variant, err := CompileKindVariant(kind)
		if err != nil {
			t.Fatalf("variant for %s: %v", kind, err)
		}
		taskType, err := CompileKindToTaskType(kind)
		if err != nil {
			t.Fatalf("task type for %s: %v", kind, err)
		}
		back, ok := TaskTypeToCompileKind(taskType)
		if !ok || back != kind {
			t.Fatalf("task type %s maps back to %q, want %q", taskType, back, kind)
		}
		if variant == "" {
			t.Fatalf("kind %s mapped to an empty variant", kind)
		}
	}
}
