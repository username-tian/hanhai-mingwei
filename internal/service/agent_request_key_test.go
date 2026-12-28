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
//

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
)

// A turn is told by a key only when the key is a name a turn can be told by.
// Anything else names no request, and the client is answered as before.
func TestATurnIsToldByARequestKeyOnlyWhenTheKeyNameOne(t *testing.T) {
	for _, tried := range []struct{ key, want string }{
		{"3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f"},
		{"request_0001", "request_0001"},
		{"  abcdefgh  ", "abcdefgh"},
		{strings.Repeat("a", 64), strings.Repeat("a", 64)},
		{"", ""},
		{"short", ""},
		{"has spaces in it", ""},
		{"键里有汉字", ""},
		{strings.Repeat("a", 65), ""},
	} {
		if got := AgentRequestKey(tried.key); got != tried.want {
			t.Errorf("AgentRequestKey(%q) = %q, want %q", tried.key, got, tried.want)
		}
	}
}

// keyedAnswer is a canvas whose only node answers with what it was asked.
func keyedAnswer(component string) entity.JSONMap {
	return entity.JSONMap{"components": map[string]any{
		"begin_0":   map[string]any{"obj": map[string]any{"component_name": "Begin", "params": map[string]any{}}, "downstream": []any{"message_0"}},
		"message_0": map[string]any{"obj": map[string]any{"component_name": component, "params": map[string]any{"text": "answer {{sys.query}}"}}, "upstream": []any{"begin_0"}},
	}, "path": []any{"begin_0", "message_0"}}
}

// turnBench is a canvas a conversation is open over.
type turnBench struct {
	t   *testing.T
	db  *gorm.DB
	svc *AgentService
}

// newTurnBench stands a canvas up for a user and opens "session-key" over it.
func newTurnBench(t *testing.T, canvasID, userID string, dsl entity.JSONMap) *turnBench {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	b := &turnBench{t: t, db: db, svc: NewAgentService()}
	b.addCanvas(canvasID, userID, dsl)
	b.addSession(canvasID, userID, "session-key")
	return b
}

func (b *turnBench) addCanvas(canvasID, userID string, dsl entity.JSONMap) {
	b.t.Helper()
	if err := b.db.Create(&entity.UserCanvas{ID: canvasID, UserID: userID, DSL: dsl}).Error; err != nil {
		b.t.Fatalf("store the canvas %s: %v", canvasID, err)
	}
}

func (b *turnBench) addSession(canvasID, userID, sessionID string) {
	b.t.Helper()
	if err := dao.NewAPI4ConversationDAO().Create(b.t.Context(), b.db, &entity.API4Conversation{
		ID: sessionID, DialogID: canvasID, UserID: userID, Message: json.RawMessage(`[]`),
	}); err != nil {
		b.t.Fatalf("create the conversation %s: %v", sessionID, err)
	}
}

// as is a context of a user of the team the canvas stands in.
func (b *turnBench) as(userID string) context.Context {
	b.t.Helper()
	return serviceTestContext(b.t, userID, "user-1")
}

// sending is one sending of a request, and the stream it got back.
type sending struct {
	events []canvas.RunEvent
	err    error
}

// send asks a question in a session, naming the request with its key when it
// has one, and reads the whole stream. A sending carries the uploads given,
// and none where none are.
func (b *turnBench) send(ctx context.Context, canvasID, sessionID, question, key string, uploads ...[]map[string]interface{}) sending {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if key != "" {
		ctx = WithAgentRequestKey(ctx, key)
	}
	var files []map[string]interface{}
	if len(uploads) > 0 {
		files = uploads[0]
	}
	events, err := b.svc.RunAgent(ctx, canvasID, sessionID, "", question, files)
	got := sending{err: err}
	if err != nil {
		return got
	}
	for event := range events {
		got.events = append(got.events, event)
	}
	return got
}

// kindsOf is the kinds of the frames of a stream, in order.
func kindsOf(events []canvas.RunEvent) []string {
	var kinds []string
	for _, event := range events {
		kinds = append(kinds, event.Type)
	}
	return kinds
}

// ran is whether making the turn went through the canvas: a run starts the
// workflow and finishes nodes, and the giving back of a kept answer does not.
func (got sending) ran() bool {
	for _, kind := range kindsOf(got.events) {
		if kind == "workflow_started" || kind == "node_started" || kind == "node_finished" {
			return true
		}
	}
	return false
}

// failed is whether the making of the turn failed.
func (got sending) failed() bool {
	if got.err != nil {
		return true
	}
	for _, kind := range kindsOf(got.events) {
		if kind == "error" {
			return true
		}
	}
	return false
}

// said is what the stream said outside its thinking.
func (got sending) said() string {
	var said strings.Builder
	for _, event := range got.events {
		if event.Type != "message" {
			continue
		}
		var message canvas.MessageEvent
		if json.Unmarshal([]byte(event.Data), &message) == nil {
			said.WriteString(message.Content)
		}
	}
	return said.String()
}

// finished is the last frame of the stream that ended the workflow, as it
// was told.
func (got sending) finished() map[string]any {
	for index := len(got.events) - 1; index >= 0; index-- {
		if got.events[index].Type != "workflow_finished" {
			continue
		}
		var told map[string]any
		if json.Unmarshal([]byte(got.events[index].Data), &told) == nil {
			return told
		}
		return nil
	}
	return nil
}

