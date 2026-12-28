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

import (
	"errors"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// A request a client names with a key, as a client that may have to send it
// again does, is one task with a user message: the document it asked for is
// answered however many times it is sent, and nothing is made twice.

// keyed is the conversation of a request a client named with a key.
func keyed(key string) Conversation {
	return Conversation{Request: key}
}

// A request a client names with a key asks for one document however many
// times it is sent: the document the first sending asked for is answered as
// it stands, and the model is not asked again. Another key asks for another
// document, and so does the same key for another format. A request that names
// no key, or one that is not a name a request can be told by, asks for a
// document each time, as before.
func TestARequestAClientNamesWithAKeyAsksForOneDocumentHoweverManyTimesItIsSent(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	first, fresh, err := b.store.Register(ctx, ask, keyed("request-0001"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, first, err)
	}
	if err := b.store.Run(ctx, first.ID); err != nil {
		t.Fatalf("make the document: %v", err)
	}
	again, fresh, err := b.store.Register(ctx, ask, keyed("request-0001"))
	if err != nil || fresh || again.ID != first.ID || again.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the request sent again: fresh %v, %+v, %v; want the document %s as it stands", fresh, again, err, first.ID)
	}
	for name, asked := range map[string]struct {
		key     string
		request docgen.Request
	}{
		"another key":    {key: "request-0002", request: ask},
		"another format": {key: "request-0001", request: docgen.Request{Text: "写一份总结", Format: docgen.FormatDOCX}},
	} {
		other, fresh, err := b.store.Register(ctx, asked.request, keyed(asked.key))
		if err != nil || !fresh || other.ID == first.ID {
			t.Fatalf("%s: fresh %v, %+v, %v", name, fresh, other, err)
		}
	}
	for name, conversation := range map[string]Conversation{
		"no key":                   {},
		"a key that is not a name": keyed("short"),
	} {
		one, firstFresh, err := b.store.Register(ctx, ask, conversation)
		if err != nil || !firstFresh {
			t.Fatalf("%s, the first document: fresh %v, %+v, %v", name, firstFresh, one, err)
		}
		two, secondFresh, err := b.store.Register(ctx, ask, conversation)
		if err != nil || !secondFresh || two.ID == one.ID {
			t.Fatalf("%s, the second document: fresh %v, %+v, %v", name, secondFresh, two, err)
		}
	}
	if b.models.writer.asks != 1 {
		t.Fatalf("the model was asked %d times, want once", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, ""); total != 7 {
		t.Fatalf("the user has %d documents, want seven", total)
	}
}

// A revision a request names with a key is one version however many times the
// request is sent, and is answered as it stands, made or being made. Another
// key asks for another version, and so does the same key in other words on the
// version it made; in the words it was made with, on that version, it is that
// version. A request that names no key is a version each time, as before.
// Nobody else is answered the version.
func TestARevisionARequestNamesWithAKeyIsOneVersionHoweverManyTimesItIsSent(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged, sheetChanged, sheetAnswer}}, nil)
	ctx := asOf(t, owner)
	first, err := b.store.Generate(ctx, spreadsheetOf(), Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, fresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", keyed("request-0001"))
	if err != nil || !fresh || second.ParentID != first.ID {
		t.Fatalf("register the revision: fresh %v, %+v, %v", fresh, second, err)
	}
	if err := b.store.RunRevision(ctx, second.ID, "加一列合计"); err != nil {
		t.Fatalf("make the revision: %v", err)
	}
	again, fresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", keyed("request-0001"))
	if err != nil || fresh || again.ID != second.ID || again.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the request sent again: fresh %v, %+v, %v; want the version %s as it stands", fresh, again, err, second.ID)
	}

	// Sent again while the version is still being made, it is that version.
	making, fresh, err := b.store.RegisterRevision(ctx, first.ID, "把表头换成英文", keyed("request-0002"))
	if err != nil || !fresh || making.ParentID != first.ID {
		t.Fatalf("register the second revision: fresh %v, %+v, %v", fresh, making, err)
	}
	once, fresh, err := b.store.RegisterRevision(ctx, first.ID, "把表头换成英文", keyed("request-0002"))
	if err != nil || fresh || once.ID != making.ID || once.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("the request sent again while being made: fresh %v, %+v, %v; want the version %s pending", fresh, once, err, making.ID)
	}
	if err := b.store.RunRevision(ctx, making.ID, "把表头换成英文"); err != nil {
		t.Fatalf("make the second revision: %v", err)
	}

	for name, asked := range map[string]struct{ document, feedback, key string }{
		"another key for the same change": {first.ID, "加一列合计", "request-0003"},
		"the same key for another change": {second.ID, "把表头换成英文", "request-0001"},
	} {
		other, fresh, err := b.store.RegisterRevision(ctx, asked.document, asked.feedback, keyed(asked.key))
		if err != nil || !fresh || other.ParentID != asked.document || other.ID == second.ID {
			t.Fatalf("%s: fresh %v, %+v, %v", name, fresh, other, err)
		}
	}
	// The key on the version it made, in the words it was made with, is that version.
	own, fresh, err := b.store.RegisterRevision(ctx, second.ID, "加一列合计", keyed("request-0001"))
	if err != nil || fresh || own.ID != second.ID {
		t.Fatalf("the key on the version it made: fresh %v, %+v, %v; want %s", fresh, own, err, second.ID)
	}

	// A request that names no key is a version each time, as before.
	one, firstFresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", Conversation{})
	if err != nil || !firstFresh {
		t.Fatalf("a revision no key names: fresh %v, %+v, %v", firstFresh, one, err)
	}
	two, secondFresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", Conversation{})
	if err != nil || !secondFresh || two.ID == one.ID {
		t.Fatalf("the revision no key names again: fresh %v, %+v, %v", secondFresh, two, err)
	}

	// Nobody else is answered the version, whoever's key it is named with.
	if _, _, err := b.store.RegisterRevision(asOf(t, mate), first.ID, "加一列合计", keyed("request-0001")); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate was answered the revision: %v, want forbidden", err)
	}
	if _, _, err := b.store.RegisterRevision(permission.WithIdentity(t.Context(), owner, "tenant-2"), first.ID, "加一列合计", keyed("request-0001")); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("another team was answered the revision: %v, want not found", err)
	}
	// A teammate's own document is revised as a version of the teammate's own.
	mates, err := b.store.Generate(asOf(t, mate), spreadsheetOf(), Conversation{})
	if err != nil {
		t.Fatalf("Generate as a teammate: %v", err)
	}
	ofMate, fresh, err := b.store.RegisterRevision(asOf(t, mate), mates.ID, "加一列合计", keyed("request-0001"))
	if err != nil || !fresh || ofMate.ParentID != mates.ID || ofMate.ID == second.ID {
		t.Fatalf("the teammate's revision under the same key: fresh %v, %+v, %v", fresh, ofMate, err)
	}

	if b.models.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want once for each document and revision that was made", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, ""); total != 7 {
		t.Fatalf("the user has %d documents, want seven", total)
	}
}

