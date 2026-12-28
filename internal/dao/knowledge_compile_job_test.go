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
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

func newJobTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.KnowledgeCompileJob{}); err != nil {
		t.Fatalf("migrate jobs: %v", err)
	}
	return db
}

func jobFixture(tenant, kb, doc, kind string) entity.KnowledgeCompileJob {
	return entity.KnowledgeCompileJob{
		TenantID: tenant, DatasetID: kb, DocumentID: doc,
		SourceRevision: "rev7", Kind: kind, PlanRevision: 1,
		TemplateID: "tpl-" + kind, State: entity.CompileJobPending,
	}
}

// The unique key collapses duplicate events for the same source revision: a
// re-delivered completion never re-bills a done compile, and a still-pending
// row stays pending instead of doubling.
func TestSchedulePendingIsIdempotentPerRevision(t *testing.T) {
	db := newJobTestDB(t)
	d := NewKnowledgeCompileJobDAO()

	woken, err := d.SchedulePending(t.Context(), db, []entity.KnowledgeCompileJob{
		jobFixture("t1", "kb1", "doc1", entity.CompileKindWiki),
		jobFixture("t1", "kb1", "doc1", entity.CompileKindGraph),
	})
	if err != nil {
		t.Fatalf("first schedule: %v", err)
	}
	if len(woken) != 2 {
		t.Fatalf("first schedule woken = %v, want both kinds", woken)
	}

	// Same revision again (queue redelivery, double click): nothing new.
	woken, err = d.SchedulePending(t.Context(), db, []entity.KnowledgeCompileJob{
		jobFixture("t1", "kb1", "doc1", entity.CompileKindWiki),
	})
	if err != nil {
		t.Fatalf("duplicate schedule: %v", err)
	}
	if len(woken) != 1 || woken[0] != entity.CompileKindWiki {
		t.Fatalf("pending row must stay pending and wakeable, got %v", woken)
	}
	var count int64
	db.Model(&entity.KnowledgeCompileJob{}).Count(&count)
	if count != 2 {
		t.Fatalf("job rows = %d, want 2 (no duplicate)", count)
	}

	// The same kind already done for this revision is not re-billed.
	var wikiJob entity.KnowledgeCompileJob
	if err := db.Where("kind = ?", entity.CompileKindWiki).Take(&wikiJob).Error; err != nil {
		t.Fatalf("load wiki job: %v", err)
	}
	db.Model(&wikiJob).Update("state", entity.CompileJobDone)
	woken, err = d.SchedulePending(t.Context(), db, []entity.KnowledgeCompileJob{
		jobFixture("t1", "kb1", "doc1", entity.CompileKindWiki),
	})
	if err != nil {
		t.Fatalf("schedule over done row: %v", err)
	}
	if len(woken) != 0 {
		t.Fatalf("done row must not wake, got %v", woken)
	}
}

func TestJobLeaseLifecycle(t *testing.T) {
	db := newJobTestDB(t)
	d := NewKnowledgeCompileJobDAO()
	if _, err := d.SchedulePending(t.Context(), db, []entity.KnowledgeCompileJob{jobFixture("t1", "kb1", "doc1", entity.CompileKindTree)}); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	var job entity.KnowledgeCompileJob
	if err := db.Take(&job).Error; err != nil {
		t.Fatalf("load job: %v", err)
	}

	// Claim flips it to running under a lease and counts the attempt.
	ok, err := d.MarkRunning(t.Context(), db, job.ID, "worker-1", time.Now().Local().Add(time.Minute))
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	var claimed entity.KnowledgeCompileJob
	db.Take(&claimed)
	if claimed.State != entity.CompileJobRunning || claimed.LeaseOwner != "worker-1" || claimed.Attempt != 1 {
		t.Fatalf("claimed = %+v", claimed)
	}

	// Done is only accepted from the lease holder.
	if err := d.MarkDone(t.Context(), db, job.ID, "worker-2", "rev7", 3); err == nil {
		t.Fatalf("done from a foreign lease must be refused")
	}
	if err := d.MarkDone(t.Context(), db, job.ID, "worker-1", "rev7", 3); err != nil {
		t.Fatalf("done from lease holder: %v", err)
	}
	var done entity.KnowledgeCompileJob
	db.Take(&done)
	if done.State != entity.CompileJobDone || done.ResultCount != 3 || done.ResultRevision != "rev7" {
		t.Fatalf("done = %+v", done)
	}
	// result_count=0 is a recorded, legitimate outcome — never re-run.
}

