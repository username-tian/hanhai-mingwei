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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/server"
	"hanhai-mingwei/internal/server/config"
)

// Store is where chained events are kept and read back.
type Store interface {
	// Insert writes chained events. Writing the same event again is not an
	// error: the store keeps one copy of each.
	Insert(ctx context.Context, events []Event) error
	// Search returns the events matching filter, newest first, and their number.
	Search(ctx context.Context, filter Filter) ([]Event, uint64, error)
	// Stream calls fn with every event in chain order, starting after seq.
	Stream(ctx context.Context, afterSeq uint64, fn func(Event) error) error
	// Get returns one event by its chain number.
	Get(ctx context.Context, seq uint64) (*Event, error)
	// Ping reports whether the store answers.
	Ping(ctx context.Context) error
}

// DefaultStore is the audit store of this process, built from the server
// configuration on first use. It is nil when the store cannot be addressed.
func DefaultStore() Store {
	defaultStoreOnce.Do(func() {
		settings := server.GetConfig()
		if settings == nil {
			return
		}
		clickhouse := settings.GetClickhouseConfig()
		store, err := NewClickHouse(clickhouse, clickhouse.HTTPPort)
		if err != nil {
			common.Error("The audit store address is invalid", err)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := store.EnsureSchema(ctx); err != nil {
			common.Warn("The audit column store is not ready; it is contacted again on first use", zap.String("error", err.Error()))
		}
		defaultStore = store
	})
	return defaultStore
}

var (
	defaultStoreOnce sync.Once
	defaultStore     Store
)

// Filter narrows a search. The zero value matches everything.
type Filter struct {
	From, To                 time.Time
	UserID, TenantID         string
	Category                 string
	Operation                string
	ResourceKind, ResourceID string
	Failed                   *bool
	Keyword                  string // matched in the path, the error and the detail
	Limit                    int
	Offset                   int
}

// ErrNotFound is returned for a chain number that holds no event.
var ErrNotFound = errors.New("no audit event has this number")

// ClickHouse is the column store. It is spoken to over its HTTP interface, so
// the server needs no driver for it.
type ClickHouse struct {
	baseURL  *url.URL
	user     string
	password string
	database string
	client   *http.Client
}

// NewClickHouse opens a handle. The handle is lazy: it connects on first use.
func NewClickHouse(settings config.ClickhouseConfig, httpPort int) (*ClickHouse, error) {
	if httpPort <= 0 {
		httpPort = 8123
	}
	base, err := url.Parse(fmt.Sprintf("http://%s:%d", settings.Host, httpPort))
	if err != nil {
		return nil, fmt.Errorf("parse the ClickHouse address: %w", err)
	}
	return &ClickHouse{baseURL: base, user: settings.User, password: settings.Password, database: settings.Database, client: &http.Client{Timeout: 60 * time.Second}}, nil
}

// ddl is the schema of the event table. Rows are keyed by event id and the
// copy with the highest chain number survives a merge, which is what makes a
// repeated write harmless. There is no time-to-live: nothing expires.
const ddl = "CREATE TABLE IF NOT EXISTS %s.audit_event (" +
	"seq UInt64, ts DateTime64(3), event_id String, user_id String, tenant_id String, role String," +
	"ip String, user_agent String, auth_via String, category String, operation String, api_path String," +
	"http_method String, status_code Int32, error String, duration_ms Int64, request_id String, session_id String," +
	"resource_kind String, resource_id String, detail String, incomplete UInt8, prev_hash String, hash String" +
	") ENGINE = ReplacingMergeTree(seq) PARTITION BY toYYYYMM(ts) ORDER BY event_id"

// EnsureSchema creates the database and the event table.
func (c *ClickHouse) EnsureSchema(ctx context.Context) error {
	if _, err := c.call(ctx, "CREATE DATABASE IF NOT EXISTS "+c.database); err != nil {
		return err
	}
	_, err := c.call(ctx, fmt.Sprintf(ddl, c.database))
	return err
}

// Ping reports whether the store answers.
func (c *ClickHouse) Ping(ctx context.Context) error {
	_, err := c.call(ctx, "SELECT 1")
	return err
}

// row is the wire form of an event; the keys are the column names.
type row struct {
	Seq          uint64 `json:"seq"`
	Ts           string `json:"ts"`
	EventID      string `json:"event_id"`
	UserID       string `json:"user_id"`
	TenantID     string `json:"tenant_id"`
	Role         string `json:"role"`
	IP           string `json:"ip"`
	UserAgent    string `json:"user_agent"`
	AuthVia      string `json:"auth_via"`
	Category     string `json:"category"`
	Operation    string `json:"operation"`
	APIPath      string `json:"api_path"`
	HTTPMethod   string `json:"http_method"`
	StatusCode   int32  `json:"status_code"`
	Error        string `json:"error"`
	DurationMS   int64  `json:"duration_ms"`
	RequestID    string `json:"request_id"`
	SessionID    string `json:"session_id"`
	ResourceKind string `json:"resource_kind"`
	ResourceID   string `json:"resource_id"`
	Detail       string `json:"detail"`
	Incomplete   uint8  `json:"incomplete"`
	PrevHash     string `json:"prev_hash"`
	Hash         string `json:"hash"`
}

func rowOf(event Event) row {
	detail := ""
	if len(event.Detail) > 0 {
		detail = string(event.Detail)
	}
	return row{
		Seq: event.Seq, Ts: event.Time.UTC().Format("2006-01-02 15:04:05.000"), EventID: event.EventID,
		UserID: event.UserID, TenantID: event.TenantID, Role: event.Role, IP: event.IP, UserAgent: event.UserAgent,
		AuthVia: event.AuthVia, Category: event.Category, Operation: event.Operation, APIPath: event.APIPath,
		HTTPMethod: event.HTTPMethod, StatusCode: int32(event.StatusCode), Error: event.Error, DurationMS: event.DurationMS,
		RequestID: event.RequestID, SessionID: event.SessionID, ResourceKind: event.ResourceKind, ResourceID: event.ResourceID,
		Detail: detail, Incomplete: boolByte(event.Incomplete), PrevHash: event.PrevHash, Hash: event.Hash,
	}
}

func boolByte(value bool) uint8 {
	if value {
		return 1
	}
	return 0
}

// Insert writes events in the JSONEachRow format.
func (c *ClickHouse) Insert(ctx context.Context, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	for _, event := range events {
		if err := encoder.Encode(rowOf(event)); err != nil {
			return err
		}
	}
	_, err := c.do(ctx, "INSERT INTO "+c.database+".audit_event FORMAT JSONEachRow", body.Bytes())
	return err
}

// call runs a statement and returns its body.
func (c *ClickHouse) call(ctx context.Context, statement string) ([]byte, error) {
	return c.do(ctx, statement, nil)
}

// do sends a statement to the HTTP interface. An insert carries the statement
// in the URL and the rows in the body; any other statement is the body.
func (c *ClickHouse) do(ctx context.Context, statement string, rows []byte) ([]byte, error) {
	target := *c.baseURL
	query := url.Values{}
	// Every statement names its database, so none is selected up front.
	var reader io.Reader
	requestMethod := http.MethodPost
	if rows != nil {
		query.Set("query", statement)
		// Dates come in a text form; JSON input reads a null as the default.
		query.Set("date_time_input_format", "best_effort")
		reader = bytes.NewReader(rows)
	} else {
		query.Set("default_format", "JSONEachRow")
		// Numbers come back as numbers, not as quoted strings.
		query.Set("output_format_json_quote_64bit_integers", "0")
		reader = strings.NewReader(statement)
	}
	target.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, requestMethod, target.String(), reader)
	if err != nil {
		return nil, err
	}
	request.SetBasicAuth(c.user, c.password)
	if rows != nil {
		request.Header.Set("Content-Type", "text/plain")
	}
	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("ClickHouse is unreachable: %w", err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("ClickHouse rejected the statement (%d): %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	return payload, nil
}

// quote renders a text literal for a statement.
func quote(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value) + "'"
}

// where renders the filter as a WHERE clause without the keyword.
func (f Filter) where() string {
	var clauses []string
	if !f.From.IsZero() {
		clauses = append(clauses, "ts >= "+quote(f.From.UTC().Format("2006-01-02 15:04:05.000")))
	}
	if !f.To.IsZero() {
		clauses = append(clauses, "ts < "+quote(f.To.UTC().Format("2006-01-02 15:04:05.000")))
	}
	for _, clause := range [][2]string{
		{"user_id", f.UserID}, {"tenant_id", f.TenantID}, {"category", f.Category}, {"operation", f.Operation},
		{"resource_kind", f.ResourceKind}, {"resource_id", f.ResourceID},
	} {
		if clause[1] != "" {
			clauses = append(clauses, clause[0]+" = "+quote(clause[1]))
		}
	}
	// An event failed when it carries an error or an HTTP status that is one.
	if f.Failed != nil {
		failed := "(error != '' OR status_code >= 400)"
		if !*f.Failed {
			failed = "NOT " + failed
		}
		clauses = append(clauses, failed)
	}
	if len(clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(clauses, " AND ")
}

// keywordClause matches the keyword in the fields the summary projection
// displays (工单 P0-1: the route path only). The detail and error columns hold
// content and provider messages — searching them would leak by hit count what
// the projection refuses to show.
func keywordClause(keyword string) string {
	if keyword == "" {
		return ""
	}
	return "(positionCaseInsensitive(api_path, " + quote(keyword) + ") > 0)"
}

// condition joins the filter clause and the keyword conditions.
func condition(filter Filter) string {
	where, keyword := filter.where(), keywordClause(filter.Keyword)
	switch {
	case keyword == "":
	case where == "":
		where = " WHERE " + keyword
	default:
		where += " AND " + keyword
	}
	return where
}

const selectedColumns = "seq, ts, event_id, user_id, tenant_id, role, ip, user_agent, auth_via, category, operation," +
	" api_path, http_method, status_code, error, duration_ms, request_id, session_id, resource_kind, resource_id," +
	" detail, incomplete, prev_hash, hash"

// Search returns the matching events, newest first.
func (c *ClickHouse) Search(ctx context.Context, filter Filter) ([]Event, uint64, error) {
	where := condition(filter)
	var head struct {
		Count json.Number `json:"count()"`
	}
	payload, err := c.call(ctx, "SELECT count() FROM "+c.database+".audit_event FINAL"+where)
	if err != nil {
		return nil, 0, err
	}
	if err := json.Unmarshal(payload, &head); err != nil {
		return nil, 0, fmt.Errorf("read the event count: %w", err)
	}
	total, _ := strconv.ParseUint(head.Count.String(), 10, 64)
	limit, offset := filter.Limit, filter.Offset
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	statement := "SELECT " + selectedColumns + " FROM " + c.database + ".audit_event FINAL" + where +
		" ORDER BY seq DESC LIMIT " + strconv.Itoa(limit) + " OFFSET " + strconv.Itoa(offset)
	payload, err = c.call(ctx, statement)
	if err != nil {
		return nil, 0, err
	}
	events, err := decodeRows(payload)
	return events, total, err
}

// Get returns the event with the chain number seq.
func (c *ClickHouse) Get(ctx context.Context, seq uint64) (*Event, error) {
	payload, err := c.call(ctx, "SELECT "+selectedColumns+" FROM "+c.database+".audit_event FINAL WHERE seq = "+
		strconv.FormatUint(seq, 10)+" LIMIT 1")
	if err != nil {
		return nil, err
	}
	events, err := decodeRows(payload)
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return nil, ErrNotFound
	}
	return &events[0], nil
}

// Stream calls fn with every event after afterSeq, in chain order.
func (c *ClickHouse) Stream(ctx context.Context, afterSeq uint64, fn func(Event) error) error {
	statement := "SELECT " + selectedColumns + " FROM " + c.database + ".audit_event FINAL WHERE seq > " +
		strconv.FormatUint(afterSeq, 10) + " ORDER BY seq"
	target := *c.baseURL
	query := url.Values{}
	query.Set("default_format", "JSONEachRow")
	query.Set("output_format_json_quote_64bit_integers", "0")
	target.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), strings.NewReader(statement))
	if err != nil {
		return err
	}
	request.SetBasicAuth(c.user, c.password)
	response, err := c.client.Do(request)
	if err != nil {
		return fmt.Errorf("ClickHouse is unreachable: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		return fmt.Errorf("ClickHouse rejected the statement (%d): %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}
	decoder := json.NewDecoder(bufio.NewReaderSize(response.Body, 1<<20))
	for {
		var stored row
		if err := decoder.Decode(&stored); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read an event: %w", err)
		}
		if err := fn(stored.event()); err != nil {
			return err
		}
	}
}