func (b *turnBench) conversation(sessionID string) *entity.API4Conversation {
	b.t.Helper()
	conversation, err := dao.NewAPI4ConversationDAO().GetByID(b.t.Context(), b.db, sessionID, dao.ConversationHistoryOptions{IncludeReference: true})
	if err != nil || conversation == nil {
		b.t.Fatalf("reload the conversation %s: %v", sessionID, err)
	}
	return conversation
}

// history is what a conversation holds, as its history tells of it.
func (b *turnBench) history(sessionID string) []map[string]interface{} {
	b.t.Helper()
	return parseMessages(b.conversation(sessionID).Message)
}

// kept is what a conversation keeps of itself: its history, its round and
// what failed in it.
func (b *turnBench) kept(sessionID string) string {
	b.t.Helper()
	conversation := b.conversation(sessionID)
	told, err := json.Marshal(parseMessages(conversation.Message))
	if err != nil {
		b.t.Fatalf("tell the history of %s: %v", sessionID, err)
	}
	return fmt.Sprintf("round %d, failed %v, history %s", conversation.Round, conversation.Errors, told)
}

// conversations is the ids of the conversations a user has on a canvas.
func (b *turnBench) conversations(userID, canvasID string) []string {
	b.t.Helper()
	var ids []string
	if err := b.db.Model(&entity.API4Conversation{}).Where("user_id = ? AND dialog_id = ?", userID, canvasID).
		Order("id").Pluck("id", &ids).Error; err != nil {
		b.t.Fatalf("read the conversations: %v", err)
	}
	return ids
}

// open is a request that names no conversation, as the boundary of a request
// hands it to the service: the conversation is told by the key, and named as
// the request's own.
func (b *turnBench) open(userID, canvasID, key string) (context.Context, string) {
	b.t.Helper()
	ctx := b.as(userID)
	sessionID := AgentSessionIDForRequest(ctx, canvasID, key)
	return WithAgentSessionID(ctx, sessionID), sessionID
}

// sameConversations is that a user's conversations on a canvas are the ones
// named, and no more.
func (b *turnBench) sameConversations(userID, canvasID string, ids ...string) bool {
	b.t.Helper()
	have := b.conversations(userID, canvasID)
	want := slices.Clone(ids)
	slices.Sort(have)
	slices.Sort(want)
	return slices.Equal(have, want)
}

// The conversation a request that names none opens is told by the key, and by
// the team, the user and the canvas that sent it: another key, canvas, user or
// team opens another conversation. A request that names no key a turn can be
// told by, or is sent by nobody, opens a conversation of the server's own.
func TestARequestNamedWithAKeyOpensOneConversationHoweverManyTimesItIsSent(t *testing.T) {
	const key = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f"
	opens := func(user, team, canvas, requestKey string) string {
		return AgentSessionIDForRequest(permission.WithIdentity(t.Context(), user, team), canvas, requestKey)
	}
	opened := opens("user-1", "team-1", "canvas-key", key)
	if len(opened) != len(common.GenerateToken()) {
		t.Fatalf("the conversation is named %q, not as long as the server names its own", opened)
	}
	for _, digit := range opened {
		if !(digit >= '0' && digit <= '9' || digit >= 'a' && digit <= 'f') {
			t.Fatalf("the conversation is named %q, want 32 hexadecimal digits", opened)
		}
	}
	if again := opens("user-1", "team-1", "canvas-key", key); again != opened {
		t.Fatalf("the request opens %q and then %q", opened, again)
	}
	for name, other := range map[string]string{
		"another key":    opens("user-1", "team-1", "canvas-key", "request-0002"),
		"another canvas": opens("user-1", "team-1", "canvas-mate", key),
		"another user":   opens("user-2", "team-1", "canvas-key", key),
		"another team":   opens("user-1", "team-2", "canvas-key", key),
	} {
		if other == opened {
			t.Fatalf("%s opens the conversation %q", name, opened)
		}
	}
	for name, requestKey := range map[string]string{"no key": "", "a key that is not a name": "short"} {
		if first, second := opens("user-1", "team-1", "canvas-key", requestKey), opens("user-1", "team-1", "canvas-key", requestKey); first == second {
			t.Fatalf("a request with %s opens the conversation %q twice", name, first)
		}
	}
	if first, second := AgentSessionIDForRequest(t.Context(), "canvas-key", key), AgentSessionIDForRequest(t.Context(), "canvas-key", key); first == second {
		t.Fatalf("a request sent by nobody opens the conversation %q twice", first)
	}
}

