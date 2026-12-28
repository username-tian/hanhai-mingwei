//go:build integration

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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/server/config"
	"hanhai-mingwei/internal/storage"

	"gorm.io/gorm"
)

// integrationStore connects to the ClickHouse named by the environment and
// gives the run a database of its own, so runs never see each other's rows.
func integrationStore(t *testing.T) *ClickHouse {
	t.Helper()
	raw := os.Getenv("AUDIT_IT_CLICKHOUSE")
	if raw == "" {
		raw = "http://127.0.0.1:8123"
	}
	endpoint, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse AUDIT_IT_CLICKHOUSE: %v", err)
	}
	user, password := os.Getenv("AUDIT_IT_CLICKHOUSE_USER"), os.Getenv("AUDIT_IT_CLICKHOUSE_PASSWORD")
	if user == "" {
		user, password = "ragflow", "infini_rag_flow"
	}
	database := fmt.Sprintf("audit_it_%d", time.Now().UnixNano())
	store, err := NewClickHouse(config.ClickhouseConfig{
		Host: endpoint.Hostname(), HTTPPort: portOf(endpoint), User: user, Password: password, Database: database,
	}, 0)
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := store.EnsureSchema(ctx); err != nil {
		t.Skipf("ClickHouse is not answering at %s: %v", raw, err)
	}
	t.Cleanup(func() {
		// The database of this run alone is dropped; nothing else is touched.
		_, _ = store.call(context.Background(), "DROP DATABASE IF EXISTS "+database)
	})
	return store
}

func portOf(endpoint *url.URL) int {
	port := 80
	if endpoint.Port() != "" {
		fmt.Sscanf(endpoint.Port(), "%d", &port)
	}
	return port
}

// TestPipelineThroughRealQueueAndColumnStore runs the whole path against the
// real message queue and the real column store: events recorded through the
// HTTP middleware and directly, numbered once by the chain, written to the
// column store, read back, and verified.
func TestPipelineThroughRealQueueAndColumnStore(t *testing.T) {
	started := time.Now()
	natsURL := os.Getenv("AUDIT_IT_NATS")
	if natsURL == "" {
		natsURL = "nats://127.0.0.1:4222"
	}
	store := integrationStore(t)
	db := newChainDB(t)
	p, err := Start(t.Context(), Options{NATSURL: natsURL, SpoolDir: t.TempDir(), Store: store, DB: db})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(p.Close)
	deadline := time.Now().Add(15 * time.Second)
	for !p.connected() {
		if time.Now().After(deadline) {
			t.Skipf("NATS is not answering at %s", natsURL)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("connecting took %s", time.Since(started))

	// A conversation call through the middleware.
	original := Record
	Record = original
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("tenant_id", "tenant-1")
		c.Next()
	}, Middleware(CategoryRequest))
	router.POST("/api/v1/agentbots/agent-1/completions", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString("data: {\"content\":\"你\"}\n\ndata: {\"content\":\"好\"}\n\ndata: [DONE]\n\n")
	})
	for i := range 3 {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/agentbots/agent-1/completions", strings.NewReader(`{"query":"问题"}`))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), request)
		// A direct event, as the authorization layer writes one.
		Record(Event{Category: CategoryAuthorization, Operation: "grant.set", UserID: "user-1", TenantID: "tenant-1",
			ResourceKind: "dataset", ResourceID: "kb-1", Detail: DetailOf(map[string]any{"before": nil, "after": "view"})})
		_ = i
	}
	step := time.Now()
	if err := p.Flush(t.Context()); err != nil {
		t.Fatalf("the pipeline did not catch up: %v", err)
	}
	t.Logf("first flush took %s", time.Since(step))

	events, total, err := store.Search(t.Context(), Filter{Limit: 100})
	if err != nil || total != 6 || len(events) != 6 {
		t.Fatalf("search = (%d events, total %d, %v), want 6", len(events), total, err)
	}
	result, err := Verify(t.Context(), store)
	if err != nil || result.Seq != 0 || result.Checked != 6 {
		t.Fatalf("verify = (%+v, %v) over the real column store, want a whole chain of 6", result, err)
	}
	if head, _, err := ChainHead(t.Context(), db); err != nil || head != 6 {
		t.Fatalf("chain head = (%d, %v), want 6", head, err)
	}

	// The question and the answer came back as they were recorded.
	answers, _, err := store.Search(t.Context(), Filter{Keyword: "问题", Limit: 10})
	if err != nil || len(answers) != 3 {
		t.Fatalf("keyword search = (%d events, %v), want the three questions", len(answers), err)
	}
	var detail struct {
		Question string `json:"question"`
		Answer   string `json:"answer"`
	}
	if err := json.Unmarshal(answers[0].Detail, &detail); err != nil || detail.Question != "问题" || detail.Answer != "你好" {
		t.Fatalf("detail = (%+v, %v), want the question and the streamed answer", detail, err)
	}
	one, err := store.Get(t.Context(), 1)
	if err != nil || one.Seq != 1 || one.Hash != one.hashOf() {
		t.Fatalf("the first event = (%+v, %v), want the event whose hash verifies", one, err)
	}

	// A second pipeline sharing the queue extends the same chain.
	step = time.Now()
	other, err := Start(t.Context(), Options{NATSURL: natsURL, SpoolDir: t.TempDir(), Store: store, DB: db})
	if err != nil {
		t.Fatalf("start a second pipeline: %v", err)
	}
	other.record(event("from-the-second-pipeline"))
	if err := other.Flush(t.Context()); err != nil {
		t.Fatalf("the second pipeline did not catch up: %v", err)
	}
	t.Logf("second pipeline took %s", time.Since(step))
	step = time.Now()
	other.Close()
	t.Logf("closing the second pipeline took %s", time.Since(step))
	if head, _, err := ChainHead(t.Context(), db); err != nil || head != 7 {
		t.Fatalf("chain head = (%d, %v), want 7 after a second writer", head, err)
	}
	if result, err := Verify(t.Context(), store); err != nil || result.Seq != 0 {
		t.Fatalf("verify after a second writer = (%+v, %v), want whole", result, err)
	}
}

