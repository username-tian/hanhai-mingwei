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
	"encoding/json"
	"errors"
	"strings"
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

// What a user said for a spreadsheet, kept apart from what a model made of
// it. The words are what the document is made to, and the reading says less
// than they do.
const (
	saidBudget    = "把今年的部门预算整理成一张 Excel 表，金额单位用万元，只列研发和市场两个部门。"
	readBudget    = "整理成 Excel 表格"
	readOtherwise = "做一张预算表"
	saidOfNext    = "把部门的预算数字汇总到一个 Excel 工作簿里，每个部门一行。"
	saidElsewhere = "把下面这些费用做成 Excel 表。"
	saidOfMate    = "把我们组的报销汇总成 Excel，每笔一行。"
)

// What the user said against a version, in a message after the one that had
// the document made.
const (
	changeTwo   = "加一列合计"
	changeThree = "把表头换成英文"
	changeFour  = "再加一行总计"
)

// budgetAs is the spreadsheet asked for in the user's words, apart from what a
// model made of them. Either may be empty, as a caller that has it not leaves
// it.
func budgetAs(said, read string) docgen.Request {
	asked := spreadsheetOf()
	asked.UserText, asked.Text = said, read
	return asked
}

// shownChat is a chat model that keeps the last message of each ask, which is
// what the ask puts in front of the model, and answers as the test wrote.
type shownChat struct {
	fakeChat
	shown []string
}

func (c *shownChat) ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	if clientsvctest.PlanAsked(messages) {
		// A plan is answered at once and is not among the asks kept: the indexes
		// the tests read are of the writing and the revisions.
		return c.fakeChat.ChatWithMessages(ctx, messages, config, usage)
	}
	said, _ := messages[len(messages)-1].Content.(string)
	c.shown = append(c.shown, said)
	return c.fakeChat.ChatWithMessages(ctx, messages, config, usage)
}

// shownSource is a model source whose writer keeps what it is shown.
type shownSource struct {
	writer *shownChat
}

func (s *shownSource) Writer(context.Context, string) (docgen.ChatModel, error) { return s.writer, nil }
func (s *shownSource) Critic(context.Context) (docgen.ChatModel, error)         { return nil, nil }

// openShown is a bench whose writer keeps what it is shown.
func openShown(t *testing.T, answers ...string) (*bench, *shownChat) {
	t.Helper()
	shown := &shownChat{fakeChat: fakeChat{answers: answers}}
	service := clientsvctest.Start(t)
	b := opened(t, clientsvc.Default(), &shownSource{writer: shown})
	b.service = service
	return b, shown
}

// keptOf is a document's row as the register keeps it.
func keptOf(t *testing.T, ctx context.Context, b *bench, id string) *entity.GeneratedDocument {
	t.Helper()
	row, err := b.store.dao.GetByID(ctx, dao.DB, id)
	if err != nil {
		t.Fatalf("the document %s was not kept: %v", id, err)
	}
	return row
}

// askedIn fails the test unless the register gives a document back in the
// request it was asked with: the user's words and the model's reading of them.
func askedIn(t *testing.T, ctx context.Context, b *bench, id string, request docgen.Request) {
	t.Helper()
	kept := requestOf(keptOf(t, ctx, b, id))
	if kept.UserText != request.UserText || kept.Text != request.Text {
		t.Fatalf("the document %s is kept as asked in the words %q and the reading %q; want %q and %q", id, kept.UserText, kept.Text, request.UserText, request.Text)
	}
}

// shownFirst fails the test unless the model's ask at was put in front of it
// as words begin, word for word.
func shownFirst(t *testing.T, chat *shownChat, at int, words string) {
	t.Helper()
	if at >= len(chat.shown) {
		t.Fatalf("the model was shown %d asks, want more than %d", len(chat.shown), at)
	}
	if shown := chat.shown[at]; !strings.HasPrefix(shown, words) {
		t.Fatalf("the model was shown at ask %d:\n%s\nwant it to begin with %q", at, shown, words)
	}
}

