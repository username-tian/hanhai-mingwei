package service_test

import (
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"testing"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/ingestion/task"
	"hanhai-mingwei/internal/service"
)

func TestCompileDefaultsMatchUnconfiguredTeamPlan(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&entity.TenantKnowledgeCompileDefault{}, &entity.CompilationTemplate{}); err != nil {
		t.Fatal(err)
	}
	svc := service.NewKnowledgeCompileDefaultsService(db)
	ctx := t.Context()
	view, err := svc.Get(ctx, "a")
	if err != nil || len(view.Builtins) != 5 || len(view.Defaults) != 5 {
		t.Fatalf("settings: %+v %v", view, err)
	}
	plan, err := task.ResolveCompilationPlan(ctx, db, "a", &entity.Document{ID: "first"})
	if err != nil || len(plan.Kinds) != 5 || plan.PlanRevision != view.PlanRevision {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	for _, slot := range plan.Kinds {
		current := view.Defaults[slot.Kind]
		if current == nil || current.TemplateKind == "" || current.TemplateID != slot.TemplateID || current.TemplateID != view.Builtins[slot.Kind] {
			t.Fatalf("settings disagree with plan for %s", slot.Kind)
		}
	}
}