func TestFailedJobBacksOffAndRetakes(t *testing.T) {
	db := newJobTestDB(t)
	d := NewKnowledgeCompileJobDAO()
	if _, err := d.SchedulePending(t.Context(), db, []entity.KnowledgeCompileJob{jobFixture("t1", "kb1", "doc1", entity.CompileKindMindMap)}); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	var job entity.KnowledgeCompileJob
	db.Take(&job)
	if _, err := d.MarkRunning(t.Context(), db, job.ID, "w1", time.Now().Local().Add(time.Minute)); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := d.MarkFailedWithBackoff(t.Context(), db, job.ID, "w1", "compile_failed", "llm unavailable", 1); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	var failed entity.KnowledgeCompileJob
	db.Take(&failed)
	if failed.State != entity.CompileJobFailed || failed.NextRetryAt == nil {
		t.Fatalf("failed = %+v", failed)
	}
	if !failed.NextRetryAt.After(time.Now().Local()) {
		t.Fatalf("next retry must be in the future: %v", failed.NextRetryAt)
	}
	// The failed job is retakable once its retry falls due.
	due := time.Now().Local().Add(-time.Second)
	db.Model(&failed).Update("next_retry_at", due)
	ok, err := d.MarkRunning(t.Context(), db, job.ID, "w2", time.Now().Local().Add(time.Minute))
	if err != nil || !ok {
		t.Fatalf("retake failed job: ok=%v err=%v", ok, err)
	}
}

