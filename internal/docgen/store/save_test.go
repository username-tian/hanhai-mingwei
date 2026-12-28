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

// A finished document is saved once, whatever may ask at once: the saving the
// register answers first is the one that puts the copy where it is kept, and
// the others are answered before they put anything anywhere.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
)

// madeDocument is a document of a conversation, kept and ready to be saved.
func madeDocument(t *testing.T, b *bench, sessionID string) *View {
	t.Helper()
	view, err := b.store.Generate(asOf(t, owner), ask, Conversation{SessionID: sessionID})
	if err != nil || view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document of %s: %+v, %v", sessionID, view, err)
	}
	return view
}

// saves counts what is recorded of a document's savings.
func saves(b *bench, id string) int {
	return strings.Count(strings.Join(b.events.operations(), ";")+";", "document.save "+id+";")
}

// Of the savings of a document that arrive together one goes on: the only one
// that puts a copy anywhere, and the only one on the record. The others are
// answered with the document as it stands, and it says it was saved once, to
// where that one put its copy. Asked again afterwards, it is answered the
// same, and nothing is put anywhere.
func TestADocumentIsSavedOnceHoweverManySavingsArriveTogether(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	made := madeDocument(t, b, "session-1")

	const savings = 8
	start := make(chan struct{})
	put := make(chan string, savings)
	answered := make(chan error, savings)
	var together sync.WaitGroup
	for n := range savings {
		to := "file:" + strconv.Itoa(n)
		together.Add(1)
		go func() {
			defer together.Done()
			<-start
			view, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) {
				put <- to
				return to, nil
			})
			if err == nil && (!view.Saved || view.SavedTo != to) {
				err = fmt.Errorf("answered saved to %q, want %q", view.SavedTo, to)
			}
			answered <- err
		}()
	}
	close(start)
	together.Wait()
	close(put)
	close(answered)

	// Only one of them put a copy anywhere, and it is the one answered.
	var where string
	for to := range put {
		if where != "" {
			t.Fatalf("a second saving put a copy: %s and %s", where, to)
		}
		where = to
	}
	if where == "" {
		t.Fatal("no saving put a copy")
	}
	wentOn := 0
	for err := range answered {
		switch {
		case err == nil:
			wentOn++
		case errors.Is(err, ErrBusy), errors.Is(err, docgen.ErrAlreadySaved):
		default:
			t.Fatalf("a saving that did not go on was answered: %v", err)
		}
	}
	if wentOn != 1 {
		t.Fatalf("%d savings went on, want one", wentOn)
	}
	if kept := keptOf(t, ctx, b, made.ID); kept.SavedAt == nil || kept.SavedTo != where {
		t.Fatalf("the document is saved at %v to %q; want %q", kept.SavedAt, kept.SavedTo, where)
	}
	if saves(b, made.ID) != 1 {
		t.Fatalf("%d savings are on the record, want one", saves(b, made.ID))
	}

	// Asked again, it is saved already, and nothing is put anywhere.
	view, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) {
		t.Error("a saving after the document was saved put a copy")
		return "file:again", nil
	})
	if !errors.Is(err, docgen.ErrAlreadySaved) || view != nil {
		t.Fatalf("saved again: %+v, %v", view, err)
	}
	if saves(b, made.ID) != 1 {
		t.Fatalf("%d savings are on the record after it was asked again, want one", saves(b, made.ID))
	}
}