// A conversation a keyed request opens is the one the request is sent again
// into, though the client that sends it again never learned its id: answered,
// it is answered with what was kept, and nothing is made again. One
// conversation stands for the request. Another request opens another, and a
// request that names no key opens one of the server's own each time.
func TestAConversationARequestOpenedIsTheOneTheRequestIsSentAgainInto(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "请做一份汇报 PPT"
	before := b.conversations("user-1", "canvas-key")

	ctx, opened := b.open("user-1", "canvas-key", key)
	first := b.send(ctx, "canvas-key", opened, question, key)
	if !first.ran() || first.said() == "" || len(first.events) == 0 || first.events[0].SessionID != opened {
		t.Fatalf("the first sending was not answered in the conversation it opened: %v, %v", first.err, kindsOf(first.events))
	}
	messages := b.history(opened)
	answer, _ := messages[len(messages)-1]["content"].(string)
	kept := b.kept(opened)

	// The client never learned the id, so it sends the request again naming no conversation.
	ctx, again := b.open("user-1", "canvas-key", key)
	if again != opened {
		t.Fatalf("the request opens %q and then %q", opened, again)
	}
	resend := b.send(ctx, "canvas-key", again, question, key)
	if resend.err != nil || resend.ran() || resend.said() != answer {
		t.Fatalf("the request sent again was not answered with what was kept: %v, %v", resend.err, kindsOf(resend.events))
	}
	if got := b.kept(opened); got != kept {
		t.Fatalf("sending the request again changed what the conversation keeps:\nbefore %s\nafter  %s", kept, got)
	}
	if !b.sameConversations("user-1", "canvas-key", append(slices.Clone(before), opened)...) {
		t.Fatalf("the request sent twice left more than one conversation: %v", b.conversations("user-1", "canvas-key"))
	}

	// Another request opens another conversation, and is made there.
	otherContext, other := b.open("user-1", "canvas-key", "request-0002")
	if other == opened {
		t.Fatalf("another request opens the conversation %q", opened)
	}
	if made := b.send(otherContext, "canvas-key", other, question, "request-0002"); made.err != nil || !made.ran() || made.said() == "" {
		t.Fatalf("another request was not made in the conversation it opened: %v, %v", made.err, kindsOf(made.events))
	}

	// A request that names no key opens a conversation of the server's own, each time.
	for count := 1; count <= 2; count++ {
		if plain := b.send(b.as("user-1"), "canvas-key", "", question, ""); plain.err != nil || !plain.ran() || plain.said() == "" {
			t.Fatalf("a request without a key was not answered: %v, %v", plain.err, kindsOf(plain.events))
		}
	}
	have := b.conversations("user-1", "canvas-key")
	if len(have) != len(before)+4 {
		t.Fatalf("four requests left %d conversations besides the %d made before: %v", len(have)-len(before), len(before), have)
	}
}

// A conversation a request opened and left with its question alone, the making
// of the turn having failed or been cut off, is made in when the request is
// sent again, and no second conversation is opened for it.
func TestAConversationARequestLeftWithItsQuestionAloneIsMadeInWhenItIsSentAgain(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "request-cut-off", "请做一份汇报 PPT"
	before := b.conversations("user-1", "canvas-key")
	ctx, opened := b.open("user-1", "canvas-key", key)
	askedAt := float64(time.Now().Add(-time.Minute).Unix())
	if err := b.svc.createAgentRunSession(b.as("user-1"), opened, "canvas-key", nil, question); err != nil {
		t.Fatalf("open the conversation: %v", err)
	}
	if err := b.svc.persistAgentRunQuestion(b.as("user-1"), "canvas-key", opened, key, question, askedAt, nil); err != nil {
		t.Fatalf("store the question of the turn cut off: %v", err)
	}

	resend := b.send(ctx, "canvas-key", opened, question, key)
	if resend.err != nil || !resend.ran() || resend.said() == "" {
		t.Fatalf("the turn cut off was not made: %v, %v", resend.err, kindsOf(resend.events))
	}
	messages := b.history(opened)
	if len(messages) != 2 {
		t.Fatalf("the turn cut off and made again left %d messages: %v", len(messages), messages)
	}
	for index, role := range map[int]string{0: "user", 1: "assistant"} {
		if messages[index]["role"] != role || messages[index]["id"] != key {
			t.Fatalf("message %d is not the %s of the turn: %v", index, role, messages[index])
		}
	}
	if !b.sameConversations("user-1", "canvas-key", append(slices.Clone(before), opened)...) {
		t.Fatalf("sending the request again opened another conversation: %v", b.conversations("user-1", "canvas-key"))
	}
}

// A request a client names with a key is one turn, however many times the
// client sends it. Sent again with the same question once the turn was
// answered, it is answered with the answer the conversation keeps: the canvas
// is not run again, nothing is written again, and the turns made before stay
// as they were.
func TestARequestSentAgainWithTheKeyOfAnAnsweredTurnIsAnsweredWithWhatWasKept(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "请做一份汇报 PPT"

	// A turn made before the keyed one.
	if earlier := b.send(b.as("user-1"), "canvas-key", "session-key", "先问的一句", ""); !earlier.ran() || earlier.said() == "" {
		t.Fatalf("the turn made before was not answered: %v, %v", earlier.err, kindsOf(earlier.events))
	}
	first := b.send(b.as("user-1"), "canvas-key", "session-key", question, key)
	if !first.ran() || first.said() == "" || first.finished() == nil {
		t.Fatalf("the first sending was not answered: %v, %v", first.err, kindsOf(first.events))
	}
	messages := b.history("session-key")
	if len(messages) != 4 || messages[2]["id"] != key || messages[3]["id"] != key {
		t.Fatalf("the turns made: %v", messages)
	}
	answer, _ := messages[3]["content"].(string)
	if answer == "" {
		t.Fatalf("the answer the conversation keeps: %v", messages[3])
	}
	kept := b.kept("session-key")

	for count := 2; count <= 3; count++ {
		again := b.send(b.as("user-1"), "canvas-key", "session-key", question, key)
		if again.err != nil {
			t.Fatalf("sending %d: %v", count, again.err)
		}
		if again.ran() {
			t.Fatalf("sending %d ran the canvas again: %v", count, kindsOf(again.events))
		}
		if ended := again.finished(); again.said() != answer || ended == nil || ended["restored"] != true || ended["outputs"] != answer {
			t.Fatalf("sending %d was not answered with the answer kept: said %q, ended %v", count, again.said(), ended)
		}
		if got := b.kept("session-key"); got != kept {
			t.Fatalf("sending %d changed what the conversation keeps:\nbefore %s\nafter  %s", count, kept, got)
		}
	}
}

