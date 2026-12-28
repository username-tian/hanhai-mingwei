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
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
)

// A user message asks for a document of a format once. What is asked for in
// another format, in another message, in another conversation or by another
// user is another document, and so is each of several designs the message
// asked for at once.

// inTurn is the conversation of a user message.
func inTurn(sessionID, messageID string) Conversation {
	return Conversation{SessionID: sessionID, MessageID: messageID}
}

// listed is how many documents the user has in the conversation.
func listed(t *testing.T, ctx context.Context, b *bench, sessionID string) int64 {
	t.Helper()
	_, total, err := b.store.List(ctx, sessionID, 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return total
}

// The model calls for the same document three times in one message, the third
// time in other words and on another layout path: it is made once, and each
// call is answered with it.
func TestAUserMessageAsksForOneDocumentHoweverManyTimesTheModelCallsForIt(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, ask, in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	again, err := b.store.Generate(ctx, docgen.Request{
		Text: "再做一份同样的汇报 PPT", Material: "要点", Format: "pptx", Path: docgen.PathFree, Style: "科技",
	}, in)
	if err != nil {
		t.Fatalf("Generate again: %v", err)
	}
	third, err := b.store.Generate(ctx, ask, in)
	if err != nil {
		t.Fatalf("Generate a third time: %v", err)
	}
	for name, view := range map[string]*View{"second": again, "third": third} {
		if view.ID != first.ID || view.Status != entity.GeneratedDocumentStatusReady || view.DownloadURL != DownloadURL(first.ID) {
			t.Fatalf("the %s call was answered with %+v, want the document %s", name, view, first.ID)
		}
	}
	if b.models.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 1 {
		t.Fatalf("%d documents in the conversation, want one", total)
	}
	if keys := b.keys(t); len(keys) != 4 {
		t.Fatalf("kept %v, want the file and three pages", keys)
	}
}

// Another format in the same message, the same words in another message, the
// same message id in another conversation, and the same message of another
// user or another team are each a document of their own. Nobody is answered
// another user's document.
func TestWhatIsAskedForInAnotherFormatMessageConversationOrByAnotherUserIsAnotherDocument(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{
		deckAnswer(t), `{"title":"总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"}]}`,
		deckAnswer(t), deckAnswer(t), deckAnswer(t), deckAnswer(t),
	}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	deck, err := b.store.Generate(ctx, ask, in)
	if err != nil {
		t.Fatalf("Generate a deck: %v", err)
	}
	word, err := b.store.Generate(ctx, docgen.Request{Text: "写一份总结", Format: docgen.FormatDOCX}, in)
	if err != nil || word.Format != "docx" {
		t.Fatalf("Generate a Word document in the same message: %+v, %v", word, err)
	}
	next, err := b.store.Generate(ctx, ask, inTurn("session-1", "message-2"))
	if err != nil {
		t.Fatalf("Generate in the next message: %v", err)
	}
	elsewhere, err := b.store.Generate(ctx, ask, inTurn("session-2", "message-1"))
	if err != nil {
		t.Fatalf("Generate in another conversation: %v", err)
	}
	mates, err := b.store.Generate(asOf(t, mate), ask, in)
	if err != nil {
		t.Fatalf("Generate as a teammate: %v", err)
	}
	abroad, err := b.store.Generate(permission.WithIdentity(t.Context(), owner, "tenant-2"), ask, in)
	if err != nil {
		t.Fatalf("Generate in another team: %v", err)
	}
	seen := map[string]bool{}
	for name, view := range map[string]*View{"deck": deck, "word": word, "next message": next, "another conversation": elsewhere, "teammate's": mates, "another team's": abroad} {
		if view.ID == "" || seen[view.ID] || view.ParentID != "" || view.Status != entity.GeneratedDocumentStatusReady {
			t.Fatalf("%s: %+v is not a first version of its own", name, view)
		}
		seen[view.ID] = true
	}
	if b.models.writer.asks != 6 {
		t.Fatalf("the model was asked %d times", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, ""); total != 4 {
		t.Fatalf("the owner has %d documents, want four", total)
	}
	if total := listed(t, asOf(t, mate), b, ""); total != 1 {
		t.Fatalf("the teammate has %d documents, want one", total)
	}
	if total := listed(t, permission.WithIdentity(t.Context(), owner, "tenant-2"), b, ""); total != 1 {
		t.Fatalf("the owner has %d documents in the other team, want one", total)
	}
	// The teammate's document is not found from the owner's message.
	if _, err := b.store.Get(ctx, mates.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("the owner opened the teammate's document: %v, want forbidden", err)
	}
}

// A message that asks for several designs of one format has several
// documents, one for each design it names. A design named again is the
// document it already has, whatever the case and the spacing of its name.
func TestSeveralDesignsAMessageAsksForAtOnceAreSeveralDocuments(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	base := inTurn("session-1", "message-1")
	named := func(variant string) Conversation {
		in := base
		in.Variant = variant
		return in
	}
	second, err := b.store.Generate(ctx, ask, named("方案二"))
	if err != nil {
		t.Fatalf("Generate the second design: %v", err)
	}
	first, err := b.store.Generate(ctx, ask, base)
	if err != nil {
		t.Fatalf("Generate the first design: %v", err)
	}
	third, err := b.store.Generate(ctx, ask, named("方案三"))
	if err != nil {
		t.Fatalf("Generate the third design: %v", err)
	}
	again, err := b.store.Generate(ctx, ask, named(" 方案二 "))
	if err != nil {
		t.Fatalf("Generate the second design again: %v", err)
	}
	if second.ID == first.ID || third.ID == first.ID || third.ID == second.ID || again.ID != second.ID {
		t.Fatalf("first %s, second %s, third %s, second again %s", first.ID, second.ID, third.ID, again.ID)
	}
	for _, view := range []*View{first, second, third} {
		if view.ParentID != "" || view.FamilyID != view.ID {
			t.Fatalf("a design is not a family of its own: %+v", view)
		}
	}
	if b.models.writer.asks != 3 {
		t.Fatalf("the model was asked %d times", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 3 {
		t.Fatalf("%d documents in the conversation, want three", total)
	}
}

// A writer that holds its answer back until released, so that a document is
// still being made while the test looks at what another call is answered.
type heldChat struct {
	fakeChat
	calls   atomic.Int32
	arrived chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *heldChat) ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	if clientsvctest.PlanAsked(messages) {
		// A plan is answered at once: only what the test wrote an answer for is held.
		return c.fakeChat.ChatWithMessages(ctx, messages, config, usage)
	}
	if c.calls.Add(1) == 1 {
		c.once.Do(func() { close(c.arrived) })
	}
	<-c.release
	return c.fakeChat.ChatWithMessages(ctx, messages, config, usage)
}

// heldSource is a model source whose writer is held back until released.
type heldSource struct {
	writer *heldChat
}

func (s *heldSource) Writer(context.Context, string) (docgen.ChatModel, error) { return s.writer, nil }
func (s *heldSource) Critic(context.Context) (docgen.ChatModel, error)         { return nil, nil }

// openHeld is a bench whose writer answers as written, once it is released.
func openHeld(t *testing.T, answers ...string) (*bench, *heldChat) {
	t.Helper()
	writer := &heldChat{fakeChat: fakeChat{answers: answers}, arrived: make(chan struct{}), release: make(chan struct{})}
	service := clientsvctest.Start(t)
	b := opened(t, clientsvc.Default(), &heldSource{writer: writer})
	b.service = service
	return b, writer
}

// answered is a call's answer as a goroutine hands it back.
type answered struct {
	view *View
	err  error
}

// longerThanAPoll is longer than a call that waits for a document waits
// between two looks at it.
const longerThanAPoll = 2 * taskPoll

// A call that arrives while the document of its message is still being made
// waits for it and is answered with it: nothing is made a second time.
func TestACallThatArrivesWhileTheDocumentIsBeingMadeWaitsForIt(t *testing.T) {
	b, writer := openHeld(t, deckAnswer(t))
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, second := make(chan answered, 1), make(chan answered, 1)
	go func() {
		view, err := b.store.Generate(ctx, ask, in)
		first <- answered{view, err}
	}()
	<-writer.arrived
	go func() {
		view, err := b.store.Generate(ctx, ask, in)
		second <- answered{view, err}
	}()
	// The second call does not come back, and does not start a generation.
	select {
	case got := <-second:
		t.Fatalf("the second call came back while the document was being made: %+v, %v", got.view, got.err)
	case <-time.After(longerThanAPoll):
	}
	if calls := writer.calls.Load(); calls != 1 {
		t.Fatalf("the writer was called %d times, want once", calls)
	}
	if total := listed(t, ctx, b, "session-1"); total != 1 {
		t.Fatalf("%d documents in the conversation while one is being made, want one", total)
	}
	close(writer.release)
	made, waited := <-first, <-second
	if made.err != nil || waited.err != nil || waited.view.ID != made.view.ID || made.view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("made: %+v, %v; waited: %+v, %v", made.view, made.err, waited.view, waited.err)
	}
	if calls := writer.calls.Load(); calls != 1 {
		t.Fatalf("the writer was called %d times, want once", calls)
	}
	if total := listed(t, ctx, b, "session-1"); total != 1 {
		t.Fatalf("%d documents in the conversation, want one", total)
	}
	if keys := b.keys(t); len(keys) != 4 {
		t.Fatalf("kept %v, want the file and three pages", keys)
	}
}

// A call that arrives while the document of its message is failing is
// answered with the failure: it does not make a second attempt on its own.
func TestACallThatArrivesWhileADocumentFailsAnswersTheFailure(t *testing.T) {
	b, writer := openHeld(t, "改不了。", "还是改不了。", "第三次也不行。")
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, second := make(chan answered, 1), make(chan answered, 1)
	go func() {
		view, err := b.store.Generate(ctx, ask, in)
		first <- answered{view, err}
	}()
	<-writer.arrived
	go func() {
		view, err := b.store.Generate(ctx, ask, in)
		second <- answered{view, err}
	}()
	time.Sleep(longerThanAPoll)
	close(writer.release)
	made, waited := <-first, <-second
	if !errors.Is(made.err, docgen.ErrRedo) || made.view != nil {
		t.Fatalf("the first call: %+v, %v", made.view, made.err)
	}
	if !errors.Is(waited.err, ErrFailed) || waited.view != nil {
		t.Fatalf("the call that waited: %+v, %v", waited.view, waited.err)
	}
	if calls := writer.calls.Load(); calls != 3 {
		t.Fatalf("the writer was called %d times, want the three of one attempt", calls)
	}
	if total := listed(t, ctx, b, "session-1"); total != 1 {
		t.Fatalf("%d documents in the conversation, want the one that failed", total)
	}
	if keys := b.keys(t); len(keys) != 0 {
		t.Fatalf("a failed generation kept something: %v", keys)
	}
}

// A call that waits for a document stops when its caller goes away. The
// document being made is not touched.
func TestACallThatWaitsForADocumentStopsWhenItsCallerGoesAway(t *testing.T) {
	b, writer := openHeld(t, deckAnswer(t))
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, second := make(chan answered, 1), make(chan answered, 1)
	go func() {
		view, err := b.store.Generate(ctx, ask, in)
		first <- answered{view, err}
	}()
	<-writer.arrived
	going, cancel := context.WithCancel(ctx)
	go func() {
		view, err := b.store.Generate(going, ask, in)
		second <- answered{view, err}
	}()
	time.Sleep(longerThanAPoll)
	cancel()
	waited := <-second
	if !errors.Is(waited.err, context.Canceled) || waited.view != nil {
		t.Fatalf("the call whose caller went away: %+v, %v", waited.view, waited.err)
	}
	close(writer.release)
	made := <-first
	if made.err != nil || made.view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document being made: %+v, %v", made.view, made.err)
	}
	if calls := writer.calls.Load(); calls != 1 {
		t.Fatalf("the writer was called %d times, want once", calls)
	}
}

// Of two consumers handed the same pending document, one makes it and the
// other is told it was already started.
func TestOfTwoConsumersOfAPendingDocumentOnlyOneMakesIt(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	row, err := b.store.Open(ctx, ask, Conversation{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// The second consumer read the row while it was still pending, as a
	// consumer that was handed the row earlier would.
	pending, err := b.store.dao.GetByID(ctx, dao.DB, row.ID)
	if err != nil || pending.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("the pending row: %+v, %v", pending, err)
	}
	results := make([]error, 2)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = b.store.Run(ctx, row.ID)
		}(i)
	}
	wg.Wait()
	went := 0
	for i, err := range results {
		if err == nil {
			went++
		} else if !errors.Is(err, ErrBusy) {
			t.Fatalf("consumer %d: %v", i, err)
		}
	}
	if went != 1 {
		t.Fatalf("%d consumers made the document, want one", went)
	}
	if b.models.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.models.writer.asks)
	}
}