// A saving that does not happen leaves the document one that was never saved:
// the call is answered with what went wrong, the document is not saved and
// nothing is on the record, and the saving after it is the one that saves it.
// Such a document is expired when its retention is over, as any unsaved one.
func TestASavingThatDoesNotHappenLeavesTheDocumentUnsaved(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	made := madeDocument(t, b, "session-1")

	refused := errors.New("a dataset the caller may not edit")
	if view, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) { return "", refused }); !errors.Is(err, refused) || view != nil {
		t.Fatalf("the saving that did not happen: %+v, %v", view, err)
	}
	if view, err := b.store.Get(ctx, made.ID); err != nil || view.Saved || view.SavedAt != nil || view.SavedTo != "" {
		t.Fatalf("the document after a saving that did not happen: saved %v at %v to %q, %v", view.Saved, view.SavedAt, view.SavedTo, err)
	}
	if saves(b, made.ID) != 0 {
		t.Fatalf("%d savings are on the record, want none", saves(b, made.ID))
	}
	if view, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) { return "file:after", nil }); err != nil || !view.Saved || view.SavedTo != "file:after" {
		t.Fatalf("the saving after it: saved %v to %q, %v", view.Saved, view.SavedTo, err)
	}

	// A document whose saving did not happen goes when its retention is over.
	other := madeDocument(t, b, "session-2")
	if _, err := b.store.Save(ctx, other.ID, func(context.Context) (string, error) { return "", refused }); !errors.Is(err, refused) {
		t.Fatalf("the saving that did not happen: %v", err)
	}
	b.clock = b.clock.Add(retention + time.Minute)
	if expired, err := b.store.Expire(ctx); err != nil || expired != 1 {
		t.Fatalf("the cleanup pass: %d expired, %v; want the one whose saving did not happen", expired, err)
	}
	if view, err := b.store.Get(ctx, other.ID); err != nil || !view.Expired {
		t.Fatalf("the document whose retention is over: expired %v, %v", view.Expired, err)
	}
	if view, err := b.store.Get(ctx, made.ID); err != nil || view.Status != entity.GeneratedDocumentStatusReady || !view.Saved {
		t.Fatalf("the saved document: status %q, saved %v, %v", view.Status, view.Saved, err)
	}
}

// While a saving goes on the document is told of as not saved yet, is not
// expired though its retention is over, and is another's to save: asked again,
// it is answered as already started and nothing is put anywhere. Once the
// saving finished, the document is told of as saved, to where the file was
// put, and is kept for good.
func TestASavingThatGoesOnIsAnotherSAndIsToldOfAsNotSavedYet(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	made := madeDocument(t, b, "session-1")
	// Its retention ends while its saving goes on.
	if err := b.store.dao.Update(ctx, dao.DB, made.ID, map[string]any{"expires_at": b.clock.Add(time.Minute)}); err != nil {
		t.Fatalf("bring its retention to its end: %v", err)
	}

	view, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) {
		if told, err := b.store.Get(ctx, made.ID); err != nil || told.Saved || told.SavedAt != nil || told.SavedTo != "" {
			t.Errorf("while its saving goes on the document is told of as saved %v at %v to %q, %v", told.Saved, told.SavedAt, told.SavedTo, err)
		}
		// A saving takes less than a while: the clock is moved by that much at most.
		b.clock = b.clock.Add(2 * time.Minute)
		if expired, err := b.store.Expire(ctx); err != nil || expired != 0 {
			t.Errorf("a document whose saving goes on: %d expired, %v", expired, err)
		}
		if told, err := b.store.Get(ctx, made.ID); err != nil || told.Status != entity.GeneratedDocumentStatusReady {
			t.Errorf("the document while its saving goes on: status %q, %v", told.Status, err)
		}
		if _, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) {
			t.Error("another saving put a copy while one went on")
			return "file:other", nil
		}); !errors.Is(err, ErrBusy) {
			t.Errorf("another saving while one goes on: %v", err)
		}
		return "dataset:kb-1", nil
	})
	if err != nil || !view.Saved || view.SavedAt == nil || view.SavedTo != "dataset:kb-1" {
		t.Fatalf("the saved document: saved %v at %v to %q, %v", view.Saved, view.SavedAt, view.SavedTo, err)
	}
	if saves(b, made.ID) != 1 {
		t.Fatalf("%d savings are on the record, want one", saves(b, made.ID))
	}
	// Saved, it is kept for good.
	b.clock = b.clock.Add(time.Hour)
	if expired, err := b.store.Expire(ctx); err != nil || expired != 0 {
		t.Fatalf("the cleanup pass: %d expired, %v; want none", expired, err)
	}
	if kept, data, err := b.store.File(ctx, made.ID); err != nil || kept == nil || kept.Status != entity.GeneratedDocumentStatusReady || len(data) == 0 {
		t.Fatalf("expected a readable saved document after an hour, got %d bytes, %v", len(data), err)
	}
}

