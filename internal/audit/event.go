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

// Package audit is the append-only record of what happened in the system:
// who did what, to which resource, with what result. Events are queued
// durably, numbered by one chain, and written to a column store; nothing in
// this package ever deletes or changes a written event.
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Event categories. A category names the part of the system the event comes
// from; the operation names what happened inside it.
const (
	CategoryRequest       = "request"       // an API call
	CategoryAuthorization = "authorization" // sharing, publication, roles
	CategoryModel         = "model"         // a model call
	CategoryDocument      = "document"      // a generated document: made, downloaded, previewed, saved, cleaned up
	CategoryAdmin         = "admin"         // the admin backend, audit viewing included
)

// Event is one audit record. Detail carries whatever the operation adds:
// for a conversation the question and the answer, for a deletion the name of
// what was deleted, for an authorization change the before and after.
type Event struct {
	EventID      string          `json:"event_id"`
	Time         time.Time       `json:"time"`
	UserID       string          `json:"user_id"`
	TenantID     string          `json:"tenant_id"`
	Role         string          `json:"role"`
	IP           string          `json:"ip"`
	UserAgent    string          `json:"user_agent"`
	AuthVia      string          `json:"auth_via"`
	Category     string          `json:"category"`
	Operation    string          `json:"operation"`
	APIPath      string          `json:"api_path"`
	HTTPMethod   string          `json:"http_method"`
	StatusCode   int             `json:"status_code"`
	Error        string          `json:"error"`
	DurationMS   int64           `json:"duration_ms"`
	RequestID    string          `json:"request_id"`
	SessionID    string          `json:"session_id"`
	ResourceKind string          `json:"resource_kind"`
	ResourceID   string          `json:"resource_id"`
	Detail       json.RawMessage `json:"detail"`
	// Incomplete marks a record whose detail is missing or cut short.
	Incomplete bool `json:"incomplete"`

	// Seq, PrevHash and Hash are filled in when the event enters the chain.
	Seq      uint64 `json:"seq"`
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
}

// DetailOf builds the detail of an event from any JSON-serializable value.
func DetailOf(value any) json.RawMessage {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return raw
}

// hashOf is the hash of one chained event: the previous hash and the event in
// its wire form, which lists the fields in a fixed order.
func (e *Event) hashOf() string {
	clone := *e
	clone.Hash = ""
	// The hash covers the event as the store keeps it: UTC to the millisecond.
	clone.Time = clone.Time.UTC().Truncate(time.Millisecond)
	payload, err := json.Marshal(struct {
		PrevHash string `json:"prev_hash"`
		Event    Event  `json:"event"`
	}{e.PrevHash, clone})
	if err != nil {
		// Event holds only strings, numbers and raw JSON, so this cannot fail.
		panic(fmt.Sprintf("marshal audit event: %v", err))
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// ErrChainEmpty is returned for a chain that has no event yet.
var ErrChainEmpty = errors.New("the audit chain is empty")

// chain reserves the numbers for a batch and writes the batch into the chain.
// Every event gets the next number and the hash of the event before it; the
// last hash becomes the end of the chain. The numbering, the event ids and
// the new end of the chain are committed together, so a crash before the
// commit leaves no trace and the batch is simply numbered again.
//
// An event whose id already has a number was delivered twice by the queue; it
// is dropped from the batch and keeps its first number.
func chain(ctx context.Context, db *gorm.DB, events []Event) ([]Event, error) {
	if len(events) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.EventID)
	}
	var kept []Event
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var head entity.AuditChain
		// The row is created outside a concurrent first write; the lock below
		// then serializes every writer.
		if err := tx.Where("id = ?", 1).FirstOrCreate(&head, &entity.AuditChain{ID: 1}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", 1).Take(&head).Error; err != nil {
			return err
		}
		var known []string
		if err := tx.Model(&entity.AuditEventSeq{}).Where("event_id IN ?", ids).Pluck("event_id", &known).Error; err != nil {
			return err
		}
		seen := make(map[string]bool, len(known))
		for _, id := range known {
			seen[id] = true
		}
		kept = make([]Event, 0, len(events))
		for _, event := range events {
			if seen[event.EventID] {
				continue
			}
			event.Seq = head.LastSeq + 1
			event.PrevHash = head.LastHash
			event.Hash = event.hashOf()
			head.LastSeq = event.Seq
			head.LastHash = event.Hash
			kept = append(kept, event)
		}
		for _, event := range kept {
			if err := tx.Create(&entity.AuditEventSeq{EventID: event.EventID, Seq: event.Seq}).Error; err != nil {
				return err
			}
		}
		if len(kept) == 0 {
			return nil
		}
		return tx.Model(&entity.AuditChain{}).Where("id = ?", 1).
			Updates(map[string]interface{}{"last_seq": head.LastSeq, "last_hash": head.LastHash}).Error
	})
	if err != nil {
		return nil, fmt.Errorf("append %d events to the audit chain: %w", len(events), err)
	}
	return kept, nil
}

// ChainHead returns the number and hash of the last event in the chain.
func ChainHead(ctx context.Context, db *gorm.DB) (uint64, string, error) {
	if db == nil {
		db = dao.DB
	}
	var head entity.AuditChain
	err := db.WithContext(ctx).Where("id = ?", 1).Take(&head).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, "", ErrChainEmpty
	}
	if err != nil {
		return 0, "", err
	}
	if head.LastSeq == 0 {
		return 0, "", ErrChainEmpty
	}
	return head.LastSeq, head.LastHash, nil
}

// headBefore reads the chain head as a batch about to be numbered would
// continue it: the number and the hash the batch links to. A chain without
// events reads (0, "").
func headBefore(ctx context.Context, db *gorm.DB) (uint64, string, error) {
	var head entity.AuditChain
	err := db.WithContext(ctx).Where("id = ?", 1).Take(&head).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	return head.LastSeq, head.LastHash, nil
}

// unnumber gives a batch's numbers back after the store refused it: the event
// ids leave audit_event_seq and the chain head returns to where the batch
// began, so the same events are numbered once more on their next delivery.
// When another writer already continued the chain past the batch, the head
// stays where it is and the batch is numbered after those events instead.
func unnumber(ctx context.Context, db *gorm.DB, preSeq uint64, preHash string, numbered []Event) error {
	if len(numbered) == 0 {
		return nil
	}
	ids := make([]string, 0, len(numbered))
	endSeq, endHash := numbered[len(numbered)-1].Seq, numbered[len(numbered)-1].Hash
	for _, event := range numbered {
		ids = append(ids, event.EventID)
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var head entity.AuditChain
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", 1).Take(&head).Error; err != nil {
			return err
		}
		// The rollback is a rewind only while the head is still at this
		// batch's end. Past it, later events already continue the chain with
		// their own numbers and keep them.
		if head.LastSeq != endSeq || head.LastHash != endHash {
			return nil
		}
		if err := tx.Where("event_id IN ?", ids).Delete(&entity.AuditEventSeq{}).Error; err != nil {
			return err
		}
		return tx.Model(&entity.AuditChain{}).Where("id = ?", 1).
			Updates(map[string]interface{}{"last_seq": preSeq, "last_hash": preHash}).Error
	})
}