// A request whose turn was cut off after its question was stored, so that
// nothing answered it, is made when it is sent again with the same key: the
// question kept is not stored again, and the answer stands in the place the
// question reserved.
func TestARequestSentAgainWithTheKeyOfATurnNothingAnsweredIsMadeWhereItsQuestionWaited(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "request-cut-off", "请做一份汇报 PPT"
	askedAt := float64(time.Now().Add(-time.Minute).Unix())
	if err := b.svc.persistAgentRunQuestion(b.as("user-1"), "canvas-key", "session-key", key, question, askedAt, nil); err != nil {
		t.Fatalf("store the question of the turn cut off: %v", err)
	}

	again := b.send(b.as("user-1"), "canvas-key", "session-key", question, key)
	if again.err != nil || !again.ran() || again.said() == "" {
		t.Fatalf("the turn cut off was not made: %v, %v", again.err, kindsOf(again.events))
	}
	messages := b.history("session-key")
	if len(messages) != 2 {
		t.Fatalf("the turn cut off and made again left %d messages: %v", len(messages), messages)
	}
	for index, role := range map[int]string{0: "user", 1: "assistant"} {
		if messages[index]["role"] != role || messages[index]["id"] != key {
			t.Fatalf("message %d is not the %s of the turn: %v", index, role, messages[index])
		}
	}
	if at, _ := messages[0]["created_at"].(float64); int64(at) != int64(askedAt) {
		t.Fatalf("the question kept was stored again: made at %v, want %v", messages[0]["created_at"], askedAt)
	}
}

// A request whose turn failed is made when it is sent again with the same key
// once what failed no longer does. The failure leaves no answer behind, and
// the conversation ends with one question and one answer of the turn.
func TestARequestWhoseTurnFailedIsMadeWhenItIsSentAgain(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("No such component"))
	const key, question = "request-failed", "请做一份汇报 PPT"

	if failed := b.send(b.as("user-1"), "canvas-key", "session-key", question, key); !failed.failed() {
		t.Fatalf("a canvas that cannot be built was answered: %v, %v", failed.err, kindsOf(failed.events))
	}
	for index, message := range b.history("session-key") {
		if message["role"] != "user" {
			t.Fatalf("the failure left message %d behind: %v", index, message)
		}
	}

	// The canvas is mended.
	if err := b.db.Model(&entity.UserCanvas{}).Where("id = ?", "canvas-key").Update("dsl", keyedAnswer("Message")).Error; err != nil {
		t.Fatalf("mend the canvas: %v", err)
	}
	again := b.send(b.as("user-1"), "canvas-key", "session-key", question, key)
	if again.err != nil || !again.ran() || again.said() == "" {
		t.Fatalf("the turn that failed was not made: %v, %v", again.err, kindsOf(again.events))
	}
	messages := b.history("session-key")
	if len(messages) != 2 {
		t.Fatalf("the turn that failed and was made again left %d messages: %v", len(messages), messages)
	}
	for index, role := range map[int]string{0: "user", 1: "assistant"} {
		if messages[index]["role"] != role || messages[index]["id"] != key {
			t.Fatalf("message %d is not the %s of the turn: %v", index, role, messages[index])
		}
	}
}

// The same key sent with another question is a turn of its own: the turn the
// key named first stays as it was, question and answer both. A request that
// names no key is a turn each time, as before.
func TestTheSameKeySentWithAnotherQuestionIsATurnOfItsOwn(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "请做一份汇报 PPT"
	if first := b.send(b.as("user-1"), "canvas-key", "session-key", question, key); !first.ran() || first.said() == "" {
		t.Fatalf("the first sending was not answered: %v, %v", first.err, kindsOf(first.events))
	}
	before := b.history("session-key")
	if len(before) != 2 || before[0]["id"] != key || before[1]["id"] != key {
		t.Fatalf("the turn the key named first: %v", before)
	}

	other := b.send(b.as("user-1"), "canvas-key", "session-key", "再讲讲预算", key)
	if other.err != nil || !other.ran() || other.said() == "" {
		t.Fatalf("the key sent with another question was not answered: %v, %v", other.err, kindsOf(other.events))
	}
	messages := b.history("session-key")
	if len(messages) != 4 {
		t.Fatalf("the key sent with another question left %d messages: %v", len(messages), messages)
	}
	if id := messages[2]["id"]; id == "" || id == key || messages[3]["id"] != id {
		t.Fatalf("the turn the key was reused for: %v, %v", messages[2], messages[3])
	}
	if told, _ := json.Marshal(messages[:2]); string(told) != tellMessages(t, before) {
		t.Fatalf("the turn the key named first was changed:\nbefore %s\nafter  %s", tellMessages(t, before), told)
	}

	// A request that names no key is a turn each time, as before.
	if plain := b.send(b.as("user-1"), "canvas-key", "session-key", question, ""); plain.err != nil || !plain.ran() || plain.said() == "" {
		t.Fatalf("a request without a key was not answered: %v, %v", plain.err, kindsOf(plain.events))
	}
	messages = b.history("session-key")
	if len(messages) != 6 {
		t.Fatalf("a request without a key left %d messages: %v", len(messages), messages)
	}
	if id := messages[4]["id"]; id == "" || id == key || messages[5]["id"] != id {
		t.Fatalf("the turn asked without a key: %v, %v", messages[4], messages[5])
	}
}

