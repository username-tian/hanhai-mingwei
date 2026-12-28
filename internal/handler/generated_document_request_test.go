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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/docgen/progress"
	docgenstore "hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"
	"hanhai-mingwei/internal/service/file"
	"hanhai-mingwei/internal/storage"
)

// A request the routes are sent again, as a dropped connection or a second
// click makes necessary, is the document the first sending asked for, made or
// being made, and nothing is made twice.

// documentRequestKey is the key a client names a request with.
const documentRequestKey = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f"

// pausingWriter answers as the test wrote and, at the call named, only once
// the test lets it: a document is still being made when a request comes again.
type pausingWriter struct {
	documentWriter
	calls   atomic.Int32
	pauseAt int32
	arrived chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *pausingWriter) ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	if clientsvctest.PlanAsked(messages) {
		// A plan is answered at once: it is none of the calls the test counts,
		// so the call paused at is the one the test means.
		return w.documentWriter.ChatWithMessages(ctx, messages, config, usage)
	}
	if w.calls.Add(1) == w.pauseAt {
		w.once.Do(func() { close(w.arrived) })
		select {
		case <-w.release:
		case <-time.After(30 * time.Second):
			return nil, errors.New("the test did not let the model answer")
		}
	}
	return w.documentWriter.ChatWithMessages(ctx, messages, config, usage)
}

// pausingModels is a team whose only model is a pausing writer.
type pausingModels struct{ writer docgen.ChatModel }

func (s *pausingModels) Writer(context.Context, string) (docgen.ChatModel, error) {
	return s.writer, nil
}
func (s *pausingModels) Critic(context.Context) (docgen.ChatModel, error) {
	return nil, nil
}

// servedBy is the bench's routes served by a store that asks the models, and
// reads the chat sessions, the test gave.
func (b *documentBench) servedBy(team *pausingModels, chats generatedDocumentChatReader) {
	documents := docgenstore.New(7 * 24 * time.Hour).
		WithService(clientsvc.Default()).
		WithModels(team).
		WithObjects(func() storage.Storage { return b.objects })
	handler := NewGeneratedDocumentHandler(documents, file.NewFileService(nil), b.links).WithChatReader(chats)
	b.engine = gin.New()
	b.engine.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), b.who, documentsTeam))
		c.Next()
	})
	RegisterGeneratedDocumentRoutes(b.engine.Group("/api/v1"), handler)
}

// chatOfReply is a chat session whose one reply says reply, asked by the owner.
func chatOfReply(reply string) generatedDocumentChatReader {
	owner := documentsOwner
	return chatWordReaderFunc(func(_ context.Context, chatID, sessionID string) (*service.ChatSessionPayload, common.ErrorCode, error) {
		if chatID != "chat-1" || sessionID != "session-1" {
			return nil, common.CodeNotFound, errors.New("the chat is not there")
		}
		return &service.ChatSessionPayload{
			ID: sessionID, ChatID: chatID, UserID: &owner, Source: entity.ChatSessionSourceNormal,
			Messages: []map[string]any{{"id": "reply-1", "role": "assistant", "content": reply}},
		}, common.CodeSuccess, nil
	})
}