// A revision a request names with a key that failed is made again when the
// request is sent again with the key: a new version of the document revised,
// not of the attempt that failed, which keeps its place in the history with
// why it failed.
func TestARevisionARequestNamesWithAKeyThatFailedIsMadeAgainOfTheDocumentRevised(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer}}, nil)
	ctx := asOf(t, owner)
	first, err := b.store.Generate(ctx, spreadsheetOf(), Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	b.models.writer.answers = []string{"改不了。", "还是改不了。", "第三次也不行。"}
	failed, fresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", keyed("request-0001"))
	if err != nil || !fresh {
		t.Fatalf("register the revision: fresh %v, %+v, %v", fresh, failed, err)
	}
	if err := b.store.RunRevision(ctx, failed.ID, "加一列合计"); err == nil {
		t.Fatal("a revision nobody answered was made")
	}

	// Sent again with the same key, the request is the next version of the document revised.
	b.models.writer.answers = []string{sheetChanged}
	again, fresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", keyed("request-0001"))
	if err != nil || !fresh || again.ID == failed.ID || again.ParentID != first.ID {
		t.Fatalf("the request sent again after the failure: fresh %v, %+v, %v", fresh, again, err)
	}
	if err := b.store.RunRevision(ctx, again.ID, "加一列合计"); err != nil {
		t.Fatalf("make the revision again: %v", err)
	}
	made, err := b.store.Get(ctx, again.ID)
	if err != nil || made.Status != entity.GeneratedDocumentStatusReady || made.FamilyID != first.ID {
		t.Fatalf("the revision made again: %+v, %v", made, err)
	}
	// The attempt that failed keeps its place in the family, and why it failed.
	rows, total, err := b.store.List(ctx, "", 1, 10)
	if err != nil || total != 3 {
		t.Fatalf("%d documents of %d, %v; want the document, the attempt that failed and the revision", len(rows), total, err)
	}
	kept, err := b.store.Get(ctx, failed.ID)
	if err != nil || kept.Status != entity.GeneratedDocumentStatusFailed || kept.Error == "" || kept.ParentID != first.ID || kept.FamilyID != first.ID {
		t.Fatalf("the attempt that failed: %+v, %v", kept, err)
	}
}