// The user's words a caller hands apart from its reading of them are kept with
// the document and read back with it, each as it was given: the words are
// kept apart in the register and are not joined into the request, and the
// rest of what the document was asked with is kept as before. What the caller
// is told of the document is the reading, as before.
func TestTheUsersWordsAreKeptWithTheDocumentAndReadBackWithIt(t *testing.T) {
	b, chat := openShown(t)
	ctx := asOf(t, owner)
	asked := budgetAs(saidBudget, readBudget)
	row, fresh, err := b.store.Register(ctx, asked, inTurn("session-1", "message-1"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	stored := keptOf(t, ctx, b, row.ID)
	if stored.Options == nil {
		t.Fatal("nothing is kept with the document")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*stored.Options), &fields); err != nil {
		t.Fatalf("what the register keeps of the document: %v", err)
	}
	for name, want := range map[string]string{"user_text": asked.UserText, "material": asked.Material} {
		if said, _ := json.Marshal(want); string(fields[name]) != string(said) {
			t.Fatalf("the register keeps %s as %s; want %s", name, fields[name], said)
		}
	}
	if stored.Request != readBudget {
		t.Fatalf("the request is kept as %q; want the reading alone, the words apart", stored.Request)
	}
	view, err := b.store.Get(ctx, row.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if view.Request != readBudget {
		t.Fatalf("the document is told of as asked in %q; want the reading alone", view.Request)
	}
	askedIn(t, ctx, b, row.ID, asked)
	if len(chat.shown) != 0 {
		t.Fatalf("a model was shown %v; want none", chat.shown)
	}
}

// A document is made to the words the user said and not only to the reading
// of them. The request is read back from the register before the model is
// asked, as it is for a document made after the caller that registered it is
// gone, and the model is shown the user's words first and the reading after
// them.
func TestADocumentIsMadeToTheUsersWordsReadBackFromTheRegister(t *testing.T) {
	b, chat := openShown(t, sheetAnswer)
	ctx := asOf(t, owner)
	asked := budgetAs(saidBudget, readBudget)
	row, fresh, err := b.store.Register(ctx, asked, inTurn("session-1", "message-1"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	if err := b.store.Run(ctx, row.ID); err != nil {
		t.Fatalf("make the document: %v", err)
	}
	shownFirst(t, chat, 0, saidBudget)
	if shown := chat.shown[0]; !strings.Contains(shown, readBudget) {
		t.Fatalf("the model was not shown the reading as a supplement:\n%s", shown)
	}
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document: %+v, %v", view, err)
	}
	askedIn(t, ctx, b, row.ID, asked)
}

// Each document is asked for in the words of its own message. Asked for again
// by the same message, it is answered as it was first asked for: its words are
// not written over by the reading the model made the second time, and the
// model is not asked again. Another message, another conversation, another
// user, and a caller that has the words in the reading alone, each has a
// document of its own, made to the words of its own asking.
func TestADocumentKeepsTheWordsOfItsOwnMessage(t *testing.T) {
	b, chat := openShown(t, sheetAnswer, sheetAnswer, sheetAnswer, sheetAnswer, sheetAnswer)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	asked := budgetAs(saidBudget, readBudget)
	first, err := b.store.Generate(ctx, asked, in)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// Asked for again by the message, it is answered as it was first asked for.
	again, err := b.store.Generate(ctx, budgetAs(saidBudget, readOtherwise), in)
	if err != nil || again.ID != first.ID {
		t.Fatalf("asked for again by the message: %+v, %v; want the document %s", again, err, first.ID)
	}
	askedIn(t, ctx, b, first.ID, asked)

	made := []string{first.ID}
	for _, call := range []struct {
		name  string
		ctx   context.Context
		asked docgen.Request
		in    Conversation
	}{
		{"another message", ctx, budgetAs(saidOfNext, readOtherwise), inTurn("session-1", "message-2")},
		{"another conversation", ctx, budgetAs(saidElsewhere, readBudget), inTurn("session-2", "message-1")},
		{"the reading alone", ctx, spreadsheetOf(), inTurn("session-1", "message-3")},
		{"another user", asOf(t, mate), budgetAs(saidOfMate, readBudget), in},
	} {
		view, err := b.store.Generate(call.ctx, call.asked, call.in)
		if err != nil {
			t.Fatalf("%s: Generate: %v", call.name, err)
		}
		if view.ID == first.ID {
			t.Fatalf("%s was answered with the message's document", call.name)
		}
		askedIn(t, ctx, b, view.ID, call.asked)
		made = append(made, view.ID)
	}

	// Each was made to the words of its own asking, as the register gave them back.
	if len(chat.shown) != len(made) {
		t.Fatalf("the model was shown %d asks; want one for each of %d documents", len(chat.shown), len(made))
	}
	for at, id := range made {
		request := requestOf(keptOf(t, ctx, b, id))
		if request.UserText == "" {
			shownFirst(t, chat, at, request.Text)
		} else {
			shownFirst(t, chat, at, request.UserText)
		}
	}
	if total := listed(t, ctx, b, "session-1"); total != 3 {
		t.Fatalf("%d documents in the conversation; want the first message's, the second message's and the third's", total)
	}
	if total := listed(t, ctx, b, "session-2"); total != 1 {
		t.Fatalf("%d documents in the other conversation; want one", total)
	}
	if total := listed(t, asOf(t, mate), b, "session-1"); total != 1 {
		t.Fatalf("%d documents of the teammate in the conversation; want the teammate's own alone", total)
	}
	// Nobody else is answered the document, whatever words it is asked in.
	if _, err := b.store.Get(asOf(t, mate), first.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate opened the document: %v; want forbidden", err)
	}
}

// A document that failed, and one whose file went when it expired, is made
// again to the words it was asked for: the remake is asked for as the first
// was, with the words the register kept after it, and the model is shown them
// again. What was before keeps its words and its place.
func TestADocumentMadeAgainIsAskedForInTheWordsKeptWithIt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answers []string
		expired bool
		over    string
	}{
		{"one that failed", []string{"改不了。", "还是改不了。", "第三次也不行。", sheetAnswer}, false, entity.GeneratedDocumentStatusFailed},
		{"one whose file expired", []string{sheetAnswer, sheetAnswer}, true, entity.GeneratedDocumentStatusExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, chat := openShown(t, tc.answers...)
			ctx := asOf(t, owner)
			asked := budgetAs(saidBudget, readBudget)
			made, err := b.store.Generate(ctx, asked, Conversation{SessionID: "session-1"})
			var id string
			if tc.expired {
				if err != nil {
					t.Fatalf("Generate: %v", err)
				}
				id = made.ID
				b.clock = b.clock.Add(retention + time.Minute)
				if _, err := b.store.Expire(t.Context()); err != nil {
					t.Fatalf("Expire: %v", err)
				}
			} else {
				if !errors.Is(err, docgen.ErrRedo) || made != nil {
					t.Fatalf("Generate: %+v, %v", made, err)
				}
				rows, total, err := b.store.List(ctx, "session-1", 1, 10)
				if err != nil || total != 1 {
					t.Fatalf("after the failure: %d documents, %v", total, err)
				}
				id = rows[0].ID
			}
			if kept := keptOf(t, ctx, b, id); kept.Status != tc.over {
				t.Fatalf("the document is %s; want it %s", kept.Status, tc.over)
			}
			// Its row stays with what was asked, and the remake is asked in that.
			askedIn(t, ctx, b, id, asked)
			again, fresh, err := b.store.RegisterAgain(ctx, id, Conversation{})
			if err != nil || !fresh || again.ParentID != id {
				t.Fatalf("register the remake: fresh %v, %+v, %v", fresh, again, err)
			}
			askedIn(t, ctx, b, again.ID, asked)
			if err := b.store.Run(ctx, again.ID); err != nil {
				t.Fatalf("make the remake: %v", err)
			}
			shownFirst(t, chat, len(tc.answers)-1, saidBudget)
			// What was before is as it was, next to the remake.
			if kept := keptOf(t, ctx, b, id); kept.Status != tc.over {
				t.Fatalf("the document was made again in place: %s", kept.Status)
			}
			askedIn(t, ctx, b, id, asked)
			if total := listed(t, ctx, b, "session-1"); total != 2 {
				t.Fatalf("%d documents in the conversation; want the one that did not last and its remake", total)
			}
		})
	}
}