// whenFailed reads a document until it has failed.
func (b *documentBench) whenFailed(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, view, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil)
		if view["status"] == entity.GeneratedDocumentStatusFailed {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("the document is still %v", view["status"])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// documentsIn is how many documents the register keeps for a conversation.
func documentsIn(t *testing.T, b *documentBench, sessionID string) int64 {
	t.Helper()
	var total int64
	if err := b.db.Model(&entity.GeneratedDocument{}).Where("session_id = ?", sessionID).Count(&total).Error; err != nil {
		t.Fatalf("count the documents: %v", err)
	}
	return total
}

// versionsOf is a document and each of its versions, as a client is answered
// them.
func versionsOf(t *testing.T, b *documentBench, id string) []map[string]any {
	t.Helper()
	_, _, versions := b.call(t, http.MethodGet, docgenstore.VersionsURL(id), nil)
	var answer versionsAnswer
	if err := json.Unmarshal(versions.Body.Bytes(), &answer); err != nil || versions.Code != http.StatusOK || answer.Code != common.CodeSuccess {
		t.Fatalf("the versions of %s: %d %s, %v", id, versions.Code, versions.Body.String(), err)
	}
	return answer.Data
}

// A revision a request names with a key is one version however many times the
// request is sent: sent again while the version is being made, or after it
// was made, the version is answered and nothing is made twice. Another key
// asks for another version, and so does a request that names no key or a key
// that is no name, as before. Nobody else is answered the version.
func TestARevisionARequestNamesWithAKeyIsOneVersionHoweverManyTimesTheRequestIsSent(t *testing.T) {
	const revised = `{"theme":"fresh","changes":"换了风格","deck":{"slides":[{"layout":"cover","title":"新的总结","lead":"导语"},{"title":"目标","bullets":["一","二"]}]}}`
	b := openDocuments(t)
	writer := &pausingWriter{
		documentWriter: documentWriter{answers: []string{deckAnswerOf(t), revised, revised, revised, revised, revised, revised, revised}},
		pauseAt:        2,
		arrived:        make(chan struct{}),
		release:        make(chan struct{}),
	}
	b.servedBy(&pausingModels{writer: writer}, nil)
	_, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份关于“企业知识库试点”的汇报 PPT。", "format": "pptx"})
	id := view["id"].(string)
	b.until(t, id, entity.GeneratedDocumentStatusReady)

	revise := func(body map[string]any) map[string]any {
		t.Helper()
		code, view, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", body)
		if code != common.CodeSuccess || view["id"] == "" || view["id"] == id {
			t.Fatalf("revise with %v: code %d, %v", body, code, view)
		}
		return view
	}
	named := revise(map[string]any{"feedback": "不好看", "request_key": documentRequestKey})

	// Sent again while the version is being made, it is that version.
	<-writer.arrived
	again := revise(map[string]any{"feedback": "不好看", "request_key": documentRequestKey})
	if again["id"] != named["id"] {
		t.Fatalf("sent again while being made: %v, want the version %v", again, named["id"])
	}
	close(writer.release)
	b.until(t, named["id"].(string), entity.GeneratedDocumentStatusReady)

	// Sent again after it was made, it is the version that was made.
	once := revise(map[string]any{"feedback": "不好看", "request_key": documentRequestKey})
	if once["id"] != named["id"] || once["status"] != entity.GeneratedDocumentStatusReady {
		t.Fatalf("sent again after it was made: %v, want the version %v ready", once, named["id"])
	}

	// Another key asks for another version of the same document.
	other := revise(map[string]any{"feedback": "不好看", "request_key": "request-0002"})
	if other["id"] == named["id"] {
		t.Fatalf("another key asked for the version the first key did: %v", other)
	}
	b.until(t, other["id"].(string), entity.GeneratedDocumentStatusReady)

	// A request that names no key, or a key that is no name, is a version each time, as before.
	made := []string{named["id"].(string), other["id"].(string)}
	for name, body := range map[string]map[string]any{
		"no key":                {"feedback": "不好看"},
		"a key that is no name": {"feedback": "不好看", "request_key": "short"},
	} {
		for count := 1; count <= 2; count++ {
			version := revise(body)
			for _, earlier := range made {
				if version["id"] == earlier {
					t.Fatalf("%s, the %d request: %v is a version made before", name, count, version)
				}
			}
			made = append(made, version["id"].(string))
			b.until(t, version["id"].(string), entity.GeneratedDocumentStatusReady)
		}
	}

	// Nobody else is answered the version, whoever's key it is named with.
	for _, who := range []string{documentsMate, documentsAdmin} {
		b.who = who
		if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", map[string]any{"feedback": "不好看", "request_key": documentRequestKey}); code != common.CodeForbidden {
			t.Fatalf("%s revised the document under the key: code %d, want forbidden", who, code)
		}
		if code, _, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id+"/versions", nil); code != common.CodeForbidden {
			t.Fatalf("%s read the document history: code %d, want forbidden", who, code)
		}
	}
	b.who = documentsOwner
	// The document has its six versions, and no more.
	if got := len(versionsOf(t, b, id)); got != 7 {
		t.Fatalf("the document and its versions are %d, want seven", got)
	}
}

