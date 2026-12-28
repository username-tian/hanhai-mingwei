package dataset

import (
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/ingestion/task"
	"testing"
	"time"
)

func TestCompilationCurrentRevisions(t *testing.T) {
	plan := &task.CompilationPlan{PlanRevision: 2, Kinds: []task.PlannedKind{{Kind: "wiki", TemplateID: "tpl"}}}
	revs := map[string]string{"a": "same", "b": "same"}
	now := time.Now()
	a := entity.KnowledgeCompileJob{DocumentID: "a", SourceRevision: "same", ResultRevision: "same", Kind: "wiki", PlanRevision: 2, State: entity.CompileJobDone, MergedAt: &now, ResultCount: 1}
	b := a
	b.DocumentID = "b"
	check := func(want string, manage, backfill, retry bool) {
		t.Helper()
		for _, i := range currentCompilationItems(plan, revs, []entity.KnowledgeCompileJob{a, b}, manage) {
			if i.Kind != "wiki" {
				continue
			}
			if i.State != want || i.CanBackfill != backfill || i.CanRetry != retry {
				t.Fatalf("want %s, got %+v", want, i)
			}
			return
		}
		t.Fatal("missing wiki")
	}
	check("completed", true, false, false)
	b.PlanRevision = 1
	check("missing", true, true, false)
	check("missing", false, false, false)
	b.PlanRevision = 2
	b.SourceRevision = "old"
	check("missing", true, true, false)
	b.SourceRevision = "same"
	b.MergedAt = nil
	check("merging", true, false, false)
	b.State = entity.CompileJobFailed
	check("failed", true, false, true)
	check("failed", false, false, false)
	b.State = entity.CompileJobDone
	b.MergedAt = &now
	a.ResultCount = 0
	b.ResultCount = 0
	check("empty", true, false, false)
}
