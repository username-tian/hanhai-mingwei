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

package store

// A document's making says it is there while it goes on, and a maker that is
// gone is told of as gone: by what its own row says, and never by what the
// process that reads may know of the process that makes.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/progress"
	"hanhai-mingwei/internal/entity"
)

// startedIn is a document of a conversation whose making began and entered the
// steps given, and whose maker wrote nothing after that: the row a maker that
// is gone leaves behind.
func startedIn(t *testing.T, ctx context.Context, b *bench, in Conversation, steps ...progress.Stage) *entity.GeneratedDocument {
	t.Helper()
	row, fresh, err := b.store.Register(ctx, ask, in)
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	if began, err := b.store.dao.Start(ctx, dao.DB, row.ID, b.clock); err != nil || !began {
		t.Fatalf("start the document: %v, %v", began, err)
	}
	if len(steps) > 0 {
		kept := make([]progress.Step, 0, len(steps))
		for _, stage := range steps {
			kept = append(kept, progress.Step{Stage: stage, At: b.clock})
		}
		if err := b.store.dao.Update(ctx, dao.DB, row.ID, map[string]any{"steps": encoded(kept)}); err != nil {
			t.Fatalf("keep the steps: %v", err)
		}
	}
	return keptOf(t, ctx, b, row.ID)
}

// eventually fails the test unless found says so within a few seconds.
func eventually(t *testing.T, found func() bool) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); !found(); {
		if time.Now().After(until) {
			t.Fatal("it did not happen in time")
		}
		time.Sleep(time.Millisecond)
	}
}