// TestArchiveThroughRealColumnStore archives from the real column store into
// an object storage and reads the copy back.
func TestArchiveThroughRealColumnStore(t *testing.T) {
	store := integrationStore(t)
	db := newChainDB(t)
	if err := db.AutoMigrate(&entity.AuditArchive{}); err != nil {
		t.Fatalf("migrate the archive table: %v", err)
	}
	batch := []Event{event("old-1"), event("old-2")}
	batch[0].Time, batch[1].Time = time.Now().Add(-400*time.Hour), time.Now().Add(-399*time.Hour)
	kept, err := chain(t.Context(), db, batch)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if err := store.Insert(t.Context(), kept); err != nil {
		t.Fatalf("insert: %v", err)
	}
	objects := storage.NewMemoryStorage()
	count, err := (&Archiver{Store: store, DB: db, Objects: objects, Window: 24 * time.Hour}).Run(t.Context())
	if err != nil || count != 2 {
		t.Fatalf("archive = (%d, %v), want the two old events", count, err)
	}
	var record entity.AuditArchive
	if err := db.Order("month DESC").Take(&record).Error; err != nil {
		t.Fatalf("the archive was not recorded: %v", err)
	}
	archived, err := ReadPart(t.Context(), objects, record.ObjectKey)
	if err != nil || len(archived) != 2 || archived[1].Hash != kept[1].Hash {
		t.Fatalf("archived events = (%+v, %v)", archived, err)
	}
	if _, total, err := store.Search(t.Context(), Filter{}); err != nil || total != 2 {
		t.Fatalf("the column store holds %d events after archiving (%v), want both kept", total, err)
	}
	if !errors.Is(err, err) {
		t.Fatal("unreachable")
	}
}

var _ = gorm.ErrRecordNotFound