// The document of a message that failed is made again when the model calls
// for it in the same message: the next call takes the task over, and its
// document is the next version of the one that failed. A call after that is
// answered with it.
func TestADocumentThatFailedIsMadeAgainForTheSameMessageAsItsNextVersion(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{"改不了。", "还是改不了。", "第三次也不行。", deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	if view, err := b.store.Generate(ctx, ask, in); !errors.Is(err, docgen.ErrRedo) || view != nil {
		t.Fatalf("Generate: %+v, %v", view, err)
	}
	rows, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 1 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("after the failure: %d documents %+v, %v", total, rows, err)
	}
	failed := rows[0]
	// The model tries again in the same message.
	done, err := b.store.Generate(ctx, ask, in)
	if err != nil {
		t.Fatalf("Generate again in the same message: %v", err)
	}
	if done.ID == failed.ID || done.ParentID != failed.ID || done.FamilyID != failed.ID || done.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document made again: %+v", done)
	}
	again, err := b.store.Generate(ctx, ask, in)
	if err != nil || again.ID != done.ID {
		t.Fatalf("Generate a third time: %+v, %v, want %s", again, err, done.ID)
	}
	if b.models.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want the three of the failed attempt and one", b.models.writer.asks)
	}
	// The conversation has the failed version and the one made after it, of one family; only the latter has a file.
	rows, total, err = b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 2 || rows[0].ID != done.ID || rows[1].ID != failed.ID || rows[1].FamilyID != failed.ID {
		t.Fatalf("the conversation's documents: %+v of %d, %v", rows, total, err)
	}
	if keys := b.keys(t); len(keys) != 4 {
		t.Fatalf("kept %v, want the file and three pages", keys)
	}
	// The failed one gave the task up and keeps why it failed.
	old, err := b.store.dao.GetByID(t.Context(), dao.DB, failed.ID)
	if err != nil || old.Status != entity.GeneratedDocumentStatusFailed || old.TaskKey != nil || old.Error == "" {
		t.Fatalf("the failed document: %+v, %v", old, err)
	}
	kept, err := b.store.dao.GetByID(t.Context(), dao.DB, done.ID)
	if err != nil || kept.TaskKey == nil {
		t.Fatalf("the document made again: %+v, %v", kept, err)
	}
	versions, err := b.store.Versions(ctx, done.ID)
	if err != nil || len(versions) != 2 || versions[0].ID != failed.ID || versions[1].ID != done.ID || versions[1].ParentID != failed.ID {
		t.Fatalf("the versions: %+v, %v", versions, err)
	}
	for _, version := range versions {
		if version.FamilyID != failed.ID {
			t.Fatalf("a version is not told its family: %+v", version)
		}
	}
}

