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

// A user message's task. A message asks for a document of a format in a
// delivery, and has one: however many times the model calls for it, the
// document is made once and answered again. The register settles it, since
// the task's key is unique in it: of two calls that arrive together, one
// stores the document and the other waits for it. A document of the task
// that failed, expired or was cut off gives the task up, and the next call
// makes the document again as its version. What the user asked for again is
// another message, and so another document. A request no message asked for
// that a client named with a key is a message of its own: sent again with the
// same key, it is the document the first sending asked for. A chat reply's
// Word that the user asked for again on purpose is told apart by the key the
// client named that asking with, and is a version of the reply's Word.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
)

const (
	// taskPoll is how long a call that was answered with a document still
	// being made waits before it looks again.
	taskPoll = 250 * time.Millisecond
	// mostVariantRunes is how much of a delivery's name is kept.
	mostVariantRunes = 64
)

// task is a document's place in a user message: what it is a delivery of,
// and which delivery.
type task struct {
	// subject is what the document delivers: its format, or the document a
	// revision is a version of.
	subject string
	// variant names the delivery among those of the subject.
	variant string
	// madeOf is the document the document is a version of when the task
	// changes hands. Empty names the document that gave the task up.
	madeOf string
	// change is what a revision of a user message was asked for, and step
	// says it is a step on a version the message made before it, and not the
	// message's first revision of a document. A revision keeps both.
	change string
	step   bool
}

// words is a text as texts are compared by: in lower case, the whitespace of
// it as one space.
func words(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

// variantOf is a delivery's name as it is kept, and as a task is told apart
// by: the words of it, cut to what is kept of a name.
func variantOf(variant string) string {
	variant = words(variant)
	if runes := []rune(variant); len(runes) > mostVariantRunes {
		variant = string(runes[:mostVariantRunes])
	}
	return variant
}

// A retry may insert or remove spaces between Chinese characters. Preserve
// whitespace between words in names, numbers and other scripts.
func changeWords(text string) string {
	parts := strings.Fields(words(text))
	var result strings.Builder
	for i, part := range parts {
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(parts[i-1])
			next, _ := utf8.DecodeRuneInString(part)
			if !unicode.Is(unicode.Han, prev) || !unicode.Is(unicode.Han, next) {
				result.WriteByte(' ')
			}
		}
		result.WriteString(part)
	}
	return result.String()
}

// fingerprint is a short print of a text, the same for the same text.
func fingerprint(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// stepOf is the name of a step, a change made on a version the user message
// made before it: the delivery it was asked in, and the change. Steps of one
// version are told apart by their change.
func stepOf(variant, change string) string {
	return variant + "\x1f" + fingerprint(change)
}

// delivery is the name of the delivery of a format that a document is, as its
// task is told apart by: the one a canvas node names, else the one the caller
// named, else for a message's export a print of what it exports, else none. A
// message's export is told apart by what it exports: one turn of a
// conversation can have several messages exported, each its own text, and
// each text is a file of its own.
func delivery(made, text string, conversation Conversation) string {
	if conversation.Delivery != "" {
		return conversation.Delivery
	}
	if variant := variantOf(conversation.Variant); variant != "" {
		return variant
	}
	if made == messageExport {
		return fingerprint(text)
	}
	return ""
}

// ReplyWordDelivery is the delivery of the Word document a chat reply is
// formatted as: the reply's own among everything its message asked for, and
// told apart by what the reply said. A reply answered again is a Word of its
// own, and the Word of a reply is made once however many times it is asked
// for. Asked for again on purpose, it is AnotherWordDelivery.
func ReplyWordDelivery(reply string) string {
	return "the reply as a Word document " + fingerprint(reply)
}

// AnotherWordDelivery is the delivery of another Word of a chat reply that the
// user asked for on purpose, told apart by the key the client named that asking
// with. The asking has one Word however many times its key is sent, and a key
// of its own asks for another. That Word is a version of the reply's, and not
// a Word of its own: it is asked for with the reply's message.
func AnotherWordDelivery(again string) string {
	return "another Word of the reply " + fingerprint(again)
}

// taskMessage is what names the message a document is the task of: the user
// message that asked for it or, for a request no message asked for, the key a
// client named the request with. It is empty when neither does: such a
// document is no task, and is registered each time it is asked for.
func taskMessage(conversation Conversation) string {
	if messageID := strings.TrimSpace(conversation.MessageID); messageID != "" {
		return messageID
	}
	if key := common.NormalizeRequestKey(conversation.Request); key != "" {
		return "request:" + key
	}
	return ""
}

// taskKey is the identity of the document a user message, or a request a
// client named with a key, asked for: the team, the user, the conversation,
// the message, the subject and the delivery, hashed into the register's key.
// It is empty when no message is named: such a document is no task, and is
// registered each time it is asked for.
func taskKey(tenantID, userID string, conversation Conversation, subject, variant string) string {
	messageID := taskMessage(conversation)
	if messageID == "" {
		return ""
	}
	var key strings.Builder
	for _, part := range []string{tenantID, userID, conversation.SessionID, messageID, subject, variant} {
		fmt.Fprintf(&key, "%d:%s", len(part), part)
	}
	sum := sha256.Sum256([]byte(key.String()))
	return hex.EncodeToString(sum[:])
}

// claim stores a document to be made and says whether the row is this call's
// to make. A document no message asked for is stored as it is. One a message
// asked for claims the message's task: when the message already has the
// document, that one is answered instead and false is returned.
func (s *Store) claim(ctx context.Context, row *entity.GeneratedDocument, conversation Conversation, place task) (*entity.GeneratedDocument, bool, error) {
	if key := taskKey(row.TenantID, row.UserID, conversation, place.subject, place.variant); key != "" {
		row.TaskKey = &key
		now := s.now()
		held, err := s.dao.CreateTask(ctx, dao.DB, row, now.Add(-staleAfter), now.Add(-beatStale), interrupted, place.madeOf)
		if err != nil {
			return nil, false, fmt.Errorf("register the document: %w", err)
		}
		if held != nil {
			return held, false, nil
		}
		return row, true, nil
	}
	if err := s.dao.Create(ctx, dao.DB, row); err != nil {
		return nil, false, fmt.Errorf("register the document: %w", err)
	}
	return row, true, nil
}

// awaited is the document of a task that the message already had when the
// call came. A document still being made is waited for; the document is then
// answered as it stands, a revision's question with it, and a generation
// that failed is that failure. A making cut off while the call waits is not
// waited for any longer: it is that failure too.
func (s *Store) awaited(ctx context.Context, id string) (*View, error) {
	row, err := s.dao.GetByID(ctx, dao.DB, id)
	if err != nil {
		return nil, err
	}
	looked := time.Now()
	for row.Status == entity.GeneratedDocumentStatusPending || row.Status == entity.GeneratedDocumentStatusRunning {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(taskPoll):
		}
		if row, err = s.dao.GetByID(ctx, dao.DB, id); err != nil {
			return nil, err
		}
		// The clock is read once a second at most: the heartbeat it is judged
		// by changes every few seconds.
		if time.Since(looked) >= time.Second {
			looked = time.Now()
			if row, err = s.settled(ctx, row); err != nil {
				return nil, err
			}
		}
	}
	if row.Status != entity.GeneratedDocumentStatusClarify {
		if err := finished(row); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, id)
}