// A message whose document failed asks for it again in the same words: the
// next version is asked for as the message says then, with the reading the
// model made this time, and not as the attempt that failed was. That attempt
// keeps its place in the family with the words it was asked in.
func TestAMessageThatAsksAgainForADocumentThatFailedGetsItInTheWordsItSays(t *testing.T) {
	b, chat := openShown(t, "改不了。", "还是改不了。", "第三次也不行。", sheetAnswer)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	asked := budgetAs(saidBudget, readBudget)
	if view, err := b.store.Generate(ctx, asked, in); !errors.Is(err, docgen.ErrRedo) || view != nil {
		t.Fatalf("Generate: %+v, %v", view, err)
	}
	rows, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 1 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("after the failure: %d documents %+v, %v", total, rows, err)
	}
	failed := rows[0].ID
	askedIn(t, ctx, b, failed, asked)

	// The model calls for the document again in the message, and reads it otherwise this time.
	askedAgain := budgetAs(saidBudget, readOtherwise)
	done, err := b.store.Generate(ctx, askedAgain, in)
	if err != nil {
		t.Fatalf("Generate again in the message: %v", err)
	}
	if done.ID == failed || done.ParentID != failed || done.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document made again: %+v", done)
	}
	askedIn(t, ctx, b, done.ID, askedAgain)
	shownFirst(t, chat, 3, saidBudget)
	if shown := chat.shown[3]; !strings.Contains(shown, readOtherwise) {
		t.Fatalf("the model was not shown the reading of this asking:\n%s", shown)
	}

	// The attempt that failed keeps its place in the family and the words it was asked in.
	askedIn(t, ctx, b, failed, asked)
	versions, err := b.store.Versions(ctx, done.ID)
	if err != nil || len(versions) != 2 || versions[0].ID != failed || versions[1].ID != done.ID || versions[1].ParentID != failed {
		t.Fatalf("the versions: %+v, %v", versions, err)
	}
}

