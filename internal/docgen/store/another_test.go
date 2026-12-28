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

// A document a user message asked for is asked for again on purpose with a
// key: the next version of it, on the same document, and the one made before
// is left as it was. The asking has one version however many times its key is
// sent; another key asks for another version; asked for without a key, the
// message still has the document it had.

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
)

// againOf is a document asked for again on purpose, with the key given, and
// made to the end.
func againOf(t *testing.T, b *bench, in Conversation, key string) *entity.GeneratedDocument {
	t.Helper()
	row, fresh, err := b.store.RegisterAnother(asOf(t, owner), ask, in, key)
	if err != nil || !fresh || row.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("ask for another with the key %s: fresh %v, %+v, %v", key, fresh, row, err)
	}
	if err := b.store.Run(asOf(t, owner), row.ID); err != nil {
		t.Fatalf("make the version asked for with the key %s: %v", key, err)
	}
	return row
}

// A document of a message is asked for again on purpose, with a key: it is the
// next version of the document, in its family, made from what the first was
// asked for, and the first is as it was. Sent again with the same key, the
// version is answered as it stands. Another key asks for another version, and
// the message asked for without a key still has the document it had. Nobody
// else is answered a version.
func TestAnotherDocumentOfAMessageIsItsNextVersionAndIsAskedForOnceAKey(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, ask, in)
	if err != nil || first.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document of the message: %+v, %v", first, err)
	}
	_, file, err := b.store.File(ctx, first.ID)
	if err != nil {
		t.Fatalf("the file of the document of the message: %v", err)
	}

	// Asked for again on purpose.
	second := againOf(t, b, in, "again-0001")
	if second.ID == first.ID || second.ParentID != first.ID {
		t.Fatalf("the version asked for again: %s of %q; want another row of %s", second.ID, second.ParentID, first.ID)
	}
	if kept := optionsOf(second); kept.RequestKey != "again-0001" || kept.MessageID != "message-1" {
		t.Fatalf("the version asked for again is kept as asked with the key %q in the message %q", kept.RequestKey, kept.MessageID)
	}
	// Sent again with the same key, it is that version.
	again, fresh, err := b.store.RegisterAnother(ctx, ask, in, "again-0001")
	if err != nil || fresh || again.ID != second.ID {
		t.Fatalf("sent again with the key: fresh %v, %+v, %v; want the version %s", fresh, again, err, second.ID)
	}
	// Another key asks for another version.
	third := againOf(t, b, in, "again-0002")
	if third.ID == first.ID || third.ID == second.ID || third.ParentID != first.ID {
		t.Fatalf("the version another key asked for: %s of %q", third.ID, third.ParentID)
	}
	// The message asked for without a key still has the document it had.
	same, err := b.store.Generate(ctx, ask, in)
	if err != nil || same.ID != first.ID {
		t.Fatalf("the message asked for without a key: %+v, %v; want %s", same, err, first.ID)
	}

	// All three are the one document, and the first is as it was.
	mine, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 3 || len(mine) != 3 {
		t.Fatalf("the conversation's documents: %+v of %d, %v", mine, total, err)
	}
	for _, view := range mine {
		if view.FamilyID != first.ID || view.Status != entity.GeneratedDocumentStatusReady || view.MessageID != "message-1" {
			t.Fatalf("a version of the document: %+v", view)
		}
	}
	versions, err := b.store.Versions(ctx, third.ID)
	if err != nil || len(versions) != 3 || versions[0].ID != first.ID || versions[1].ID != second.ID || versions[2].ID != third.ID {
		t.Fatalf("the versions of the document: %+v, %v", versions, err)
	}
	if _, after, err := b.store.File(ctx, first.ID); err != nil || !bytes.Equal(file, after) {
		t.Fatalf("the first version is not as it was: %d bytes, was %d, %v", len(after), len(file), err)
	}
	if view, err := b.store.Get(ctx, first.ID); err != nil || view.ParentID != "" || view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the first version: parent %q, status %q, %v", view.ParentID, view.Status, err)
	}

	// Nobody else is answered a version.
	if _, fresh, err := b.store.RegisterAnother(asOf(t, mate), ask, in, "again-0001"); !errors.Is(err, docgen.ErrNotFound) || fresh {
		t.Fatalf("a teammate was answered a version of another's message: fresh %v, %v", fresh, err)
	}
	if row := keptOf(t, ctx, b, first.ID); row.TaskKey == nil {
		t.Fatalf("the message's document gave its task up: %+v", row)
	}
}