// A remake a request names with a key is made once however many times the
// request is sent: the remake the first sending asked for is answered as it
// stands, made or being made. Another key asks for another remake, and a
// request that names no key a remake each time, as before. Nobody else is
// answered the remake.
func TestARemakeARequestNamesWithAKeyIsMadeOnceHoweverManyTimesItIsSent(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{"改不了。", "还是改不了。", "第三次也不行。", deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	if view, err := b.store.Generate(ctx, ask, Conversation{}); err == nil || view != nil {
		t.Fatalf("a document nobody answered: %+v, %v", view, err)
	}
	rows, _, err := b.store.List(ctx, "", 1, 10)
	if err != nil || len(rows) != 1 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("after the failure: %+v, %v", rows, err)
	}
	first := rows[0]

	again, fresh, err := b.store.RegisterAgain(ctx, first.ID, keyed("request-0001"))
	if err != nil || !fresh || again.ParentID != first.ID {
		t.Fatalf("register the remake: fresh %v, %+v, %v", fresh, again, err)
	}
	if err := b.store.Run(ctx, again.ID); err != nil {
		t.Fatalf("make the remake: %v", err)
	}
	once, fresh, err := b.store.RegisterAgain(ctx, first.ID, keyed("request-0001"))
	if err != nil || fresh || once.ID != again.ID || once.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the request sent again: fresh %v, %+v, %v; want the remake %s as it stands", fresh, once, err, again.ID)
	}

	// Sent again while the remake is still being made, it is that remake.
	making, fresh, err := b.store.RegisterAgain(ctx, first.ID, keyed("request-0002"))
	if err != nil || !fresh || making.ID == again.ID || making.ParentID != first.ID {
		t.Fatalf("register the second remake: fresh %v, %+v, %v", fresh, making, err)
	}
	once, fresh, err = b.store.RegisterAgain(ctx, first.ID, keyed("request-0002"))
	if err != nil || fresh || once.ID != making.ID || once.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("the request sent again while being made: fresh %v, %+v, %v; want the remake %s pending", fresh, once, err, making.ID)
	}

	// A request that names no key is a remake each time, as before.
	for count := 1; count <= 2; count++ {
		plain, fresh, err := b.store.RegisterAgain(ctx, first.ID, Conversation{})
		if err != nil || !fresh || plain.ID == again.ID || plain.ID == making.ID || plain.ParentID != first.ID {
			t.Fatalf("the remake %d no key names: fresh %v, %+v, %v", count, fresh, plain, err)
		}
	}

	// Nobody else is answered the remake, whoever's key it is named with.
	if _, _, err := b.store.RegisterAgain(asOf(t, mate), first.ID, keyed("request-0001")); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate was answered the remake: %v, want forbidden", err)
	}
	if _, _, err := b.store.RegisterAgain(permission.WithIdentity(t.Context(), owner, "tenant-2"), first.ID, keyed("request-0001")); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("another team was answered the remake: %v, want not found", err)
	}
	if b.models.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want three refusals and one remake", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, ""); total != 5 {
		t.Fatalf("the user has %d documents, want five", total)
	}
}

