package dataset

import (
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/ingestion/task"
	"testing"
	"time"
)

func TestQARevisionDedup(t *testing.T) {
	now := time.Now()
	p := &task.CompilationPlan{PlanRevision: 2, Kinds: []task.PlannedKind{{Kind: "wiki", TemplateID: "w"}}}
	a := entity.KnowledgeCompileJob{DocumentID: "a", SourceRevision: "rev", ResultRevision: "rev", Kind: "wiki", TemplateID: "w", PlanRevision: 1, State: entity.CompileJobDone, MergedAt: &now, ResultCount: 1}
	b := a
	b.PlanRevision = 2
	for _, i := range currentCompilationItems(p, map[string]string{"a": "rev"}, []entity.KnowledgeCompileJob{a, b}, true) {
		if i.Kind == "wiki" && i.DocsDone != 1 {
			t.Errorf("one doc marked done %d/%d", i.DocsDone, i.DocsTotal)
		}
	}
	a.State = entity.CompileJobFailed
	for _, i := range currentCompilationItems(p, map[string]string{"a": "rev"}, []entity.KnowledgeCompileJob{a, b}, true) {
		if i.Kind == "wiki" && i.State != "completed" {
			t.Errorf("obsolete failure masked current done: %s", i.State)
		}
	}
}