// A saving that began and was not finished in time is given back, for the
// process that began it may have stopped. Until then the document is told of
// as not saved and is another's to save. Given back, it is saved by the saving
// after it. One nobody reads is given back by the cleanup pass, and goes when
// its retention is over, as any document that was never saved.
func TestASavingThatBeganAndWasNotFinishedIsGivenBackAfterAWhile(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	made := madeDocument(t, b, "session-1")
	nothing := func(context.Context) (string, error) {
		t.Error("a saving put a copy where it should not have")
		return "file:nothing", nil
	}

	// A saving its process stopped in the middle of, as the register keeps it.
	if claimed, err := b.store.dao.ClaimSave(ctx, dao.DB, made.ID, dao.SavingTo+"stopped", b.clock); err != nil || !claimed {
		t.Fatalf("the saving that began: %v, %v", claimed, err)
	}
	if view, err := b.store.Get(ctx, made.ID); err != nil || view.Saved || view.SavedAt != nil || view.SavedTo != "" {
		t.Fatalf("while a saving goes on the document is told of as saved %v at %v to %q, %v", view.Saved, view.SavedAt, view.SavedTo, err)
	}
	// Within a while it is that saving's still.
	b.clock = b.clock.Add(saveStale - 10*time.Second)
	if _, err := b.store.Save(ctx, made.ID, nothing); !errors.Is(err, ErrBusy) {
		t.Fatalf("asked to save within a while: %v", err)
	}
	// After a while nothing finished it: whoever reads gives it back.
	b.clock = b.clock.Add(20 * time.Second)
	if view, err := b.store.Get(ctx, made.ID); err != nil || view.Saved {
		t.Fatalf("a while after its saving began: saved %v, %v", view.Saved, err)
	}
	if row := keptOf(t, ctx, b, made.ID); row.SavedAt != nil || row.SavedTo != "" {
		t.Fatalf("the saving that did not finish was not given back: saved at %v to %q", row.SavedAt, row.SavedTo)
	}
	if view, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) { return "file:after", nil }); err != nil || view.SavedTo != "file:after" {
		t.Fatalf("the saving after it: saved %v to %q, %v", view.Saved, view.SavedTo, err)
	}
	if saves(b, made.ID) != 1 {
		t.Fatalf("%d savings are on the record, want one", saves(b, made.ID))
	}

	// One nobody reads is given back by the cleanup pass, and is expired with
	// the others whose retention is over.
	other := madeDocument(t, b, "session-2")
	if err := b.store.dao.Update(ctx, dao.DB, other.ID, map[string]any{"expires_at": b.clock.Add(time.Minute)}); err != nil {
		t.Fatalf("bring its retention to its end: %v", err)
	}
	if claimed, err := b.store.dao.ClaimSave(ctx, dao.DB, other.ID, dao.SavingTo+"stopped", b.clock); err != nil || !claimed {
		t.Fatalf("the saving that began: %v, %v", claimed, err)
	}
	b.clock = b.clock.Add(saveStale + 2*time.Minute)
	if expired, err := b.store.Expire(ctx); err != nil || expired != 1 {
		t.Fatalf("the cleanup pass: %d expired, %v; want the one whose saving never finished", expired, err)
	}
	if view, err := b.store.Get(ctx, other.ID); err != nil || !view.Expired || view.Saved {
		t.Fatalf("the document whose saving never finished: expired %v, saved %v, %v", view.Expired, view.Saved, err)
	}
	if view, err := b.store.Get(ctx, made.ID); err != nil || !view.Saved || view.Expired {
		t.Fatalf("the saved document: saved %v, expired %v, %v", view.Saved, view.Expired, err)
	}
}

