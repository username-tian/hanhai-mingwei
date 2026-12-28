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

package dao

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

// conversationsWithKeyedTurns is a register with two conversations. The first
// is a user's and holds two turns: one made before, and the one a request
// named with a key asked for. The second is another user's and holds a turn of
// the same key that says something else.
func conversationsWithKeyedTurns(t *testing.T, db *gorm.DB) *API4ConversationDAO {
	t.Helper()
	store := NewAPI4ConversationDAO()
	for _, conversation := range []*entity.API4Conversation{
		{ID: "session-key", DialogID: "agent-1", UserID: "user-1", Message: json.RawMessage(`[]`)},
		{ID: "session-other", DialogID: "agent-1", UserID: "user-2", Message: json.RawMessage(`[]`)},
	} {
		if err := store.Create(t.Context(), db, conversation); err != nil {
			t.Fatalf("create the conversation %s: %v", conversation.ID, err)
		}
	}
	for _, turn := range []struct{ session, user, id, question string }{
		{"session-key", "user-1", "turn-before", "a question made before"},
		{"session-key", "user-1", "request-0001", "the question sent again"},
		{"session-other", "user-2", "request-0001", "somebody else's question"},
	} {
		asked := ConversationHistoryUpdate{Message: map[string]interface{}{"role": "user", "content": turn.question, "id": turn.id}}
		if err := store.UpdateHistory(t.Context(), db, turn.session, "agent-1", turn.user, nil, asked); err != nil {
			t.Fatalf("store the question of %s: %v", turn.id, err)
		}
		answered := ConversationHistoryUpdate{QuestionID: turn.id, Message: map[string]interface{}{"role": "assistant", "content": "an answer", "id": turn.id}}
		if err := store.UpdateHistory(t.Context(), db, turn.session, "agent-1", turn.user, nil, answered); err != nil {
			t.Fatalf("store the answer of %s: %v", turn.id, err)
		}
	}
	return store
}

// keyedRegister is a register holding the two conversations.
func keyedRegister(t *testing.T) (*API4ConversationDAO, *gorm.DB) {
	t.Helper()
	db := setupConversationHistoryMigrationDB(t, false)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire the register: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	return conversationsWithKeyedTurns(t, db), db
}

// turnsOf is what a conversation holds: each row as the place it stands in,
// its role, its id, what it says and when it was made.
func turnsOf(t *testing.T, db *gorm.DB, sessionID string) []string {
	t.Helper()
	var rows []entity.ConversationMessage
	if err := db.Table(apiConversationMessageTable).Where("conversation_id = ?", sessionID).Order("position").Find(&rows).Error; err != nil {
		t.Fatalf("read the conversation %s: %v", sessionID, err)
	}
	var held []string
	for _, row := range rows {
		held = append(held, fmt.Sprintf("%d %s %s %q %v", row.Position, turnText(row.Role), turnText(row.MessageID), turnText(row.Content), row.CreatedAt))
	}
	return held
}

func turnText(value *string) string {
	if value == nil {
		return "<none>"
	}
	return *value
}

func sameTurns(held, other []string) bool {
	if len(held) != len(other) {
		return false
	}
	for index, row := range held {
		if row != other[index] {
			return false
		}
	}
	return true
}

// expectNothingChanged is that neither conversation lost or changed a row.
func expectNothingChanged(t *testing.T, db *gorm.DB, keyBefore, otherBefore []string) {
	t.Helper()
	if held := turnsOf(t, db, "session-key"); !sameTurns(held, keyBefore) {
		t.Fatalf("the conversation was changed:\nbefore %v\nafter  %v", keyBefore, held)
	}
	if other := turnsOf(t, db, "session-other"); !sameTurns(other, otherBefore) {
		t.Fatalf("the other conversation was changed:\nbefore %v\nafter  %v", otherBefore, other)
	}
}