// decodeRows reads the events of a search result, newest first.
func decodeRows(payload []byte) ([]Event, error) {
	events := make([]Event, 0)
	decoder := json.NewDecoder(bytes.NewReader(payload))
	for {
		var stored row
		if err := decoder.Decode(&stored); err != nil {
			if errors.Is(err, io.EOF) {
				return events, nil
			}
			return nil, fmt.Errorf("read an event: %w", err)
		}
		events = append(events, stored.event())
	}
}

// event converts a stored row back to an event.
func (r row) event() Event {
	event := Event{
		EventID: r.EventID, UserID: r.UserID, TenantID: r.TenantID, Role: r.Role, IP: r.IP, UserAgent: r.UserAgent,
		AuthVia: r.AuthVia, Category: r.Category, Operation: r.Operation, APIPath: r.APIPath, HTTPMethod: r.HTTPMethod,
		StatusCode: int(r.StatusCode), Error: r.Error, DurationMS: r.DurationMS, RequestID: r.RequestID,
		SessionID: r.SessionID, ResourceKind: r.ResourceKind, ResourceID: r.ResourceID,
		Incomplete: r.Incomplete == 1, Seq: r.Seq, PrevHash: r.PrevHash, Hash: r.Hash,
	}
	// ClickHouse returns DateTime64 as text, or as a unix number.
	if ts, err := time.Parse("2006-01-02 15:04:05.000", r.Ts); err == nil {
		event.Time = ts
	} else if millis, err := strconv.ParseInt(r.Ts, 10, 64); err == nil {
		event.Time = time.UnixMilli(millis)
	}
	if r.Detail != "" {
		event.Detail = json.RawMessage(r.Detail)
	}
	return event
}