func TestCancelForDocsSparesTerminalJobs(t *testing.T) {
	db := newJobTestDB(t)
	d := NewKnowledgeCompileJobDAO()
	jobs := []entity.KnowledgeCompileJob{
		jobFixture("t1", "kb1", "doc1", entity.CompileKindWiki),
		jobFixture("t1", "kb1", "doc1", entity.CompileKindGraph),
		jobFixture("t1", "kb1", "doc2", entity.CompileKindTree),
	}
	if _, err := d.SchedulePending(t.Context(), db, jobs); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	var doneJob entity.KnowledgeCompileJob
	db.Where("kind = ?", entity.CompileKindGraph).Take(&doneJob)
	db.Model(&doneJob).Update("state", entity.CompileJobDone)

	if err := d.CancelForDocs(t.Context(), db, "kb1", []string{"doc1"}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	// Non-terminal rows of doc1 are DELETED (a same-key terminal row would
	// block the unique index from ever re-scheduling after a re-enable); the
	// done row and other docs' rows survive.
	var states map[string]string
	states = map[string]string{}
	var all []entity.KnowledgeCompileJob
	db.Find(&all)
	for _, j := range all {
		states[j.ID] = j.State
	}
	if _, alive := states[jobs[0].ID]; alive {
		t.Fatalf("pending job of deleted doc should be gone, got %s", states[jobs[0].ID])
	}
	if states[doneJob.ID] != entity.CompileJobDone {
		t.Fatalf("done job must stay done, got %s", states[doneJob.ID])
	}
	if states[jobs[2].ID] != entity.CompileJobPending {
		t.Fatalf("other doc's job untouched, got %s", states[jobs[2].ID])
	}
}

func TestRequeueBlockedResetsTeamJobs(t *testing.T) {
	db := newJobTestDB(t)
	d := NewKnowledgeCompileJobDAO()
	jobs := []entity.KnowledgeCompileJob{
		jobFixture("t1", "kb1", "doc1", entity.CompileKindWiki),
		jobFixture("t1", "kb1", "doc1", entity.CompileKindGraph),
		jobFixture("t2", "kb2", "doc9", entity.CompileKindTree),
	}
	if _, err := d.SchedulePending(t.Context(), db, jobs); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	db.Model(&entity.KnowledgeCompileJob{}).Where("tenant_id = ?", "t1").
		Update("state", entity.CompileJobBlocked)
	count, err := d.RequeueBlocked(t.Context(), db, "t1")
	if err != nil || count != 2 {
		t.Fatalf("requeue count=%d err=%v, want 2", count, err)
	}
	var other entity.KnowledgeCompileJob
	db.Where("tenant_id = ?", "t2").Take(&other)
	if other.State != entity.CompileJobPending {
		t.Fatalf("other team untouched, got %s", other.State)
	}
}

// K4 retry_failed: the dataset's blocked and failed jobs re-queue with their
// attempt history kept (only the retry gate clears); done rows stay done.
// 工单 F03 问题一: 重复保存相同配置不升版——done 任务不因重复保存失效。
func TestSaveSameDefaultsKeepsRevision(t *testing.T) {
	db := newJobTestDB(t)
	if err := db.AutoMigrate(&entity.TenantKnowledgeCompileDefault{}); err != nil {
		t.Fatalf("migrate defaults: %v", err)
	}
	d := NewTenantKnowledgeCompileDefaultDAO()
	ctx := t.Context()

	initial, err := d.Effective(ctx, db, "team-x")
	if err != nil || initial.PlanRevision != 1 {
		t.Fatalf("initial plan: %+v %v", initial, err)
	}
	if row, err := d.Get(ctx, db, "team-x"); err != nil || row != nil {
		t.Fatal("reading automatic defaults must not write a row")
	}
	rev1, _, err := d.Save(ctx, db, "team-x", `{"wiki":{"template_id":"tpl-1"}}`)
	if err != nil || rev1 != 2 {
		t.Fatalf("first save: rev=%d err=%v", rev1, err)
	}
	// 相同语义（键序不同）→ 不升版。
	rev2, _, err := d.Save(ctx, db, "team-x", `{"wiki":{"template_id":"tpl-1"}}`)
	if err != nil || rev2 != rev1 {
		t.Fatalf("identical save: rev=%d err=%v, want revision kept at 2", rev2, err)
	}
	// 不同配置 → 升版。
	rev3, _, err := d.Save(ctx, db, "team-x", `{"wiki":{"template_id":"tpl-2"}}`)
	if err != nil || rev3 != 3 {
		t.Fatalf("changed save: rev=%d err=%v, want 3", rev3, err)
	}
	// 主动关闭也是变更 → 升版。
	rev4, _, err := d.Save(ctx, db, "team-x", `{"wiki":{"disabled":true}}`)
	if err != nil || rev4 != 4 {
		t.Fatalf("disable save: rev=%d err=%v, want 4", rev4, err)
	}
}

func TestRequeueRetryableForDatasetScopesAndResets(t *testing.T) {
	db := newJobTestDB(t)
	d := NewKnowledgeCompileJobDAO()
	jobs := []entity.KnowledgeCompileJob{
		jobFixture("t1", "kb1", "doc1", entity.CompileKindWiki),
		jobFixture("t1", "kb1", "doc1", entity.CompileKindGraph),
		jobFixture("t1", "kb1", "doc2", entity.CompileKindTree),
		jobFixture("t1", "kb2", "doc9", entity.CompileKindMindMap),
	}
	if _, err := d.SchedulePending(t.Context(), db, jobs); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	var wikiJob, graphJob, treeJob entity.KnowledgeCompileJob
	db.Where("kind = ?", entity.CompileKindWiki).Take(&wikiJob)
	db.Where("kind = ?", entity.CompileKindGraph).Take(&graphJob)
	db.Where("kind = ?", entity.CompileKindTree).Take(&treeJob)
	db.Model(&wikiJob).Update("state", entity.CompileJobBlocked)
	db.Model(&graphJob).Update("state", entity.CompileJobFailed)
	var doneJob entity.KnowledgeCompileJob
	db.Where("kind = ?", entity.CompileKindMindMap).Take(&doneJob)
	db.Model(&doneJob).Update("state", entity.CompileJobDone)

	requeued, err := d.RequeueRetryableForDataset(t.Context(), db, "t1", "kb1")
	if err != nil || len(requeued) != 2 {
		t.Fatalf("requeued=%v err=%v, want 2 (blocked+failed of kb1 only)", requeued, err)
	}
	load := func(id string) entity.KnowledgeCompileJob {
		var row entity.KnowledgeCompileJob
		if err := db.Where("id = ?", id).Take(&row).Error; err != nil {
			t.Fatalf("load job %s: %v", id, err)
		}
		return row
	}
	if row := load(wikiJob.ID); row.State != entity.CompileJobPending || row.Attempt != 0 {
		t.Fatalf("blocked job after requeue = %+v", row)
	}
	if row := load(graphJob.ID); row.State != entity.CompileJobPending || row.NextRetryAt != nil {
		t.Fatalf("failed job after requeue = %+v", row)
	}
	if row := load(doneJob.ID); row.State != entity.CompileJobDone {
		t.Fatalf("done job of other dataset must stay done, got %s", row.State)
	}
	if row := load(treeJob.ID); row.State != entity.CompileJobPending {
		t.Fatalf("pending job untouched, got %s", row.State)
	}
}