// A generation of a message that a stop of the service cut off, and that
// nothing will finish, is made again when the message asks again: it is marked
// failed with why, and the document made after it is its next version.
func TestADocumentAStopCutOffIsMadeAgainForTheSameMessage(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	key := taskKey(team, owner, in, "pptx", "")
	stale := &entity.GeneratedDocument{
		ID: "cut-off", TenantID: team, UserID: owner, SessionID: "session-1", Request: ask.Text,
		Kind: "slides", Format: "pptx", Filename: "汇报.pptx", Status: entity.GeneratedDocumentStatusRunning, Path: "template",
		CreatedAt: b.clock.Add(-2 * time.Hour), ExpiresAt: b.clock.Add(retention), TaskKey: &key,
	}
	if err := b.store.dao.Create(t.Context(), dao.DB, stale); err != nil {
		t.Fatalf("store the document that was cut off: %v", err)
	}
	done, err := b.store.Generate(ctx, ask, in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if done.ID == "cut-off" || done.ParentID != "cut-off" || done.FamilyID != "cut-off" || done.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document made after the cut-off one: %+v", done)
	}
	cut, err := b.store.dao.GetByID(t.Context(), dao.DB, "cut-off")
	if err != nil || cut.Status != entity.GeneratedDocumentStatusFailed || cut.Error != interrupted || cut.TaskKey != nil {
		t.Fatalf("the document that was cut off: %+v, %v", cut, err)
	}
	again, err := b.store.Generate(ctx, ask, in)
	if err != nil || again.ID != done.ID {
		t.Fatalf("Generate again: %+v, %v, want %s", again, err, done.ID)
	}
	if b.models.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 2 {
		t.Fatalf("%d documents in the conversation, want the one cut off and the one made after it", total)
	}
}

