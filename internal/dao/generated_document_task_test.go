//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package dao

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hanhai-mingwei/internal/entity"
)

// A user message's task in the register: the key is unique, callers that
// arrive together get one document, and a document that failed or was cut off
// gives the task up.

const (
	registerTaskKey   = "one-task"
	registerCutOffWhy = "the generation was interrupted before it finished: generate the document again"
	registerCallers   = 16
)

// taskRegister is the register of generated documents over one connection:
// every statement of a test is seen in order.
func taskRegister(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if err := db.AutoMigrate(&entity.GeneratedDocument{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// taskDocument is a document to register, as the document of a task when key
// is not nil.
func taskDocument(id string, key *string, status string, at time.Time) *entity.GeneratedDocument {
	return &entity.GeneratedDocument{
		ID: id, TenantID: "team-1", UserID: "user-1", SessionID: "session-1", Request: "做一份汇报 PPT",
		Kind: "slides", Format: "pptx", Filename: "汇报.pptx", Status: status, Path: "template",
		CreatedAt: at, ExpiresAt: at.Add(24 * time.Hour), TaskKey: key,
	}
}

// counted is how many rows answer the condition.
func counted(t *testing.T, db *gorm.DB, condition string, args ...any) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&entity.GeneratedDocument{}).Where(condition, args...).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	return count
}

// A register that has documents from before a document could be a user
// message's task is given the task's key over the rows that are there: the
// column and its unique index are added, and the rows, which have no key,
// never clash with one another or with a task's document.
func TestAGeneratedDocumentRegisterTakesTheTaskKeyOverTheRowsItHas(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	// The register as it was before the key: no column, no index, and rows.
	if err := db.Exec("DROP INDEX idx_generated_document_task").Error; err != nil {
		t.Fatalf("drop the task index: %v", err)
	}
	if err := db.Exec("ALTER TABLE generated_document DROP COLUMN task_key").Error; err != nil {
		t.Fatalf("drop the task column: %v", err)
	}
	at := time.Now()
	for _, id := range []string{"old-1", "old-2", "old-3"} {
		if err := db.Exec("INSERT INTO generated_document (id, tenant_id, user_id, request, kind, format, filename, status, error, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			id, "team-1", "user-1", "做一份汇报", "slides", "pptx", "汇报.pptx", entity.GeneratedDocumentStatusReady, "", at, at.Add(time.Hour)).Error; err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	if db.Migrator().HasColumn(&entity.GeneratedDocument{}, "task_key") {
		t.Fatalf("the register still has the task key column")
	}

	// A server started on it brings the column and the index.
	if err := db.AutoMigrate(&entity.GeneratedDocument{}); err != nil {
		t.Fatalf("migrate over the rows that are there: %v", err)
	}
	if !db.Migrator().HasColumn(&entity.GeneratedDocument{}, "task_key") {
		t.Fatalf("the task key column was not added")
	}
	indexes, err := db.Migrator().GetIndexes(&entity.GeneratedDocument{})
	if err != nil {
		t.Fatalf("read the indexes: %v", err)
	}
	unique := false
	for _, index := range indexes {
		if index.Name() == "idx_generated_document_task" {
			isUnique, known := index.Unique()
			columns := index.Columns()
			unique = known && isUnique && len(columns) == 1 && columns[0] == "task_key"
		}
	}
	if !unique {
		t.Fatalf("the task key has no unique index of its own: %+v", indexes)
	}
	if kept := counted(t, db, "task_key IS NULL"); kept != 3 {
		t.Fatalf("%d rows without a key, want the three that were there", kept)
	}
	if all := counted(t, db, "1 = 1"); all != 3 {
		t.Fatalf("%d rows, want the three that were there", all)
	}

	// The rows that were there hold no task: a document of a task is stored
	// beside them, and they are not answered as its document.
	d := NewGeneratedDocumentDAO()
	key := registerTaskKey
	fresh := taskDocument("new-1", &key, entity.GeneratedDocumentStatusPending, time.Now())
	if held, err := d.CreateTask(ctx, db, fresh, time.Now().Add(-time.Hour), time.Time{}, registerCutOffWhy, ""); err != nil || held != nil {
		t.Fatalf("store the document of a task beside the rows that were there: %+v, %v", held, err)
	}
	holder, err := d.GetByTaskKey(ctx, db, key)
	if err != nil || holder.ID != "new-1" {
		t.Fatalf("the task is held by %+v, %v", holder, err)
	}
	if all := counted(t, db, "1 = 1"); all != 4 {
		t.Fatalf("%d rows after one task's document was stored, want four", all)
	}
}

// A register that has documents from before a document's steps were kept is
// given the steps column over the rows that are there. The rows, which have
// no steps, read as documents that entered none; a reader that knows nothing
// of the column, as a server started from before the column was added, still
// reads them; and the column takes what a making enters afterwards.
func TestAGeneratedDocumentRegisterTakesTheStepsColumnOverTheRowsItHas(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	// The register as it was before the steps were kept: no column, and rows.
	if err := db.Exec("ALTER TABLE generated_document DROP COLUMN steps").Error; err != nil {
		t.Fatalf("drop the steps column: %v", err)
	}
	at := time.Now()
	for _, status := range []string{entity.GeneratedDocumentStatusReady, entity.GeneratedDocumentStatusRunning, entity.GeneratedDocumentStatusFailed} {
		id := "old-" + status
		if err := db.Exec("INSERT INTO generated_document (id, tenant_id, user_id, request, kind, format, filename, status, error, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			id, "team-1", "user-1", "做一份汇报", "slides", "pptx", "汇报.pptx", status, "", at, at.Add(time.Hour)).Error; err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	if db.Migrator().HasColumn(&entity.GeneratedDocument{}, "steps") {
		t.Fatalf("the register still has the steps column")
	}

	// A server started on it brings the column.
	if err := db.AutoMigrate(&entity.GeneratedDocument{}); err != nil {
		t.Fatalf("migrate over the rows that are there: %v", err)
	}
	if !db.Migrator().HasColumn(&entity.GeneratedDocument{}, "steps") {
		t.Fatalf("the steps column was not added")
	}
	if kept := counted(t, db, "steps IS NULL"); kept != 3 {
		t.Fatalf("%d rows without steps; want the three that were there", kept)
	}
	d := NewGeneratedDocumentDAO()
	running, err := d.GetByID(ctx, db, "old-"+entity.GeneratedDocumentStatusRunning)
	if err != nil || running.Steps != nil || running.Status != entity.GeneratedDocumentStatusRunning {
		t.Fatalf("a document from before steps were kept, as it reads now: %+v, %v", running, err)
	}

	// A reader from before the column was kept reads the rows, and never sees the column.
	type olderReader struct {
		ID     string `gorm:"column:id;primaryKey"`
		Status string `gorm:"column:status"`
	}
	var read olderReader
	if err := db.Table("generated_document").Where("id = ?", running.ID).Take(&read).Error; err != nil || read.ID != running.ID || read.Status != entity.GeneratedDocumentStatusRunning {
		t.Fatalf("a reader from before the column was kept: %+v, %v", read, err)
	}

	// The column takes what a making enters afterwards.
	steps := `[{"stage":"writing","at":"2026-12-25T10:00:00Z"}]`
	if err := d.Update(ctx, db, running.ID, map[string]any{"steps": steps}); err != nil {
		t.Fatalf("keep a step: %v", err)
	}
	if kept := counted(t, db, "steps IS NULL"); kept != 2 {
		t.Fatalf("%d rows without steps after one entered a step; want two", kept)
	}
	stopped, err := d.GetByID(ctx, db, running.ID)
	if err != nil {
		t.Fatalf("read the document again: %v", err)
	}
	if stopped.Steps == nil || *stopped.Steps != steps {
		t.Fatalf("the step kept: %v", stopped.Steps)
	}
}

// A task has one document. Asked for again while it is being made or after it
// was made, the document is answered and nothing is stored; the register
// itself refuses a second row with the key; and documents that are no task
// never clash with one another.
func TestAGeneratedDocumentTaskIsStoredOnceAndAnsweredWithItsDocument(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now, key := time.Now(), registerTaskKey
	staleBefore := now.Add(-time.Hour)

	first := taskDocument("doc-1", &key, entity.GeneratedDocumentStatusPending, now)
	if held, err := d.CreateTask(ctx, db, first, staleBefore, time.Time{}, registerCutOffWhy, ""); err != nil || held != nil {
		t.Fatalf("store the document of a task: %+v, %v", held, err)
	}
	for _, status := range []string{
		entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning,
		entity.GeneratedDocumentStatusReady, entity.GeneratedDocumentStatusClarify,
	} {
		if err := d.Update(ctx, db, "doc-1", map[string]any{"status": status}); err != nil {
			t.Fatalf("mark the document %s: %v", status, err)
		}
		again := taskDocument("doc-"+status, &key, entity.GeneratedDocumentStatusPending, now)
		held, err := d.CreateTask(ctx, db, again, staleBefore, time.Time{}, registerCutOffWhy, "")
		if err != nil || held == nil || held.ID != "doc-1" || again.ParentID != "" {
			t.Fatalf("asked again while %s: answered %+v, %v", status, held, err)
		}
	}
	if rows := counted(t, db, "1 = 1"); rows != 1 {
		t.Fatalf("%d rows stored for one task, want one", rows)
	}

	twin := taskDocument("twin", &key, entity.GeneratedDocumentStatusPending, now)
	if err := d.Create(ctx, db, twin); !IsDuplicateKeyErr(err) {
		t.Fatalf("a second row with the key of a task: %v, want refused", err)
	}
	for i := 0; i < 3; i++ {
		if err := d.Create(ctx, db, taskDocument(fmt.Sprintf("loose-%d", i), nil, entity.GeneratedDocumentStatusPending, now)); err != nil {
			t.Fatalf("store a document that is no task: %v", err)
		}
	}
}

// A document of a task that failed or expired gives the task up: it keeps
// what it was, but for the key, and the next document of the task is stored
// and names it as its parent.
func TestAFailedOrExpiredDocumentGivesItsTaskUpAndIsTheParentOfTheNextOne(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now := time.Now()
	for i, status := range []string{entity.GeneratedDocumentStatusFailed, entity.GeneratedDocumentStatusExpired} {
		key := fmt.Sprintf("%s-%d", registerTaskKey, i)
		old := taskDocument("old-"+status, &key, status, now)
		if err := d.Create(ctx, db, old); err != nil {
			t.Fatalf("store a %s document of a task: %v", status, err)
		}
		next := taskDocument("next-"+status, &key, entity.GeneratedDocumentStatusPending, now)
		held, err := d.CreateTask(ctx, db, next, now.Add(-time.Hour), time.Time{}, registerCutOffWhy, "")
		if err != nil || held != nil || next.ParentID != old.ID {
			t.Fatalf("the task of a %s document: stored %+v, answered %+v, %v", status, next, held, err)
		}
		kept, err := d.GetByID(ctx, db, old.ID)
		if err != nil || kept.Status != status || kept.TaskKey != nil {
			t.Fatalf("the %s document after it gave the task up: %+v, %v", status, kept, err)
		}
		holder, err := d.GetByTaskKey(ctx, db, key)
		if err != nil || holder.ID != next.ID {
			t.Fatalf("the task is held by %+v, %v", holder, err)
		}
	}
}

// A document of a task that a stop of the service cut off, pending or running
// for longer than any generation runs, is marked failed with why and gives
// the task up. One that is still within that time keeps it.
func TestADocumentAStopCutOffGivesItsTaskUpAndOneStillBeingMadeKeepsIt(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now, staleBefore := time.Now(), time.Now().Add(-time.Hour)
	for i, status := range []string{entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning} {
		key := fmt.Sprintf("%s-cut-%d", registerTaskKey, i)
		cut := taskDocument("cut-"+status, &key, status, now.Add(-2*time.Hour))
		if err := d.Create(ctx, db, cut); err != nil {
			t.Fatalf("store a %s document cut off: %v", status, err)
		}
		again := taskDocument("again-"+status, &key, entity.GeneratedDocumentStatusPending, now)
		held, err := d.CreateTask(ctx, db, again, staleBefore, time.Time{}, registerCutOffWhy, "")
		if err != nil || held != nil || again.ParentID != cut.ID {
			t.Fatalf("the task of a %s document cut off: stored %+v, answered %+v, %v", status, again, held, err)
		}
		kept, err := d.GetByID(ctx, db, cut.ID)
		if err != nil || kept.Status != entity.GeneratedDocumentStatusFailed || kept.Error != registerCutOffWhy || kept.TaskKey != nil {
			t.Fatalf("the %s document after it gave the task up: %+v, %v", status, kept, err)
		}
	}

	freshKey := registerTaskKey + "-fresh"
	fresh := taskDocument("fresh", &freshKey, entity.GeneratedDocumentStatusRunning, now.Add(-5*time.Minute))
	if err := d.Create(ctx, db, fresh); err != nil {
		t.Fatalf("store a document being made: %v", err)
	}
	again := taskDocument("again-fresh", &freshKey, entity.GeneratedDocumentStatusPending, now)
	held, err := d.CreateTask(ctx, db, again, staleBefore, time.Time{}, registerCutOffWhy, "")
	if err != nil || held == nil || held.ID != "fresh" || again.ParentID != "" {
		t.Fatalf("the task of a document being made: stored %+v, answered %+v, %v", again, held, err)
	}
	if rows := counted(t, db, "1 = 1"); rows != 5 {
		t.Fatalf("%d rows, want the two cut off, each with the document made after it, and the one being made", rows)
	}
}

// A revision of a task that failed gives the task up like any other document.
// The revision made after it is a version of the document revised, not of the
// attempt that failed.
func TestARevisionOfAFailedTaskIsMadeOfTheDocumentRevised(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now, key := time.Now(), registerTaskKey
	if err := d.Create(ctx, db, taskDocument("draft", nil, entity.GeneratedDocumentStatusReady, now)); err != nil {
		t.Fatalf("store the document revised: %v", err)
	}
	failed := taskDocument("failed-revision", &key, entity.GeneratedDocumentStatusFailed, now)
	failed.ParentID = "draft"
	if err := d.Create(ctx, db, failed); err != nil {
		t.Fatalf("store the failed revision: %v", err)
	}
	revision := taskDocument("revision", &key, entity.GeneratedDocumentStatusPending, now)
	revision.ParentID = "draft"
	held, err := d.CreateTask(ctx, db, revision, now.Add(-time.Hour), time.Time{}, registerCutOffWhy, "draft")
	if err != nil || held != nil || revision.ParentID != "draft" {
		t.Fatalf("store the revision after the failed one: stored %+v, answered %+v, %v", revision, held, err)
	}
	kept, err := d.GetByID(ctx, db, failed.ID)
	if err != nil || kept.TaskKey != nil || kept.Status != entity.GeneratedDocumentStatusFailed || kept.ParentID != "draft" {
		t.Fatalf("the failed revision: %+v, %v", kept, err)
	}
	if rows := counted(t, db, "parent_id = ?", "draft"); rows != 2 {
		t.Fatalf("%d documents name the draft as their parent, want the failed revision and the one after it", rows)
	}
}

// claimTogether has registerCallers callers store a document of the task at
// the same moment. It returns how many of them stored theirs, the id of the
// document each was answered with (empty for the one that stored), and the
// documents they tried to store.
func claimTogether(t *testing.T, db *gorm.DB, key string) (stored []string, answered []string) {
	t.Helper()
	ctx := t.Context()
	answered = make([]string, registerCallers)
	errs := make([]error, registerCallers)
	var wg sync.WaitGroup
	for i := 0; i < registerCallers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			document := taskDocument(fmt.Sprintf("doc-%02d", i), &key, entity.GeneratedDocumentStatusPending, time.Now())
			held, err := NewGeneratedDocumentDAO().CreateTask(ctx, db, document, time.Now().Add(-time.Hour), time.Time{}, registerCutOffWhy, "")
			errs[i], answered[i] = err, ""
			if held != nil {
				answered[i] = held.ID
			}
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: %v", i, err)
		}
		if answered[i] == "" {
			stored = append(stored, fmt.Sprintf("doc-%02d", i))
		}
	}
	return stored, answered
}

// However many callers ask for the document of one task at the same moment,
// one is stored and every other is answered with it.
func TestAGeneratedDocumentTaskIsStoredOnceHoweverManyCallersArriveTogether(t *testing.T) {
	db := taskRegister(t)
	stored, answered := claimTogether(t, db, registerTaskKey)
	if len(stored) != 1 {
		t.Fatalf("%d callers stored a document: %v", len(stored), stored)
	}
	for i, id := range answered {
		if id != "" && id != stored[0] {
			t.Fatalf("caller %d was answered with %s, want %s", i, id, stored[0])
		}
	}
	if rows := counted(t, db, "1 = 1"); rows != 1 {
		t.Fatalf("%d rows stored for one task, want one", rows)
	}
	if rows := counted(t, db, "task_key = ?", registerTaskKey); rows != 1 {
		t.Fatalf("%d rows hold the key of the task, want one", rows)
	}
}

// The same when the document the task had failed: of the callers that arrive
// together, one takes the task over and the others are answered with that
// one's document. The failed one is the parent of it and of no other.
func TestAFailedTasksDocumentIsTakenOverOnceHoweverManyCallersArriveTogether(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	key := registerTaskKey
	if err := d.Create(ctx, db, taskDocument("failed", &key, entity.GeneratedDocumentStatusFailed, time.Now())); err != nil {
		t.Fatalf("store the failed document: %v", err)
	}
	stored, answered := claimTogether(t, db, key)
	if len(stored) != 1 {
		t.Fatalf("%d callers took the task over: %v", len(stored), stored)
	}
	for i, id := range answered {
		if id != "" && id != stored[0] {
			t.Fatalf("caller %d was answered with %s, want %s", i, id, stored[0])
		}
	}
	next, err := d.GetByID(ctx, db, stored[0])
	if err != nil || next.ParentID != "failed" || next.TaskKey == nil {
		t.Fatalf("the document that took the task over: %+v, %v", next, err)
	}
	if rows := counted(t, db, "parent_id = ?", "failed"); rows != 1 {
		t.Fatalf("%d documents name the failed one as their parent, want one", rows)
	}
	if rows := counted(t, db, "task_key = ?", key); rows != 1 {
		t.Fatalf("%d rows hold the key of the task, want one", rows)
	}
}

// Of the consumers of one pending document, the first to start it makes it:
// the others find it started and are told so.
func TestOnlyTheFirstToStartAPendingDocumentMakesIt(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	if err := d.Create(ctx, db, taskDocument("doc-1", nil, entity.GeneratedDocumentStatusPending, time.Now())); err != nil {
		t.Fatalf("store a pending document: %v", err)
	}
	if started, err := d.Start(ctx, db, "doc-1", time.Now()); err != nil || !started {
		t.Fatalf("start a pending document: %v, %v", started, err)
	}
	started, err := d.GetByID(ctx, db, "doc-1")
	if err != nil || started.BeatAt == nil {
		t.Fatalf("a document being made keeps no heartbeat: %+v, %v", started, err)
	}
	if started, err := d.Start(ctx, db, "doc-1", time.Now()); err != nil || started {
		t.Fatalf("start it again: %v, %v", started, err)
	}
	if started, err := d.Start(ctx, db, "no-such-document", time.Now()); err != nil || started {
		t.Fatalf("start a document that is not: %v, %v", started, err)
	}
	if err := d.Create(ctx, db, taskDocument("doc-2", nil, entity.GeneratedDocumentStatusFailed, time.Now())); err != nil {
		t.Fatalf("store a failed document: %v", err)
	}
	if started, err := d.Start(ctx, db, "doc-2", time.Now()); err != nil || started {
		t.Fatalf("start a failed document: %v, %v", started, err)
	}

	if err := d.Create(ctx, db, taskDocument("doc-3", nil, entity.GeneratedDocumentStatusPending, time.Now())); err != nil {
		t.Fatalf("store a pending document: %v", err)
	}
	starts := make([]bool, registerCallers)
	errs := make([]error, registerCallers)
	var wg sync.WaitGroup
	for i := 0; i < registerCallers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			starts[i], errs[i] = d.Start(ctx, db, "doc-3", time.Now())
		}(i)
	}
	wg.Wait()
	went := 0
	for i, started := range starts {
		if errs[i] != nil {
			t.Fatalf("consumer %d: %v", i, errs[i])
		}
		if started {
			went++
		}
	}
	if went != 1 {
		t.Fatalf("%d consumers went on to make the document, want one", went)
	}
}

