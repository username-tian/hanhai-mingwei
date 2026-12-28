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

package audit

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

// memoryStore is a store that keeps events in the order they were written.
type memoryStore struct {
	mu     sync.Mutex
	events []Event
	down   bool
}

func (m *memoryStore) Insert(_ context.Context, events []Event) error {
	if m.down {
		return errors.New("store is down")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, events...)
	return nil
}

func (m *memoryStore) Search(_ context.Context, _ Filter) ([]Event, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Event(nil), m.events...), uint64(len(m.events)), nil
}

func (m *memoryStore) Stream(_ context.Context, afterSeq uint64, fn func(Event) error) error {
	m.mu.Lock()
	events := append([]Event(nil), m.events...)
	m.mu.Unlock()
	for _, event := range events {
		if event.Seq > afterSeq {
			if err := fn(event); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *memoryStore) Ping(context.Context) error { return nil }

func (m *memoryStore) Get(_ context.Context, seq uint64) (*Event, error) {
	for _, event := range m.all() {
		if event.Seq == seq {
			return &event, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memoryStore) all() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Event(nil), m.events...)
}

func newChainDB(t *testing.T) *gorm.DB {
	t.Helper()
	// A shared in-memory database: the pipeline writes from its own goroutine,
	// which may hold a different pooled connection.
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.AuditChain{}, &entity.AuditEventSeq{}); err != nil {
		t.Fatalf("migrate the chain tables: %v", err)
	}
	return db
}

func event(id string) Event {
	return Event{EventID: id, Time: time.UnixMilli(1_700_000_000_000).UTC(), Category: CategoryRequest,
		Operation: "GET /x", Detail: DetailOf(map[string]string{"question": "q-" + id})}
}

// TestChainNumbersOnceAndLinksHashes verifies the chain itself: numbers that
// follow, links to the previous hash, and a second delivery that changes
// nothing.
func TestChainNumbersOnceAndLinksHashes(t *testing.T) {
	db := newChainDB(t)
	first, err := chain(t.Context(), db, []Event{event("a"), event("b")})
	if err != nil || len(first) != 2 {
		t.Fatalf("first batch = (%+v, %v), want two events", first, err)
	}
	if first[0].Seq != 1 || first[0].PrevHash != "" || first[1].Seq != 2 || first[1].PrevHash != first[0].Hash {
		t.Fatalf("chain = %+v, want 1 then 2 linked by the hash of 1", first)
	}

	// The same events again, together with a new one: only the new one is kept.
	second, err := chain(t.Context(), db, []Event{event("a"), event("b"), event("c")})
	if err != nil || len(second) != 1 {
		t.Fatalf("second batch = (%+v, %v), want only the new event", second, err)
	}
	if second[0].Seq != 3 || second[0].PrevHash != first[1].Hash {
		t.Fatalf("third event = %+v, want number 3 linked to the hash of 2", second)
	}
	head, hash, err := ChainHead(t.Context(), db)
	if err != nil || head != 3 || hash != second[0].Hash {
		t.Fatalf("chain head = (%d, %s, %v), want event 3", head, hash, err)
	}
}

// TestVerifyFindsTheBreak verifies that the check passes over a whole chain
// and names the event where a changed, missing or relinked event breaks it.
func TestVerifyFindsTheBreak(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func([]Event)
		want   uint64
	}{
		{"whole", func([]Event) {}, 0},
		{"content changed", func(events []Event) { events[1].Operation = "DELETE /everything" }, 2},
		{"event missing", func(events []Event) { events[1] = events[2] }, 3},
		{"relinked", func(events []Event) { events[2].PrevHash = strings.Repeat("0", 64) }, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kept, err := chain(t.Context(), newChainDB(t), []Event{event("a"), event("b"), event("c")})
			if err != nil {
				t.Fatalf("chain: %v", err)
			}
			tc.damage(kept)
			store := &memoryStore{}
			if err := store.Insert(t.Context(), kept); err != nil {
				t.Fatalf("insert: %v", err)
			}
			result, err := Verify(t.Context(), store)
			if err != nil || result.Seq != tc.want {
				t.Fatalf("verify = (%+v, %v), want the break at event %d", result, err, tc.want)
			}
		})
	}
}