// A revision keeps the words of the first version: it is the same document
// again, made to what was first asked. What the user said against it in a
// later message is that revision's own: it is shown to the model as what the
// user said, and is never written over the first version's words. So it is
// through a later message's change on the same document, a step on the version
// a message made just before, and a revision no message asked for.
func TestARevisionKeepsTheFirstVersionsWordsAndIsToldTheChangeApartFromThem(t *testing.T) {
	b, chat := openShown(t, sheetAnswer, sheetChanged, sheetChanged, sheetChanged, sheetAnswer, sheetChanged)
	ctx := asOf(t, owner)
	asked := budgetAs(saidBudget, readBudget)
	first, err := b.store.Generate(ctx, asked, inTurn("session-1", "message-1"))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	shownFirst(t, chat, 0, saidBudget)

	// A later message's change on the document.
	second, err := b.store.ReviseIn(ctx, first.ID, changeTwo, inTurn("session-1", "message-2"))
	if err != nil {
		t.Fatalf("ReviseIn: %v", err)
	}
	if second.ParentID != first.ID || !strings.Contains(chat.shown[1], changeTwo) {
		t.Fatalf("the revision: %+v; the model was shown:\n%s", second, chat.shown[1])
	}
	askedIn(t, ctx, b, second.ID, asked)
	if kept := optionsOf(keptOf(t, ctx, b, second.ID)); kept.UserText != saidBudget || kept.MessageID != "message-2" || kept.Step {
		t.Fatalf("what is kept with the revision: %+v", kept)
	}

	// Another message's change on the same document, not on the version before it.
	third, err := b.store.ReviseIn(ctx, first.ID, changeThree, inTurn("session-1", "message-3"))
	if err != nil {
		t.Fatalf("ReviseIn from another message: %v", err)
	}
	if third.ParentID != first.ID {
		t.Fatalf("the revision the next message asked for: %+v", third)
	}
	askedIn(t, ctx, b, third.ID, asked)
	if kept := optionsOf(keptOf(t, ctx, b, third.ID)); kept.UserText != saidBudget || kept.MessageID != "message-3" || kept.Step {
		t.Fatalf("what is kept with the revision: %+v", kept)
	}

	// A step on the version the message made just before: its own change is kept with it, and the first version's words still.
	step, err := b.store.ReviseIn(ctx, third.ID, changeFour, inTurn("session-1", "message-3"))
	if err != nil {
		t.Fatalf("ReviseIn the version the message made: %v", err)
	}
	if step.ParentID != third.ID {
		t.Fatalf("the step: %+v", step)
	}
	askedIn(t, ctx, b, step.ID, asked)
	if kept := optionsOf(keptOf(t, ctx, b, step.ID)); kept.UserText != saidBudget || !kept.Step || kept.Change != changeFour {
		t.Fatalf("what is kept with the step: %+v", kept)
	}

	// A revision no message asked for keeps the words, and is no delivery of a message.
	other := budgetAs(saidElsewhere, readBudget)
	far, err := b.store.Generate(ctx, other, Conversation{SessionID: "session-2"})
	if err != nil {
		t.Fatalf("Generate in another conversation: %v", err)
	}
	ofFar, err := b.store.Revise(ctx, far.ID, changeTwo)
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	askedIn(t, ctx, b, ofFar.ID, other)
	if kept := optionsOf(keptOf(t, ctx, b, ofFar.ID)); kept.UserText != saidElsewhere || kept.MessageID != "" || kept.Change != "" || kept.Step {
		t.Fatalf("what is kept with the revision no message asked for: %+v", kept)
	}

	// The first version is as it was asked, and nobody else is answered a revision of it.
	askedIn(t, ctx, b, first.ID, asked)
	if _, err := b.store.ReviseIn(asOf(t, mate), first.ID, changeTwo, inTurn("session-1", "message-2")); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate was answered the revision: %v; want forbidden", err)
	}
	if _, err := b.store.ReviseIn(permission.WithIdentity(t.Context(), owner, "tenant-2"), first.ID, changeTwo, inTurn("session-1", "message-2")); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("another team was answered the revision: %v; want not found", err)
	}

	// The family is four versions, each asked in the first version's words.
	versions, err := b.store.Versions(ctx, step.ID)
	if err != nil || len(versions) != 4 {
		t.Fatalf("the versions: %+v, %v", versions, err)
	}
	for _, version := range versions {
		askedIn(t, ctx, b, version.ID, asked)
		if version.Request != readBudget {
			t.Fatalf("the version %s is told of as asked in %q", version.ID, version.Request)
		}
	}
	if len(chat.shown) != 6 {
		t.Fatalf("the model was shown %d asks; want one for the document, three revisions and another document with its revision", len(chat.shown))
	}
}

