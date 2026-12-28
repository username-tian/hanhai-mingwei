package service

import (
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"testing"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/ingestion"
	taskpkg "hanhai-mingwei/internal/ingestion/task"
)

// No settings request or template group is created before a successful parse.
// Only the parse result and the data store are synthetic.
func TestFirstParseSchedulesBuiltInCompilation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&entity.Document{}, &entity.KnowledgeCompileJob{}, &entity.TenantKnowledgeCompileDefault{}, &entity.CompilationTemplate{}); err != nil {
		t.Fatal(err)
	}
	e := &Ingestor{deps: &ingestion.Deps{DB: db}, pendingCompileEvents: map[string]pendingDocumentCompileEvent{}}
	const team = "first-team"
	doc := entity.Document{ID: "parsed", KbID: "handbook", CreatedBy: "member", ParserID: "naive", ChunkNum: 3, ParserConfig: entity.JSONMap{}}
	if err = db.Create(&doc).Error; err != nil {
		t.Fatal(err)
	}
	task := &entity.IngestionTask{ID: "parse", DocumentID: doc.ID, DatasetID: doc.KbID}
	e.stagePendingCompileEvent(task.ID, team, &taskpkg.PipelineResult{})
	event := e.pendingCompileEvents[task.ID]
	for range 2 {
		_, kinds := e.schedulePlannedCompilation(t.Context(), task, event)
		if len(kinds) != 5 {
			t.Fatalf("expected five pending compilation types, got %v", kinds)
		}
	}
	rows, err := dao.NewKnowledgeCompileJobDAO().ListByDataset(t.Context(), db, team, doc.KbID)
	if err != nil || len(rows) != 5 {
		t.Fatalf("expected five distinct jobs after redelivery, got %d (%v)", len(rows), err)
	}
	for _, j := range rows {
		tpl, err := dao.NewCompilationTemplateDAO().GetTemplate(t.Context(), db, team, j.TemplateID)
		if err != nil || !tpl.IsBuiltin || j.State != entity.CompileJobPending || j.PlanRevision != 1 {
			t.Fatalf("invalid job %+v: %v", j, err)
		}
	}
	if err = db.Model(&entity.KnowledgeCompileJob{}).Where("tenant_id = ?", team).Update("state", entity.CompileJobDone).Error; err != nil {
		t.Fatal(err)
	}
	if _, kinds := e.schedulePlannedCompilation(t.Context(), task, event); len(kinds) > 0 {
		t.Fatalf("completed jobs requeued: %v", kinds)
	}
}