// A saving has a while to put the file where it is kept, far short of the
// while after which a claim is given back as stopped. One that does not finish
// in it is stopped there: the call is answered as not saved, the document is
// left one that was never saved, nothing is on the record, and the saving
// after it is the one that saves it. So a saving whose claim is given back has
// long stopped writing, and never writes where the saving that took its place
// writes. A caller that goes away is answered with that, as before.
func TestASavingThatDoesNotFinishInTimeIsStoppedAndTheDocumentIsNotSaved(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	made := madeDocument(t, b, "session-1")
	if saveWrite >= saveStale {
		t.Fatalf("a saving has %v to put its file and its claim is given back after %v: it would still be writing", saveWrite, saveStale)
	}
	b.store.saveWrite = 20 * time.Millisecond
	// A saving that goes on until it is stopped, as one whose storing hangs does.
	stopped := make(chan struct{})
	view, err := b.store.Save(ctx, made.ID, func(write context.Context) (string, error) {
		defer close(stopped)
		<-write.Done()
		return "", write.Err()
	})
	if !errors.Is(err, ErrSaveStalled) || view != nil {
		t.Fatalf("the saving that did not finish in time: %+v, %v", view, err)
	}
	<-stopped
	if row := keptOf(t, ctx, b, made.ID); row.SavedAt != nil || row.SavedTo != "" {
		t.Fatalf("the saving that did not finish in time holds the document still: saved at %v to %q", row.SavedAt, row.SavedTo)
	}
	if told, err := b.store.Get(ctx, made.ID); err != nil || told.Saved || told.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document after a saving that did not finish in time: %+v, %v", told, err)
	}
	if saves(b, made.ID) != 0 {
		t.Fatalf("%d savings are on the record, want none", saves(b, made.ID))
	}
	// The saving after it is the one that saves it.
	if told, err := b.store.Save(ctx, made.ID, func(context.Context) (string, error) { return "file:after", nil }); err != nil || !told.Saved || told.SavedTo != "file:after" {
		t.Fatalf("the saving after it: %+v, %v", told, err)
	}

	// A saving whose caller goes away is answered with that, as before.
	other := madeDocument(t, b, "session-2")
	b.store.saveWrite = time.Hour
	caller, cancel := context.WithCancel(ctx)
	defer cancel()
	if told, err := b.store.Save(caller, other.ID, func(write context.Context) (string, error) {
		cancel()
		<-write.Done()
		return "", write.Err()
	}); !errors.Is(err, context.Canceled) || told != nil {
		t.Fatalf("the saving whose caller went away: %+v, %v", told, err)
	}
	if row := keptOf(t, ctx, b, other.ID); row.SavedAt != nil || row.SavedTo != "" {
		t.Fatalf("the saving whose caller went away holds the document still: saved at %v to %q", row.SavedAt, row.SavedTo)
	}
}

// Who did not make the document does not save it, whatever asks at the time.
func TestADocumentIsSavedByItsMakerAlone(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	made := madeDocument(t, b, "session-1")
	if view, err := b.store.Save(asOf(t, mate), made.ID, func(context.Context) (string, error) {
		t.Error("a teammate's saving put a copy")
		return "file:mate", nil
	}); !errors.Is(err, docgen.ErrForbidden) || view != nil {
		t.Fatalf("a teammate saved the document: %+v, %v", view, err)
	}
	if row := keptOf(t, asOf(t, owner), b, made.ID); row.SavedAt != nil || row.SavedTo != "" {
		t.Fatalf("a teammate's asking left the document saved at %v to %q", row.SavedAt, row.SavedTo)
	}
}