// A making writes its heartbeat as it begins and keeps writing it while the
// document is made, and whoever reads the document meanwhile is told that it is
// being made and when its maker last said so. Once the document is kept, the
// maker's word is told no more.
func TestAMakingWritesItsHeartbeatWhileTheDocumentIsMade(t *testing.T) {
	b, writer := openTold(t, deckAnswer(t))
	b.store.beatEvery = 20 * time.Millisecond
	ctx := asOf(t, owner)
	row, fresh, err := b.store.Register(ctx, ask, inTurn("session-1", "message-1"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	made := make(chan error, 1)
	go func() { made <- b.store.Run(ctx, row.ID) }()
	<-writer.arrived

	kept := keptOf(t, ctx, b, row.ID)
	if kept.Status != entity.GeneratedDocumentStatusRunning || kept.BeatAt == nil {
		t.Fatalf("a document being made: status %q, heartbeat %v", kept.Status, kept.BeatAt)
	}
	first := *kept.BeatAt
	eventually(t, func() bool { return keptOf(t, ctx, b, row.ID).BeatAt.After(first) })
	view, err := b.store.Get(ctx, row.ID)
	if err != nil || view.Status != entity.GeneratedDocumentStatusRunning || view.HeartbeatAt == nil || !view.HeartbeatAt.After(first) || view.Interrupted {
		t.Fatalf("the document while it is being made: status %q, heartbeat %v, interrupted %v, %v", view.Status, view.HeartbeatAt, view.Interrupted, err)
	}
	mine, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 1 || mine[0].Status != entity.GeneratedDocumentStatusRunning || mine[0].HeartbeatAt == nil {
		t.Fatalf("the conversation's documents while it is being made: %+v of %d, %v", mine, total, err)
	}

	close(writer.release)
	if err := <-made; err != nil {
		t.Fatalf("make the document: %v", err)
	}
	done, err := b.store.Get(ctx, row.ID)
	if err != nil || done.Status != entity.GeneratedDocumentStatusReady || done.HeartbeatAt != nil || done.Interrupted {
		t.Fatalf("the document kept: status %q, heartbeat %v, interrupted %v, %v", done.Status, done.HeartbeatAt, done.Interrupted, err)
	}
}

// A maker that stops writing its heartbeat is taken for gone, and only then.
// Until a minute went by without a heartbeat the document is still being made;
// after it whoever reads it is answered that its making was interrupted, in the
// step it stopped in, and the row says so from then on. A document that was
// kept is never touched, and nobody else is answered anything of it.
func TestADocumentWhoseMakerWentSilentIsConfirmedInterrupted(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	kept, err := b.store.Generate(ctx, ask, Conversation{SessionID: "session-1"})
	if err != nil || kept.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document kept before: %+v, %v", kept, err)
	}
	gone := startedIn(t, ctx, b, inTurn("session-1", "message-2"), progress.Writing)

	b.clock = b.clock.Add(beatStale - 10*time.Second)
	if view, err := b.store.Get(ctx, gone.ID); err != nil || view.Status != entity.GeneratedDocumentStatusRunning || view.Interrupted || view.HeartbeatAt == nil {
		t.Fatalf("within a minute of its maker's last heartbeat: status %q, heartbeat %v, interrupted %v, %v", view.Status, view.HeartbeatAt, view.Interrupted, err)
	}

	b.clock = b.clock.Add(20 * time.Second)
	view, err := b.store.Get(ctx, gone.ID)
	if err != nil || view.Status != entity.GeneratedDocumentStatusFailed || view.Error != interrupted || !view.Interrupted || view.Stage != string(progress.Writing) || len(view.Steps) == 0 || view.HeartbeatAt != nil {
		t.Fatalf("after a minute without a heartbeat: status %q, error %q, stage %q, steps %v, heartbeat %v, interrupted %v, %v", view.Status, view.Error, view.Stage, stagesOf(view.Steps), view.HeartbeatAt, view.Interrupted, err)
	}
	if told, err := json.Marshal(view); err != nil || !strings.Contains(string(told), `"interrupted":true`) || strings.Contains(string(told), "heartbeat_at") {
		t.Fatalf("the document as its caller is told of it: %s, %v", told, err)
	}
	if row := keptOf(t, ctx, b, gone.ID); row.Status != entity.GeneratedDocumentStatusFailed || row.Error != interrupted {
		t.Fatalf("the row after it was read: status %q, error %q", row.Status, row.Error)
	}
	if _, err := b.store.Get(asOf(t, mate), gone.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate was answered about the document: %v", err)
	}
	if before, err := b.store.Get(ctx, kept.ID); err != nil || before.Status != entity.GeneratedDocumentStatusReady || before.Interrupted || before.Error != "" {
		t.Fatalf("the document that was kept before: status %q, error %q, interrupted %v, %v", before.Status, before.Error, before.Interrupted, err)
	}
}

// A maker that keeps writing its heartbeat is never taken for gone, however
// long the making takes: an hour, which ended any making before heartbeats were
// kept, cuts off a document only when it wrote none.
func TestAMakerThatKeepsWritingItsHeartbeatIsNeverTakenForGone(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	making := startedIn(t, ctx, b, Conversation{SessionID: "session-1"}, progress.Writing)
	for range 3 {
		b.clock = b.clock.Add(30 * time.Second)
		if err := b.store.dao.Beat(ctx, dao.DB, making.ID, b.clock); err != nil {
			t.Fatalf("write the heartbeat: %v", err)
		}
		if view, err := b.store.Get(ctx, making.ID); err != nil || view.Status != entity.GeneratedDocumentStatusRunning || view.Interrupted {
			t.Fatalf("while its maker keeps writing its heartbeat: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
		}
	}

	// Two hours in, and its maker is still there.
	b.clock = b.clock.Add(2 * time.Hour)
	if err := b.store.dao.Beat(ctx, dao.DB, making.ID, b.clock); err != nil {
		t.Fatalf("write the heartbeat: %v", err)
	}
	if expired, err := b.store.Expire(ctx); err != nil || expired != 0 {
		t.Fatalf("the cleanup pass: %d expired, %v", expired, err)
	}
	if view, err := b.store.Get(ctx, making.ID); err != nil || view.Status != entity.GeneratedDocumentStatusRunning || view.Interrupted {
		t.Fatalf("two hours in, its maker still there: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}
}

// A document made by a version that kept no heartbeat, or one waiting to be
// made, is cut off only by the hour since it was registered, as before. Within
// the hour it is told of as it stands, without a heartbeat; whoever reads it
// after the hour is answered that its making was interrupted.
func TestADocumentThatKeepsNoHeartbeatIsInterruptedOnlyAfterTheHour(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	row, fresh, err := b.store.Register(ctx, ask, inTurn("session-1", "message-1"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	// As a version before heartbeats left it: running, and no heartbeat.
	if err := b.store.dao.Update(ctx, dao.DB, row.ID, map[string]any{"status": entity.GeneratedDocumentStatusRunning}); err != nil {
		t.Fatalf("mark it running: %v", err)
	}
	view, err := b.store.Get(ctx, row.ID)
	if err != nil || view.Status != entity.GeneratedDocumentStatusRunning || view.HeartbeatAt != nil || view.Interrupted {
		t.Fatalf("a document that keeps no heartbeat: status %q, heartbeat %v, interrupted %v, %v", view.Status, view.HeartbeatAt, view.Interrupted, err)
	}
	if told, err := json.Marshal(view); err != nil || strings.Contains(string(told), "heartbeat_at") || strings.Contains(string(told), "interrupted") {
		t.Fatalf("the document as its caller is told of it: %s, %v", told, err)
	}
	b.clock = b.clock.Add(30 * time.Minute)
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusRunning {
		t.Fatalf("half an hour in: status %q, %v", view.Status, err)
	}
	b.clock = b.clock.Add(31 * time.Minute)
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusFailed || view.Error != interrupted || !view.Interrupted {
		t.Fatalf("an hour after it was registered: status %q, error %q, interrupted %v, %v", view.Status, view.Error, view.Interrupted, err)
	}

	// One waiting to be made for an hour is cut off the same way.
	waiting, fresh, err := b.store.Register(ctx, ask, inTurn("session-1", "message-3"))
	if err != nil || !fresh {
		t.Fatalf("register a document waiting to be made: fresh %v, %+v, %v", fresh, waiting, err)
	}
	b.clock = b.clock.Add(61 * time.Minute)
	if view, err := b.store.Get(ctx, waiting.ID); err != nil || view.Status != entity.GeneratedDocumentStatusFailed || !view.Interrupted {
		t.Fatalf("a document that waited for an hour: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}
}

// A maker that was only slow keeps its document. A reader that saw the
// heartbeat stale marks the document interrupted only where no newer heartbeat
// came since; one that came in between leaves the document as it was.
func TestAHeartbeatThatComesBackKeepsTheDocumentFromBeingInterrupted(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	making := startedIn(t, ctx, b, Conversation{SessionID: "session-1"}, progress.Writing)

	// What a reader saw two minutes after the maker's last heartbeat.
	b.clock = b.clock.Add(2 * time.Minute)
	now := b.store.now()
	staleBefore, beatBefore := now.Add(-staleAfter), now.Add(-beatStale)
	if !dao.CutOff(making, staleBefore, beatBefore) {
		t.Fatal("a document two minutes after its maker's last heartbeat is not taken for cut off")
	}
	// The maker's heartbeat came before the reader marked it.
	if err := b.store.dao.Beat(ctx, dao.DB, making.ID, b.store.now()); err != nil {
		t.Fatalf("write the heartbeat: %v", err)
	}
	if done, err := b.store.dao.InterruptIfCutOff(ctx, dao.DB, making.ID, staleBefore, beatBefore, interrupted); err != nil || done {
		t.Fatalf("the document was marked interrupted over a heartbeat that came: %v, %v", done, err)
	}
	if view, err := b.store.Get(ctx, making.ID); err != nil || view.Status != entity.GeneratedDocumentStatusRunning || view.Interrupted {
		t.Fatalf("the document after its maker's heartbeat came back: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}
}

// The message that asks again for a document whose maker went silent is
// answered with the document made after it, at once and not an hour later: the
// one cut off gives the task up and keeps its place with why, and is the parent
// of the one made after it. Asked for again, it is that document.
func TestTheMessageAsksAgainForADocumentWhoseMakerWentSilentAndGetsTheNextVersion(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	gone := startedIn(t, ctx, b, in, progress.Writing)
	b.clock = b.clock.Add(2 * time.Minute)

	done, err := b.store.Generate(ctx, ask, in)
	if err != nil || done.ID == gone.ID || done.ParentID != gone.ID || done.Status != entity.GeneratedDocumentStatusReady || done.Interrupted {
		t.Fatalf("the document made after the one cut off: %+v, %v", done, err)
	}
	if cut := keptOf(t, ctx, b, gone.ID); cut.Status != entity.GeneratedDocumentStatusFailed || cut.Error != interrupted || cut.TaskKey != nil {
		t.Fatalf("the document that was cut off: status %q, error %q, task %v", cut.Status, cut.Error, cut.TaskKey)
	}
	again, err := b.store.Generate(ctx, ask, in)
	if err != nil || again.ID != done.ID {
		t.Fatalf("asked for again: %+v, %v; want %s", again, err, done.ID)
	}
	mine, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 2 || mine[0].ID != done.ID || mine[1].ID != gone.ID || !mine[1].Interrupted {
		t.Fatalf("the conversation's documents: %+v of %d, %v", mine, total, err)
	}
}

// The cleanup pass marks interrupted a document whose maker went silent before
// the pass reached it, and nothing else.
func TestTheCleanupPassMarksADocumentWhoseMakerWentSilentInterrupted(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	silent := startedIn(t, ctx, b, Conversation{SessionID: "session-1"}, progress.Writing)
	there := startedIn(t, ctx, b, Conversation{SessionID: "session-1"})
	b.clock = b.clock.Add(2 * time.Minute)
	if err := b.store.dao.Beat(ctx, dao.DB, there.ID, b.clock); err != nil {
		t.Fatalf("write the heartbeat: %v", err)
	}
	if expired, err := b.store.Expire(ctx); err != nil || expired != 0 {
		t.Fatalf("the cleanup pass: %d expired, %v", expired, err)
	}
	if row := keptOf(t, ctx, b, silent.ID); row.Status != entity.GeneratedDocumentStatusFailed || row.Error != interrupted {
		t.Fatalf("the document whose maker went silent: status %q, error %q", row.Status, row.Error)
	}
	if row := keptOf(t, ctx, b, there.ID); row.Status != entity.GeneratedDocumentStatusRunning {
		t.Fatalf("the document whose maker is still there: status %q, error %q", row.Status, row.Error)
	}
}

// A call that waits for a document still being made does not wait for a maker
// that went silent: it is answered the failure, and not only when its caller
// goes away.
func TestACallThatWaitsForADocumentWhoseMakerWentSilentIsAnsweredTheFailure(t *testing.T) {
	b, writer := openHeld(t, deckAnswer(t))
	// The maker says nothing after the heartbeat it wrote as it began.
	b.store.beatEvery = time.Hour
	ctx := asOf(t, owner)
	row, fresh, err := b.store.Register(ctx, ask, inTurn("session-1", "message-1"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	making := make(chan error, 1)
	go func() { making <- b.store.Run(ctx, row.ID) }()
	<-writer.arrived
	b.clock = b.clock.Add(2 * time.Minute)

	waited := make(chan answered, 1)
	go func() {
		view, err := b.store.awaited(ctx, row.ID)
		waited <- answered{view: view, err: err}
	}()
	select {
	case got := <-waited:
		if got.view != nil || !errors.Is(got.err, ErrFailed) || !strings.Contains(got.err.Error(), interrupted) {
			t.Fatalf("the call that waited: %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call that waited was not answered")
	}

	// The maker comes back after the call was answered: the document was taken
	// from its making, and nothing of the making is kept.
	close(writer.release)
	if err := <-making; !errors.Is(err, ErrCutOff) {
		t.Fatalf("the maker that came back late: %v", err)
	}
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusFailed || !view.Interrupted {
		t.Fatalf("the document after its late maker came back: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}
}