// Text laid out as it is, a file kept as it was and a message's export are
// each made once for a message too, whatever the words of the later call. A
// message's export is told apart by what it exports: the same text again is
// the document it already has, and another text is a document of its own.
func TestTextAKeptFileAndAnExportAreEachMadeOnceForAMessage(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	text, err := b.store.Write(ctx, docgen.Input{Text: "# 纪要\n\n- 一", Format: docgen.FormatMarkdown}, inTurn("session-1", "message-1"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	written, err := b.store.Write(ctx, docgen.Input{Text: "## 另一份纪要\n\n- 二", Format: docgen.FormatMarkdown}, inTurn("session-1", "message-1"))
	if err != nil || written.ID != text.ID {
		t.Fatalf("Write again in the same message: %+v, %v, want %s", written, err, text.ID)
	}
	kept, err := b.store.Keep(ctx, docgen.Request{Text: "填写模板 申请表", Filename: "申请表.xlsx"}, []byte("the filled workbook"), docgen.FormatXLSX, inTurn("session-1", "message-1"))
	if err != nil {
		t.Fatalf("Keep: %v", err)
	}
	again, err := b.store.Keep(ctx, docgen.Request{Text: "填写模板 申请表", Filename: "申请表.xlsx"}, []byte("the filled workbook again"), docgen.FormatXLSX, inTurn("session-1", "message-1"))
	if err != nil || again.ID != kept.ID || again.Size != kept.Size {
		t.Fatalf("Keep again in the same message: %+v, %v, want %s", again, err, kept.ID)
	}
	exported, err := b.store.Export(ctx, "## 第一节\n\n正文一", docgen.FormatDOCX, inTurn("session-1", "message-2"))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	exportedAgain, err := b.store.Export(ctx, "## 第一节\n\n正文一", docgen.FormatDOCX, inTurn("session-1", "message-2"))
	if err != nil || exportedAgain.ID != exported.ID {
		t.Fatalf("Export again for the same message: %+v, %v, want %s", exportedAgain, err, exported.ID)
	}
	// Another text exported for the same message, as another message node of
	// the conversation's canvas does: a file of its own, not the first one.
	otherText, err := b.store.Export(ctx, "## 第二节\n\n正文二", docgen.FormatDOCX, inTurn("session-1", "message-2"))
	if err != nil || otherText.ID == "" || otherText.ID == exported.ID || otherText.Request == exported.Request {
		t.Fatalf("Export another text for the same message: %+v, %v, not %s", otherText, err, exported.ID)
	}
	if b.models.writer.asks != 0 {
		t.Fatalf("a model was asked %d times", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 4 {
		t.Fatalf("%d documents in the conversation, want four", total)
	}
}

// Each row of a list names the first version of its family, whichever page of
// the list it is on, and each row keeps the document it was made of: a branch
// of the family is not straightened into a line. A parent that is gone, or
// another user's, leaves the row a first version, as the versions do.
func TestRowsCarryTheFirstVersionOfTheirFamilyOnEveryPage(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged, sheetChanged, sheetChanged, sheetAnswer, sheetChanged}}, nil)
	ctx := asOf(t, owner)
	in := Conversation{SessionID: "session-1"}
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.Revise(ctx, first.ID, "加一列合计")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	third, err := b.store.Revise(ctx, second.ID, "再加一行")
	if err != nil {
		t.Fatalf("Revise the revision: %v", err)
	}
	branch, err := b.store.Revise(ctx, first.ID, "换个表头")
	if err != nil {
		t.Fatalf("Revise the first version again: %v", err)
	}
	other, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate another spreadsheet: %v", err)
	}
	otherSecond, err := b.store.Revise(ctx, other.ID, "加一列合计")
	if err != nil {
		t.Fatalf("Revise the other spreadsheet: %v", err)
	}
	wantFamily := map[string]string{
		first.ID: first.ID, second.ID: first.ID, third.ID: first.ID, branch.ID: first.ID,
		other.ID: other.ID, otherSecond.ID: other.ID,
	}
	wantParent := map[string]string{second.ID: first.ID, third.ID: second.ID, branch.ID: first.ID, otherSecond.ID: other.ID}

	seen := map[string]bool{}
	for page := 1; page <= 3; page++ {
		rows, total, err := b.store.List(ctx, "session-1", page, 2)
		if err != nil || total != 6 || len(rows) != 2 {
			t.Fatalf("page %d: %d rows of %d, %v", page, len(rows), total, err)
		}
		for _, row := range rows {
			seen[row.ID] = true
			if row.FamilyID != wantFamily[row.ID] || row.ParentID != wantParent[row.ID] {
				t.Fatalf("page %d: %+v, want family %s and parent %q", page, row, wantFamily[row.ID], wantParent[row.ID])
			}
		}
	}
	if len(seen) != 6 {
		t.Fatalf("%d documents over three pages, want six", len(seen))
	}
	// One document read alone is told the same.
	for id, family := range wantFamily {
		view, err := b.store.Get(ctx, id)
		if err != nil || view.FamilyID != family || view.ParentID != wantParent[id] {
			t.Fatalf("read %s: %+v, %v, want family %s", id, view, err, family)
		}
	}
	// Read from the branch, the versions go up to the first and name each
	// document's own parent.
	versions, err := b.store.Versions(ctx, branch.ID)
	if err != nil || len(versions) != 4 {
		t.Fatalf("the versions: %+v, %v", versions, err)
	}
	byID := map[string]*View{}
	for _, version := range versions {
		if version.FamilyID != first.ID {
			t.Fatalf("a version is not told its family: %+v", version)
		}
		byID[version.ID] = version
	}
	if byID[third.ID] == nil || byID[third.ID].ParentID != second.ID || byID[branch.ID].ParentID != first.ID {
		t.Fatalf("the versions as read from the branch: %+v", versions)
	}

	// A parent that is gone, and one that is another user's.
	if err := b.store.dao.Update(t.Context(), dao.DB, third.ID, map[string]any{"parent_id": "no-such-document"}); err != nil {
		t.Fatalf("lose the parent: %v", err)
	}
	foreign := &entity.GeneratedDocument{
		ID: "mates-document", TenantID: team, UserID: mate, SessionID: "session-1", Request: "预算",
		Kind: "sheet", Format: "xlsx", Status: entity.GeneratedDocumentStatusReady, Path: "sheet",
		CreatedAt: b.clock, ExpiresAt: b.clock.Add(retention),
	}
	if err := b.store.dao.Create(t.Context(), dao.DB, foreign); err != nil {
		t.Fatalf("store the teammate's document: %v", err)
	}
	if err := b.store.dao.Update(t.Context(), dao.DB, branch.ID, map[string]any{"parent_id": foreign.ID}); err != nil {
		t.Fatalf("name another user's document as the parent: %v", err)
	}
	for _, id := range []string{third.ID, branch.ID} {
		view, err := b.store.Get(ctx, id)
		if err != nil || view.FamilyID != id {
			t.Fatalf("read %s: %+v, %v, want a family of its own", id, view, err)
		}
	}
	for page := 1; page <= 3; page++ {
		rows, _, err := b.store.List(ctx, "session-1", page, 2)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		for _, row := range rows {
			if row.ID == third.ID || row.ID == branch.ID {
				if row.FamilyID != row.ID {
					t.Fatalf("page %d: %+v, want a family of its own", page, row)
				}
			} else if row.FamilyID != wantFamily[row.ID] {
				t.Fatalf("page %d: %+v, want family %s", page, row, wantFamily[row.ID])
			}
		}
	}
}