// The documents made before a row is named by are read by id inside their
// team alone.
func TestGeneratedDocumentsAreReadByIDInsideTheirTeamAlone(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	at := time.Now()
	first := taskDocument("doc-1", nil, entity.GeneratedDocumentStatusReady, at)
	second := taskDocument("doc-2", nil, entity.GeneratedDocumentStatusReady, at)
	second.ParentID = "doc-1"
	elsewhere := taskDocument("doc-3", nil, entity.GeneratedDocumentStatusReady, at)
	elsewhere.TenantID = "team-2"
	for _, row := range []*entity.GeneratedDocument{first, second, elsewhere} {
		if err := d.Create(ctx, db, row); err != nil {
			t.Fatalf("store %s: %v", row.ID, err)
		}
	}
	made, err := d.ListByIDs(ctx, db, "team-1", []string{"doc-1", "doc-2", "doc-3", "no-such"})
	if err != nil || len(made) != 2 {
		t.Fatalf("read by id: %+v, %v", made, err)
	}
	for _, row := range made {
		if row.ID == "doc-2" && (row.ParentID != "doc-1" || row.UserID != "user-1" || row.TenantID != "team-1") {
			t.Fatalf("read back %+v", row)
		}
	}
	if made, err := d.ListByIDs(ctx, db, "team-1", nil); err != nil || len(made) != 0 {
		t.Fatalf("read by no id: %+v, %v", made, err)
	}
}