// A remake a request names with a key is made once however many times the
// request is sent: sent again while the remake is being made, or after it was
// made, the remake is answered and nothing is made twice. Another key asks
// for another remake, and a request that names no key a remake each time, as
// before. The version that failed stays as it failed, and nobody else is
// answered the remake.
func TestARemakeARequestNamesWithAKeyIsMadeOnceHoweverManyTimesTheRequestIsSent(t *testing.T) {
	b := openDocuments(t)
	writer := &pausingWriter{
		documentWriter: documentWriter{answers: []string{"改不了。", "还是改不了。", "第三次也不行。", deckAnswerOf(t), deckAnswerOf(t), deckAnswerOf(t), deckAnswerOf(t)}},
		pauseAt:        4,
		arrived:        make(chan struct{}),
		release:        make(chan struct{}),
	}
	b.servedBy(&pausingModels{writer: writer}, nil)
	_, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份关于“企业知识库试点”的汇报 PPT。", "format": "pptx"})
	id := view["id"].(string)
	b.whenFailed(t, id)

	remake := func(body map[string]any) map[string]any {
		t.Helper()
		code, view, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/regenerate", body)
		if code != common.CodeSuccess || view["id"] == "" || view["id"] == id || view["parent_id"] != id {
			t.Fatalf("generate again with %v: code %d, %v", body, code, view)
		}
		return view
	}
	named := remake(map[string]any{"request_key": documentRequestKey})

	// Sent again while the remake is being made, it is that remake.
	<-writer.arrived
	again := remake(map[string]any{"request_key": documentRequestKey})
	if again["id"] != named["id"] {
		t.Fatalf("sent again while being made: %v, want the remake %v", again, named["id"])
	}
	close(writer.release)
	b.until(t, named["id"].(string), entity.GeneratedDocumentStatusReady)

	// Sent again after it was made, it is the remake that was made.
	once := remake(map[string]any{"request_key": documentRequestKey})
	if once["id"] != named["id"] || once["status"] != entity.GeneratedDocumentStatusReady {
		t.Fatalf("sent again after it was made: %v, want the remake %v ready", once, named["id"])
	}

	// Another key asks for another remake.
	other := remake(map[string]any{"request_key": "request-0002"})
	if other["id"] == named["id"] {
		t.Fatalf("another key asked for the remake the first key did: %v", other)
	}
	b.until(t, other["id"].(string), entity.GeneratedDocumentStatusReady)

	// A request that names no key is a remake each time, as before.
	made := []string{named["id"].(string), other["id"].(string)}
	for count := 1; count <= 2; count++ {
		plain := remake(nil)
		for _, earlier := range made {
			if plain["id"] == earlier {
				t.Fatalf("the %d request no key names: %v is a remake made before", count, plain)
			}
		}
		made = append(made, plain["id"].(string))
		b.until(t, plain["id"].(string), entity.GeneratedDocumentStatusReady)
	}

	// Nobody else is answered the remake, whoever's key it is named with.
	b.who = documentsMate
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/regenerate", map[string]any{"request_key": documentRequestKey}); code != common.CodeForbidden {
		t.Fatalf("a teammate generated it again under the key: code %d, want forbidden", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil); code != common.CodeForbidden {
		t.Fatalf("a teammate read the failed version: code %d, want forbidden", code)
	}
	b.who = documentsOwner
	// The version that failed stays as it failed.
	if code, failed, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil); code != common.CodeSuccess || failed["status"] != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("the version that failed was changed: %v", failed)
	}
}