// A remake a request names with a key that failed is made again when the
// request is sent again with the key, as the next version of the document that
// was to be made again. The attempts that failed keep their places with why
// they failed.
func TestARemakeARequestNamesWithAKeyThatFailedIsMadeAgainWhenTheRequestIsSentAgain(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{
		"改不了。", "还是改不了。", "第三次也不行。", "改不了。", "还是改不了。", "第三次也不行。", deckAnswer(t),
	}}, nil)
	ctx := asOf(t, owner)
	if view, err := b.store.Generate(ctx, ask, Conversation{}); err == nil || view != nil {
		t.Fatalf("a document nobody answered: %+v, %v", view, err)
	}
	rows, _, err := b.store.List(ctx, "", 1, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("after the failure: %+v, %v", rows, err)
	}
	first := rows[0]
	failed, fresh, err := b.store.RegisterAgain(ctx, first.ID, keyed("request-0001"))
	if err != nil || !fresh {
		t.Fatalf("register the remake: fresh %v, %+v, %v", fresh, failed, err)
	}
	if err := b.store.Run(ctx, failed.ID); err == nil {
		t.Fatal("a remake nobody answered was made")
	}
	again, fresh, err := b.store.RegisterAgain(ctx, first.ID, keyed("request-0001"))
	if err != nil || !fresh || again.ID == failed.ID || again.ParentID != first.ID {
		t.Fatalf("the request sent again after the failure: fresh %v, %+v, %v", fresh, again, err)
	}
	if err := b.store.Run(ctx, again.ID); err != nil {
		t.Fatalf("make the remake again: %v", err)
	}
	made, err := b.store.Get(ctx, again.ID)
	if err != nil || made.Status != entity.GeneratedDocumentStatusReady || made.FamilyID != first.ID {
		t.Fatalf("the remake made again: %+v, %v", made, err)
	}
	// The attempts that failed keep their places in the family, and why they failed.
	for _, id := range []string{first.ID, failed.ID} {
		kept, err := b.store.Get(ctx, id)
		if err != nil || kept.Status != entity.GeneratedDocumentStatusFailed || kept.Error == "" || kept.FamilyID != first.ID {
			t.Fatalf("the attempt %s that failed: %+v, %v", id, kept, err)
		}
	}
	if total := listed(t, ctx, b, ""); total != 3 {
		t.Fatalf("the user has %d documents, want three", total)
	}
}

// The Word of a chat reply is the reply's own delivery of its message, told
// apart by what the reply said: asked for again, it is the Word already
// registered. A reply answered again is a Word of its own, and so is what
// else the message asked for, the same reply of another conversation, and the
// Word another user asks for.
func TestTheWordOfAReplyIsRegisteredOnceHoweverManyTimesTheReplyIsAskedForIt(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	word := docgen.Request{
		Text: "Format the reply as an editable Word document.", Material: "第一条结论。\n\n第二条结论。",
		Format: docgen.FormatDOCX, Kind: docgen.KindDocument, Path: docgen.PathTemplate,
	}
	reply := Conversation{SessionID: "chat-1", MessageID: "reply-1", Delivery: ReplyWordDelivery(word.Material)}
	first, fresh, err := b.store.Register(ctx, word, reply)
	if err != nil || !fresh {
		t.Fatalf("register the Word of the reply: fresh %v, %+v, %v", fresh, first, err)
	}
	again, fresh, err := b.store.Register(ctx, word, reply)
	if err != nil || fresh || again.ID != first.ID {
		t.Fatalf("the reply asked for its Word again: fresh %v, %+v, %v; want the Word %s as it stands", fresh, again, err, first.ID)
	}
	for name, asked := range map[string]struct {
		request      docgen.Request
		conversation Conversation
	}{
		"the reply answered again":               {word, Conversation{SessionID: "chat-1", MessageID: "reply-1", Delivery: ReplyWordDelivery("改过的结论。")}},
		"what else the message asked for":        {docgen.Request{Text: "写一份总结", Format: docgen.FormatDOCX}, Conversation{SessionID: "chat-1", MessageID: "reply-1"}},
		"the same reply of another conversation": {word, Conversation{SessionID: "chat-2", MessageID: "reply-1", Delivery: ReplyWordDelivery(word.Material)}},
	} {
		other, fresh, err := b.store.Register(ctx, asked.request, asked.conversation)
		if err != nil || !fresh || other.ID == first.ID {
			t.Fatalf("%s: fresh %v, %+v, %v", name, fresh, other, err)
		}
	}
	mates, fresh, err := b.store.Register(asOf(t, mate), word, reply)
	if err != nil || !fresh || mates.ID == first.ID {
		t.Fatalf("the Word a teammate asked for: fresh %v, %+v, %v", fresh, mates, err)
	}
	if b.models.writer.asks != 0 {
		t.Fatalf("the model was asked %d times, want none: nothing was run", b.models.writer.asks)
	}
	// The fourth chat-1 document belongs exclusively to the teammate.
	if total := listed(t, ctx, b, "chat-1"); total != 3 {
		t.Fatalf("the conversation has %d documents, want three of this user's own", total)
	}
	if total := listed(t, ctx, b, "chat-2"); total != 1 {
		t.Fatalf("the other conversation has %d documents, want one", total)
	}
	if total := listed(t, asOf(t, mate), b, "chat-1"); total != 1 {
		t.Fatalf("the teammate has %d documents, want one", total)
	}
}