// The heartbeat of a document is written only while the document is being
// made.
func TestAHeartbeatIsWrittenOnlyWhileTheDocumentIsBeingMade(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now := time.Now()
	for _, status := range []string{
		entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning,
		entity.GeneratedDocumentStatusReady, entity.GeneratedDocumentStatusFailed,
	} {
		id := "beat-" + status
		if err := d.Create(ctx, db, taskDocument(id, nil, status, now)); err != nil {
			t.Fatalf("store a %s document: %v", status, err)
		}
		if err := d.Beat(ctx, db, id, now); err != nil {
			t.Fatalf("write the heartbeat of a %s document: %v", status, err)
		}
		kept, err := d.GetByID(ctx, db, id)
		if err != nil {
			t.Fatalf("read the %s document: %v", status, err)
		}
		if (kept.BeatAt != nil) != (status == entity.GeneratedDocumentStatusRunning) {
			t.Fatalf("a %s document after a heartbeat was written for it: heartbeat %v", status, kept.BeatAt)
		}
	}
	if err := d.Beat(ctx, db, "no-such-document", now); err != nil {
		t.Fatalf("write the heartbeat of a document that is not: %v", err)
	}
}

// A document still marked pending or running is marked interrupted on what its
// row says alone: its maker wrote a heartbeat and none came for a minute, or it
// wrote none and an hour went by since it was registered. A heartbeat that
// still comes, a document younger than the hour that wrote none, and a finished
// document are left as they are; what was marked is not marked again.
func TestADocumentIsMarkedInterruptedOnlyWhereItsMakingWasCutOff(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now := time.Now()
	staleBefore, beatBefore := now.Add(-time.Hour), now.Add(-time.Minute)

	// A maker that began four minutes ago and said nothing since.
	silent := taskDocument("silent", nil, entity.GeneratedDocumentStatusPending, now.Add(-5*time.Minute))
	if err := d.Create(ctx, db, silent); err != nil {
		t.Fatalf("store a document whose maker went silent: %v", err)
	}
	if started, err := d.Start(ctx, db, silent.ID, now.Add(-4*time.Minute)); err != nil || !started {
		t.Fatalf("start it: %v, %v", started, err)
	}
	// A maker that began two hours ago and said it is there a second ago.
	there := taskDocument("there", nil, entity.GeneratedDocumentStatusPending, now.Add(-2*time.Hour))
	if err := d.Create(ctx, db, there); err != nil {
		t.Fatalf("store a document whose maker is still there: %v", err)
	}
	if started, err := d.Start(ctx, db, there.ID, now.Add(-2*time.Hour)); err != nil || !started {
		t.Fatalf("start it: %v, %v", started, err)
	}
	if err := d.Beat(ctx, db, there.ID, now.Add(-time.Second)); err != nil {
		t.Fatalf("write its heartbeat: %v", err)
	}
	// As a version before heartbeats left them: running, no heartbeat, one two
	// hours old and one five minutes old. And a document that was kept.
	old := taskDocument("old", nil, entity.GeneratedDocumentStatusRunning, now.Add(-2*time.Hour))
	young := taskDocument("young", nil, entity.GeneratedDocumentStatusRunning, now.Add(-5*time.Minute))
	done := taskDocument("done", nil, entity.GeneratedDocumentStatusReady, now.Add(-3*time.Hour))
	for _, row := range []*entity.GeneratedDocument{old, young, done} {
		if err := d.Create(ctx, db, row); err != nil {
			t.Fatalf("store %s: %v", row.ID, err)
		}
	}

	for _, c := range []struct {
		id  string
		cut bool
	}{
		{silent.ID, true}, {there.ID, false}, {old.ID, true}, {young.ID, false}, {done.ID, false},
	} {
		if got, err := d.InterruptIfCutOff(ctx, db, c.id, staleBefore, beatBefore, registerCutOffWhy); err != nil || got != c.cut {
			t.Fatalf("%s: marked %v, %v; want %v", c.id, got, err, c.cut)
		}
	}
	for _, c := range []struct {
		id     string
		status string
		why    string
	}{
		{silent.ID, entity.GeneratedDocumentStatusFailed, registerCutOffWhy},
		{there.ID, entity.GeneratedDocumentStatusRunning, ""},
		{old.ID, entity.GeneratedDocumentStatusFailed, registerCutOffWhy},
		{young.ID, entity.GeneratedDocumentStatusRunning, ""},
		{done.ID, entity.GeneratedDocumentStatusReady, ""},
	} {
		kept, err := d.GetByID(ctx, db, c.id)
		if err != nil {
			t.Fatalf("read %s again: %v", c.id, err)
		}
		if kept.Status != c.status || kept.Error != c.why {
			t.Fatalf("%s is %q for %q; want %q for %q", c.id, kept.Status, kept.Error, c.status, c.why)
		}
	}
	if again, err := d.InterruptIfCutOff(ctx, db, silent.ID, staleBefore, beatBefore, registerCutOffWhy); err != nil || again {
		t.Fatalf("a document marked already was marked again: %v, %v", again, err)
	}
}