// A revision that failed and is asked for again is made as the document is,
// to the words of its first version, as a version of the attempt that failed.
func TestADocumentMadeAgainAfterAFailedRevisionIsAskedForInTheWordsOfTheFirstVersion(t *testing.T) {
	b, chat := openShown(t, sheetAnswer, "改不了。", "还是改不了。", "第三次也不行。", sheetAnswer)
	ctx := asOf(t, owner)
	asked := budgetAs(saidBudget, readBudget)
	first, err := b.store.Generate(ctx, asked, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	failed, fresh, err := b.store.RegisterRevision(ctx, first.ID, changeTwo, keyed("request-0001"))
	if err != nil || !fresh {
		t.Fatalf("register the revision: fresh %v, %+v, %v", fresh, failed, err)
	}
	if err := b.store.RunRevision(ctx, failed.ID, changeTwo); err == nil {
		t.Fatal("a revision nobody answered was made")
	}
	askedIn(t, ctx, b, failed.ID, asked)

	again, fresh, err := b.store.RegisterAgain(ctx, failed.ID, Conversation{})
	if err != nil || !fresh || again.ParentID != failed.ID {
		t.Fatalf("register the remake: fresh %v, %+v, %v", fresh, again, err)
	}
	askedIn(t, ctx, b, again.ID, asked)
	if err := b.store.Run(ctx, again.ID); err != nil {
		t.Fatalf("make the remake: %v", err)
	}
	shownFirst(t, chat, 4, saidBudget)

	// The attempt that failed keeps its place with why, and its words.
	if kept, err := b.store.Get(ctx, failed.ID); err != nil || kept.Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("the revision that failed: %+v, %v", kept, err)
	}
	askedIn(t, ctx, b, failed.ID, asked)
}