// A version no message asked for is told of under the user message that asked
// for the document's first version: a revision and a remake a route was asked
// for with a key, and one asked for with no key. A page that comes back finds
// the document under that turn, newest version first. The version is no task
// of that message: the key still tells the request apart, and a revision a
// later message asked for is that message's, as before.
func TestAVersionNoMessageAskedForIsToldOfUnderTheMessageThatAskedForTheDocument(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer}}, nil)
	ctx := asOf(t, owner)
	first, err := b.store.Generate(ctx, spreadsheetOf(), inTurn("session-1", "message-1"))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// failedIn leaves in the conversation a document a message asked for, whose making failed.
	failedIn := func(messageID string) *View {
		t.Helper()
		b.models.writer.answers = []string{"改不了。", "还是改不了。", "第三次也不行。"}
		if view, err := b.store.Generate(ctx, spreadsheetOf(), inTurn("session-1", messageID)); err == nil || view != nil {
			t.Fatalf("a document nobody answered was made in %s: %+v, %v", messageID, view, err)
		}
		rows, _, err := b.store.List(ctx, "session-1", 1, 100)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, row := range rows {
			if row.Status == entity.GeneratedDocumentStatusFailed && row.MessageID == messageID {
				return row
			}
		}
		t.Fatalf("no document failed in %s: %v", messageID, rows)
		return nil
	}

	// A revision a route was asked for with a key.
	b.models.writer.answers = []string{sheetChanged}
	revised, fresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", keyed("request-0001"))
	if err != nil || !fresh || revised.ParentID != first.ID {
		t.Fatalf("register the revision a key names: fresh %v, %+v, %v", fresh, revised, err)
	}
	if err := b.store.RunRevision(ctx, revised.ID, "加一列合计"); err != nil {
		t.Fatalf("make the revision: %v", err)
	}
	if again, fresh, err := b.store.RegisterRevision(ctx, first.ID, "加一列合计", keyed("request-0001")); err != nil || fresh || again.ID != revised.ID {
		t.Fatalf("the key sent again: fresh %v, %+v, %v; want the version %s", fresh, again, err, revised.ID)
	}
	// A revision of it a route was asked for with no key.
	b.models.writer.answers = []string{sheetChanged}
	plain, fresh, err := b.store.RegisterRevision(ctx, revised.ID, "加一列合计", Conversation{})
	if err != nil || !fresh || plain.ParentID != revised.ID {
		t.Fatalf("register the revision no key names: fresh %v, %+v, %v", fresh, plain, err)
	}
	if err := b.store.RunRevision(ctx, plain.ID, "加一列合计"); err != nil {
		t.Fatalf("make the revision no key names: %v", err)
	}
	// Remakes of documents that failed, one a key names and one no key does.
	failed, failedToo := failedIn("message-2"), failedIn("message-3")
	b.models.writer.answers = []string{sheetAnswer}
	remade, fresh, err := b.store.RegisterAgain(ctx, failed.ID, keyed("request-0002"))
	if err != nil || !fresh || remade.ParentID != failed.ID {
		t.Fatalf("register the remake a key names: fresh %v, %+v, %v", fresh, remade, err)
	}
	if err := b.store.Run(ctx, remade.ID); err != nil {
		t.Fatalf("make the remake: %v", err)
	}
	if once, fresh, err := b.store.RegisterAgain(ctx, failed.ID, keyed("request-0002")); err != nil || fresh || once.ID != remade.ID {
		t.Fatalf("the key sent again: fresh %v, %+v, %v; want the remake %s", fresh, once, err, remade.ID)
	}
	b.models.writer.answers = []string{sheetAnswer}
	unkeyed, fresh, err := b.store.RegisterAgain(ctx, failedToo.ID, Conversation{})
	if err != nil || !fresh || unkeyed.ParentID != failedToo.ID {
		t.Fatalf("register the remake no key names: fresh %v, %+v, %v", fresh, unkeyed, err)
	}
	if err := b.store.Run(ctx, unkeyed.ID); err != nil {
		t.Fatalf("make the remake no key names: %v", err)
	}
	// A revision a later message asked for is that message's task.
	b.models.writer.answers = []string{sheetChanged}
	elsewhere, err := b.store.ReviseIn(ctx, first.ID, "把表头换成英文", inTurn("session-1", "message-9"))
	if err != nil {
		t.Fatalf("revise the document in another message: %v", err)
	}
	// A revision of that one a route asks for is told of under the turn of the
	// document's first version, and not under the turn of that message.
	b.models.writer.answers = []string{sheetChanged}
	after, fresh, err := b.store.RegisterRevision(ctx, elsewhere.ID, "加一列合计", Conversation{})
	if err != nil || !fresh || after.ParentID != elsewhere.ID {
		t.Fatalf("register the revision of it no key names: fresh %v, %+v, %v", fresh, after, err)
	}
	if err := b.store.RunRevision(ctx, after.ID, "加一列合计"); err != nil {
		t.Fatalf("make the revision of it: %v", err)
	}

	// Each is told of under the message that asked for the document, and is no
	// task of it: what the register keeps apart says so.
	for _, version := range []struct{ id, told, task, asked, key string }{
		{first.ID, "message-1", "message-1", "", ""},
		{revised.ID, "message-1", "", "message-1", "request-0001"},
		{plain.ID, "message-1", "", "message-1", ""},
		{remade.ID, "message-2", "", "message-2", "request-0002"},
		{unkeyed.ID, "message-3", "", "message-3", ""},
		{elsewhere.ID, "message-9", "message-9", "message-1", ""},
		{after.ID, "message-1", "", "message-1", ""},
	} {
		view, err := b.store.Get(ctx, version.id)
		if err != nil {
			t.Fatalf("the document %s was not read back: %v", version.id, err)
		}
		if view.MessageID != version.told {
			t.Fatalf("the document %s is told of under %q, want %q", version.id, view.MessageID, version.told)
		}
		if kept := optionsOf(keptOf(t, ctx, b, version.id)); kept.MessageID != version.task || kept.AskedIn != version.asked || kept.RequestKey != version.key {
			t.Fatalf("the document %s is kept as the task of %q, asked for in %q, under the key %q; want %q, %q, %q", version.id, kept.MessageID, kept.AskedIn, kept.RequestKey, version.task, version.asked, version.key)
		}
	}
	// Every version of the document is found under the turn, and nothing of the conversation is told of under no message.
	versions, err := b.store.Versions(ctx, first.ID)
	if err != nil || len(versions) != 5 {
		t.Fatalf("%d versions of the document, want the first, the one another message asked for and three a route asked for: %v", len(versions), err)
	}
	rows, total, err := b.store.List(ctx, "session-1", 1, 100)
	if err != nil || total != 9 || len(rows) != 9 {
		t.Fatalf("%d documents of %d in the conversation, want nine: %v", len(rows), total, err)
	}
	for _, view := range append(versions, rows...) {
		if view.MessageID == "" {
			t.Fatalf("a document of the conversation is told of under no message: %+v", view)
		}
	}

	// A document no message asked for is told of under none, as before.
	b.models.writer.answers = []string{sheetAnswer}
	loose, err := b.store.Generate(ctx, spreadsheetOf(), Conversation{})
	if err != nil {
		t.Fatalf("Generate a document no message asked for: %v", err)
	}
	b.models.writer.answers = []string{sheetChanged}
	ofLoose, fresh, err := b.store.RegisterRevision(ctx, loose.ID, "加一列合计", keyed("request-0003"))
	if err != nil || !fresh {
		t.Fatalf("register the revision of it: fresh %v, %+v, %v", fresh, ofLoose, err)
	}
	if err := b.store.RunRevision(ctx, ofLoose.ID, "加一列合计"); err != nil {
		t.Fatalf("make the revision of it: %v", err)
	}
	for _, id := range []string{loose.ID, ofLoose.ID} {
		row := keptOf(t, ctx, b, id)
		view, err := b.store.Get(ctx, id)
		if err != nil || view.MessageID != "" || strings.Contains(*row.Options, "asked_in") {
			t.Fatalf("the document %s no message asked for is told of under %q and kept %s: %v", id, view.MessageID, *row.Options, err)
		}
	}
}