// A document of a task whose maker stopped writing its heartbeat gives the task
// up at once, however recently it was registered: it is marked failed with why,
// and the document made after it is its next version. One whose maker still
// writes it keeps the task, however long ago it was registered.
func TestADocumentWhoseMakerWentSilentGivesItsTaskUpAndOneStillThereKeepsIt(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now := time.Now()
	staleBefore, beatBefore := now.Add(-time.Hour), now.Add(-time.Minute)

	key := registerTaskKey + "-silent"
	silent := taskDocument("silent", &key, entity.GeneratedDocumentStatusPending, now.Add(-5*time.Minute))
	if err := d.Create(ctx, db, silent); err != nil {
		t.Fatalf("store a document whose maker went silent: %v", err)
	}
	if started, err := d.Start(ctx, db, silent.ID, now.Add(-4*time.Minute)); err != nil || !started {
		t.Fatalf("start it: %v, %v", started, err)
	}
	again := taskDocument("again-silent", &key, entity.GeneratedDocumentStatusPending, now)
	held, err := d.CreateTask(ctx, db, again, staleBefore, beatBefore, registerCutOffWhy, "")
	if err != nil || held != nil || again.ParentID != silent.ID {
		t.Fatalf("the task of a document whose maker went silent: stored %+v, answered %+v, %v", again, held, err)
	}
	kept, err := d.GetByID(ctx, db, silent.ID)
	if err != nil {
		t.Fatalf("read it again: %v", err)
	}
	if kept.Status != entity.GeneratedDocumentStatusFailed || kept.Error != registerCutOffWhy || kept.TaskKey != nil {
		t.Fatalf("the document whose maker went silent, after it gave the task up: %+v", kept)
	}

	aliveKey := registerTaskKey + "-alive"
	alive := taskDocument("alive", &aliveKey, entity.GeneratedDocumentStatusPending, now.Add(-2*time.Hour))
	if err := d.Create(ctx, db, alive); err != nil {
		t.Fatalf("store a document whose maker is still there: %v", err)
	}
	if started, err := d.Start(ctx, db, alive.ID, now.Add(-2*time.Hour)); err != nil || !started {
		t.Fatalf("start it: %v, %v", started, err)
	}
	if err := d.Beat(ctx, db, alive.ID, now.Add(-time.Second)); err != nil {
		t.Fatalf("write its heartbeat: %v", err)
	}
	next := taskDocument("next-alive", &aliveKey, entity.GeneratedDocumentStatusPending, now)
	held, err = d.CreateTask(ctx, db, next, staleBefore, beatBefore, registerCutOffWhy, "")
	if err != nil || held == nil || held.ID != alive.ID || next.ParentID != "" {
		t.Fatalf("the task of a document whose maker is still there: stored %+v, answered %+v, %v", next, held, err)
	}
	if rows := counted(t, db, "1 = 1"); rows != 3 {
		t.Fatalf("%d rows; want the one cut off, the one made after it, and the one still being made", rows)
	}
}