// The Word of a reply is made once however many times the reply is asked for
// it: asked again while it is being made, or after it was made, the Word is
// answered and nothing is made twice. A reply answered again is a Word of its
// own, and only who asked the reply gets one.
func TestTheWordOfAReplyIsMadeOnceHoweverManyTimesTheReplyIsAskedForIt(t *testing.T) {
	const word = `{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"},{"type":"quote","text":"小步快跑。"}]}`
	b := openDocuments(t)
	writer := &pausingWriter{
		documentWriter: documentWriter{answers: []string{word}},
		pauseAt:        1,
		arrived:        make(chan struct{}),
		release:        make(chan struct{}),
	}
	b.servedBy(&pausingModels{writer: writer}, chatOfReply("试点要在三个月内铺开。"))
	asked := map[string]any{"chat_id": "chat-1", "session_id": "session-1", "message_id": "reply-1"}
	ask := func(body map[string]any) map[string]any {
		t.Helper()
		code, view, _ := b.call(t, http.MethodPost, docgenstore.Route+"/from-chat", body)
		if code != common.CodeSuccess || view["id"] == "" {
			t.Fatalf("ask for the Word with %v: code %d, %v", body, code, view)
		}
		return view
	}
	first := ask(asked)

	// Asked again while the Word is being made, it is that Word.
	<-writer.arrived
	again := ask(asked)
	if again["id"] != first["id"] {
		t.Fatalf("asked again while being made: %v, want the Word %v", again, first["id"])
	}
	close(writer.release)
	b.until(t, first["id"].(string), entity.GeneratedDocumentStatusReady)

	// Asked again after it was made, it is the Word that was made.
	once := ask(asked)
	if once["id"] != first["id"] || once["status"] != entity.GeneratedDocumentStatusReady {
		t.Fatalf("asked again after it was made: %v, want the Word %v ready", once, first["id"])
	}

	// A reply answered again is a Word of its own.
	answered := &pausingWriter{documentWriter: documentWriter{answers: []string{word}}, arrived: make(chan struct{}), release: make(chan struct{})}
	b.servedBy(&pausingModels{writer: answered}, chatOfReply("试点改为先在两个部门铺开。"))
	other := ask(asked)
	if other["id"] == first["id"] {
		t.Fatalf("the reply answered again was answered the Word of what it said before: %v", other)
	}
	b.until(t, other["id"].(string), entity.GeneratedDocumentStatusReady)

	// Only who asked the reply is answered a Word, and only for a reply that is there.
	b.who = documentsMate
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/from-chat", asked); code != common.CodeNotFound {
		t.Fatalf("a teammate was answered the Word of another's reply: code %d, want not found", code)
	}
	b.who = documentsOwner
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/from-chat", map[string]any{"chat_id": "chat-1", "session_id": "session-1", "message_id": "reply-9"}); code != common.CodeNotFound {
		t.Fatalf("a reply that is not there was answered a Word: code %d, want not found", code)
	}
	// The conversation has the two Words, and no more.
	if got := documentsIn(t, b, "session-1"); got != 2 {
		t.Fatalf("the conversation has %d documents, want two", got)
	}
}

// A version of a reply's Word that a route was asked for, as a revision named
// with a key is, is told of under the reply, as the Word's first version is: a
// page that comes back finds the document under the turn, newest version
// first. It is still no task of the reply: the key tells the request apart.
func TestAVersionOfARepliesWordARouteAskedForIsToldOfAsTheRepliesWord(t *testing.T) {
	const (
		word = `{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"},{"type":"quote","text":"小步快跑。"}]}`
		cut  = `{"changes":"精简了第二段","edits":[{"index":2,"blocks":[{"type":"p","text":"精简后的正文。"}]}]}`
	)
	b := openDocuments(t)
	writer := &pausingWriter{documentWriter: documentWriter{answers: []string{word, cut}}, arrived: make(chan struct{}), release: make(chan struct{})}
	b.servedBy(&pausingModels{writer: writer}, chatOfReply("试点要在三个月内铺开。"))
	code, first, _ := b.call(t, http.MethodPost, docgenstore.Route+"/from-chat", map[string]any{"chat_id": "chat-1", "session_id": "session-1", "message_id": "reply-1"})
	if code != common.CodeSuccess || first["message_id"] != "reply-1" {
		t.Fatalf("ask for the Word of the reply: code %d, %v", code, first)
	}
	id := first["id"].(string)
	b.until(t, id, entity.GeneratedDocumentStatusReady)

	revise := func(body map[string]any) (common.ErrorCode, map[string]any) {
		code, view, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", body)
		return code, view
	}
	code, revised := revise(map[string]any{"feedback": "第二段精简一些", "request_key": documentRequestKey})
	if code != common.CodeSuccess || revised["parent_id"] != id || revised["id"] == id {
		t.Fatalf("revise the Word with a key: code %d, %v", code, revised)
	}
	made := b.until(t, revised["id"].(string), entity.GeneratedDocumentStatusReady)
	if made["message_id"] != "reply-1" || made["family_id"] != id {
		t.Fatalf("the version made is told of under %v of the family %v, want the reply and the Word: %v", made["message_id"], made["family_id"], made)
	}
	// The key still tells the request apart: sent again, it is that version.
	if code, again := revise(map[string]any{"feedback": "第二段精简一些", "request_key": documentRequestKey}); code != common.CodeSuccess || again["id"] != revised["id"] {
		t.Fatalf("the key sent again: code %d, %v, want the version %v", code, again, revised["id"])
	}
	// What the conversation holds, and the versions of the Word, are each told of under the reply.
	for _, path := range []string{docgenstore.Route + "?session_id=session-1", docgenstore.VersionsURL(id)} {
		rows := rowsOf(t, b, path)
		if len(rows) != 2 {
			t.Fatalf("%d documents at %s, want the Word and its version: %v", len(rows), path, rows)
		}
		for _, row := range rows {
			if row["message_id"] != "reply-1" {
				t.Fatalf("a document of the reply at %s is told of under %v: %v", path, row["message_id"], row)
			}
		}
	}
}

