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

package knowledge_compile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
)

// The consumer's planned loop: claim under a lease, execute through the
// injected executor, and record exactly one of done / blocked / failed per
// outcome. merged_at stays unset until a successful batch stamps it via
// markPlannedJobsMerged.
type fakePlanned struct {
	count   int
	blocked bool
	err     error

	calls []string
}

func (f *fakePlanned) ExecutePlannedCompile(ctx context.Context, job entity.KnowledgeCompileJob, commit func(func() error) error) (int, bool, error) {
	f.calls = append(f.calls, job.Kind)
	return f.count, f.blocked, f.err
}

func plannedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.KnowledgeCompileJob{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seedPlannedJob(t *testing.T, db *gorm.DB, kind, state string) entity.KnowledgeCompileJob {
	t.Helper()
	job := entity.KnowledgeCompileJob{
		TenantID: "t1", DatasetID: "kb1", DocumentID: "doc1",
		SourceRevision: "rev5", Kind: kind, PlanRevision: 1,
		TemplateID: "tpl-" + kind, State: state,
	}
	if err := db.Create(&job).Error; err != nil {
		t.Fatalf("seed job %s: %v", kind, err)
	}
	return job
}

func TestRunPlannedCompilesExecutesAndMarksDone(t *testing.T) {
	db := plannedTestDB(t)
	exec := &fakePlanned{count: 4}
	c := &Consumer{db: db, planned: exec, ttl: time.Minute}
	seedPlannedJob(t, db, entity.CompileKindWiki, entity.CompileJobPending)

	executed, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(executed) != 1 || len(exec.calls) != 1 || exec.calls[0] != entity.CompileKindWiki {
		t.Fatalf("executed = %v calls = %v", executed, exec.calls)
	}
	var job entity.KnowledgeCompileJob
	if err := db.Where("kind = ?", entity.CompileKindWiki).Take(&job).Error; err != nil {
		t.Fatalf("load job: %v", err)
	}
	if job.State != entity.CompileJobDone || job.ResultCount != 4 || job.Attempt != 1 {
		t.Fatalf("job = %+v", job)
	}
	if job.MergedAt != nil {
		t.Fatalf("merged_at must stay unset until the batch succeeds")
	}
	c.markPlannedJobsMerged(context.Background(), executed)
	var stamped entity.KnowledgeCompileJob
	db.Take(&stamped)
	if stamped.MergedAt == nil {
		t.Fatalf("merged_at should be stamped after the batch")
	}
}

func TestRunPlannedCompilesBlockedWaitsForRequeue(t *testing.T) {
	db := plannedTestDB(t)
	exec := &fakePlanned{blocked: true, err: errors.New("missing template configuration")}
	c := &Consumer{db: db, planned: exec, ttl: time.Minute}
	seedPlannedJob(t, db, entity.CompileKindGraph, entity.CompileJobPending)

	if _, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"}); err != nil {
		t.Fatalf("run: %v", err)
	}
	var job entity.KnowledgeCompileJob
	db.Where("kind = ?", entity.CompileKindGraph).Take(&job)
	if job.State != entity.CompileJobBlocked || job.LastErrorCode == "" {
		t.Fatalf("blocked job = %+v", job)
	}

	// A blocked job is not retaken while blocked, even though the executor is
	// healthy now.
	exec.blocked = false
	exec.err = nil
	exec.count = 1
	exec.calls = nil
	if executed, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"}); err != nil || len(executed) != 0 || len(exec.calls) != 0 {
		t.Fatalf("blocked job must not re-run on its own: executed=%v calls=%v err=%v", executed, exec.calls, err)
	}

	// 重新校验被阻塞的项: the admin fix requeues and the next pass runs it.
	if _, err := dao.NewKnowledgeCompileJobDAO().RequeueBlocked(context.Background(), db, "t1"); err != nil {
		t.Fatalf("requeue: %v", err)
	}
	executed, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"})
	if err != nil || len(executed) != 1 {
		t.Fatalf("requeued job should execute: executed=%v err=%v", executed, err)
	}
	var done entity.KnowledgeCompileJob
	db.Where("kind = ?", entity.CompileKindGraph).Take(&done)
	if done.State != entity.CompileJobDone {
		t.Fatalf("done = %+v", done)
	}
}

func TestRunPlannedCompilesTransientFailureBacksOff(t *testing.T) {
	db := plannedTestDB(t)
	exec := &fakePlanned{err: errors.New("llm unavailable")}
	c := &Consumer{db: db, planned: exec, ttl: time.Minute}
	seedPlannedJob(t, db, entity.CompileKindMindMap, entity.CompileJobPending)

	if _, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"}); err != nil {
		t.Fatalf("run: %v", err)
	}
	var job entity.KnowledgeCompileJob
	db.Where("kind = ?", entity.CompileKindMindMap).Take(&job)
	if job.State != entity.CompileJobFailed || job.NextRetryAt == nil {
		t.Fatalf("failed job = %+v", job)
	}
	if !job.NextRetryAt.After(time.Now().Local()) {
		t.Fatalf("next retry must be in the future: %v", job.NextRetryAt)
	}

	// Once the retry falls due the job is retakable.
	due := time.Now().Local().Add(-time.Second)
	db.Model(&entity.KnowledgeCompileJob{}).Where("id = ?", job.ID).Update("next_retry_at", due)
	exec.err = nil
	exec.count = 2
	executed, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"})
	if err != nil || len(executed) != 1 {
		t.Fatalf("retake after backoff: executed=%v err=%v", executed, err)
	}
	var retaken entity.KnowledgeCompileJob
	db.Take(&retaken)
	if retaken.State != entity.CompileJobDone || retaken.ResultCount != 2 || retaken.Attempt != 2 {
		t.Fatalf("retaken = %+v", retaken)
	}
}

func TestRunPlannedCompilesExpiredLeaseRetakes(t *testing.T) {
	db := plannedTestDB(t)
	c := &Consumer{db: db, planned: &fakePlanned{count: 1}, ttl: time.Minute}
	// A crash left the job running with an expired lease.
	expired := time.Now().Local().Add(-time.Minute)
	seedPlannedJob(t, db, entity.CompileKindTree, entity.CompileJobRunning)
	db.Model(&entity.KnowledgeCompileJob{}).Where("1=1").Updates(map[string]any{
		"lease_owner": "dead-worker", "lease_until": expired,
	})
	executed, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"})
	if err != nil || len(executed) != 1 {
		t.Fatalf("expired lease should be retaken: executed=%v err=%v", executed, err)
	}
}

func TestRunPlannedCompilesWithoutExecutorOrDocsIsNoop(t *testing.T) {
	db := plannedTestDB(t)
	seedPlannedJob(t, db, entity.CompileKindTree, entity.CompileJobPending)
	c := &Consumer{db: db}
	if executed, err := c.runPlannedCompiles(context.Background(), "t1", "kb1", []string{"doc1"}); err != nil || executed != nil {
		t.Fatalf("no executor: executed=%v err=%v, want noop", executed, err)
	}
	c2 := &Consumer{db: db, planned: &fakePlanned{}}
	if executed, err := c2.runPlannedCompiles(context.Background(), "t1", "kb1", nil); err != nil || executed != nil {
		t.Fatalf("no docs: executed=%v err=%v, want noop", executed, err)
	}
}