// A user message that had a document made and asks to have it revised has
// one version of it. Asked again in the same message, in other words and
// naming the first version or the new one, the version the message already
// has is answered and the model is not asked again. Nobody else is answered
// it. Another message asks for the revision again.
func TestAMessageRevisesADocumentOnceHoweverManyTimesTheModelAsksToReviseIt(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged, sheetChanged}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn: %v", err)
	}
	if second.ID == first.ID || second.ParentID != first.ID || second.FamilyID != first.ID || second.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the revision: %+v", second)
	}
	type asking struct {
		named, feedback string
	}
	for name, call := range map[string]asking{
		"the first version in other words": {first.ID, "把合计也放到每一行上"},
		"the first version again":          {first.ID, "加一列合计"},
		"the new version with its change":  {second.ID, "加一列合计"},
	} {
		again, err := b.store.ReviseIn(ctx, call.named, call.feedback, in)
		if err != nil || again.ID != second.ID {
			t.Fatalf("asked for the revision again, %s: %+v, %v, want %s", name, again, err, second.ID)
		}
	}
	if b.models.writer.asks != 2 {
		t.Fatalf("the model was asked %d times, want once for the document and once for its revision", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 2 {
		t.Fatalf("%d documents in the conversation, want the document and its revision", total)
	}
	// Nobody else is answered the revision, whoever's message it is named with.
	if _, err := b.store.ReviseIn(asOf(t, mate), second.ID, "加一列合计", in); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate was answered the revision: %v, want forbidden", err)
	}
	if _, err := b.store.ReviseIn(permission.WithIdentity(t.Context(), owner, "tenant-2"), second.ID, "加一列合计", in); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("another team was answered the revision: %v, want not found", err)
	}
	// Another message asks for the revision again.
	third, err := b.store.ReviseIn(ctx, second.ID, "再加一行总计", inTurn("session-1", "message-2"))
	if err != nil || third.ID == second.ID || third.ParentID != second.ID || third.FamilyID != first.ID {
		t.Fatalf("the revision the next message asked for: %+v, %v", third, err)
	}
	if b.models.writer.asks != 3 {
		t.Fatalf("the model was asked %d times, want three", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 3 {
		t.Fatalf("%d documents in the conversation, want three", total)
	}
}

// A change asked on a version the message just made is the step after it, a
// version of its own that is not merged into the first revision, and the same
// change asked again is that step. Another change on the same version is
// another step beside it. The family is told from every version.
func TestAnotherChangeOnTheVersionAMessageJustMadeIsTheStepAfterIt(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged, sheetChanged, sheetChanged}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn: %v", err)
	}
	third, err := b.store.ReviseIn(ctx, second.ID, "把表头换成英文", in)
	if err != nil {
		t.Fatalf("ReviseIn the version the message made: %v", err)
	}
	if third.ID == second.ID || third.ParentID != second.ID || third.FamilyID != first.ID {
		t.Fatalf("the step after the revision: %+v", third)
	}
	again, err := b.store.ReviseIn(ctx, second.ID, "把表头换成英文", in)
	if err != nil || again.ID != third.ID {
		t.Fatalf("asked for the step again: %+v, %v, want %s", again, err, third.ID)
	}
	beside, err := b.store.ReviseIn(ctx, second.ID, "  再加一行 总计 ", in)
	if err != nil {
		t.Fatalf("ReviseIn with another change: %v", err)
	}
	if beside.ID == third.ID || beside.ParentID != second.ID || beside.FamilyID != first.ID {
		t.Fatalf("another step on the same version: %+v", beside)
	}
	same, err := b.store.ReviseIn(ctx, second.ID, "再加一行总计", in)
	if err != nil || same.ID != beside.ID {
		t.Fatalf("asked for the other step in other spacing: %+v, %v, want %s", same, err, beside.ID)
	}
	if b.models.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want four", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 4 {
		t.Fatalf("%d documents in the conversation, want four", total)
	}
	versions, err := b.store.Versions(ctx, beside.ID)
	if err != nil || len(versions) != 4 {
		t.Fatalf("the versions: %+v, %v", versions, err)
	}
	parent := map[string]string{first.ID: "", second.ID: first.ID, third.ID: second.ID, beside.ID: second.ID}
	for _, version := range versions {
		if version.FamilyID != first.ID || version.ParentID != parent[version.ID] {
			t.Fatalf("a version is not told its family and its own parent: %+v", version)
		}
	}
}

// Each of several documents a message had made is revised once for it: a
// spreadsheet and a deck, each into a version of its own family. Asked for
// again, each is answered with the version it already has.
func TestEachOfSeveralDocumentsIsRevisedOnceForAMessage(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{
		sheetAnswer, deckAnswer(t), sheetChanged,
		`{"theme":"fresh","changes":"换了风格","deck":{"slides":[{"layout":"cover","title":"新的总结","lead":"导语"},{"title":"目标","bullets":["一","二"]}]}}`,
	}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	sheet, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate the spreadsheet: %v", err)
	}
	deck, err := b.store.Generate(ctx, ask, in)
	if err != nil {
		t.Fatalf("Generate the deck: %v", err)
	}
	sheetSecond, err := b.store.ReviseIn(ctx, sheet.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn the spreadsheet: %v", err)
	}
	deckSecond, err := b.store.ReviseIn(ctx, deck.ID, "太素了，换个配色", in)
	if err != nil {
		t.Fatalf("ReviseIn the deck: %v", err)
	}
	type family struct {
		first, second *View
		format        string
	}
	for name, made := range map[string]family{
		"spreadsheet": {sheet, sheetSecond, "xlsx"},
		"deck":        {deck, deckSecond, "pptx"},
	} {
		if made.second.ID == made.first.ID || made.second.ParentID != made.first.ID || made.second.FamilyID != made.first.ID ||
			made.second.Format != made.format || made.second.Status != entity.GeneratedDocumentStatusReady {
			t.Fatalf("the revision of the %s: %+v, of %+v", name, made.second, made.first)
		}
	}
	if sheetSecond.ID == deckSecond.ID || sheetSecond.FamilyID == deckSecond.FamilyID {
		t.Fatalf("the spreadsheet's revision %+v and the deck's %+v are of one family", sheetSecond, deckSecond)
	}
	againSheet, err := b.store.ReviseIn(ctx, sheet.ID, "把合计加上", in)
	if err != nil || againSheet.ID != sheetSecond.ID {
		t.Fatalf("asked for the spreadsheet's revision again: %+v, %v, want %s", againSheet, err, sheetSecond.ID)
	}
	againDeck, err := b.store.ReviseIn(ctx, deck.ID, "换个配色", in)
	if err != nil || againDeck.ID != deckSecond.ID {
		t.Fatalf("asked for the deck's revision again: %+v, %v, want %s", againDeck, err, deckSecond.ID)
	}
	if b.models.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want four", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 4 {
		t.Fatalf("%d documents in the conversation, want four", total)
	}
}