// A document is told of its steps as they are kept, through the routes a page
// reads. While it is being made its status is running and, where a step began,
// the stage told of is the last step kept; once it is kept it is in no step,
// and the last step told of is the register's own. A document a request
// started is the task of no message.
func TestADocumentIsToldOfItsStepsAsTheyAreKept(t *testing.T) {
	writer := &pausingWriter{documentWriter: documentWriter{answers: []string{deckAnswerOf(t)}}, pauseAt: 1, arrived: make(chan struct{}), release: make(chan struct{})}
	b := openDocuments(t)
	b.servedBy(&pausingModels{writer: writer}, nil)
	code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份关于“企业知识库试点”的汇报 PPT。", "format": "pptx"})
	if code != common.CodeSuccess || view["status"] != entity.GeneratedDocumentStatusPending {
		t.Fatalf("start the document: code %d, %v", code, view)
	}
	id := view["id"].(string)
	if _, told := view["message_id"]; told {
		t.Fatalf("a document a request started is told to be the task of a message: %v", view)
	}

	// The page reads the document while the model is being asked.
	<-writer.arrived
	_, told, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil)
	if told["status"] != entity.GeneratedDocumentStatusRunning {
		t.Fatalf("the document while the model is being asked: %v", told)
	}
	// The stage told of is the last step kept, and no step is told of that is not kept.
	steps, _ := told["steps"].([]any)
	if stage, has := told["stage"]; has {
		if stage == "" || len(steps) == 0 {
			t.Fatalf("a stage is told of that no step kept: %v", told)
		}
		if last, _ := steps[len(steps)-1].(map[string]any); last["stage"] != stage {
			t.Fatalf("the stage told of is not the last step kept: %v", told)
		}
	} else if len(steps) != 0 {
		t.Fatalf("steps are kept and no stage is told of while the document is being made: %v", told)
	}

	close(writer.release)
	done := b.until(t, id, entity.GeneratedDocumentStatusReady)
	if _, has := done["stage"]; has {
		t.Fatalf("a document that is kept is told to be in a step: %v", done)
	}
	steps, _ = done["steps"].([]any)
	if len(steps) == 0 {
		t.Fatalf("a document that is kept is told of no step: %v", done)
	}
	if last, _ := steps[len(steps)-1].(map[string]any); last["stage"] != string(progress.Saving) {
		t.Fatalf("the last step told of is not the register's own: %v", done)
	}
}

