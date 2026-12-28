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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/server/config"
	"hanhai-mingwei/internal/storage"
)

// fakeClickHouse answers the HTTP interface like the column store: it keeps
// the rows of an insert and serves them back.
type fakeClickHouse struct {
	mu   sync.Mutex
	rows []map[string]any
	seen []string
	fail bool
}

func (f *fakeClickHouse) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	query := r.URL.Query().Get("query")
	if query == "" {
		payload, _ := io.ReadAll(r.Body)
		query = string(payload)
	}
	f.seen = append(f.seen, query)
	if f.fail {
		http.Error(w, "storage is down", http.StatusInternalServerError)
		return
	}
	if strings.HasPrefix(query, "INSERT") {
		decoder := json.NewDecoder(r.Body)
		for {
			row := map[string]any{}
			if decoder.Decode(&row) != nil {
				break
			}
			f.rows = append(f.rows, row)
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	if strings.Contains(query, "count()") {
		_, _ = w.Write([]byte("{\"count()\":\"" + itoa(len(f.rows)) + "\"}\n"))
		return
	}
	// Rows are served newest first by default, as the column store does; a
	// chain-order read is served oldest first.
	rows := f.rows
	if _, after, found := strings.Cut(query, "WHERE seq = "); found {
		rows = nil
		if index := int(after[0]-'0') - 1; index >= 0 && index < len(f.rows) {
			rows = []map[string]any{f.rows[index]}
		}
	}
	first, last, step := len(rows)-1, -1, -1
	if strings.Contains(query, "ORDER BY seq") && !strings.Contains(query, "DESC") {
		first, last, step = 0, len(rows), 1
	}
	for i := first; i != last; i += step {
		line, _ := json.Marshal(rows[i])
		_, _ = w.Write(append(line, '\n'))
	}
}

func itoa(value int) string {
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	if digits == "" {
		return "0"
	}
	return digits
}

func newFakeStore(t *testing.T) (*ClickHouse, *fakeClickHouse) {
	t.Helper()
	fake := &fakeClickHouse{}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)
	store, err := NewClickHouse(config.ClickhouseConfig{Host: "ignored"}, 0)
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	store.baseURL.Host = strings.TrimPrefix(server.URL, "http://")
	return store, fake
}

// TestClickHouseWritesAndReadsEvents verifies the wire form: what is written
// is read back as the same event, with the hash that verifies.
func TestClickHouseWritesAndReadsEvents(t *testing.T) {
	store, fake := newFakeStore(t)
	batch := []Event{event("a"), event("b")}
	batch[1].Time = batch[1].Time.Add(time.Second)
	kept, err := chain(t.Context(), newChainDB(t), batch)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if err := store.Insert(t.Context(), kept); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if len(fake.rows) != 2 || fake.rows[0]["detail"] != `{"question":"q-a"}` || fake.rows[0]["ts"] != "2023-11-14 22:13:20.000" {
		t.Fatalf("rows = %+v", fake.rows)
	}

	events, total, err := store.Search(t.Context(), Filter{UserID: "u"})
	if err != nil || total != 2 || len(events) != 2 || events[0].Seq != 2 {
		t.Fatalf("search = (%+v, %d, %v), want both events newest first", events, total, err)
	}
	// What comes back verifies against the chain it was written into.
	if break_ := verifyEvents(t, store); break_.Seq != 0 {
		t.Fatalf("the stored chain verifies as broken at %d: %s", break_.Seq, break_.Reason)
	}
	got, err := store.Get(t.Context(), 1)
	if err != nil || got.EventID != "a" || string(got.Detail) != `{"question":"q-a"}` {
		t.Fatalf("get = (%+v, %v)", got, err)
	}
	if _, err := store.Get(t.Context(), 9); err != ErrNotFound {
		t.Fatalf("get a missing event: error = %v, want %v", err, ErrNotFound)
	}

	// While the store is down the failure reaches the caller.
	fake.fail = true
	if err := store.Insert(t.Context(), kept); err == nil {
		t.Fatalf("an insert into a down store succeeded")
	}
}

func verifyEvents(t *testing.T, store Store) Break {
	t.Helper()
	result, err := Verify(t.Context(), store)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	return result
}

// TestArchiveCopiesAndNeverRepeats verifies that events past the window are
// copied to object storage as a second keep, that the archive reads back as
// the same chain, and that a second pass copies nothing again.
func TestArchiveCopiesAndNeverRepeats(t *testing.T) {
	db := newChainDB(t)
	if err := db.AutoMigrate(&entity.AuditArchive{}); err != nil {
		t.Fatalf("migrate the archive table: %v", err)
	}
	store := &memoryStore{}
	// Two events a year old and one from now.
	old := time.Now().Add(-365 * 24 * time.Hour)
	batch := []Event{event("old-1"), event("old-2"), event("new")}
	batch[0].Time, batch[1].Time, batch[2].Time = old, old.Add(time.Second), time.Now()
	kept, err := chain(t.Context(), db, batch)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if err := store.Insert(t.Context(), kept); err != nil {
		t.Fatalf("insert: %v", err)
	}
	objects := storage.NewMemoryStorage()
	archiver := &Archiver{Store: store, DB: db, Objects: objects, Window: 90 * 24 * time.Hour}

	count, err := archiver.Run(t.Context())
	if err != nil || count != 2 {
		t.Fatalf("first pass = (%d, %v), want the two old events", count, err)
	}
	var record entity.AuditArchive
	if err := db.Order("month DESC").Take(&record).Error; err != nil {
		t.Fatalf("the archive was not recorded: %v", err)
	}
	if record.EventCount != 2 || record.FirstSeq != 1 || record.LastSeq != 2 || record.LastHash != kept[1].Hash || len(record.ContentSHA) != 64 {
		t.Fatalf("archive record = %+v", record)
	}
	archived, err := ReadPart(t.Context(), objects, record.ObjectKey)
	if err != nil || len(archived) != 2 || archived[0].EventID != "old-1" || archived[1].Hash != kept[1].Hash {
		t.Fatalf("archived events = (%+v, %v)", archived, err)
	}
	// The column store was not emptied.
	if len(store.all()) != 3 {
		t.Fatalf("the store holds %d events after archiving, want all 3", len(store.all()))
	}

	// Again in the same month: nothing is copied twice.
	if count, err := archiver.Run(t.Context()); err != nil || count != 0 {
		t.Fatalf("second pass = (%d, %v), want nothing", count, err)
	}
}

// TestArchiveWithoutObjectStorage verifies that archiving is simply off when
// no object storage is configured.
func TestArchiveWithoutObjectStorage(t *testing.T) {
	archiver := &Archiver{Store: &memoryStore{}, DB: newChainDB(t)}
	if _, err := archiver.Run(t.Context()); err != ErrArchiveDisabled {
		t.Fatalf("run without object storage: error = %v, want %v", err, ErrArchiveDisabled)
	}
}