// Several ways of revising one document in one message are several versions
// beside each other, each made of the document and none of them of another. A
// way named again is the version it already has, whatever the case and the
// spacing of its name, and a change on a way's version is the step after it,
// in that way.
func TestSeveralWaysOfRevisingADocumentInOneMessageAreSeveralVersions(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged, sheetChanged, sheetChanged, sheetChanged}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	named := func(variant string) Conversation {
		way := in
		way.Variant = variant
		return way
	}
	plain, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn: %v", err)
	}
	cautious, err := b.store.ReviseIn(ctx, first.ID, "把标题改成“预算（草案）”", named("保守"))
	if err != nil {
		t.Fatalf("ReviseIn the cautious way: %v", err)
	}
	bold, err := b.store.ReviseIn(ctx, first.ID, "换成深色表头", named("大胆"))
	if err != nil {
		t.Fatalf("ReviseIn the bold way: %v", err)
	}
	if plain.ID == cautious.ID || bold.ID == cautious.ID || bold.ID == plain.ID {
		t.Fatalf("the ways are not versions of their own: %s, %s, %s", plain.ID, cautious.ID, bold.ID)
	}
	for _, way := range []*View{plain, cautious, bold} {
		if way.ParentID != first.ID || way.FamilyID != first.ID {
			t.Fatalf("a way is not made of the document revised: %+v", way)
		}
	}
	again, err := b.store.ReviseIn(ctx, first.ID, "标题改成预算草案", named(" 保守 "))
	if err != nil || again.ID != cautious.ID {
		t.Fatalf("a way named again: %+v, %v, want %s", again, err, cautious.ID)
	}
	stepped, err := b.store.ReviseIn(ctx, bold.ID, "再加一行总计", named("大胆"))
	if err != nil {
		t.Fatalf("ReviseIn a way's version: %v", err)
	}
	if stepped.ID == bold.ID || stepped.ParentID != bold.ID || stepped.FamilyID != first.ID {
		t.Fatalf("the step after the bold way: %+v", stepped)
	}
	same, err := b.store.ReviseIn(ctx, bold.ID, "再加一行总计", named("大胆"))
	if err != nil || same.ID != stepped.ID {
		t.Fatalf("asked for the step again: %+v, %v, want %s", same, err, stepped.ID)
	}
	if b.models.writer.asks != 5 {
		t.Fatalf("the model was asked %d times, want five", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 5 {
		t.Fatalf("%d documents in the conversation, want five", total)
	}
}

// A revision of a message that failed is made again when the model asks for
// it in the same message: it gives the task up, and the version made after it
// is of the document revised, not of the attempt that failed. The same goes
// for a step that failed.
func TestARevisionThatFailedIsMadeAgainForTheSameMessage(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	refusing := []string{"改不了。", "还是改不了。", "第三次也不行。"}
	b.models.writer.answers = refusing
	if view, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in); err == nil || view != nil {
		t.Fatalf("a revision nobody answered: %+v, %v", view, err)
	}
	rows, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 2 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("after the failure: %+v of %d, %v", rows, total, err)
	}
	failed := rows[0]
	// The model tries again in the same message.
	b.models.writer.answers = []string{sheetChanged}
	before := b.models.writer.asks
	second, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn again in the same message: %v", err)
	}
	if second.ID == failed.ID || second.ParentID != first.ID || second.FamilyID != first.ID || second.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the revision made again: %+v", second)
	}
	if b.models.writer.asks != before+1 {
		t.Fatalf("the model was asked %d times for the revision made again, want once", b.models.writer.asks-before)
	}
	// A step that failed is made again as the step.
	b.models.writer.answers = refusing
	if view, err := b.store.ReviseIn(ctx, second.ID, "把表头换成英文", in); err == nil || view != nil {
		t.Fatalf("a step nobody answered: %+v, %v", view, err)
	}
	rows, total, err = b.store.List(ctx, "session-1", 1, 10)
	// Original, failed revision, successful retry and failed next step.
	if err != nil || total != 4 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("after the step failed: %+v of %d, %v", rows, total, err)
	}
	failedStep := rows[0]
	b.models.writer.answers = []string{sheetChanged}
	before = b.models.writer.asks
	third, err := b.store.ReviseIn(ctx, second.ID, "把表头换成英文", in)
	if err != nil {
		t.Fatalf("ask for the step again in the same message: %v", err)
	}
	if third.ID == failedStep.ID || third.ParentID != second.ID || third.FamilyID != first.ID {
		t.Fatalf("the step made again: %+v", third)
	}
	// The model was asked once more for each version made again.
	if b.models.writer.asks != before+1 {
		t.Fatalf("the model was asked %d times for the step made again, want once", b.models.writer.asks-before)
	}
	if total := listed(t, ctx, b, "session-1"); total != 5 {
		t.Fatalf("%d documents in the conversation, want five", total)
	}
	// The attempts that failed keep why they failed, and gave their tasks up.
	for _, id := range []string{failed.ID, failedStep.ID} {
		row, err := b.store.dao.GetByID(t.Context(), dao.DB, id)
		if err != nil || row.Status != entity.GeneratedDocumentStatusFailed || row.TaskKey != nil || row.Error == "" {
			t.Fatalf("the attempt %s that failed: %+v, %v", id, row, err)
		}
	}
}

// A call that arrives while the revision of its message is still being made
// waits for it and is answered with it, whatever the words of its change:
// nothing is revised twice.
func TestACallThatArrivesWhileARevisionIsBeingMadeWaitsForIt(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	writer := &heldChat{fakeChat: fakeChat{answers: []string{sheetChanged}}, arrived: make(chan struct{}), release: make(chan struct{})}
	b.store.models = &heldSource{writer: writer}
	making, waiting := make(chan answered, 1), make(chan answered, 1)
	go func() {
		view, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
		making <- answered{view, err}
	}()
	<-writer.arrived
	go func() {
		view, err := b.store.ReviseIn(ctx, first.ID, "把合计也放到每一行上", in)
		waiting <- answered{view, err}
	}()
	// The second call does not come back, and does not start a revision.
	select {
	case got := <-waiting:
		t.Fatalf("the second call came back while the revision was being made: %+v, %v", got.view, got.err)
	case <-time.After(longerThanAPoll):
	}
	if calls := writer.calls.Load(); calls != 1 {
		t.Fatalf("the writer was called %d times, want once", calls)
	}
	if total := listed(t, ctx, b, "session-1"); total != 2 {
		t.Fatalf("%d documents in the conversation while a revision is being made, want two", total)
	}
	close(writer.release)
	made, waited := <-making, <-waiting
	if made.err != nil || waited.err != nil || waited.view.ID != made.view.ID || made.view.ParentID != first.ID ||
		made.view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("made: %+v, %v; waited: %+v, %v", made.view, made.err, waited.view, waited.err)
	}
	if calls := writer.calls.Load(); calls != 1 {
		t.Fatalf("the writer was called %d times, want once", calls)
	}
	if total := listed(t, ctx, b, "session-1"); total != 2 {
		t.Fatalf("%d documents in the conversation, want two", total)
	}
}