// The pipeline has a document planned before it is written wherever the
// request names a number of pages. Through the routes the planning ask takes
// none of the answers the test wrote and is none of the calls a test counts:
// the document comes out as scripted, with its plan had.
func TestAPlanningAskTakesNoneOfTheAnswersTheTestWrote(t *testing.T) {
	writer := &pausingWriter{documentWriter: documentWriter{answers: []string{deckAnswerOf(t)}}}
	b := openDocuments(t)
	b.servedBy(&pausingModels{writer: writer}, nil)
	code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份关于“企业知识库试点”的汇报 PPT，正好 10 页。", "format": "pptx"})
	if code != common.CodeSuccess || view["status"] != entity.GeneratedDocumentStatusPending {
		t.Fatalf("start the document: code %d, %v", code, view)
	}
	done := b.until(t, view["id"].(string), entity.GeneratedDocumentStatusReady)
	notes, _ := done["notes"].([]any)
	for _, note := range notes {
		if said, _ := note.(string); strings.Contains(said, "逐页计划没有做成") {
			t.Fatalf("the plan was not had, and the deck was delivered without it: %v", notes)
		}
	}
	if writer.calls.Load() != 1 {
		t.Fatalf("the model was called %d times for what the test wrote an answer; want once", writer.calls.Load())
	}
}

