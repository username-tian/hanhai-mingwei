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

// A making finishes its document only while the document is still its making.
// One that was marked interrupted while its maker was silent, or made again in
// its place, is left as it stands when the maker comes back late: with a file,
// with a failure or with a question. What the late making put under the
// document's own name is taken back, and nothing else is. A maker that was only
// slow, and said so before it was marked, keeps its document.

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/storage"
)

// anotherProcess is a second store over the same register and the same bucket,
// with a clock and models of its own: to the first, what another process of
// the service is.
func anotherProcess(b *bench, answers ...string) *Store {
	return &Store{
		objects: func() storage.Storage { return b.objects }, dao: dao.NewGeneratedDocumentDAO(),
		service: clientsvc.Default(), models: &fakeSource{writer: &fakeChat{answers: answers}},
		retention: retention, budget: time.Minute,
		now: func() time.Time {
			b.clock = b.clock.Add(time.Second)
			return b.clock
		},
	}
}

// silentMaker is a making of a message's document that began and then went
// silent: its maker holds the document, wrote no heartbeat since it began, and
// goes on only when release is closed. The document is marked interrupted
// before the making is given back.
func silentMaker(t *testing.T, b *bench, writer *heldChat, in Conversation) (row *entity.GeneratedDocument, making <-chan error) {
	t.Helper()
	ctx := asOf(t, owner)
	row, fresh, err := b.store.Register(ctx, ask, in)
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	done := make(chan error, 1)
	go func() { done <- b.store.Run(ctx, row.ID) }()
	<-writer.arrived
	// Two minutes later, its maker has said nothing for longer than a maker
	// that is there does.
	b.clock = b.clock.Add(2 * time.Minute)
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusFailed || !view.Interrupted {
		t.Fatalf("the document whose maker went silent: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}
	return row, done
}

// keptSteps is what the register keeps of a document's steps, as it keeps it.
func keptSteps(t *testing.T, ctx context.Context, b *bench, id string) string {
	t.Helper()
	if row := keptOf(t, ctx, b, id); row.Steps != nil {
		return *row.Steps
	}
	return ""
}

// A maker that comes back late does not write over the document it lost. Its
// document was marked interrupted while it was silent; when it comes back with
// a file, the row is left as it stands, what it put under the document's name
// is taken back and nothing else is, a document that was kept before is still
// there, its late heartbeat and its late steps change nothing, and nobody else
// is answered anything of it. The maker is told that nothing of its making was
// kept.
func TestAMakerThatComesBackLateDoesNotWriteOverTheDocumentItLost(t *testing.T) {
	b, writer := openHeld(t, deckAnswer(t))
	b.store.beatEvery = time.Hour
	ctx := asOf(t, owner)
	// A document kept before, by another process.
	other := anotherProcess(b, deckAnswer(t))
	before, err := other.Generate(ctx, ask, Conversation{SessionID: "session-1"})
	if err != nil || before.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document kept before: %+v, %v", before, err)
	}
	_, beforeFile, err := other.File(ctx, before.ID)
	if err != nil {
		t.Fatalf("the file of the document kept before: %v", err)
	}

	lost, making := silentMaker(t, b, writer, inTurn("session-1", "message-1"))
	steps, beat := keptSteps(t, ctx, b, lost.ID), *keptOf(t, ctx, b, lost.ID).BeatAt

	// The maker comes back with the document.
	close(writer.release)
	if err := <-making; !errors.Is(err, ErrCutOff) {
		t.Fatalf("the maker that came back late: %v", err)
	}
	row := keptOf(t, ctx, b, lost.ID)
	if row.Status != entity.GeneratedDocumentStatusFailed || row.Error != interrupted {
		t.Fatalf("the document the late maker would have kept: status %q, error %q", row.Status, row.Error)
	}
	if told := keptSteps(t, ctx, b, lost.ID); told != steps || strings.Contains(told, "saving") {
		t.Fatalf("the late maker told a step of a document that is no longer being made:\n%s\nwant it as it was:\n%s", told, steps)
	}
	// What it put under the document's name was taken back, and nothing else was.
	for _, key := range b.keys(t) {
		if strings.HasPrefix(key, lost.ID+"/") {
			t.Fatalf("something of the late making is still kept: %s", key)
		}
	}
	if _, file, err := b.store.File(ctx, before.ID); err != nil || !bytes.Equal(file, beforeFile) {
		t.Fatalf("the document kept before is not as it was: %d bytes, %v", len(file), err)
	}
	// Its late heartbeat and its late step change nothing of it.
	b.clock = b.clock.Add(time.Minute)
	if err := b.store.dao.Beat(ctx, dao.DB, lost.ID, b.clock); err != nil {
		t.Fatalf("the late heartbeat: %v", err)
	}
	if told, err := b.store.dao.UpdateIfMaking(ctx, dao.DB, lost.ID, map[string]any{"steps": `[{"stage":"saving","at":"2026-12-25T10:00:00Z"}]`}); err != nil || told {
		t.Fatalf("a step was kept for a document that is no longer being made: %v, %v", told, err)
	}
	row = keptOf(t, ctx, b, lost.ID)
	if row.Status != entity.GeneratedDocumentStatusFailed || row.Error != interrupted || !row.BeatAt.Equal(beat) {
		t.Fatalf("the document after its late maker's heartbeat and step: status %q, error %q, heartbeat %v; want the heartbeat %v", row.Status, row.Error, row.BeatAt, beat)
	}
	if view, err := b.store.Get(ctx, lost.ID); err != nil || !view.Interrupted || strings.Contains(keptSteps(t, ctx, b, lost.ID), "saving") {
		t.Fatalf("the document as it is told of: %+v, %v", view, err)
	}
	if _, err := b.store.Get(asOf(t, mate), lost.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate was answered about the document: %v", err)
	}
}

// The message asks again while the maker of its document is silent: another
// process makes the next version. When the first maker comes back late it
// writes over neither that version nor the one it lost. The message is left
// with the one document it asked for, as its next version, and with the one
// cut off.
func TestAMakerThatComesBackLateDoesNotDuplicateTheVersionMadeAgainForItsMessage(t *testing.T) {
	b, writer := openHeld(t, deckAnswer(t))
	b.store.beatEvery = time.Hour
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	lost, making := silentMaker(t, b, writer, in)

	// The message asks again, and another process makes the next version.
	other := anotherProcess(b, deckAnswer(t))
	again, err := other.Generate(ctx, ask, in)
	if err != nil || again.ID == lost.ID || again.ParentID != lost.ID || again.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document made again for the message: %+v, %v", again, err)
	}
	_, file, err := other.File(ctx, again.ID)
	if err != nil {
		t.Fatalf("the file of the document made again: %v", err)
	}
	if _, err := other.Get(asOf(t, mate), again.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate was answered about the document made again: %v", err)
	}

	// The first maker comes back late with a document of its own.
	close(writer.release)
	if err := <-making; !errors.Is(err, ErrCutOff) {
		t.Fatalf("the maker that came back late: %v", err)
	}

	cut := keptOf(t, ctx, b, lost.ID)
	if cut.Status != entity.GeneratedDocumentStatusFailed || cut.Error != interrupted || cut.TaskKey != nil {
		t.Fatalf("the document cut off, after the late maker came back: status %q, error %q, task %v", cut.Status, cut.Error, cut.TaskKey)
	}
	kept := keptOf(t, ctx, b, again.ID)
	if kept.Status != entity.GeneratedDocumentStatusReady || kept.TaskKey == nil || kept.ParentID != lost.ID {
		t.Fatalf("the document made again, after the late maker came back: status %q, task %v, parent %q", kept.Status, kept.TaskKey, kept.ParentID)
	}
	if _, againFile, err := other.File(ctx, again.ID); err != nil || !bytes.Equal(againFile, file) {
		t.Fatalf("the document made again is not as it was kept: %d bytes, %v", len(againFile), err)
	}
	for _, key := range b.keys(t) {
		if strings.HasPrefix(key, lost.ID+"/") {
			t.Fatalf("something of the late making is still kept: %s", key)
		}
	}

	// The message has the one document it asked for, and the one cut off.
	third, err := other.Generate(ctx, ask, in)
	if err != nil || third.ID != again.ID {
		t.Fatalf("the message asked a third time: %+v, %v; want %s", third, err, again.ID)
	}
	mine, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 2 || len(mine) != 2 || mine[0].ID != again.ID || mine[0].Status != entity.GeneratedDocumentStatusReady || mine[0].Interrupted || mine[1].ID != lost.ID || !mine[1].Interrupted {
		t.Fatalf("the conversation's documents: %+v of %d, %v", mine, total, err)
	}
	versions, err := b.store.Versions(ctx, lost.ID)
	if err != nil || len(versions) != 2 || versions[0].ID != lost.ID || !versions[0].Interrupted || versions[1].ID != again.ID || versions[1].Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the versions of the document: %+v, %v", versions, err)
	}
}