func tellMessages(t *testing.T, messages []map[string]interface{}) string {
	t.Helper()
	told, err := json.Marshal(messages)
	if err != nil {
		t.Fatalf("tell the messages: %v", err)
	}
	return string(told)
}

// The same key and question in another conversation of the same user is a
// turn of that conversation: it is made there, and the first conversation is
// neither read into it nor changed.
func TestTheSameKeyInAnotherConversationIsATurnOfThatConversation(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	b.addSession("canvas-key", "user-1", "session-again")
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "请做一份汇报 PPT"
	if first := b.send(b.as("user-1"), "canvas-key", "session-key", question, key); !first.ran() || first.said() == "" {
		t.Fatalf("the first sending was not answered: %v, %v", first.err, kindsOf(first.events))
	}
	kept := b.kept("session-key")

	there := b.send(b.as("user-1"), "canvas-key", "session-again", question, key)
	if there.err != nil || !there.ran() || there.said() == "" {
		t.Fatalf("the same key in another conversation was not made there: %v, %v", there.err, kindsOf(there.events))
	}
	messages := b.history("session-again")
	if len(messages) != 2 || messages[0]["id"] != key || messages[1]["id"] != key {
		t.Fatalf("the turn of the other conversation: %v", messages)
	}
	if got := b.kept("session-key"); got != kept {
		t.Fatalf("the first conversation was changed:\nbefore %s\nafter  %s", kept, got)
	}
}

// Another user sending the same key and question is answered from their own
// conversation only: they cannot send it into the first user's conversation,
// and what they make in their own changes nothing of the first user's.
func TestAnotherUserSendingTheSameKeyIsAnsweredFromTheirOwnConversation(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	b.addCanvas("canvas-mate", "user-2", keyedAnswer("Message"))
	b.addSession("canvas-mate", "user-2", "session-mate")
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "请做一份汇报 PPT"
	if first := b.send(b.as("user-1"), "canvas-key", "session-key", question, key); !first.ran() || first.said() == "" {
		t.Fatalf("the first user's sending was not answered: %v, %v", first.err, kindsOf(first.events))
	}
	kept := b.kept("session-key")

	if into := b.send(b.as("user-2"), "canvas-key", "session-key", question, key); into.err == nil {
		t.Fatalf("another user was answered in a conversation that is not theirs: %v", kindsOf(into.events))
	}
	own := b.send(b.as("user-2"), "canvas-mate", "session-mate", question, key)
	if own.err != nil || !own.ran() || own.said() == "" {
		t.Fatalf("another user's own sending was not made: %v, %v", own.err, kindsOf(own.events))
	}
	messages := b.history("session-mate")
	if len(messages) != 2 || messages[0]["id"] != key || messages[1]["id"] != key {
		t.Fatalf("the other user's own turn: %v", messages)
	}
	if got := b.kept("session-key"); got != kept {
		t.Fatalf("the first user's conversation was changed:\nbefore %s\nafter  %s", kept, got)
	}
}

// A request sent twice at once is made once: the second sending waits for the
// first to end and is then answered with what the first kept.
func TestARequestSentTwiceAtOnceIsMadeOnce(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "请做一份汇报 PPT"
	contexts := [2]context.Context{b.as("user-1"), b.as("user-1")}
	got := [2]sending{}
	var group sync.WaitGroup
	for index := range got {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			got[index] = b.send(contexts[index], "canvas-key", "session-key", question, key)
		}(index)
	}
	group.Wait()

	made := 0
	for index, attempt := range got {
		if attempt.err != nil || attempt.said() == "" {
			t.Fatalf("sending %d: %v, %v", index, attempt.err, kindsOf(attempt.events))
		}
		if attempt.ran() {
			made++
		} else if ended := attempt.finished(); ended == nil || ended["restored"] != true {
			t.Fatalf("sending %d neither made the turn nor was answered with what was kept: %v", index, kindsOf(attempt.events))
		}
	}
	if made != 1 {
		t.Fatalf("the request sent twice at once was made %d times", made)
	}
	messages := b.history("session-key")
	if len(messages) != 2 || messages[0]["id"] != key || messages[1]["id"] != key {
		t.Fatalf("the request sent twice at once left: %v", messages)
	}
}

// A key the client names a request with reaches the turn only when the
// request carries it.
func TestARequestKeyIsReadOffTheContext(t *testing.T) {
	if got := AgentRequestKeyFromContext(t.Context()); got != "" {
		t.Fatalf("a context with no key names %q", got)
	}
	const key = "request_0001"
	if got := AgentRequestKeyFromContext(WithAgentRequestKey(t.Context(), key)); got != key {
		t.Fatalf("the key read off the context is %q, want %q", got, key)
	}
}