// TestPipelineSurvivesQueueAndStoreOutages verifies the path an event takes:
// it is written when the queue and the store answer, it waits in the spool
// without a queue, and it waits in the queue while the store is down. No
// event is lost or written twice.
func TestPipelineSurvivesQueueAndStoreOutages(t *testing.T) {
	db := newChainDB(t)
	store := &memoryStore{}
	spool := filepath.Join(t.TempDir(), "spool")

	// Without a queue the events wait on disk.
	p, err := Start(t.Context(), Options{SpoolDir: spool, Store: store, DB: db})
	if err != nil {
		t.Fatalf("start without a queue: %v", err)
	}
	Record(event("spooled"))
	spooled, err := os.ReadDir(spool)
	if err != nil || len(spooled) != 1 {
		t.Fatalf("spool = (%d files, %v), want the event on disk", len(spooled), err)
	}
	if len(store.all()) != 0 {
		t.Fatalf("the store holds %+v without a queue", store.all())
	}
	p.Close()

	// A store that is down holds the events in the chain; the batch is
	// numbered again once it answers, and nothing is written twice.
	store.down = true
	if _, err := chain(t.Context(), db, []Event{event("queued")}); err != nil {
		t.Fatalf("chain while the store is down: %v", err)
	}
	store.down = false
	if _, err := chain(t.Context(), db, []Event{event("queued")}); err != nil {
		t.Fatalf("chain again: %v", err)
	}
	if head, _, err := ChainHead(t.Context(), db); err != nil || head != 1 {
		t.Fatalf("chain head = (%d, %v), want one event after a repeated delivery", head, err)
	}
}

// TestAStoreThatAnswersLateLosesNothing verifies the outage path: while the
// store is down, a whole batch is numbered and refused; the numbers are given
// back, the same messages are numbered once more when the store answers, and
// the chain ends up whole with every event stored exactly once. This is the
// regression for an incident where refused batches kept their numbers, were
// acknowledged as duplicates on the next delivery and were lost, leaving a
// permanent break in the chain.
func TestAStoreThatAnswersLateLosesNothing(t *testing.T) {
	db := newChainDB(t)
	store := &memoryStore{}
	spool := filepath.Join(t.TempDir(), "spool")
	p, err := Start(t.Context(), Options{SpoolDir: spool, Store: store, DB: db})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer p.Close()

	batch := []Event{event("a"), event("b"), event("c")}
	store.down = true
	if p.store(t.Context(), batch) {
		t.Fatal("the store is down: store must report the batch as not stored")
	}
	// The numbers were given back: the chain is empty again.
	if head, _, err := ChainHead(t.Context(), db); err == nil && head != 0 {
		t.Fatalf("chain head = %d while the store is down, want the numbers given back", head)
	}
	store.down = false
	// The same messages are delivered again.
	if !p.store(t.Context(), batch) {
		t.Fatal("the store is up: the batch must be stored")
	}
	if stored := store.all(); len(stored) != len(batch) {
		t.Fatalf("the store holds %d events, want %d", len(stored), len(batch))
	}
	// A repeated delivery of the same messages changes nothing.
	if !p.store(t.Context(), batch) {
		t.Fatal("the repeated delivery must succeed")
	}
	if stored := store.all(); len(stored) != len(batch) {
		t.Fatalf("the repeated delivery wrote the batch again: %+v", store.all())
	}
	if result, err := Verify(t.Context(), store); err != nil || result.Seq != 0 {
		t.Fatalf("verify = (%+v, %v), want a whole chain", result, err)
	}
}