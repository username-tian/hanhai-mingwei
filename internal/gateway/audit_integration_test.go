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

package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/server/config"
)

// The integration tier: a call made through the gateway's wire is an audit
// event that reaches the real message queue and the real column store, with
// what the call used. Run it with
//
//	bash build.sh --test-integration-go -v -run TestACallIsAuditedThroughTheRealQueueAndColumnStore ./internal/gateway/...
//
// It needs the message queue and the column store of the Compose deployment
// (AUDIT_IT_NATS and AUDIT_IT_CLICKHOUSE name them) and the column store's
// credentials (AUDIT_IT_CLICKHOUSE_USER and AUDIT_IT_CLICKHOUSE_PASSWORD, or
// else those docker/.env configures). It is skipped when the column store is
// not answering. Nothing else is touched: the run gets a database of its own
// in the column store and drops it when it is over.

// openColumnStore connects to the real column store and gives the run a
// database of its own, so runs never see each other's rows. The database is
// dropped when the run is over.
func openColumnStore(t *testing.T) *audit.ClickHouse {
	t.Helper()
	raw := os.Getenv("AUDIT_IT_CLICKHOUSE")
	if raw == "" {
		raw = "http://127.0.0.1:8123"
	}
	endpoint, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse AUDIT_IT_CLICKHOUSE: %v", err)
	}
	port := 8123
	if parsed, err := strconv.Atoi(endpoint.Port()); err == nil {
		port = parsed
	}
	user, password := columnStoreCredentials(t)
	// The name is made here, of a time and nothing a caller sends.
	database := "gateway_it_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	store, err := audit.NewClickHouse(config.ClickhouseConfig{
		Host: endpoint.Hostname(), HTTPPort: port, User: user, Password: password, Database: database,
	}, 0)
	if err != nil {
		t.Fatalf("open the column store: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := store.EnsureSchema(ctx); err != nil {
		t.Skipf("the column store is not answering at %s: %v", raw, err)
	}
	t.Cleanup(func() { dropDatabase(t, endpoint, user, password, database) })
	return store
}

// dropDatabase removes the database of this run and nothing else, over the
// HTTP interface the store itself speaks.
func dropDatabase(t *testing.T, endpoint *url.URL, user, password, database string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader("DROP DATABASE IF EXISTS "+database))
	if err != nil {
		t.Errorf("build the request that drops the database of the run: %v", err)
		return
	}
	request.SetBasicAuth(user, password)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Errorf("drop the database of the run: %v", err)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("dropping the database of the run was answered with %s", response.Status)
	}
}

// columnStoreCredentials is how the run opens the column store: the variables
// of the integration tier, or else what the Compose deployment of this
// checkout is configured with.
func columnStoreCredentials(t *testing.T) (user, password string) {
	t.Helper()
	user, password = os.Getenv("AUDIT_IT_CLICKHOUSE_USER"), os.Getenv("AUDIT_IT_CLICKHOUSE_PASSWORD")
	if user != "" && password != "" {
		return user, password
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "docker", ".env"))
	if err != nil {
		t.Skipf("set AUDIT_IT_CLICKHOUSE_USER and AUDIT_IT_CLICKHOUSE_PASSWORD to open the column store: %v", err)
	}
	unquote := func(value string) string {
		return strings.Trim(strings.TrimSpace(value), `"'`)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		name, value, _ := strings.Cut(line, "=")
		switch name {
		case "CLICKHOUSE_USER":
			user = unquote(value)
		case "CLICKHOUSE_PASSWORD":
			password = unquote(value)
		}
	}
	if user == "" || password == "" {
		t.Skip("set AUDIT_IT_CLICKHOUSE_USER and AUDIT_IT_CLICKHOUSE_PASSWORD to open the column store")
	}
	return user, password
}