// A turn a request key named is read back with the question it asked and the
// answer that stands in its slot, as the history of the conversation tells of
// them. Reading takes nothing out of the conversation, and the turn made
// before and the other user's turn of the same key stay where they are.
func TestATurnARequestKeyNamedIsReadBackWithItsQuestionAndAnswer(t *testing.T) {
	store, db := keyedRegister(t)
	keyBefore, otherBefore := turnsOf(t, db, "session-key"), turnsOf(t, db, "session-other")

	turn, err := store.TurnOf(t.Context(), db, "session-key", "agent-1", "user-1", "request-0001")
	if err != nil || turn == nil || turn.Answer == nil {
		t.Fatalf("read the turn: turn %v, %v", turn, err)
	}
	if !turn.Says("the question sent again") || turn.Says("other words") {
		t.Fatalf("the question kept says %q", turnText(turn.Question.Content))
	}
	if turn.Answer.Position != turn.Question.Position+1 {
		t.Fatalf("the answer read back stands at %d, not in the slot %d the question reserved", turn.Answer.Position, turn.Question.Position+1)
	}
	answer, err := turn.AnswerAs()
	if err != nil {
		t.Fatalf("the answer as the history tells of it: %v", err)
	}
	if answer["content"] != "an answer" || answer["role"] != "assistant" || answer["id"] != "request-0001" {
		t.Fatalf("the answer read back: %v", answer)
	}
	expectNothingChanged(t, db, keyBefore, otherBefore)
}

// The answer read back offers the files the answer kept: they are what the
// conversation holds, and are not made again.
func TestTheAnswerReadBackOffersTheFilesItKept(t *testing.T) {
	store, db := keyedRegister(t)
	asked := ConversationHistoryUpdate{Message: map[string]interface{}{"role": "user", "content": "a request for a file", "id": "request-files"}}
	if err := store.UpdateHistory(t.Context(), db, "session-key", "agent-1", "user-1", nil, asked); err != nil {
		t.Fatalf("store the question: %v", err)
	}
	told := map[string]interface{}{
		"role":      "assistant",
		"content":    "the file is made",
		"id":        "request-files",
		"downloads": []interface{}{map[string]interface{}{"doc_id": "doc-1", "filename": "plan.docx"}},
	}
	answered := ConversationHistoryUpdate{QuestionID: "request-files", Message: told}
	if err := store.UpdateHistory(t.Context(), db, "session-key", "agent-1", "user-1", nil, answered); err != nil {
		t.Fatalf("store the answer: %v", err)
	}
	before := turnsOf(t, db, "session-key")

	turn, err := store.TurnOf(t.Context(), db, "session-key", "agent-1", "user-1", "request-files")
	if err != nil || turn == nil || turn.Answer == nil {
		t.Fatalf("read the turn: turn %v, %v", turn, err)
	}
	answer, err := turn.AnswerAs()
	if err != nil || answer["content"] != "the file is made" {
		t.Fatalf("the answer read back: %v, %v", answer, err)
	}
	offered, _ := answer["downloads"].([]interface{})
	if len(offered) != 1 {
		t.Fatalf("the files the answer offers: %v", answer["downloads"])
	}
	first, _ := offered[0].(map[string]interface{})
	if first["doc_id"] != "doc-1" || first["filename"] != "plan.docx" {
		t.Fatalf("the file the answer offers: %v", offered[0])
	}
	if held := turnsOf(t, db, "session-key"); !sameTurns(held, before) {
		t.Fatalf("the conversation was changed:\nbefore %v\nafter  %v", before, held)
	}
}