// sysFiles is what the last run of a conversation was given as its files, as
// what it keeps of itself tells.
func sysFiles(t *testing.T, b *turnBench, sessionID string) string {
	t.Helper()
	globals, _ := b.conversation(sessionID).RuntimeState["globals"].(map[string]any)
	return fmt.Sprint(globals["sys.files"])
}

// A turn whose making was cut off keeps, with its question, the uploads its
// first sending carried. Sent again with the same key and question and no
// uploads of its own, it is made with them. The history tells nothing of what
// is kept; a sending with uploads of its own is made with those; and nobody
// else is handed the kept ones: another conversation is not, another question
// is not, and what is kept is not trusted, for an upload that is gone or is
// not the caller's to read refuses the turn, which is told to send the question
// again with the attachments and is never made without them.
func TestARequestSentAgainWithoutUploadsIsMadeWithTheOnesItsFirstSendingCarried(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "request-with-uploads", "照附件做一份汇报"
	const first, own = "第一季度的试点要在三个月内铺开。", "第二季度的预算另算。"
	memory := storage.NewMemoryStorage()
	for id, text := range map[string]string{"upload-1": first, "upload-2": own} {
		if err := memory.Put(t.Context(), "user-1-downloads", id, []byte(text)); err != nil {
			t.Fatalf("keep the upload %s: %v", id, err)
		}
	}
	factory := storage.GetStorageFactory()
	originalStorage := factory.GetStorage()
	factory.SetStorage(memory)
	t.Cleanup(func() { factory.SetStorage(originalStorage) })
	upload := func(id, user string) map[string]interface{} {
		return map[string]interface{}{"id": id, "name": id + ".txt", "mime_type": "text/plain", "created_by": user}
	}
	askedAt := float64(time.Now().Add(-time.Minute).Unix())
	// keptQuestion leaves in a conversation the question of a turn, kept with
	// the uploads its first sending carried, its making cut off.
	keptQuestion := func(sessionID string, carried ...map[string]interface{}) {
		t.Helper()
		if err := b.svc.persistAgentRunQuestion(b.as("user-1"), "canvas-key", sessionID, key, question, askedAt, carried); err != nil {
			t.Fatalf("store the question of the turn cut off in %s: %v", sessionID, err)
		}
	}
	// cutOff opens a conversation and leaves such a question in it.
	cutOff := func(sessionID string, carried ...map[string]interface{}) {
		t.Helper()
		b.addSession("canvas-key", "user-1", sessionID)
		keptQuestion(sessionID, carried...)
	}

	// Sent again with no uploads of its own, the turn is made with the ones kept.
	keptQuestion("session-key", upload("upload-1", "user-1"))
	again := b.send(b.as("user-1"), "canvas-key", "session-key", question, key)
	if again.err != nil || !again.ran() || again.said() == "" {
		t.Fatalf("the turn cut off was not made: %v, %v", again.err, kindsOf(again.events))
	}
	if files := sysFiles(t, b, "session-key"); !strings.Contains(files, first) {
		t.Fatalf("the turn made again was not given the upload its first sending carried: %s", files)
	}
	messages := b.history("session-key")
	if len(messages) != 2 || messages[0]["id"] != key || messages[1]["id"] != key {
		t.Fatalf("the turn cut off and made again left: %v", messages)
	}
	// What the question keeps is told to nobody.
	for index, message := range messages {
		if told := tellMessages(t, []map[string]interface{}{message}); strings.Contains(told, dao.KeptUploadsKey) || strings.Contains(told, "upload-1") {
			t.Fatalf("the history tells of what the question keeps, in message %d: %s", index, told)
		}
	}
	// Answered once, the turn is answered with what was kept, and nothing of it changes.
	kept := b.kept("session-key")
	if once := b.send(b.as("user-1"), "canvas-key", "session-key", question, key); once.err != nil || once.ran() || once.said() == "" {
		t.Fatalf("sent again once answered: %v, %v", once.err, kindsOf(once.events))
	}
	if got := b.kept("session-key"); got != kept {
		t.Fatalf("sending it again once answered changed the conversation:\nbefore %s\nafter  %s", kept, got)
	}

	// Another conversation is not handed them.
	cutOff("session-again")
	if there := b.send(b.as("user-1"), "canvas-key", "session-again", question, key); there.err != nil || !there.ran() {
		t.Fatalf("the same request in another conversation was not made: %v, %v", there.err, kindsOf(there.events))
	}
	if files := sysFiles(t, b, "session-again"); strings.Contains(files, first) {
		t.Fatalf("another conversation was handed the uploads a question of the first keeps: %s", files)
	}
	// The same key with another question is a turn of its own, and is not handed them.
	if other := b.send(b.as("user-1"), "canvas-key", "session-key", "再讲讲预算", key); other.err != nil || !other.ran() {
		t.Fatalf("the key sent with another question was not made: %v, %v", other.err, kindsOf(other.events))
	}
	if len(b.history("session-key")) != 4 {
		t.Fatalf("the key sent with another question left: %v", b.history("session-key"))
	}

	// A sending with an upload of its own is made with that one.
	cutOff("session-own", upload("upload-1", "user-1"))
	if sent := b.send(b.as("user-1"), "canvas-key", "session-own", question, key, []map[string]interface{}{upload("upload-2", "user-1")}); !sent.ran() {
		t.Fatalf("the sending with an upload of its own was not made: %v, %v", sent.err, kindsOf(sent.events))
	}
	if files := sysFiles(t, b, "session-own"); !strings.Contains(files, own) || strings.Contains(files, first) {
		t.Fatalf("the sending was not made with the upload of its own alone: %s", files)
	}

	// What is kept is not trusted: it is gone through again as any upload is.
	for _, refused := range []struct {
		name    string
		session string
		carried map[string]interface{}
	}{
		{"an upload that is gone", "session-gone", upload("upload-9", "user-1")},
		{"an upload of another user", "session-others", upload("upload-2", "user-2")},
	} {
		cutOff(refused.session, refused.carried)
		got := b.send(b.as("user-1"), "canvas-key", refused.session, question, key)
		if !got.failed() {
			t.Fatalf("the turn was made with %s: %v, %v", refused.name, got.err, kindsOf(got.events))
		}
		// The turn refused is left with its question alone, as any turn is whose upload cannot be read.
		if messages := b.history(refused.session); len(messages) != 1 || messages[0]["role"] != "user" {
			t.Fatalf("a turn refused for %s left more than its question: %v", refused.name, messages)
		}
		// It is refused in so many words, and told to send the question again with the attachments.
		var told string
		for _, event := range got.events {
			if event.Type == "error" {
				told = event.Data
			}
		}
		if !strings.Contains(told, "send the question again with them") || strings.Contains(told, "upload-9") || strings.Contains(told, "created_by") {
			t.Fatalf("the turn refused for %s was told %q", refused.name, told)
		}
	}
	// Told so, a sending that carries the attachments is made, with its own.
	if sent := b.send(b.as("user-1"), "canvas-key", "session-gone", question, key, []map[string]interface{}{upload("upload-1", "user-1")}); !sent.ran() {
		t.Fatalf("the question sent again with its attachments was not made: %v, %v", sent.err, kindsOf(sent.events))
	}
	if files := sysFiles(t, b, "session-gone"); !strings.Contains(files, first) || len(b.history("session-gone")) != 2 {
		t.Fatalf("the question sent again with its attachments left: %s, %v", files, b.history("session-gone"))
	}
}