// A revision no user message asked for is made each time it is asked for, and
// is no delivery of the message that asked for the document before it: named
// with that message, it is not answered as the message's own version.
func TestWithoutAMessageARevisionIsMadeEachTime(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged, sheetChanged, sheetChanged}}, nil)
	ctx := asOf(t, owner)
	first, err := b.store.Generate(ctx, spreadsheetOf(), inTurn("session-1", "message-1"))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	in := Conversation{SessionID: "session-1"}
	second, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn: %v", err)
	}
	third, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn again: %v", err)
	}
	if third.ID == second.ID || second.ParentID != first.ID || third.ParentID != first.ID {
		t.Fatalf("the revisions: %+v, %+v", second, third)
	}
	for _, id := range []string{second.ID, third.ID} {
		row, err := b.store.dao.GetByID(t.Context(), dao.DB, id)
		if err != nil {
			t.Fatalf("read the revision %s: %v", id, err)
		}
		if kept := optionsOf(row); kept.MessageID != "" || kept.Variant != "" || kept.Change != "" || kept.Step {
			t.Fatalf("the revision %s is told a delivery of a message: %+v", id, row)
		}
	}
	fourth, err := b.store.ReviseIn(ctx, third.ID, "再加一行", inTurn("session-1", "message-1"))
	if err != nil || fourth.ID == third.ID || fourth.ParentID != third.ID {
		t.Fatalf("ReviseIn with the message that had the document made: %+v, %v", fourth, err)
	}
	if b.models.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want four", b.models.writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 4 {
		t.Fatalf("%d documents in the conversation, want four", total)
	}
}

// The change a message asked for is kept with the version it made. Asked
// again on that version, in the same words, it is that version and the model
// is not asked again; asked in other words, it is the step after it, which
// keeps its own change. The first version is as it was asked.
func TestTheChangeAMessageAskedForIsKeptWithTheVersionItMade(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged, sheetChanged}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn: %v", err)
	}
	if kept := optionsOf(keptOf(t, ctx, b, second.ID)); kept.Change != "加一列合计" || kept.Step || kept.MessageID != "message-1" {
		t.Fatalf("what is kept with the revision: %+v", kept)
	}
	// The same change on the version the message made is that version, whatever spaces the asking has around it.
	again, err := b.store.ReviseIn(ctx, second.ID, "  加一列合计 ", in)
	if err != nil || again.ID != second.ID {
		t.Fatalf("asked for the same change on the version the message made: %+v, %v; want %s", again, err, second.ID)
	}
	if b.models.writer.asks != 2 {
		t.Fatalf("the model was asked %d times; want once for the document and once for its revision", b.models.writer.asks)
	}
	// Another change on it is the step after it, which keeps its own change.
	step, err := b.store.ReviseIn(ctx, second.ID, "把表头换成英文", in)
	if err != nil {
		t.Fatalf("ReviseIn with another change: %v", err)
	}
	if step.ID == second.ID || step.ParentID != second.ID || step.FamilyID != first.ID {
		t.Fatalf("the step: %+v", step)
	}
	if kept := optionsOf(keptOf(t, ctx, b, step.ID)); kept.Change != "把表头换成英文" || !kept.Step {
		t.Fatalf("what is kept with the step: %+v", kept)
	}
	if kept := optionsOf(keptOf(t, ctx, b, first.ID)); kept.Change != "" || kept.Step || kept.MessageID != "message-1" {
		t.Fatalf("the first version is told a change: %+v", kept)
	}
	if total := listed(t, ctx, b, "session-1"); total != 3 {
		t.Fatalf("%d documents in the conversation; want the document, its revision and the step", total)
	}
}

// A revision of a message that failed and is asked for again by naming the
// version that failed is made again with the change of that asking: the change
// kept with the new version is the one it was made with. Asking for it again
// is answered with that version, and the attempt that failed keeps its own
// change and why it failed.
func TestAFailedRevisionNamedAgainIsMadeAgainWithTheChangeOfThatAsking(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	b.models.writer.answers = []string{"改不了。", "还是改不了。", "第三次也不行。"}
	if view, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in); err == nil || view != nil {
		t.Fatalf("a revision nobody answered: %+v, %v", view, err)
	}
	rows, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 2 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("after the failure: %+v of %d, %v", rows, total, err)
	}
	failed := rows[0].ID
	if kept := optionsOf(keptOf(t, ctx, b, failed)); kept.Change != "加一列合计" || kept.Step {
		t.Fatalf("what is kept with the revision that failed: %+v", kept)
	}

	// The model names the version that failed, and says another change.
	b.models.writer.answers = []string{sheetChanged}
	made, err := b.store.ReviseIn(ctx, failed, "把表头换成英文", in)
	if err != nil {
		t.Fatalf("ReviseIn the version that failed: %v", err)
	}
	if made.ID == failed || made.ParentID != first.ID || made.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the revision made again: %+v", made)
	}
	if kept := optionsOf(keptOf(t, ctx, b, made.ID)); kept.Change != "把表头换成英文" || kept.Step || kept.MessageID != "message-1" {
		t.Fatalf("what is kept with the revision made again: %+v", kept)
	}
	// Asked for again, it is the version made with that change.
	again, err := b.store.ReviseIn(ctx, made.ID, "把表头换成英文", in)
	if err != nil || again.ID != made.ID {
		t.Fatalf("asked for the change again: %+v, %v; want %s", again, err, made.ID)
	}
	if b.models.writer.asks != 5 {
		t.Fatalf("the model was asked %d times; want once for the document, three refusals and once for the revision made again", b.models.writer.asks)
	}
	// The attempt that failed keeps its own change, its place and why.
	if row := keptOf(t, ctx, b, failed); row.Status != entity.GeneratedDocumentStatusFailed || row.Error == "" {
		t.Fatalf("the revision that failed: %s, %q", row.Status, row.Error)
	}
	if kept := optionsOf(keptOf(t, ctx, b, failed)); kept.Change != "加一列合计" || kept.Step {
		t.Fatalf("what is kept with the revision that failed: %+v", kept)
	}
	if total := listed(t, ctx, b, "session-1"); total != 3 {
		t.Fatalf("%d documents in the conversation; want the document, the attempt that failed and the revision made again", total)
	}
}