// A maker that comes back late with a failure does not write it over the
// interruption either: why the document stands failed is what the register
// already said.
func TestAMakerThatComesBackLateWithAFailureDoesNotWriteOverTheInterruption(t *testing.T) {
	b, writer := openHeld(t, "改不了。", "还是改不了。", "第三次也不行。")
	b.store.beatEvery = time.Hour
	ctx := asOf(t, owner)
	lost, making := silentMaker(t, b, writer, inTurn("session-1", "message-1"))

	// The maker comes back with nothing.
	close(writer.release)
	if err := <-making; err == nil || errors.Is(err, ErrCutOff) {
		t.Fatalf("the maker that came back with nothing: %v", err)
	}
	row := keptOf(t, ctx, b, lost.ID)
	if row.Status != entity.GeneratedDocumentStatusFailed || row.Error != interrupted {
		t.Fatalf("the document after its late maker's failure: status %q, error %q", row.Status, row.Error)
	}
	if view, err := b.store.Get(ctx, lost.ID); err != nil || !view.Interrupted {
		t.Fatalf("the document as it is told of: %+v, %v", view, err)
	}
}

// A maker that was only slow keeps its document: its heartbeat came between
// the moment a reader saw its last one and the moment it would have been marked
// interrupted. The reader is answered the document as it stands, and the
// document is kept when the making finishes.
func TestAMakerWhoseHeartbeatComesBackBeforeItIsMarkedKeepsItsDocument(t *testing.T) {
	b, writer := openHeld(t, deckAnswer(t))
	b.store.beatEvery = time.Hour
	ctx := asOf(t, owner)
	row, fresh, err := b.store.Register(ctx, ask, inTurn("session-1", "message-1"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	making := make(chan error, 1)
	go func() { making <- b.store.Run(ctx, row.ID) }()
	<-writer.arrived

	// What a reader read two minutes after the maker's last heartbeat.
	seen := keptOf(t, ctx, b, row.ID)
	b.clock = b.clock.Add(2 * time.Minute)
	// The maker's heartbeat came before the reader marked it.
	if err := b.store.dao.Beat(ctx, dao.DB, row.ID, b.store.now()); err != nil {
		t.Fatalf("write the heartbeat: %v", err)
	}
	stood, err := b.store.settled(ctx, seen)
	if err != nil || stood.Status != entity.GeneratedDocumentStatusRunning || stood.Error != "" {
		t.Fatalf("the document after its maker's heartbeat came back: status %q, error %q, %v", stood.Status, stood.Error, err)
	}
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusRunning || view.Interrupted {
		t.Fatalf("the document as its reader is told of it: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}

	close(writer.release)
	if err := <-making; err != nil {
		t.Fatalf("the maker that was only slow: %v", err)
	}
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusReady || view.Interrupted {
		t.Fatalf("the document kept: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}
	if keys := b.keys(t); len(keys) != 4 {
		t.Fatalf("kept %v, want the file and three pages", keys)
	}
}

// A revision that comes back late with a question does not make the version it
// lost ask it: the version stays as it was left, interrupted, and the document
// revised is as it was.
func TestARevisionThatComesBackLateWithAQuestionDoesNotWriteOverTheVersionItLost(t *testing.T) {
	b, writer := openHeld(t, `{"question":{"a":"深色科技风","b":"保持浅色","why":"说不清是风格还是内容"}}`)
	b.store.beatEvery = time.Hour
	ctx := asOf(t, owner)
	first, err := anotherProcess(b, deckAnswer(t)).Generate(ctx, ask, Conversation{SessionID: "session-1"})
	if err != nil || first.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document revised: %+v, %v", first, err)
	}
	row, err := b.store.OpenRevision(ctx, first.ID)
	if err != nil || row.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("register the revision: %+v, %v", row, err)
	}
	done := make(chan error, 1)
	go func() { done <- b.store.RunRevision(ctx, row.ID, "不好看") }()
	<-writer.arrived
	b.clock = b.clock.Add(2 * time.Minute)
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusFailed || !view.Interrupted {
		t.Fatalf("the revision whose maker went silent: status %q, interrupted %v, %v", view.Status, view.Interrupted, err)
	}

	// The maker comes back with a question.
	close(writer.release)
	if err := <-done; !errors.Is(err, ErrCutOff) {
		t.Fatalf("the maker that came back late with a question: %v", err)
	}
	if kept := keptOf(t, ctx, b, row.ID); kept.Status != entity.GeneratedDocumentStatusFailed || kept.Error != interrupted || kept.Result != nil {
		t.Fatalf("the version the late maker would have made ask: status %q, error %q, result %v", kept.Status, kept.Error, kept.Result)
	}
	if view, err := b.store.Get(ctx, row.ID); err != nil || !view.Interrupted || view.Question != nil {
		t.Fatalf("the version as it is told of: %+v, %v", view, err)
	}
	if view, err := b.store.Get(ctx, first.ID); err != nil || view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document revised: %+v, %v", view, err)
	}
}