// A document made of text a caller already had keeps what the user asked for
// in the user's own words apart from the text: the text is still the document
// and what it is told by, the words are kept with the row and are put neither
// in place of the text nor into what the caller is told. No model is asked,
// the words do not tell the same message's document apart from itself, and a
// caller that hands no words has the document kept as it was before.
func TestATextDocumentKeepsTheWordsItWasAskedForApartFromTheText(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	const draft, said = "# 第一节\n\n正文一\n\n---\n\n## 第二节\n\n正文二", "把刚才讨论的试点情况整理成一份演示文稿"
	in := inTurn("session-1", "message-1")
	first, err := b.store.Write(ctx, docgen.Input{Text: draft, Format: docgen.FormatPPTX, Request: said}, in)
	if err != nil || first.Status != entity.GeneratedDocumentStatusReady || first.Request != draft || first.Filename != "第一节.pptx" {
		t.Fatalf("the document made of the text: %+v, %v", first, err)
	}
	kept := keptOf(t, ctx, b, first.ID)
	if with := optionsOf(kept); with.UserText != said || with.Made != writtenFromText || with.Change != "" || with.MessageID != "message-1" {
		t.Fatalf("what is kept with the document: %+v", with)
	}
	if kept.Request != draft {
		t.Fatalf("the document's request is %q; want the text alone, the words apart", kept.Request)
	}
	askedIn(t, ctx, b, first.ID, docgen.Request{UserText: said, Text: draft})
	if told, err := json.Marshal(first); err != nil || strings.Contains(string(told), said) {
		t.Fatalf("the document is told with the user's words in it: %s, %v", told, err)
	}
	if _, err := b.store.Get(asOf(t, mate), first.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate read the document: %v", err)
	}

	// Asked for again by the same message, it is the same document.
	again, err := b.store.Write(ctx, docgen.Input{Text: draft, Format: docgen.FormatPPTX, Request: said}, in)
	if err != nil || again.ID != first.ID {
		t.Fatalf("asked for again by the same message: %+v, %v", again, err)
	}
	if _, total, err := b.store.List(ctx, "session-1", 1, 10); err != nil || total != 1 {
		t.Fatalf("the message made %d documents, %v", total, err)
	}

	// A caller that has no words has the document kept as it was before.
	bare, err := b.store.Write(ctx, docgen.Input{Text: draft, Format: docgen.FormatPPTX}, Conversation{})
	if err != nil {
		t.Fatalf("Write without the words: %v", err)
	}
	askedIn(t, ctx, b, bare.ID, docgen.Request{Text: draft})
	if b.models.writer.asks != 0 {
		t.Fatalf("a model was asked %d times for text a caller already had", b.models.writer.asks)
	}
}