// A step of a message that failed and is asked for again in other words is
// another step beside it, made of what it was made of and kept with the change
// of that asking. Asking for that change again, on the version before it or on
// the step itself, is the step it already made. The step that failed keeps its
// own change, and is made again when its change is asked for by its name.
func TestAFailedStepNamedAgainInOtherWordsIsAnotherStep(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged}}, nil)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	first, err := b.store.Generate(ctx, spreadsheetOf(), in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.ReviseIn(ctx, first.ID, "加一列合计", in)
	if err != nil {
		t.Fatalf("ReviseIn: %v", err)
	}
	b.models.writer.answers = []string{"改不了。", "还是改不了。", "第三次也不行。"}
	if view, err := b.store.ReviseIn(ctx, second.ID, "把表头换成英文", in); err == nil || view != nil {
		t.Fatalf("a step nobody answered: %+v, %v", view, err)
	}
	rows, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 3 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("after the step failed: %+v of %d, %v", rows, total, err)
	}
	failed := rows[0].ID
	if kept := optionsOf(keptOf(t, ctx, b, failed)); kept.Change != "把表头换成英文" || !kept.Step {
		t.Fatalf("what is kept with the step that failed: %+v", kept)
	}

	// The model names the step that failed, and says another change.
	b.models.writer.answers = []string{sheetChanged}
	beside, err := b.store.ReviseIn(ctx, failed, "再加一行总计", in)
	if err != nil {
		t.Fatalf("ReviseIn the step that failed: %v", err)
	}
	if beside.ID == failed || beside.ParentID != second.ID || beside.FamilyID != first.ID {
		t.Fatalf("the step beside the one that failed: %+v", beside)
	}
	if kept := optionsOf(keptOf(t, ctx, b, beside.ID)); kept.Change != "再加一行总计" || !kept.Step {
		t.Fatalf("what is kept with the step beside: %+v", kept)
	}
	// Asking for that change again is the step it already made.
	for name, named := range map[string]string{"on the version before it": second.ID, "on the step itself": beside.ID} {
		again, err := b.store.ReviseIn(ctx, named, "再加一行总计", in)
		if err != nil || again.ID != beside.ID {
			t.Fatalf("asked for the step again %s: %+v, %v; want %s", name, again, err, beside.ID)
		}
	}
	if b.models.writer.asks != 6 {
		t.Fatalf("the model was asked %d times; want twice, three refusals and once for the step beside", b.models.writer.asks)
	}

	// The step that failed is as it was, and is made again when its change is asked for by its name.
	if row := keptOf(t, ctx, b, failed); row.Status != entity.GeneratedDocumentStatusFailed || row.Error == "" {
		t.Fatalf("the step that failed: %s, %q", row.Status, row.Error)
	}
	b.models.writer.answers = []string{sheetChanged}
	remade, err := b.store.ReviseIn(ctx, failed, "把表头换成英文", in)
	if err != nil {
		t.Fatalf("ask for the failed step by its name: %v", err)
	}
	if remade.ID == failed || remade.ID == beside.ID || remade.ParentID != second.ID {
		t.Fatalf("the step made again: %+v", remade)
	}
	if kept := optionsOf(keptOf(t, ctx, b, remade.ID)); kept.Change != "把表头换成英文" || !kept.Step {
		t.Fatalf("what is kept with the step made again: %+v", kept)
	}
	once, err := b.store.ReviseIn(ctx, second.ID, "把表头换成英文", in)
	if err != nil || once.ID != remade.ID {
		t.Fatalf("asked for the step made again: %+v, %v; want %s", once, err, remade.ID)
	}
	if total := listed(t, ctx, b, "session-1"); total != 5 {
		t.Fatalf("%d documents in the conversation; want the document, its revision, the step that failed and the two made after it", total)
	}
}

// A canvas node names what it delivers as it keeps the name: the delivery is
// told apart by that name exactly, whatever the words of the text. What the
// node names again is the document it already has, and a name that differs in
// case or spacing is a delivery of its own.
func TestACanvasNodesDeliveryIsToldApartByTheNameItGives(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	first, err := b.store.Write(ctx, docgen.Input{Text: "# 纪要\n\n- 一"}, Conversation{SessionID: "session-1", MessageID: "message-1", Delivery: "Node:A  x"})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	again, err := b.store.Write(ctx, docgen.Input{Text: "# 另一篇\n\n- 二"}, Conversation{SessionID: "session-1", MessageID: "message-1", Delivery: "Node:A  x"})
	if err != nil || again.ID != first.ID {
		t.Fatalf("the delivery named again: %+v, %v, want %s", again, err, first.ID)
	}
	for name, named := range map[string]string{"in other case": "node:a  x", "in other spacing": "Node:A x", "of another node": "Node:B  x"} {
		other, err := b.store.Write(ctx, docgen.Input{Text: "# 纪要\n\n- 一"}, Conversation{SessionID: "session-1", MessageID: "message-1", Delivery: named})
		if err != nil || other.ID == "" || other.ID == first.ID {
			t.Fatalf("a delivery named %s: %+v, %v, want a document of its own", name, other, err)
		}
	}
	if total := listed(t, ctx, b, "session-1"); total != 4 {
		t.Fatalf("%d documents in the conversation, want four", total)
	}
}

func TestRetryTextDoesNotJoinLatinWordsOrNumbers(t *testing.T) {
	if changeWords("再加一行 总计") != changeWords("再加一行总计") || changeWords("Team A") == changeWords("TeamA") || changeWords("12 34") == changeWords("1234") {
		t.Fatal("the revision key conflates different words or numbers")
	}
}