// Another Word of a reply is asked for on purpose, with a key: it is the next
// version of the reply's Word, in the reply's one document, and the Word made
// before is left as it was. Sent again with the same key, while the version is
// being made or after it was made, the version is answered and nothing is made
// twice. Another key asks for another version. The reply asked for without a
// key, or with a key that is no key, still has the Word it had. A reply that
// has no Word yet is answered no other, and neither is anybody else.
func TestAnotherWordOfAReplyARequestNamesWithAKeyIsOneVersionHoweverManyTimesTheRequestIsSent(t *testing.T) {
	const word = `{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"},{"type":"quote","text":"小步快跑。"}]}`
	const another = `{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，这一份是另起的。"},{"type":"quote","text":"小步快跑。"}]}`
	b := openDocuments(t)
	writer := &pausingWriter{
		documentWriter: documentWriter{answers: []string{word, another, another}},
		pauseAt:        2,
		arrived:        make(chan struct{}),
		release:        make(chan struct{}),
	}
	b.servedBy(&pausingModels{writer: writer}, chatOfReply("试点要在三个月内铺开。"))
	asked := map[string]any{"chat_id": "chat-1", "session_id": "session-1", "message_id": "reply-1"}
	onPurpose := func(key string) map[string]any {
		return map[string]any{"chat_id": "chat-1", "session_id": "session-1", "message_id": "reply-1", "request_key": key}
	}
	ask := func(body map[string]any) (common.ErrorCode, map[string]any, *httptest.ResponseRecorder) {
		t.Helper()
		return b.call(t, http.MethodPost, docgenstore.Route+"/from-chat", body)
	}

	// The reply's Word.
	code, first, _ := ask(asked)
	if code != common.CodeSuccess || first["id"] == "" {
		t.Fatalf("ask for the Word: code %d, %v", code, first)
	}
	firstID := first["id"].(string)
	b.until(t, firstID, entity.GeneratedDocumentStatusReady)
	before := blocksOf(t, b, firstID)

	// Asked for again on purpose: another Word, a version of the first.
	code, again, _ := ask(onPurpose(documentRequestKey))
	if code != common.CodeSuccess || again["id"] == firstID || again["parent_id"] != firstID || again["message_id"] != "reply-1" || again["session_id"] != "session-1" {
		t.Fatalf("asked for again on purpose: code %d, %v", code, again)
	}
	againID := again["id"].(string)

	// Sent again while the version is being made, it is that version.
	<-writer.arrived
	if _, same, _ := ask(onPurpose(documentRequestKey)); same["id"] != againID || writer.calls.Load() != 2 {
		t.Fatalf("sent again while being made: %v; the model was called %d times, want twice", same, writer.calls.Load())
	}
	close(writer.release)
	if made := b.until(t, againID, entity.GeneratedDocumentStatusReady); made["parent_id"] != firstID {
		t.Fatalf("the version made again on purpose: %v", made)
	}
	// The Word made before is as it was, and the new one is its own.
	if got := blocksOf(t, b, firstID); got != before {
		t.Fatalf("the Word made before was changed: %s, was %s", got, before)
	}
	if got := blocksOf(t, b, againID); got == before || !strings.Contains(got, "另起的") {
		t.Fatalf("the Word asked for again on purpose is not its own: %s", got)
	}

	// Sent again after it was made, it is that version.
	if _, once, _ := ask(onPurpose(documentRequestKey)); once["id"] != againID || once["status"] != entity.GeneratedDocumentStatusReady {
		t.Fatalf("sent again after it was made: %v, want the version %s ready", once, againID)
	}
	// The reply asked for without a key, or with a key that is no key, still has the Word it had.
	for name, body := range map[string]map[string]any{"without a key": asked, "with a key that is no key": onPurpose("short")} {
		if code, same, _ := ask(body); code != common.CodeSuccess || same["id"] != firstID {
			t.Fatalf("asked %s: code %d, %v; want the Word %s", name, code, same, firstID)
		}
	}

	// Another key asks for another version.
	code, third, _ := ask(onPurpose("another-0002"))
	if code != common.CodeSuccess || third["id"] == firstID || third["id"] == againID || third["parent_id"] != firstID {
		t.Fatalf("asked for again with another key: code %d, %v", code, third)
	}
	thirdID := third["id"].(string)
	b.until(t, thirdID, entity.GeneratedDocumentStatusReady)

	// The three are the one document: its versions, oldest first, and one card in the conversation.
	versions := versionsOf(t, b, thirdID)
	if len(versions) != 3 || versions[0]["id"] != firstID || versions[1]["id"] != againID || versions[2]["id"] != thirdID || versions[2]["family_id"] != firstID {
		t.Fatalf("the versions of the reply's Word: %v", versions)
	}
	_, _, listed := b.call(t, http.MethodGet, docgenstore.Route+"?session_id=session-1", nil)
	var documents []map[string]any
	if err := json.Unmarshal(listed.Body.Bytes(), &struct {
		Data *[]map[string]any `json:"data"`
	}{&documents}); err != nil || len(documents) != 3 {
		t.Fatalf("the conversation's documents: %d %s, %v", listed.Code, listed.Body.String(), err)
	}
	for _, document := range documents {
		if document["family_id"] != firstID {
			t.Fatalf("a version of the reply's Word is a card of its own: %v", document)
		}
	}
	// Each version downloads as a Word of its own.
	for _, version := range []string{firstID, againID, thirdID} {
		_, _, download := b.call(t, http.MethodGet, docgenstore.DownloadURL(version), nil)
		if download.Code != http.StatusOK || download.Body.Len() == 0 || !strings.Contains(download.Header().Get("Content-Disposition"), ".docx") {
			t.Fatalf("the download of the version %s: %d %s", version, download.Code, download.Header())
		}
	}
	// Two more Words were made, one for each key.
	if writer.calls.Load() != 3 {
		t.Fatalf("the model was called %d times, want once for the Word and once for each key", writer.calls.Load())
	}

	// A reply that has no Word yet is answered no other: nothing is made for the key.
	unasked := &pausingWriter{documentWriter: documentWriter{answers: []string{word}}, arrived: make(chan struct{}), release: make(chan struct{})}
	b.servedBy(&pausingModels{writer: unasked}, chatOfReply("试点改为先在两个部门铺开。"))
	if code, refused, _ := ask(onPurpose("another-0003")); code != common.CodeNotFound {
		t.Fatalf("a reply that has no Word was answered another: code %d, %v", code, refused)
	}
	if unasked.calls.Load() != 0 || documentsIn(t, b, "session-1") != 3 {
		t.Fatalf("the model was called %d times and the conversation has %d documents; want none and three", unasked.calls.Load(), documentsIn(t, b, "session-1"))
	}
	// Asked for as any reply is, it has its first Word, a document of its own.
	code, own, _ := ask(asked)
	if code != common.CodeSuccess || own["id"] == "" || own["parent_id"] != nil {
		t.Fatalf("the reply's own first Word: code %d, %v", code, own)
	}
	b.until(t, own["id"].(string), entity.GeneratedDocumentStatusReady)

	// Nobody else is answered another Word of the reply, whoever's key it is named with.
	b.who = documentsMate
	for name, body := range map[string]map[string]any{"without a key": asked, "on purpose": onPurpose(documentRequestKey)} {
		if code, _, _ := ask(body); code != common.CodeNotFound {
			t.Fatalf("a teammate asked for the Word %s: code %d, want not found", name, code)
		}
	}
}