func TestACallIsAuditedThroughTheRealQueueAndColumnStore(t *testing.T) {
	store := openColumnStore(t)
	natsURL := os.Getenv("AUDIT_IT_NATS")
	if natsURL == "" {
		natsURL = "nats://127.0.0.1:4222"
	}

	// The vendor's endpoint, the gateway's store with the models and the
	// chain of the audit record in it, the gateway and its client. A shared
	// in-memory database: the pipeline writes the chain from its own
	// goroutine, which may hold another connection.
	t.Setenv(common.EnvAllowAnyHost, "true")
	v := &vendor{t: t}
	endpoint := httptest.NewServer(v)
	t.Cleanup(endpoint.Close)
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(append(append([]any{}, wireTables...), &entity.AuditChain{}, &entity.AuditEventSeq{})...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed(t, db, endpoint.URL)
	w := serveWire(t, db, v, endpoint.URL)

	// The audit record as a process runs it: every event the gateway records
	// travels the real message queue into the real column store.
	pipeline, err := audit.Start(t.Context(), audit.Options{NATSURL: natsURL, SpoolDir: t.TempDir(), Store: store, DB: db})
	if err != nil {
		t.Fatalf("start the audit record: %v", err)
	}
	t.Cleanup(pipeline.Close)

	// A call that used tokens, and one that failed.
	driver, _ := w.driver(t, wireUser, "model-chat")
	answer, err := driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil)
	if err != nil || answer == nil || answer.Answer == nil || *answer.Answer != "Hello from the vendor" {
		t.Fatalf("the completion through the gateway = (%+v, %v)", answer, err)
	}
	down, _ := w.driver(t, wireUser, "model-down")
	if _, err = down.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil); err == nil {
		t.Fatal("the completion on the model that is down succeeded")
	}
	if err = pipeline.Flush(t.Context()); err != nil {
		t.Fatalf("the audit record did not catch up with the queue: %v", err)
	}

	// The call is one event in the column store, with what it used and the
	// status of a call the model answered.
	events, total, err := store.Search(t.Context(), audit.Filter{
		Operation: "model.chat", ResourceKind: "model", ResourceID: "model-chat", Limit: 10,
	})
	if err != nil || total != 1 || len(events) != 1 {
		t.Fatalf("the calls on model-chat in the column store = (%d events, total %d, %v), want the one call", len(events), total, err)
	}
	event := events[0]
	var detail map[string]any
	if err := json.Unmarshal(event.Detail, &detail); err != nil {
		t.Fatalf("read the audit detail: %v", err)
	}
	if event.Category != string(audit.CategoryModel) || event.UserID != wireUser || event.TenantID != wireTeam || event.Error != "" || event.StatusCode != http.StatusOK {
		t.Errorf("the event = %+v, want a model call by %s in %s that the model answered", event, wireUser, wireTeam)
	}
	if detail["prompt_tokens"] != float64(11) || detail["completion_tokens"] != float64(7) || detail["total_tokens"] != float64(18) || detail["succeeded"] != true {
		t.Errorf("the detail = %v, want the tokens the vendor reported", detail)
	}
	if spent, ok := detail["elapsed_ms"].(float64); !ok || spent < 0 {
		t.Errorf("the detail says nothing of how long the call took: %v", detail["elapsed_ms"])
	}

	// The failed call is there too, as failed: with the status the provider
	// answered with and what it said, and with what the call came to.
	events, total, err = store.Search(t.Context(), audit.Filter{
		Operation: "model.chat", ResourceKind: "model", ResourceID: "model-down", Limit: 10,
	})
	if err != nil || total != 1 || len(events) != 1 {
		t.Fatalf("the failed calls on model-down in the column store = (%d events, total %d, %v), want the one call", len(events), total, err)
	}
	if events[0].StatusCode != http.StatusServiceUnavailable || !strings.Contains(events[0].Error, "the vendor is down for maintenance") {
		t.Errorf("the failed event keeps the status %d and says %q, want the provider's 503 and message", events[0].StatusCode, events[0].Error)
	}
	if err := json.Unmarshal(events[0].Detail, &detail); err != nil || detail["succeeded"] != false {
		t.Errorf("the failed event's detail = %v (%v), want succeeded false", detail, err)
	}

	// Nothing else of this run reached the store, and the chain is whole.
	if _, total, err = store.Search(t.Context(), audit.Filter{Limit: 100}); err != nil || total != 2 {
		t.Fatalf("the column store holds %d events of this run (%v), want the two calls", total, err)
	}
	if head, _, err := audit.ChainHead(t.Context(), db); err != nil || head != 2 {
		t.Fatalf("the chain head = (%d, %v), want 2", head, err)
	}
	if verified, err := audit.Verify(t.Context(), store); err != nil || verified.Seq != 0 || verified.Checked != 2 {
		t.Fatalf("the chain over the real column store verifies as %+v (%v), want whole over 2 events", verified, err)
	}
}