// What a question keeps of its uploads is handed back to the same user asking
// in the same team alone, and only where it was kept whole.
func TestUploadsKeptAreHandedBackToTheSameUserInTheSameTeamAlone(t *testing.T) {
	const kept = `{"kept_uploads":{"user":"user-1","team":"team-1","files":[{"id":"upload-1","created_by":"user-1"}]}}`
	question := func(metadata string) *dao.StoredTurn {
		return &dao.StoredTurn{Question: entity.ConversationMessage{
			ConversationMessageFields: entity.ConversationMessageFields{Metadata: metadata},
		}}
	}
	same := permission.WithIdentity(t.Context(), "user-1", "team-1")
	if got := uploadsKept(question(kept), same); len(got) != 1 || got[0]["id"] != "upload-1" {
		t.Fatalf("the same user in the same team was handed %v", got)
	}
	for name, ctx := range map[string]context.Context{
		"another user":          permission.WithIdentity(t.Context(), "user-2", "team-1"),
		"another team":          permission.WithIdentity(t.Context(), "user-1", "team-2"),
		"a caller with no name": t.Context(),
	} {
		if got := uploadsKept(question(kept), ctx); got != nil {
			t.Fatalf("%s was handed %v", name, got)
		}
	}
	for name, metadata := range map[string]string{
		"a question that keeps nothing": "",
		"nothing kept":                  `{}`,
		"no uploads kept":               `{"kept_uploads":{"user":"user-1","team":"team-1"}}`,
		"what is not kept":              `{"kept_uploads":"not kept"}`,
		"what does not read":            `not json`,
	} {
		if got := uploadsKept(question(metadata), same); got != nil {
			t.Fatalf("from %s the same user was handed %v", name, got)
		}
	}
	if got := uploadsKept(nil, same); got != nil {
		t.Fatalf("from no turn at all the user was handed %v", got)
	}
}