// A register that has documents from before a document's making kept a
// heartbeat is given the column over the rows that are there. The rows, which
// have no heartbeat, are cut off only by the hour since they were registered;
// a reader that knows nothing of the column still reads them; and a making
// begun afterwards writes its heartbeat.
func TestAGeneratedDocumentRegisterTakesTheHeartbeatColumnOverTheRowsItHas(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	// The register as it was before the heartbeat was kept: no column, and rows.
	if err := db.Exec("ALTER TABLE generated_document DROP COLUMN beat_at").Error; err != nil {
		t.Fatalf("drop the heartbeat column: %v", err)
	}
	at := time.Now()
	for _, status := range []string{entity.GeneratedDocumentStatusReady, entity.GeneratedDocumentStatusRunning, entity.GeneratedDocumentStatusPending} {
		id := "old-" + status
		if err := db.Exec("INSERT INTO generated_document (id, tenant_id, user_id, request, kind, format, filename, status, error, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			id, "team-1", "user-1", "做一份汇报", "slides", "pptx", "汇报.pptx", status, "", at, at.Add(time.Hour)).Error; err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	if db.Migrator().HasColumn(&entity.GeneratedDocument{}, "beat_at") {
		t.Fatalf("the register still has the heartbeat column")
	}

	// A server started on it brings the column.
	if err := db.AutoMigrate(&entity.GeneratedDocument{}); err != nil {
		t.Fatalf("migrate over the rows that are there: %v", err)
	}
	if !db.Migrator().HasColumn(&entity.GeneratedDocument{}, "beat_at") {
		t.Fatalf("the heartbeat column was not added")
	}
	if kept := counted(t, db, "beat_at IS NULL"); kept != 3 {
		t.Fatalf("%d rows without a heartbeat; want the three that were there", kept)
	}
	d := NewGeneratedDocumentDAO()
	running, err := d.GetByID(ctx, db, "old-"+entity.GeneratedDocumentStatusRunning)
	if err != nil {
		t.Fatalf("read the document from before the heartbeat was kept: %v", err)
	}
	if running.Status != entity.GeneratedDocumentStatusRunning || running.BeatAt != nil {
		t.Fatalf("a document from before the heartbeat was kept, as it reads now: %+v", running)
	}
	// Of it the hour alone says.
	if CutOff(running, at.Add(-time.Minute), at.Add(-time.Second)) {
		t.Fatalf("a document from before the heartbeat was kept is cut off within the hour")
	}
	if !CutOff(running, at.Add(time.Minute), at.Add(-time.Second)) {
		t.Fatalf("a document from before the heartbeat was kept is not cut off an hour after it was registered")
	}

	// A reader from before the column was kept reads the rows, and never sees the column.
	type olderReader struct {
		ID     string `gorm:"column:id;primaryKey"`
		Status string `gorm:"column:status"`
	}
	var read olderReader
	if err := db.Table("generated_document").Where("id = ?", running.ID).Take(&read).Error; err != nil || read.ID != running.ID || read.Status != entity.GeneratedDocumentStatusRunning {
		t.Fatalf("a reader from before the column was kept: %+v, %v", read, err)
	}

	// A making begun afterwards writes its heartbeat.
	began := at.Add(2 * time.Minute)
	if started, err := d.Start(ctx, db, "old-"+entity.GeneratedDocumentStatusPending, began); err != nil || !started {
		t.Fatalf("start a making: %v, %v", started, err)
	}
	if kept := counted(t, db, "beat_at IS NULL"); kept != 2 {
		t.Fatalf("%d rows without a heartbeat after a making began; want two", kept)
	}
	making, err := d.GetByID(ctx, db, "old-"+entity.GeneratedDocumentStatusPending)
	if err != nil {
		t.Fatalf("read the document being made: %v", err)
	}
	if making.Status != entity.GeneratedDocumentStatusRunning || making.BeatAt == nil || !making.BeatAt.Equal(began) {
		t.Fatalf("the document being made: status %q, heartbeat %v; want %v", making.Status, making.BeatAt, began)
	}
}

// A document is changed by its making only while it is still pending or
// running: one that was interrupted, that asks which way to go, that was kept
// or that expired is left as it is, and so is a document that is not.
func TestADocumentIsChangedByItsMakingOnlyWhileItIsStillBeingMade(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now := time.Now()
	for _, c := range []struct {
		status  string
		changed bool
	}{
		{entity.GeneratedDocumentStatusPending, true},
		{entity.GeneratedDocumentStatusRunning, true},
		{entity.GeneratedDocumentStatusFailed, false},
		{entity.GeneratedDocumentStatusClarify, false},
		{entity.GeneratedDocumentStatusReady, false},
		{entity.GeneratedDocumentStatusExpired, false},
	} {
		id := "making-" + c.status
		if err := d.Create(ctx, db, taskDocument(id, nil, c.status, now)); err != nil {
			t.Fatalf("store a %s document: %v", c.status, err)
		}
		if changed, err := d.UpdateIfMaking(ctx, db, id, map[string]any{"error": "changed"}); err != nil || changed != c.changed {
			t.Fatalf("a %s document: changed %v, %v; want %v", c.status, changed, err, c.changed)
		}
		kept, err := d.GetByID(ctx, db, id)
		if err != nil {
			t.Fatalf("read the %s document: %v", c.status, err)
		}
		why := ""
		if c.changed {
			why = "changed"
		}
		if kept.Status != c.status || kept.Error != why {
			t.Fatalf("the %s document is %q for %q; want %q for %q", c.status, kept.Status, kept.Error, c.status, why)
		}
	}
	if changed, err := d.UpdateIfMaking(ctx, db, "making-pending", nil); err != nil || changed {
		t.Fatalf("nothing to change changed something: %v, %v", changed, err)
	}
	if changed, err := d.UpdateIfMaking(ctx, db, "no-such-document", map[string]any{"error": "changed"}); err != nil || changed {
		t.Fatalf("a document that is not was changed: %v, %v", changed, err)
	}
}

func TestFailedReplacementKeepsOriginalTaskAndParent(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now, key := time.Now(), registerTaskKey
	for _, doc := range []*entity.GeneratedDocument{
		taskDocument("previous", &key, entity.GeneratedDocumentStatusFailed, now),
		taskDocument("already-used", nil, entity.GeneratedDocumentStatusReady, now),
	} {
		if err := d.Create(ctx, db, doc); err != nil {
			t.Fatal(err)
		}
	}
	attempt := taskDocument("already-used", &key, entity.GeneratedDocumentStatusPending, now)
	if _, err := d.CreateTask(ctx, db, attempt, now.Add(-time.Hour), time.Time{}, registerCutOffWhy, ""); err == nil {
		t.Fatal("expected a duplicate row id to prevent the replacement")
	}
	original, err := d.GetByTaskKey(ctx, db, key)
	if err != nil || original.ID != "previous" || original.Status != entity.GeneratedDocumentStatusFailed || attempt.ParentID != "" {
		t.Fatalf("failed insert lost the original claim or changed the caller's parent: %v", err)
	}
	attempt.ID = "retry"
	held, err := d.CreateTask(ctx, db, attempt, now.Add(-time.Hour), time.Time{}, registerCutOffWhy, "")
	if err != nil || held != nil || attempt.ParentID != "previous" {
		t.Fatalf("retry: held=%v, err=%v, parent=%s", held != nil, err, attempt.ParentID)
	}
	held, err = d.CreateTask(ctx, db, attempt, now.Add(-time.Hour), time.Time{}, registerCutOffWhy, "")
	if err != nil || held == nil || held.ID != attempt.ID {
		t.Fatalf("replayed row acquired a second claim: held=%v, err=%v", held != nil, err)
	}
}