// ReviseIn is Revise for a document a user message asked to have revised.
// The message asks for one version of the document, and has it however many
// times the model asks and in whatever words: the version it already has is
// answered, whichever of the document's versions from before the message the
// model names, and is waited for while it is being made. A revision named
// with a variant of its own is a version beside the others, so several ways
// of revising one document stand next to each other. A change asked on a
// version the message made is the step after it, a version of its own; the
// same change asked again is the version the message already has. A revision
// the message has that failed is made again, of the document revised. Another
// message asks for the revision again.
func (s *Store) ReviseIn(ctx context.Context, id, feedback string, conversation Conversation) (*View, error) {
	messageID := taskMessage(conversation)
	if messageID == "" {
		return s.Revise(ctx, id, feedback)
	}
	row, fresh, err := s.openRevisionIn(ctx, id, feedback, messageID, conversation)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return s.awaited(ctx, row.ID)
	}
	if err := s.RunRevision(ctx, row.ID, feedback); err != nil {
		return nil, err
	}
	return s.Get(ctx, row.ID)
}

// openRevisionIn registers the revision a user message, or a request a client
// named with a key, asks for, and says whether the row is this call's to make.
// The version the message already has is answered as it stands, and is not
// registered again.
func (s *Store) openRevisionIn(ctx context.Context, id, feedback, messageID string, conversation Conversation) (*entity.GeneratedDocument, bool, error) {
	named, err := s.load(ctx, id)
	if err != nil {
		return nil, false, err
	}
	place, had := placeOf(named, messageID, variantOf(conversation.Variant), feedback)
	if had {
		return named, false, nil
	}
	previous, err := s.revisable(ctx, place.madeOf)
	if err != nil {
		return nil, false, err
	}
	return s.registerRevision(ctx, previous, conversation, &place)
}

// placeOf is where the revision a user message asks for goes: the task it
// claims, and whether the message already has it. The document the model
// names is the one revised when the message did not make it, or made it as
// another variant; whatever the words of the change, the message has one
// version of it, and the words of the asking it was made on are kept with it.
// One the message made is answered as it stands while it is being made and
// when it asked which way to go, and when the same change is asked again.
// One the message made that failed, or that expired, is made again of what it
// was made of, in the words of the asking that makes it again: those words are
// what the new version is kept with, so a later asking is answered by what was
// really made. Another change on a version the message made is a step after
// it, and the same step asked again is the step it already made.
func placeOf(named *entity.GeneratedDocument, messageID, variant, feedback string) (place task, had bool) {
	kept := optionsOf(named)
	if !revisedIn(named, messageID) || kept.Variant != variant {
		return task{subject: "revision of " + named.ID, variant: variant, change: changeWords(feedback), madeOf: named.ID}, false
	}
	change := changeWords(feedback)
	switch named.Status {
	case entity.GeneratedDocumentStatusFailed, entity.GeneratedDocumentStatusExpired:
		// It is made again of what the message's version was made of.
		place = task{subject: "revision of " + named.ParentID, variant: variant, change: change, madeOf: named.ParentID}
		if kept.Step {
			place.variant, place.step = stepOf(variant, change), true
		}
		return place, false
	case entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning, entity.GeneratedDocumentStatusClarify:
		return task{}, true
	}
	if changeWords(kept.Change) == change {
		return task{}, true
	}
	return task{subject: "revision of " + named.ID, variant: stepOf(variant, change), change: change, step: true, madeOf: named.ID}, false
}

// revisedIn says whether the document is a version a revision made in the
// user message.
func revisedIn(row *entity.GeneratedDocument, messageID string) bool {
	if row.ParentID == "" || messageID == "" {
		return false
	}
	kept := optionsOf(row)
	return taskMessage(Conversation{MessageID: kept.MessageID, Request: kept.RequestKey}) == messageID
}