// A turn nothing answered yet is read back as its question alone: the run
// that asked it is still going, or the making of it failed or was cut off. Its
// answer slot is empty, and the question stays where it was stored.
func TestATurnNothingAnsweredIsReadBackAsItsQuestionAlone(t *testing.T) {
	store, db := keyedRegister(t)
	asked := ConversationHistoryUpdate{Message: map[string]interface{}{"role": "user", "content": "a question cut off", "id": "request-cut"}}
	if err := store.UpdateHistory(t.Context(), db, "session-key", "agent-1", "user-1", nil, asked); err != nil {
		t.Fatalf("store the question: %v", err)
	}
	before := turnsOf(t, db, "session-key")

	turn, err := store.TurnOf(t.Context(), db, "session-key", "agent-1", "user-1", "request-cut")
	if err != nil || turn == nil || turn.Answer != nil || !turn.Says("a question cut off") {
		t.Fatalf("read the turn: turn %v, %v", turn, err)
	}
	if answer, err := turn.AnswerAs(); err != nil || answer != nil {
		t.Fatalf("the answer of a turn nothing answered: %v, %v", answer, err)
	}
	if held := turnsOf(t, db, "session-key"); !sameTurns(held, before) {
		t.Fatalf("the conversation was changed:\nbefore %v\nafter  %v", before, held)
	}
}

// A turn is read only in the conversation of the user who asked it. Another
// user's conversation, another canvas's, a conversation that is not, a key
// that names no question and no key at all name no turn, and nothing is taken
// out of any conversation by the asking.
func TestATurnIsReadOnlyInTheConversationOfTheUserWhoAskedit(t *testing.T) {
	for name, ask := range map[string]struct{ session, agent, user, id string }{
		"another user's conversation":   {"session-key", "agent-1", "user-2", "request-0001"},
		"another canvas's conversation": {"session-key", "agent-2", "user-1", "request-0001"},
		"a conversation that is not":    {"no-conversation", "agent-1", "user-1", "request-0001"},
		"a key that names no question":  {"session-key", "agent-1", "user-1", "request-0002"},
		"no key at all":                 {"session-key", "agent-1", "user-1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			store, db := keyedRegister(t)
			keyBefore, otherBefore := turnsOf(t, db, "session-key"), turnsOf(t, db, "session-other")

			turn, err := store.TurnOf(t.Context(), db, ask.session, ask.agent, ask.user, ask.id)
			if err != nil || turn != nil {
				t.Fatalf("a turn was read: %v, %v", turn, err)
			}
			expectNothingChanged(t, db, keyBefore, otherBefore)
		})
	}

	// The other user's turn of the same key is theirs alone to read.
	store, db := keyedRegister(t)
	turn, err := store.TurnOf(t.Context(), db, "session-other", "agent-1", "user-2", "request-0001")
	if err != nil || turn == nil || !turn.Says("somebody else's question") || turn.Says("the question sent again") {
		t.Fatalf("the other user's turn of the same key: turn %v, %v", turn, err)
	}
}

// What a question keeps of the uploads its first sending carried is read back
// with the question, for the service's own use, and is told of to nobody who
// reads the conversation.
func TestWhatAQuestionKeepsOfItsUploadsIsReadBackWithItAndToldToNobody(t *testing.T) {
	store, db := keyedRegister(t)
	message := map[string]interface{}{"role": "user", "content": "a request with an upload", "id": "request-uploads"}
	message[KeptUploadsKey] = map[string]interface{}{"user": "user-1", "team": "team-1", "files": []interface{}{map[string]interface{}{"id": "upload-1", "created_by": "user-1"}}}
	if err := store.UpdateHistory(t.Context(), db, "session-key", "agent-1", "user-1", nil, ConversationHistoryUpdate{Message: message}); err != nil {
		t.Fatalf("store the question: %v", err)
	}

	turn, err := store.TurnOf(t.Context(), db, "session-key", "agent-1", "user-1", "request-uploads")
	if err != nil || turn == nil || !strings.Contains(turn.Question.Metadata, KeptUploadsKey) || !strings.Contains(turn.Question.Metadata, "upload-1") {
		t.Fatalf("what the question keeps was not read back with it: turn %v, %v", turn, err)
	}
	conversation, err := store.GetByID(t.Context(), db, "session-key", ConversationHistoryOptions{IncludeReference: true})
	if err != nil || conversation == nil {
		t.Fatalf("read the conversation: %v, %v", conversation, err)
	}
	if told := string(conversation.Message); strings.Contains(told, KeptUploadsKey) || strings.Contains(told, "upload-1") {
		t.Fatalf("the history tells of what the question keeps: %s", told)
	}
}