// A document asked for with the user's words joined into its request after a
// mark, which is how a caller that has no field of its own hands them, is
// made, made again and revised by the words after the mark, as it was. So is
// one asked for with the words both apart and joined. The register keeps each
// as it was given and gives it back as it kept it. One asked for by a reading
// alone is made to the reading.
func TestADocumentAskedForWithItsWordsJoinedIntoItsRequestIsStillMadeByThem(t *testing.T) {
	const joinedBy = "\n\n（用户本轮原话。与上面的归纳不一致时，以用户原话为准）"
	for _, tc := range []struct {
		name    string
		request docgen.Request
		by      string
	}{
		{"the words joined into the request", budgetAs("", readBudget+joinedBy+saidBudget), saidBudget},
		{"the words apart and joined", budgetAs(saidBudget, readBudget+joinedBy+saidBudget), saidBudget},
		{"the reading alone", budgetAs("", readOtherwise), readOtherwise},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, chat := openShown(t, sheetAnswer, sheetChanged, sheetAnswer)
			ctx := asOf(t, owner)
			row, fresh, err := b.store.Register(ctx, tc.request, Conversation{SessionID: "session-1"})
			if err != nil || !fresh {
				t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
			}
			if err := b.store.Run(ctx, row.ID); err != nil {
				t.Fatalf("make the document: %v", err)
			}
			shownFirst(t, chat, 0, tc.by)
			askedIn(t, ctx, b, row.ID, tc.request)

			second, err := b.store.Revise(ctx, row.ID, changeTwo)
			if err != nil {
				t.Fatalf("Revise: %v", err)
			}
			if !strings.Contains(chat.shown[1], changeTwo) {
				t.Fatalf("the model was not shown the change:\n%s", chat.shown[1])
			}
			askedIn(t, ctx, b, second.ID, tc.request)

			b.clock = b.clock.Add(retention + time.Minute)
			if _, err := b.store.Expire(t.Context()); err != nil {
				t.Fatalf("Expire: %v", err)
			}
			again, fresh, err := b.store.RegisterAgain(ctx, row.ID, Conversation{})
			if err != nil || !fresh {
				t.Fatalf("register the remake: fresh %v, %+v, %v", fresh, again, err)
			}
			if err := b.store.Run(ctx, again.ID); err != nil {
				t.Fatalf("make the remake: %v", err)
			}
			shownFirst(t, chat, 2, tc.by)
			askedIn(t, ctx, b, again.ID, tc.request)
		})
	}
}

// A document with no name asked for it and no title of its own is named after
// what the user asked for, in the user's own words where the caller kept them;
// what the caller made of them names it only where the words were not kept, as
// before. A name asked for and the document's own title come first, and the
// name is made fit for a file as before. A document made of text a caller
// already had stays named after that text.
func TestADocumentWithNoTitleIsNamedAfterTheUsersWords(t *testing.T) {
	for _, c := range []struct {
		name    string
		request docgen.Request
		content *docgen.Content
		want    string
	}{
		{"the user's words before what was made of them", docgen.Request{UserText: "帮我写一份季度总结\n第二行不进文件名", Text: "写一份季度总结的文档"}, &docgen.Content{Format: docgen.FormatDOCX}, "帮我写一份季度总结.docx"},
		{"only what was made of them, as before", docgen.Request{Text: "写一份季度总结的文档"}, &docgen.Content{Format: docgen.FormatDOCX}, "写一份季度总结的文档.docx"},
		{"blank words are no words", docgen.Request{UserText: " \n ", Text: "写一份季度总结的文档"}, &docgen.Content{Format: docgen.FormatDOCX}, "写一份季度总结的文档.docx"},
		{"a name asked for comes first", docgen.Request{UserText: "帮我写一份季度总结", Text: "写一份季度总结的文档", Filename: "季度总结"}, &docgen.Content{Format: docgen.FormatDOCX}, "季度总结.docx"},
		{"the document's own title comes first", docgen.Request{UserText: "帮我写一份季度总结", Text: "写一份季度总结的文档"}, &docgen.Content{Format: docgen.FormatDOCX, Document: &docgen.Document{Title: "试点总结"}}, "试点总结.docx"},
		{"the words are made fit for a file", docgen.Request{UserText: "季:度?总结  *草稿*"}, &docgen.Content{Format: docgen.FormatDOCX}, "季_度_总结 草稿.docx"},
	} {
		if got := Filename(c.request, &docgen.Result{Content: c.content}); got != c.want {
			t.Errorf("%s: named %q, want %q", c.name, got, c.want)
		}
	}

	// Through the register: the words a document is kept with name it.
	b := open(t, &fakeChat{answers: []string{`{"blocks":[{"type":"h2","text":"试点背景"},{"type":"p","text":"正文，讲试点从哪里开始。"}]}`}}, nil)
	view, err := b.store.Generate(asOf(t, owner), docgen.Request{UserText: "帮我写一份试点总结的 Word 文档", Text: "写一份试点情况总结", Format: docgen.FormatDOCX}, Conversation{SessionID: "session-1"})
	if err != nil || view.Filename != "帮我写一份试点总结的 Word 文档.docx" {
		t.Fatalf("the document as the register names it: %q, %+v, %v", view.Filename, view, err)
	}
}