// The version a key asks for is registered once however many callers arrive
// together with that key: they are all answered the one version, and only one
// of them has it to make.
func TestAnotherDocumentAKeyAsksForIsRegisteredOnceHoweverManyCallersArriveTogether(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, ask, in)
	if err != nil || first.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document of the message: %+v, %v", first, err)
	}

	const callers = 8
	start := make(chan struct{})
	ids := make(chan string, callers)
	fresh := make(chan bool, callers)
	failed := make(chan error, callers)
	var together sync.WaitGroup
	for range callers {
		together.Add(1)
		go func() {
			defer together.Done()
			<-start
			row, mine, err := b.store.RegisterAnother(ctx, ask, in, "again-0001")
			if err != nil {
				failed <- err
				return
			}
			ids <- row.ID
			fresh <- mine
		}()
	}
	close(start)
	together.Wait()
	close(ids)
	close(fresh)
	close(failed)
	for err := range failed {
		t.Fatalf("a caller was not answered: %v", err)
	}
	var id string
	mine := 0
	for got := range ids {
		if id != "" && got != id {
			t.Fatalf("the callers were answered two versions: %s and %s", id, got)
		}
		id = got
	}
	for was := range fresh {
		if was {
			mine++
		}
	}
	if id == "" || id == first.ID || mine != 1 {
		t.Fatalf("the version %s was %d callers' to make; want another row than %s, one caller's", id, mine, first.ID)
	}
	if row := keptOf(t, ctx, b, id); row.ParentID != first.ID || row.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("the version asked for again: parent %q, status %q", row.ParentID, row.Status)
	}
	if _, total, err := b.store.List(ctx, "session-1", 1, 10); err != nil || total != 2 {
		t.Fatalf("the conversation has %d documents, want the document and the one version", total)
	}
}

// Another document is asked for only where the message has one: a message that
// has none is refused, and nothing is registered for it.
func TestAnotherDocumentIsRefusedWhereTheMessageHasNone(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	if row, fresh, err := b.store.RegisterAnother(ctx, ask, in, "again-0001"); !errors.Is(err, docgen.ErrNotFound) || fresh || row != nil {
		t.Fatalf("another document of a message that has none: fresh %v, %+v, %v", fresh, row, err)
	}
	if _, total, err := b.store.List(ctx, "session-1", 1, 10); err != nil || total != 0 {
		t.Fatalf("the conversation has %d documents, want none", total)
	}
	// The first is asked for as any document is, and the next is a version of it.
	if _, err := b.store.Generate(ctx, ask, in); err != nil {
		t.Fatalf("the document of the message: %v", err)
	}
	if row := againOf(t, b, in, "again-0001"); row.ParentID == "" {
		t.Fatalf("the version asked for again has no document it is the version of: %+v", row)
	}
}

// The version an asking with a key has, that failed, is made again when the
// key is sent again: the version after the one that failed, in the document's
// family, and the one that failed is left as it failed.
func TestAnotherDocumentThatFailedIsMadeAgainWhenItsKeyIsSentAgain(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), "改不了。", "还是改不了。", "第三次也不行。", deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, ask, in)
	if err != nil || first.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document of the message: %+v, %v", first, err)
	}
	// The asking's version fails.
	failed, fresh, err := b.store.RegisterAnother(ctx, ask, in, "again-0001")
	if err != nil || !fresh {
		t.Fatalf("ask for another: fresh %v, %+v, %v", fresh, failed, err)
	}
	if err := b.store.Run(ctx, failed.ID); !errors.Is(err, docgen.ErrRedo) {
		t.Fatalf("the version that fails: %v", err)
	}
	if row := keptOf(t, ctx, b, failed.ID); row.Status != entity.GeneratedDocumentStatusFailed || row.ParentID != first.ID {
		t.Fatalf("the version that failed: status %q, parent %q", row.Status, row.ParentID)
	}

	// The key sent again makes it again, as the version after the one that failed.
	remade, fresh, err := b.store.RegisterAnother(ctx, ask, in, "again-0001")
	if err != nil || !fresh || remade.ID == failed.ID || remade.ParentID != failed.ID {
		t.Fatalf("the key sent again: fresh %v, %s of %q; want a new version of %s", fresh, remade.ID, remade.ParentID, failed.ID)
	}
	if err := b.store.Run(ctx, remade.ID); err != nil {
		t.Fatalf("make the version again: %v", err)
	}
	if row := keptOf(t, ctx, b, failed.ID); row.Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("the version that failed was changed: status %q", row.Status)
	}
	if view, err := b.store.Get(ctx, remade.ID); err != nil || view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the version made again: status %q, %v", view.Status, err)
	}
	versions, err := b.store.Versions(ctx, first.ID)
	if err != nil || len(versions) != 3 || versions[1].ID != failed.ID || versions[2].ID != remade.ID {
		t.Fatalf("the versions of the document: %+v, %v", versions, err)
	}
	// The message asked for without a key still has the document it had, and
	// nothing more is made for it.
	if same, err := b.store.Generate(ctx, ask, in); err != nil || same.ID != first.ID {
		t.Fatalf("the message asked for without a key: %+v, %v; want %s", same, err, first.ID)
	}
}