// The shared page sends its first question before it has a conversation id. A
// request it names with a key opens one conversation however many times it is
// sent: sent again, it is answered with what the conversation keeps and the
// canvas is not run again, as on /agents/chat/completions. A request that
// names no key opens a conversation of the server's own each time, as before,
// and a request that names its conversation is sent into it.
func TestASharedPageRequestNamedWithAKeyOpensOneConversationHoweverManyTimesItIsSent(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate canvas versions: %v", err)
	}
	pushServiceDB(t, db)
	bots := NewBotService(NewAgentServiceWithOptions(nil, nil, nil))
	ctx := serviceTestContext(t, "user-1", "tenant-1")
	const canvas = "canvas-shared"
	makeCanvasWithDSL(t, canvas, "user-1", "tenant-1", canvas+"-version", keyedAnswer("Message"))
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "你好"
	named := AgentSessionIDForRequest(ctx, canvas, key)

	// ask sends a question the way the shared page does, and reads the whole stream.
	ask := func(question, key, session string) sending {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		raw, err := json.Marshal(map[string]string{"question": question, "request_key": key, "session_id": session})
		if err != nil {
			t.Fatalf("write the request: %v", err)
		}
		var req AgentbotCompletionRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("read the request: %v", err)
		}
		events, code, err := bots.AgentbotCompletion(ctx, canvas, req)
		if err != nil || code != common.CodeSuccess {
			t.Fatalf("the shared page asked %q with the key %q: code %d, %v", question, key, code, err)
		}
		got := sending{}
		for event := range events {
			got.events = append(got.events, event)
		}
		return got
	}
	// in is the conversation a stream says it was in.
	in := func(got sending) string {
		t.Helper()
		if len(got.events) == 0 {
			t.Fatal("the stream said nothing")
		}
		return got.events[0].SessionID
	}
	// history is what the conversation the key names keeps.
	history := func() []map[string]interface{} {
		t.Helper()
		conversation, err := dao.NewAPI4ConversationDAO().GetByID(ctx, db, named, dao.ConversationHistoryOptions{IncludeReference: true})
		if err != nil || conversation == nil {
			t.Fatalf("read the conversation the key names: %v", err)
		}
		return parseMessages(conversation.Message)
	}
	// told is what the conversation the key names keeps, as it can be told.
	told := func() string {
		t.Helper()
		raw, err := json.Marshal(history())
		if err != nil {
			t.Fatalf("tell what the conversation keeps: %v", err)
		}
		return string(raw)
	}
	// conversations is the ids of the conversations of the canvas.
	conversations := func() []string {
		t.Helper()
		var ids []string
		if err := db.Model(&entity.API4Conversation{}).Where("dialog_id = ?", canvas).Order("id").Pluck("id", &ids).Error; err != nil {
			t.Fatalf("read the conversations of the canvas: %v", err)
		}
		return ids
	}

	// The first sending opens the conversation the key names; sent again, it is answered with what was kept.
	first := ask(question, key, "")
	if !first.ran() || first.said() == "" || in(first) != named {
		t.Fatalf("the first sending: ran %v, said %q, in %q; want the canvas run in the conversation %q", first.ran(), first.said(), in(first), named)
	}
	messages := history()
	if len(messages) != 2 || messages[0]["id"] != key || messages[1]["id"] != key {
		t.Fatalf("after the first sending the conversation keeps: %v", messages)
	}
	answer, _ := messages[1]["content"].(string)
	if answer == "" {
		t.Fatalf("the answer the conversation keeps: %v", messages[1])
	}
	kept := told()
	again := ask(question, key, "")
	if ended := again.finished(); again.ran() || again.said() != answer || in(again) != named || ended == nil || ended["restored"] != true || ended["outputs"] != answer {
		t.Fatalf("sent again with the key: ran %v, said %q, in %q, ended %v; want the answer the conversation keeps, in %q", again.ran(), again.said(), in(again), ended, named)
	}
	if got := told(); got != kept {
		t.Fatalf("sending it again changed what the conversation keeps:\nbefore %s\nafter  %s", kept, got)
	}
	if ids := conversations(); len(ids) != 1 || ids[0] != named {
		t.Fatalf("the canvas has the conversations %v; want the one the key names", ids)
	}

	// A request that names no key opens a conversation of the server's own each time, as before.
	one, two := ask(question, "", ""), ask(question, "", "")
	if !one.ran() || !two.ran() || in(one) == in(two) || in(one) == named || in(two) == named {
		t.Fatalf("two requests naming no key: ran %v and %v, in %q and %q", one.ran(), two.ran(), in(one), in(two))
	}
	// A request that names its conversation is sent into it, with or without a key.
	for _, sent := range []struct{ name, question, key string }{
		{"with the key and another question", "再讲一句", key},
		{"naming no key", "还有吗", ""},
	} {
		if got := ask(sent.question, sent.key, named); !got.ran() || in(got) != named {
			t.Fatalf("a request %s: ran %v, in %q; want it run in %q", sent.name, got.ran(), in(got), named)
		}
	}
	if ids := conversations(); len(ids) != 3 {
		t.Fatalf("the canvas has the conversations %v; want three", ids)
	}
	if messages := history(); len(messages) != 6 {
		t.Fatalf("the conversation the key names keeps %d messages, want three turns: %v", len(messages), messages)
	}
}

func TestSharedRunRequiresAnEmbeddedSessionOfTheSameUser(t *testing.T) {
	ctx := context.WithValue(permission.WithIdentity(context.Background(), "member", "team"), agentEmbedWebContextKey{}, true)
	for _, tt := range []struct{ source, owner string }{
		{string(entity.AgentSessionSourceAgent), "member"},
		{string(entity.AgentSessionSourceChatChannel), "member"},
		{"", "member"},
		{string(entity.AgentSessionSourceEmbedWeb), "other"},
		{string(entity.AgentSessionSourceEmbedWeb), ""},
	} {
		session := &entity.API4Conversation{UserID: tt.owner, Source: &tt.source}
		if err := checkAgentSessionRunPermission(ctx, session); err != dao.ErrUserCanvasNotFound {
			t.Fatalf("source %q, owner %q: want unavailable session, got %v", tt.source, tt.owner, err)
		}
	}
}
