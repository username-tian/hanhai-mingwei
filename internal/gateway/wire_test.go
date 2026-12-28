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
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// The gateway over its own wire, end to end: the server on an httptest
// listener, the client and its driver over HTTP, a metadata store with saved
// models, and a provider's endpoint that speaks what the real drivers speak.

const (
	wireToken = "the-token-that-opens-the-gateway"
	wireTeam  = "team-wire"
	wireOwner = "owner-wire"
	wireUser  = "user-wire"
	// storedKey is the credential of the saved instances. It opens nothing;
	// the tests look for it where it must not appear.
	storedKey = "sk-testfixture-3a616648ee5bc6d80"
)

func ref[T any](value T) *T { return &value }

// speech is a piece of audio: not text, and not valid UTF-8.
var speech = []byte{0xFF, 0xFB, 0x90, 0x44, 'I', 'D', '3', 0x03, 0x00, 0xFF, 0xFE, 0x00, 0xC2}

// recording is a piece of audio in a file, the way a caller of a transcription
// holds one.
var recording = []byte{0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x41, 0x56, 0x45, 0xFF, 0xFE}

// document is a small PDF with bytes in it that are not text.
var document = append([]byte("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"), 0x00, 0xFF, 0x80, '\n')

// The two completions the endpoint streams. The first thinks, then answers;
// the second answers a little and calls a tool. Both end with the usage.
var plainStream = []string{
	`{"id":"chatcmpl-stream","model":"vendor-chat","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"let me think"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-stream","model":"vendor-chat","choices":[{"index":0,"delta":{"content":"Hel"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-stream","model":"vendor-chat","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":null}]}`,
	`{"id":"chatcmpl-stream","model":"vendor-chat","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	`{"id":"chatcmpl-stream","model":"vendor-chat","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
}

var toolStream = []string{
	`{"id":"chatcmpl-tools","model":"vendor-chat","choices":[{"index":0,"delta":{"content":"Checking."},"finish_reason":null}]}`,
	`{"id":"chatcmpl-tools","model":"vendor-chat","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"weather","arguments":""}}]},"finish_reason":null}]}`,
	`{"id":"chatcmpl-tools","model":"vendor-chat","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":\"Paris\"}"}}]},"finish_reason":"tool_calls"}]}`,
	`{"id":"chatcmpl-tools","model":"vendor-chat","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`,
}

// vendor is a provider's endpoint: what the OpenAI-compatible driver and the
// OpenAI and Mistral OCR drivers talk to. It keeps what it was asked.
type vendor struct {
	t *testing.T

	mu      sync.Mutex
	hits    []string
	bodies  []map[string]any
	auth    []string
	uploads [][]byte
	names   []string
	scanned []byte

	// slow sends a streamed completion a piece at a time, and gaveUp says a
	// stream was abandoned before it was over.
	slow   atomic.Bool
	gaveUp atomic.Bool
}

func (v *vendor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	v.hits = append(v.hits, r.Method+" "+r.URL.Path)
	v.auth = append(v.auth, r.Header.Get("Authorization"))
	v.mu.Unlock()

	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/chat/completions"):
		v.chat(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/embeddings"):
		body := v.read(w, r)
		if body == nil {
			return
		}
		if texts, _ := body["input"].([]any); len(texts) != 2 {
			v.t.Errorf("embeddings input = %v, want two texts", body["input"])
		}
		v.json(w, `{"id":"emb-1","data":[{"index":0,"embedding":[0.1,0.2,0.3]},{"index":1,"embedding":[0.4,0.5,0.6]}],"usage":{"prompt_tokens":4,"total_tokens":4}}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/rerank"):
		body := v.read(w, r)
		if body == nil {
			return
		}
		if documents, _ := body["documents"].([]any); body["query"] != "which" || len(documents) != 2 {
			v.t.Errorf("rerank query and documents = %v and %d, want which and 2", body["query"], len(documents))
		}
		v.json(w, `{"id":"rr-1","results":[{"index":1,"relevance_score":0.91},{"index":0,"relevance_score":0.12}],"usage":{"prompt_tokens":6,"total_tokens":6}}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/ocr"):
		v.ocr(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/audio/transcriptions"):
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			v.t.Errorf("read the transcription's form: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			v.t.Errorf("read the transcription's file: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer file.Close()
		audio, _ := io.ReadAll(file)
		if r.FormValue("model") != "vendor-asr" {
			v.t.Errorf("transcription model = %q, want vendor-asr", r.FormValue("model"))
		}
		v.mu.Lock()
		v.uploads = append(v.uploads, audio)
		v.names = append(v.names, header.Filename)
		v.mu.Unlock()
		v.json(w, `{"text":"transcribed words"}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/audio/speech"):
		body := v.read(w, r)
		if body == nil {
			return
		}
		if body["input"] != "hello there" || body["voice"] != "alloy" {
			v.t.Errorf("speech input and voice = %v and %v", body["input"], body["voice"])
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(speech[:5])
		w.(http.Flusher).Flush()
		_, _ = w.Write(speech[5:])
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/models"):
		v.json(w, `{"object":"list","data":[{"id":"vendor-chat","object":"model"}]}`)
	default:
		v.t.Errorf("the endpoint was asked for %s %s, which it does not serve", r.Method, path)
		http.NotFound(w, r)
	}
}

// chat answers a completion, streamed or not. A model called vendor-down is
// out of service.
func (v *vendor) chat(w http.ResponseWriter, r *http.Request) {
	body := v.read(w, r)
	if body == nil {
		return
	}
	if body["model"] == "vendor-down" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"message":"the vendor is down for maintenance","type":"server_error"}}`)
		return
	}
	if body["stream"] != true {
		v.json(w, `{"id":"chatcmpl-plain","model":"vendor-chat","choices":[{"index":0,"message":{"role":"assistant","content":"Hello from the vendor","reasoning_content":"let me think"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`)
		return
	}
	chunks := plainStream
	if messages, _ := body["messages"].([]any); len(messages) > 0 {
		if content, _ := messages[0].(map[string]any)["content"].(string); strings.Contains(content, "use a tool") {
			chunks = toolStream
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for i, chunk := range chunks {
		if v.slow.Load() && i > 0 {
			select {
			case <-time.After(300 * time.Millisecond):
			case <-r.Context().Done():
				// The one asking went away: the stream stops here.
				v.gaveUp.Store(true)
				return
			}
		}
		_, _ = io.WriteString(w, "data: "+chunk+"\n\n")
		w.(http.Flusher).Flush()
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

// ocr is Mistral's document endpoint. The document arrives as a data URL; its
// bytes are kept to be compared with what the caller sent.
func (v *vendor) ocr(w http.ResponseWriter, r *http.Request) {
	body := v.read(w, r)
	if body == nil {
		return
	}
	sent, _ := body["document"].(map[string]any)
	dataURL, _ := sent["document_url"].(string)
	encoded, ok := strings.CutPrefix(dataURL, "data:application/pdf;base64,")
	if sent["type"] != "document_url" || !ok {
		v.t.Errorf("the document was sent as %v, want a PDF data URL", sent)
		http.Error(w, "not a document", http.StatusBadRequest)
		return
	}
	scanned, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		v.t.Errorf("decode the document: %v", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	v.mu.Lock()
	v.scanned = append(v.scanned, scanned...)
	v.mu.Unlock()
	v.json(w, `{"model":"mistral-ocr-2501","usage_info":{"pages_processed":2},"pages":[{"index":0,"markdown":"# Title\n\nfirst page"},{"index":1,"markdown":"second page"}]}`)
}

// read keeps the JSON body of a request.
func (v *vendor) read(w http.ResponseWriter, r *http.Request) map[string]any {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		v.t.Errorf("read the request to %s: %v", r.URL.Path, err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil
	}
	v.mu.Lock()
	v.bodies = append(v.bodies, body)
	v.mu.Unlock()
	return body
}

func (v *vendor) json(w http.ResponseWriter, document string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, document)
}

func (v *vendor) last(t *testing.T) (map[string]any, string) {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.bodies) == 0 {
		t.Fatal("the endpoint was asked nothing")
	}
	return v.bodies[len(v.bodies)-1], v.auth[len(v.auth)-1]
}

// wire is the gateway as a deployment runs it, at its smallest.
type wire struct {
	t      *testing.T
	db     *gorm.DB
	svc    *gateway.Service
	vendor *vendor
	// endpoint is where the vendor listens.
	endpoint string
	server   *httptest.Server
	client   *client.Client
}

func newWire(t *testing.T) *wire {
	t.Helper()
	// The endpoints are this test's own servers on 127.0.0.1, which the strict
	// guard against private addresses refuses.
	t.Setenv(common.EnvAllowAnyHost, "true")

	v := &vendor{t: t}
	endpoint := httptest.NewServer(v)
	t.Cleanup(endpoint.Close)

	db := openWireStore(t)
	seed(t, db, endpoint.URL)
	return serveWire(t, db, v, endpoint.URL)
}

// wireTables are the tables the gateway resolves the models from, checks who
// may use them and counts the calls into.
var wireTables = []any{
	&entity.User{}, &entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{},
	&entity.TenantModel{}, &entity.ModelAllowedUser{}, &entity.ModelQuota{}, &entity.ModelUsage{},
}

// openWireStore is the gateway's store, on one pinned connection so that the
// in-memory database is the same one for every query.
func openWireStore(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	// An in-memory SQLite database is a separate database per connection; one
	// pinned connection keeps every query on the migrated schema.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(wireTables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// serveWire starts the gateway over a store, in front of a vendor's endpoint,
// with the client that reaches it.
func serveWire(t *testing.T, db *gorm.DB, v *vendor, endpoint string) *wire {
	t.Helper()
	w := &wire{t: t, db: db, svc: gateway.New(db), vendor: v, endpoint: endpoint}
	w.server = httptest.NewServer(gateway.NewServer(w.svc, wireToken))
	t.Cleanup(w.server.Close)
	w.client = client.New(client.Options{BaseURL: w.server.URL, Token: wireToken})
	return w
}

// seed gives the team three providers behind the endpoint, and a model per
// kind of call. provider-compat is asked nothing but where the endpoint is;
// the Mistral and OpenAI instances hold a key, which must never leave the
// gateway.
func seed(t *testing.T, db *gorm.DB, endpoint string) {
	t.Helper()
	at := func(fields map[string]string) string {
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatalf("write an instance's settings: %v", err)
		}
		return string(raw)
	}
	joined := entity.TenantMembershipStatusJoined
	compat := at(map[string]string{"base_url": endpoint})
	rows := []any{
		&entity.UserTenant{ID: "ut-owner", UserID: wireOwner, TenantID: wireTeam, Role: string(permission.RoleOwner), Status: &joined},
		&entity.UserTenant{ID: "ut-user", UserID: wireUser, TenantID: wireTeam, Role: string(permission.RoleNormal), Status: &joined},
		&entity.TenantModelProvider{ID: "provider-compat", UserID: wireOwner, TenantID: wireTeam, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-compat", ProviderID: "provider-compat", InstanceName: "default", Status: "active", Extra: compat},
		&entity.TenantModelProvider{ID: "provider-mistral", UserID: wireOwner, TenantID: wireTeam, ProviderName: "Mistral"},
		&entity.TenantModelInstance{ID: "instance-mistral", ProviderID: "provider-mistral", InstanceName: "default", APIKey: storedKey, Status: "active", Extra: compat},
		&entity.TenantModelProvider{ID: "provider-openai", UserID: wireOwner, TenantID: wireTeam, ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-openai", ProviderID: "provider-openai", InstanceName: "default", APIKey: storedKey, Status: "active", Extra: compat},
	}
	model := func(id, name, extra string, modelType entity.ModelType, provider string) {
		rows = append(rows, &entity.TenantModel{
			ID: id, ProviderID: "provider-" + provider, InstanceID: "instance-" + provider,
			ModelName: name, ModelType: int(modelType), Status: "active", Extra: extra,
		})
	}
	model("model-chat", "vendor-chat", "{}", entity.ModelTypeChat, "compat")
	model("model-down", "vendor-down", "{}", entity.ModelTypeChat, "compat")
	model("model-listed", "vendor-chat", "{}", entity.ModelTypeChat, "compat")
	model("model-plain", "vendor-chat", "{}", entity.ModelTypeChat, "compat")
	model("model-qwen", "vendor-chat", `{"thinking_dialect":"qwen"}`, entity.ModelTypeChat, "compat")
	model("model-zhipu", "vendor-chat", `{"thinking_dialect":"zhipu"}`, entity.ModelTypeChat, "compat")
	model("model-embed", "vendor-embed", "{}", entity.ModelTypeEmbedding, "compat")
	model("model-rerank", "vendor-rerank", "{}", entity.ModelTypeRerank, "compat")
	model("model-ocr", "mistral-ocr-2501", "{}", entity.ModelTypeOCR, "mistral")
	model("model-asr", "vendor-asr", "{}", entity.ModelTypeSpeech2Text, "openai")
	model("model-tts", "vendor-tts", "{}", entity.ModelTypeTTS, "openai")
	// One model is for the users on its list, and the list names nobody of
	// this team but its owner.
	rows = append(rows, &entity.ModelAllowedUser{ID: "allow-1", ModelID: "model-listed", UserID: wireOwner})
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
}

func (w *wire) as(user string) modelconfig.Caller {
	return modelconfig.Caller{UserID: user, TenantID: wireTeam}
}

// driver resolves a saved model for a user of the team and is the driver the
// client builds for it.
func (w *wire) driver(t *testing.T, user, refID string) (*client.Driver, protocol.Target) {
	t.Helper()
	target := protocol.RefTarget(refID, "")
	resolved, err := w.client.Resolve(t.Context(), w.as(user), target)
	if err != nil {
		t.Fatalf("Resolve %s: %v", refID, err)
	}
	return w.client.NewDriver(w.as(user), target, resolved), target
}

// post sends a document straight to the wire and reads the whole answer.
func (w *wire) post(t *testing.T, token, route string, document any) (int, http.Header, string) {
	t.Helper()
	payload, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("write the request to %s: %v", route, err)
	}
	return w.postRaw(t, token, route, payload)
}

// postRaw sends bytes straight to the wire, whatever they are.
func (w *wire) postRaw(t *testing.T, token, route string, payload []byte) (int, http.Header, string) {
	t.Helper()
	response, body := w.send(t, token, route, payload)
	raw, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read the answer of %s: %v", route, err)
	}
	return response.StatusCode, response.Header, string(raw)
}

// open sends a document straight to the wire and leaves the answer open, for
// a stream that is read a frame at a time.
func (w *wire) open(t *testing.T, token, route string, document any) (*http.Response, *bufio.Reader) {
	t.Helper()
	payload, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("write the request to %s: %v", route, err)
	}
	return w.send(t, token, route, payload)
}

func (w *wire) send(t *testing.T, token, route string, payload []byte) (*http.Response, *bufio.Reader) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, w.server.URL+route, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("build the request to %s: %v", route, err)
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := w.server.Client().Do(request)
	if err != nil {
		t.Fatalf("call %s: %v", route, err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response, bufio.NewReader(response.Body)
}

// frames reads a stream to its end, each line as it was written.
func frames(t *testing.T, body *bufio.Reader) []map[string]json.RawMessage {
	t.Helper()
	var read []map[string]json.RawMessage
	for {
		line, err := body.ReadBytes('\n')
		if frame := bytes.TrimSpace(line); len(frame) > 0 {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(frame, &fields); err != nil {
				t.Fatalf("the frame %s is not JSON: %v", frame, err)
			}
			read = append(read, fields)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return read
			}
			t.Fatalf("read the stream: %v", err)
		}
	}
}

func keys(frame map[string]json.RawMessage) []string {
	return slices.Sorted(maps.Keys(frame))
}

func field[T any](t *testing.T, frame map[string]json.RawMessage, name string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(frame[name], &value); err != nil {
		t.Fatalf("read %s of the frame %v: %v", name, frame, err)
	}
	return value
}

// failure is the error the wire answered.
func failure(t *testing.T, body string) *protocol.Error {
	t.Helper()
	var answered *protocol.Error
	if err := json.Unmarshal([]byte(body), &answered); err != nil || answered == nil {
		t.Fatalf("the answer %s is not the gateway's error", body)
	}
	return answered
}

// counted is a usage row without what differs from call to call.
func counted(row entity.ModelUsage) entity.ModelUsage {
	row.ID, row.Hour, row.ElapsedMS, row.BaseModel = "", time.Time{}, 0, entity.BaseModel{}
	return row
}

func (w *wire) usageRows(t *testing.T) []entity.ModelUsage {
	t.Helper()
	var rows []entity.ModelUsage
	if err := w.db.Order("model_id, user_id, succeeded DESC").Find(&rows).Error; err != nil {
		t.Fatalf("read the usage: %v", err)
	}
	return rows
}

// captureEvents collects the audit events recorded during a test.
func captureEvents(t *testing.T) *[]audit.Event {
	t.Helper()
	events := &[]audit.Event{}
	original := audit.Record
	audit.Record = func(event audit.Event) { *events = append(*events, event) }
	t.Cleanup(func() { audit.Record = original })
	return events
}

func hello() []models.Message {
	return []models.Message{{Role: "user", Content: "hello"}}
}

func TestWireChatRoundTrip(t *testing.T) {
	w := newWire(t)
	events := captureEvents(t)
	driver, _ := w.driver(t, wireUser, "model-chat")
	if driver.Name() != "OpenAI-API-Compatible" {
		t.Errorf("the driver is called %q, want the provider's driver name", driver.Name())
	}
	// A model is built per call with the addresses it is to use. The gateway
	// holds the addresses of a model, so the new one is the same driver.
	built := driver.NewInstance(map[string]string{"default": "http://an-address-the-gateway-never-hears-of"})
	if built == models.ModelDriver(driver) || built.Name() != driver.Name() {
		t.Errorf("a model built for a call = %v, want its own instance of the same driver", built)
	}

	// The caller names a model and hands a credential of its own. Neither is
	// the gateway's to use: it calls the model the target resolved to.
	usage := &common.ModelUsage{UserID: wireUser, TenantID: wireTeam, StartAt: time.Now()}
	answer, err := driver.ChatWithMessages(t.Context(), "what-the-caller-calls-it", hello(),
		&models.APIConfig{ApiKey: ref("a-key-the-caller-holds")}, &models.ChatConfig{Temperature: ref(0.2)}, usage)
	if err != nil {
		t.Fatalf("a completion through the gateway: %v", err)
	}
	if answer == nil || answer.Answer == nil || *answer.Answer != "Hello from the vendor" {
		t.Fatalf("the answer = %+v, want the vendor's", answer)
	}
	if answer.ReasonContent == nil || *answer.ReasonContent != "let me think" {
		t.Errorf("the reason = %v, want the vendor's", answer.ReasonContent)
	}

	body, auth := w.vendor.last(t)
	if messages, _ := body["messages"].([]any); body["model"] != "vendor-chat" || body["temperature"] != 0.2 || len(messages) != 1 {
		t.Errorf("the vendor was asked for %v, %v and %d messages, want vendor-chat, 0.2 and 1", body["model"], body["temperature"], len(messages))
	}
	if auth != "" {
		t.Error("the vendor was asked with an Authorization header, want none: the caller's credential is not the gateway's to use")
	}

	// The usage the caller handed over says what the call used, as a driver
	// in the caller's own process would have left it.
	if usage.InputTokens != 11 || usage.OutputTokens != 7 || usage.TotalTokens != 18 {
		t.Errorf("the usage counts %d, %d and %d tokens, want 11, 7 and 18", usage.InputTokens, usage.OutputTokens, usage.TotalTokens)
	}
	if usage.RequestID != "chatcmpl-plain" || usage.Type != "chat" || usage.ModelName != "vendor-chat" || usage.ProviderName != "OpenAI-API-Compatible" || usage.InstanceID != "instance-compat" {
		t.Errorf("the usage = %+v, want the vendor's request, a chat call and the model's name, provider and instance", *usage)
	}

	want := []entity.ModelUsage{{
		TenantID: wireTeam, UserID: wireUser, ModelID: "model-chat", ModelName: "vendor-chat",
		ProviderName: "OpenAI-API-Compatible", ModelType: "chat", Succeeded: true,
		Calls: 1, PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18,
	}}
	if rows := w.usageRows(t); len(rows) != 1 || !reflect.DeepEqual(counted(rows[0]), want[0]) {
		t.Fatalf("the usage rows = %+v, want %+v", rows, want)
	}

	// The call is one audit event, with what it used.
	if len(*events) != 1 {
		t.Fatalf("%d audit events were written, want 1", len(*events))
	}
	event := (*events)[0]
	var detail map[string]any
	if err := json.Unmarshal(event.Detail, &detail); err != nil {
		t.Fatalf("read the audit detail: %v", err)
	}
	if event.Operation != "model.chat" || event.UserID != wireUser || event.TenantID != wireTeam || event.ResourceID != "model-chat" ||
		event.Error != "" || event.StatusCode != http.StatusOK {
		t.Errorf("the audit event = %+v, want a chat call by %s in %s on model-chat that the model answered", event, wireUser, wireTeam)
	}
	if detail["prompt_tokens"] != float64(11) || detail["completion_tokens"] != float64(7) || detail["total_tokens"] != float64(18) || detail["succeeded"] != true {
		t.Errorf("the audit detail = %v, want the tokens the call used", detail)
	}
}

func TestWireStreamedChatKeepsTheDeltasInOrder(t *testing.T) {
	w := newWire(t)

	// On the wire: a frame per delta, carrying only what the delta carried,
	// and the usage last.
	request := protocol.CallRequest{
		Caller:  protocol.Caller{UserID: wireUser, TenantID: wireTeam},
		Target:  protocol.RefTarget("model-chat", ""),
		Config:  json.RawMessage(`{"stream":true}`),
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"hello"}]}`),
	}
	response, body := w.open(t, wireToken, "/v1/stream/chat", request)
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), protocol.ContentType) {
		t.Fatalf("the stream answered %d as %s, want 200 as %s", response.StatusCode, response.Header.Get("Content-Type"), protocol.ContentType)
	}
	read := frames(t, body)
	wantKeys := [][]string{{"reason"}, {"answer"}, {"answer"}, {"answer"}, {"usage"}}
	if len(read) != len(wantKeys) {
		t.Fatalf("the stream has %d frames %v, want %d", len(read), read, len(wantKeys))
	}
	for i, want := range wantKeys {
		if got := keys(read[i]); !reflect.DeepEqual(got, want) {
			t.Errorf("frame %d has the fields %v, want %v", i, got, want)
		}
	}
	for i, want := range []string{"Hel", "lo", "[DONE]"} {
		if got := field[string](t, read[i+1], "answer"); got != want {
			t.Errorf("frame %d answers %q, want %q", i+1, got, want)
		}
	}
	if reason := field[string](t, read[0], "reason"); reason != "let me think" {
		t.Errorf("the first frame's reason = %q, want the vendor's", reason)
	}
	spent := field[common.ModelUsage](t, read[4], "usage")
	if spent.InputTokens != 5 || spent.OutputTokens != 2 || spent.TotalTokens != 7 {
		t.Errorf("the last frame's usage = %+v, want the vendor's 5, 2 and 7", spent)
	}

	// Through the driver: each delta as the driver in the gateway's process
	// handed it over, then what it collected by the end.
	driver, _ := w.driver(t, wireUser, "model-chat")
	var answers, reasons []string
	config := &models.ChatConfig{Stream: ref(true)}
	err := driver.ChatStreamlyWithSender(t.Context(), "ignored", hello(), nil, config, nil, func(answer, reason *string) error {
		if answer != nil {
			answers = append(answers, *answer)
		}
		if reason != nil {
			reasons = append(reasons, *reason)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("a streamed completion through the gateway: %v", err)
	}
	if want := []string{"Hel", "lo", "[DONE]"}; !reflect.DeepEqual(answers, want) {
		t.Errorf("the answers = %q, want %q", answers, want)
	}
	if want := []string{"let me think"}; !reflect.DeepEqual(reasons, want) {
		t.Errorf("the reasons = %q, want %q", reasons, want)
	}
	if config.ToolCallsResult != nil {
		t.Errorf("a completion that called no tool collected %v", *config.ToolCallsResult)
	}
	if config.UsageResult == nil || config.UsageResult.TotalTokens != 7 {
		t.Errorf("the usage collected over the stream = %+v, want the vendor's", config.UsageResult)
	}

	// The tool calls a streamed completion made travel in the last frame.
	config = &models.ChatConfig{Stream: ref(true)}
	err = driver.ChatStreamlyWithSender(t.Context(), "ignored",
		[]models.Message{{Role: "user", Content: "use a tool"}}, nil, config, nil, func(*string, *string) error { return nil })
	if err != nil {
		t.Fatalf("a streamed completion that calls a tool: %v", err)
	}
	if config.ToolCallsResult == nil || len(*config.ToolCallsResult) != 1 {
		t.Fatalf("the tool calls collected = %v, want one", config.ToolCallsResult)
	}
	call := (*config.ToolCallsResult)[0]
	tool, _ := call["function"].(map[string]any)
	if call["id"] != "call_1" || tool["name"] != "weather" || tool["arguments"] != `{"city":"Paris"}` {
		t.Errorf("the tool call = %v, want weather called for Paris", call)
	}

	// The three calls add up in the row of their hour.
	rows := w.usageRows(t)
	if len(rows) != 1 {
		t.Fatalf("%d usage rows were written, want the one row the calls of the hour share", len(rows))
	}
	if row := counted(rows[0]); !row.Succeeded || row.Calls != 3 || row.PromptTokens != 15 || row.CompletionTokens != 7 || row.TotalTokens != 22 || row.ModelType != "chat" {
		t.Errorf("the usage row = %+v, want three successful chat calls of 7, 7 and 8 tokens", row)
	}
}

func TestWireEmbeddingAndRerankRoundTrip(t *testing.T) {
	w := newWire(t)
	embedder, _ := w.driver(t, wireUser, "model-embed")
	usage := &common.ModelUsage{UserID: wireUser, TenantID: wireTeam, StartAt: time.Now()}
	vectors, err := embedder.Embed(t.Context(), nil,
		models.EmbedRequest{Texts: []string{"first", "second"}}, nil, &models.EmbeddingConfig{Dimension: 3}, usage)
	if err != nil {
		t.Fatalf("embed through the gateway: %v", err)
	}
	if len(vectors) != 2 || vectors[0].Index != 0 || len(vectors[0].Embedding) != 3 || vectors[1].Embedding[2] != 0.6 {
		t.Errorf("the vectors = %+v, want two of three dimensions", vectors)
	}
	if body, _ := w.vendor.last(t); body["model"] != "vendor-embed" || body["dimensions"] != float64(3) {
		t.Errorf("the vendor was asked for %v in %v dimensions, want vendor-embed in 3", body["model"], body["dimensions"])
	}
	if usage.InputTokens != 4 || usage.TotalTokens != 4 || usage.RequestID != "emb-1" || usage.Type != "embedding" {
		t.Errorf("the embedding usage = %+v, want the vendor's 4 tokens and request", *usage)
	}

	reranker, _ := w.driver(t, wireUser, "model-rerank")
	usage = &common.ModelUsage{UserID: wireUser, TenantID: wireTeam}
	scores, err := reranker.Rerank(t.Context(), nil,
		models.RerankRequest{Query: "which", Documents: []string{"first", "second"}}, nil, &models.RerankConfig{TopN: 2}, usage)
	if err != nil {
		t.Fatalf("rerank through the gateway: %v", err)
	}
	if scores == nil || len(scores.Data) != 2 || scores.Data[0].Index != 1 || scores.Data[0].RelevanceScore != 0.91 || scores.Data[1].Index != 0 {
		t.Errorf("the scores = %+v, want the vendor's order", scores)
	}
	if body, _ := w.vendor.last(t); body["top_n"] != float64(2) || body["model"] != "vendor-rerank" {
		t.Errorf("the vendor was asked for the top %v of %v, want the top 2 of vendor-rerank", body["top_n"], body["model"])
	}
	if usage.InputTokens != 6 || usage.TotalTokens != 6 || usage.RequestID != "rr-1" || usage.Type != "rerank" {
		t.Errorf("the rerank usage = %+v, want the vendor's 6 tokens and request", *usage)
	}

	want := []entity.ModelUsage{
		{TenantID: wireTeam, UserID: wireUser, ModelID: "model-embed", ModelName: "vendor-embed", ProviderName: "OpenAI-API-Compatible", ModelType: "embed", Succeeded: true, Calls: 1, PromptTokens: 4, TotalTokens: 4},
		{TenantID: wireTeam, UserID: wireUser, ModelID: "model-rerank", ModelName: "vendor-rerank", ProviderName: "OpenAI-API-Compatible", ModelType: "rerank", Succeeded: true, Calls: 1, PromptTokens: 6, TotalTokens: 6},
	}
	rows := w.usageRows(t)
	if len(rows) != len(want) {
		t.Fatalf("%d usage rows were written, want %d", len(rows), len(want))
	}
	for i, row := range rows {
		if got := counted(row); !reflect.DeepEqual(got, want[i]) {
			t.Errorf("usage row %d = %+v, want %+v", i, got, want[i])
		}
	}
}

// A document, a recording and a piece of audio cross the wire as bytes.
func TestWireBytesSurviveTheWire(t *testing.T) {
	w := newWire(t)

	// A document reaches the provider as it left the caller, and the pages
	// the driver read off it come back whole: the driver's type keeps them
	// out of its own JSON, so the wire carries them by name.
	reader, _ := w.driver(t, wireUser, "model-ocr")
	scanned, err := reader.OCRFile(t.Context(), nil, document, nil, nil, &models.OCRConfig{}, nil)
	if err != nil {
		t.Fatalf("read a document through the gateway: %v", err)
	}
	if !bytes.Equal(w.vendor.scanned, document) {
		t.Errorf("the provider read %d bytes, want the %d the caller sent", len(w.vendor.scanned), len(document))
	}
	if scanned == nil || scanned.Text == nil || *scanned.Text != "# Title\n\nfirst page\n\nsecond page" {
		t.Errorf("the text = %v, want both pages", scanned.Text)
	}
	if len(scanned.Pages) != 2 || scanned.Pages[0].Index != 0 || scanned.Pages[1].Index != 1 || !scanned.Pages[1].KeepPagePosition {
		t.Errorf("the pages = %+v, want two, each kept with its position", scanned.Pages)
	}

	// A recording goes as bytes and the name it was sent under, because a
	// provider reads its format off the name.
	path := filepath.Join(t.TempDir(), "recording.wav")
	if err := os.WriteFile(path, recording, 0o600); err != nil {
		t.Fatalf("write the recording: %v", err)
	}
	transcriber, _ := w.driver(t, wireUser, "model-asr")
	transcript, err := transcriber.TranscribeAudio(t.Context(), nil, &path, nil, nil, nil)
	if err != nil {
		t.Fatalf("transcribe through the gateway: %v", err)
	}
	if transcript == nil || transcript.Text != "transcribed words" {
		t.Errorf("the transcript = %+v, want the vendor's", transcript)
	}
	// The recording reaches the provider under the name it was sent with, whole:
	// a provider reads its format off the name, and a name of its own could
	// carry more than the format.
	if len(w.vendor.uploads) != 1 || !bytes.Equal(w.vendor.uploads[0], recording) || w.vendor.names[0] != "recording.wav" {
		t.Errorf("the provider got %d recordings, the first of %d bytes called %q, want one of %d bytes called recording.wav",
			len(w.vendor.uploads), len(w.vendor.uploads[0]), w.vendor.names[0], len(recording))
	}

	// A streamed transcription sends the text as it is read.
	var heard []string
	err = transcriber.TranscribeAudioWithSender(t.Context(), nil, &path, nil, nil, nil, func(answer, _ *string) error {
		if answer != nil {
			heard = append(heard, *answer)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("transcribe as a stream through the gateway: %v", err)
	}
	if want := []string{"transcribed words", "[DONE]"}; !reflect.DeepEqual(heard, want) {
		t.Errorf("the streamed transcript = %q, want %q", heard, want)
	}

	// Speech synthesis hands over bytes that are not text. On the wire each
	// piece is base64; the caller gets it back as the bytes the driver sent.
	speaker, _ := w.driver(t, wireUser, "model-tts")
	config := &models.TTSConfig{Params: map[string]any{"voice": "alloy"}}
	request := protocol.CallRequest{
		Caller:  protocol.Caller{UserID: wireUser, TenantID: wireTeam},
		Target:  protocol.RefTarget("model-tts", ""),
		Config:  json.RawMessage(`{"params":{"voice":"alloy"}}`),
		Request: json.RawMessage(`{"audio_content":"hello there"}`),
	}
	_, body := w.open(t, wireToken, "/v1/stream/tts", request)
	read := frames(t, body)
	if len(read) < 2 {
		t.Fatalf("the stream has %d frames, want pieces of audio and the usage", len(read))
	}
	// Every frame but the last is a piece of audio, as base64; the last says
	// what the call used.
	if !reflect.DeepEqual(keys(read[len(read)-1]), []string{"usage"}) {
		t.Errorf("the last frame has the fields %v, want the usage", keys(read[len(read)-1]))
	}
	var onTheWire []byte
	for _, frame := range read[:len(read)-1] {
		if !reflect.DeepEqual(keys(frame), []string{"answer_b64"}) {
			t.Fatalf("a frame has the fields %v, want a piece of audio as answer_b64", keys(frame))
		}
		piece, err := base64.StdEncoding.DecodeString(field[string](t, frame, "answer_b64"))
		if err != nil {
			t.Fatalf("the frame %v is not base64: %v", frame, err)
		}
		onTheWire = append(onTheWire, piece...)
	}
	if !bytes.Equal(onTheWire, speech) {
		t.Errorf("the stream carried %d bytes, want the %d the vendor spoke", len(onTheWire), len(speech))
	}

	var spoken []byte
	err = speaker.AudioSpeechWithSender(t.Context(), ref("ignored"), ref("hello there"), nil, config, nil, func(answer, _ *string) error {
		spoken = append(spoken, *answer...)
		return nil
	})
	if err != nil {
		t.Fatalf("synthesize speech as a stream through the gateway: %v", err)
	}
	if !bytes.Equal(spoken, speech) {
		t.Errorf("the caller heard %d bytes, want the %d the vendor spoke", len(spoken), len(speech))
	}

	// Four calls, each counted under its own kind: the two transcriptions in
	// the row of their hour.
	want := []entity.ModelUsage{
		{TenantID: wireTeam, UserID: wireUser, ModelID: "model-asr", ModelName: "vendor-asr", ProviderName: "OpenAI", ModelType: "asr", Succeeded: true, Calls: 2},
		{TenantID: wireTeam, UserID: wireUser, ModelID: "model-ocr", ModelName: "mistral-ocr-2501", ProviderName: "Mistral", ModelType: "ocr", Succeeded: true, Calls: 1},
		{TenantID: wireTeam, UserID: wireUser, ModelID: "model-tts", ModelName: "vendor-tts", ProviderName: "OpenAI", ModelType: "tts", Succeeded: true, Calls: 2},
	}
	rows := w.usageRows(t)
	if len(rows) != len(want) {
		t.Fatalf("%d usage rows were written, want %d", len(rows), len(want))
	}
	for i, row := range rows {
		if got := counted(row); !reflect.DeepEqual(got, want[i]) {
			t.Errorf("usage row %d = %+v, want %+v", i, got, want[i])
		}
	}
}

func TestWireOpensOnlyWithTheToken(t *testing.T) {
	w := newWire(t)
	request := protocol.ResolveRequest{Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: protocol.RefTarget("model-chat", "")}

	for name, token := range map[string]string{"without a token": "", "with another token": "another-token"} {
		status, _, body := w.post(t, token, "/v1/resolve", request)
		answered := failure(t, body)
		if status != http.StatusUnauthorized || answered.Code != protocol.CodeUnauthorized {
			t.Errorf("%s the gateway answered %d %s, want 401 unauthorized", name, status, body)
		}
	}
	status, _, _ := w.post(t, wireToken, "/v1/resolve", request)
	if status != http.StatusOK {
		t.Errorf("with the token the gateway answered %d, want 200", status)
	}

	// A client that holds another token has no gateway to use.
	mistaken := client.New(client.Options{BaseURL: w.server.URL, Token: "another-token"})
	_, err := mistaken.Resolve(t.Context(), w.as(wireUser), request.Target)
	if !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a client with another token got %v, want ErrGatewayUnavailable", err)
	}
	if failure := client.AsError(err); failure == nil || failure.Code != protocol.CodeUnauthorized {
		t.Errorf("the client's error = %v, want the unauthorized code", err)
	}
}

func TestWireRefusalIsReadable(t *testing.T) {
	w := newWire(t)

	// A user who is not on a model's allow list is told so; the owner of the
	// team, who manages its models, is not held by the list.
	listed, target := w.driver(t, wireUser, "model-listed")
	_, err := listed.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil)
	if !errors.Is(err, gateway.ErrModelNotAllowed) {
		t.Fatalf("a completion by a user off the allow list got %v, want ErrModelNotAllowed", err)
	}
	if failure := client.AsError(err); failure == nil || failure.Code != protocol.CodeNotAllowed || !strings.Contains(failure.Message, "user "+wireUser+" is not on the allow list of model \"vendor-chat\"") {
		t.Errorf("the refusal = %v, want to name the user and the model", err)
	}
	status, _, body := w.post(t, wireToken, "/v1/call/chat", protocol.CallRequest{
		Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: target,
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"hello"}]}`),
	})
	if answered := failure(t, body); status != http.StatusForbidden || answered.Code != protocol.CodeNotAllowed {
		t.Errorf("on the wire the refusal is %d %s, want 403 not_allowed", status, body)
	}
	owner, _ := w.driver(t, wireOwner, "model-listed")
	if answer, err := owner.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil); err != nil || answer == nil || *answer.Answer != "Hello from the vendor" {
		t.Errorf("the team's owner got (%+v, %v), want the vendor's answer", answer, err)
	}

	// A reference that names no model is not found, by the code that asks.
	unknown := protocol.RefTarget("model-nope", "")
	if _, _, err = w.client.Chat(t.Context(), w.as(wireUser), unknown, nil, hello()); !errors.Is(err, gateway.ErrModelNotFound) {
		t.Fatalf("a call to a model that does not exist got %v, want ErrModelNotFound", err)
	}
	if status, _, body := w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{
		Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: unknown,
	}); status != http.StatusNotFound || failure(t, body).Code != protocol.CodeNotFound {
		t.Errorf("on the wire an unknown model is %d %s, want 404 not_found", status, body)
	}

	// A model of another kind is not a model of the kind the call asks for,
	// and the resolver's own words say which kind it asked for.
	embedder, embedTarget := w.driver(t, wireUser, "model-embed")
	_, err = embedder.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil)
	if !errors.Is(err, gateway.ErrModelNotFound) || !strings.Contains(err.Error(), `model "model-embed" cannot be used as chat model`) {
		t.Errorf("a completion on an embedding model got %v, want ErrModelNotFound in the resolver's words", err)
	}
	if status, _, body := w.post(t, wireToken, "/v1/stream/embed", protocol.CallRequest{
		Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: embedTarget, Request: json.RawMessage(`{"texts":["first"]}`),
	}); status != http.StatusNotFound || failure(t, body).Code != protocol.CodeNotFound {
		t.Errorf("a streamed embedding on the wire is %d %s, want 404: an embedding call is not streamed", status, body)
	}
	if status, _, body := w.post(t, wireToken, "/v1/call/paint", protocol.CallRequest{
		Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: embedTarget, Request: json.RawMessage(`{}`),
	}); status != http.StatusNotFound || failure(t, body).Code != protocol.CodeNotFound {
		t.Errorf("a paint call on the wire is %d %s, want 404: the gateway makes no such call", status, body)
	}

	// A request that is not the JSON the gateway reads is refused before
	// anything is resolved.
	if status, _, body := w.postRaw(t, wireToken, "/v1/call/chat", []byte(`{"caller":`)); status != http.StatusBadRequest || failure(t, body).Code != protocol.CodeBadRequest {
		t.Errorf("a request that is not JSON is %d %s, want 400 bad_request", status, body)
	}

	// Nothing was counted: none of these calls reached a model.
	if rows := w.usageRows(t); len(rows) != 1 || rows[0].UserID != wireOwner || !rows[0].Succeeded {
		t.Errorf("the usage rows = %+v, want the owner's one completion", rows)
	}
}

func TestWireQuotaRefusalCarriesTheLimit(t *testing.T) {
	w := newWire(t)
	// One call a day for the whole team, on every model.
	if err := w.svc.SetQuota(t.Context(), &entity.ModelQuota{TenantID: wireTeam, Period: entity.QuotaPeriodDay, MaxCalls: 1}); err != nil {
		t.Fatalf("set a quota: %v", err)
	}
	driver, target := w.driver(t, wireUser, "model-chat")
	if _, err := driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil); err != nil {
		t.Fatalf("the first completion of the day: %v", err)
	}

	_, err := driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil)
	if !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("the second completion of the day got %v, want ErrQuotaExceeded", err)
	}
	refusal := client.AsError(err)
	want := gateway.QuotaExceeded{Scope: "team", TenantID: wireTeam, Period: "day", Metric: "calls", Used: 1, Limit: 1}
	if refusal == nil || refusal.Code != protocol.CodeQuotaExceeded || refusal.Quota == nil || *refusal.Quota != want {
		t.Fatalf("the refusal = %+v, want the quota %+v", refusal, want)
	}
	if !strings.Contains(refusal.Message, "1 of 1 calls used") {
		t.Errorf("the refusal %q does not say how much of the limit was used", refusal.Message)
	}
	status, _, body := w.post(t, wireToken, "/v1/call/chat", protocol.CallRequest{
		Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: target,
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"hello"}]}`),
	})
	answered := failure(t, body)
	if status != http.StatusTooManyRequests || answered.Code != protocol.CodeQuotaExceeded || answered.Detail.Quota == nil {
		t.Fatalf("on the wire the refusal is %d %s, want 429 with the quota", status, body)
	}
	if got := *answered.Detail.Quota; got.Used != 1 || got.Limit != 1 || got.Metric != "calls" || got.Period != "day" {
		t.Errorf("the quota on the wire = %+v, want one of one call used today", got)
	}
	// A refused call is not counted.
	if rows := w.usageRows(t); len(rows) != 1 {
		t.Errorf("%d calls were counted, want the one that was made", len(rows))
	}
}

func TestWireAFailedCallPassesTheProviderErrorThrough(t *testing.T) {
	w := newWire(t)
	events := captureEvents(t)
	driver, _ := w.driver(t, wireUser, "model-down")
	_, err := driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil)
	if err == nil {
		t.Fatal("a completion on a model that is down succeeded")
	}
	if failure := client.AsError(err); failure == nil || failure.Code != protocol.CodeProviderError || !strings.Contains(failure.Message, "the vendor is down for maintenance") {
		t.Errorf("the failure = %v, want the provider's own message", err)
	}
	// What tells a payload refusal from a provider that is down is kept: the
	// provider's status, as the type that acts on it reads.
	var status *models.APIStatusError
	if !errors.As(err, &status) || status.Status != http.StatusServiceUnavailable {
		t.Errorf("the failure carries no provider status, want 503: %v", err)
	}
	if models.IsRequestRejected(err) {
		t.Error("a provider that is down was taken for a request it refused")
	}
	onTheWire, _, body := w.post(t, wireToken, "/v1/call/chat", protocol.CallRequest{
		Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: protocol.RefTarget("model-down", ""),
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"hello"}]}`),
	})
	answered := failure(t, body)
	if onTheWire != http.StatusBadGateway || answered.Code != protocol.CodeProviderError || answered.Detail.Status != http.StatusServiceUnavailable {
		t.Errorf("on the wire the failure is %d %s, want 502 with the provider's status", onTheWire, body)
	}

	// A stream that fails before its first delta is answered the same way.
	streamed, _, body := w.post(t, wireToken, "/v1/stream/chat", protocol.CallRequest{
		Caller: protocol.Caller{UserID: wireUser, TenantID: wireTeam}, Target: protocol.RefTarget("model-down", ""),
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"hello"}]}`),
	})
	answered = failure(t, body)
	if streamed != http.StatusBadGateway || answered.Code != protocol.CodeProviderError || !strings.Contains(answered.Message, "the vendor is down for maintenance") {
		t.Errorf("on the wire the failed stream is %d %s, want 502 with the provider's message", streamed, body)
	}

	// The failed calls are recorded as failed, together in the row of their
	// hour, with nothing spent.
	rows := w.usageRows(t)
	if len(rows) != 1 {
		t.Fatalf("%d usage rows were written, want the one row the failed calls of the hour share", len(rows))
	}
	if row := counted(rows[0]); row.Succeeded || row.Calls != 3 || row.TotalTokens != 0 || row.ModelID != "model-down" || row.UserID != wireUser {
		t.Errorf("the usage row = %+v, want three failed calls", row)
	}

	// Each failed call is an audit event that keeps the status the provider
	// answered with and what it said.
	if len(*events) != 3 {
		t.Fatalf("%d audit events were written, want the three failed calls", len(*events))
	}
	for i, event := range *events {
		if event.StatusCode != http.StatusServiceUnavailable || !strings.Contains(event.Error, "the vendor is down for maintenance") || event.ResourceID != "model-down" {
			t.Errorf("audit event %d keeps the status %d and says %q, want the provider's 503 and its message", i, event.StatusCode, event.Error)
		}
	}
}

func TestWireResolveCarriesNoCredential(t *testing.T) {
	w := newWire(t)
	caller := protocol.Caller{UserID: wireUser, TenantID: wireTeam}

	// model-ocr sits on an instance that holds a key. Nothing in what the
	// gateway says of it is a key, by name or by value.
	status, _, body := w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{Caller: caller, Target: protocol.RefTarget("model-ocr", "")})
	if status != http.StatusOK {
		t.Fatalf("resolve answered %d %s", status, body)
	}
	var said map[string]any
	if err := json.Unmarshal([]byte(body), &said); err != nil {
		t.Fatalf("the answer %s is not JSON: %v", body, err)
	}
	if strings.Contains(strings.ToLower(body), storedKey) {
		t.Error("the resolve answer carries the instance's key")
	}
	if names := keyNames(said); len(names) > 0 {
		t.Errorf("the resolve answer has the fields %v, which carry a credential", names)
	}
	for name, want := range map[string]any{
		"model_id": "model-ocr", "model_name": "mistral-ocr-2501", "instance_id": "instance-mistral",
		"instance_name": "default", "provider_name": "Mistral", "driver_name": "mistral", "local": false, "inline": false,
	} {
		if said[name] != want {
			t.Errorf("%s = %v, want %v", name, said[name], want)
		}
	}

	// A built-in embedding model and the built-in document parser run in the
	// main service's own process. The gateway says so, and refuses to call
	// them: the main service calls them itself.
	resolved, err := w.client.Resolve(t.Context(), w.as(wireUser), protocol.RefTarget("BAAI/bge-small-en-v1.5@Builtin", "embedding"))
	if err != nil {
		t.Fatalf("resolve a built-in embedding model: %v", err)
	}
	if !resolved.Local || resolved.Info.ProviderName != "Builtin" || resolved.Info.Name != "BAAI/bge-small-en-v1.5" {
		t.Errorf("a built-in embedding model = %+v, want a local one", *resolved)
	}
	status, _, body = w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{Caller: caller, Target: protocol.RefTarget(modelconfig.DeepDocModelRef, "ocr")})
	if status != http.StatusOK || !strings.Contains(body, `"local":true`) {
		t.Fatalf("the document parser resolves to %d %s, want 200 and local", status, body)
	}
	for name, target := range map[string]protocol.Target{
		"a built-in embedding model": protocol.RefTarget("BAAI/bge-small-en-v1.5@Builtin", "embedding"),
		"the document parser":        protocol.RefTarget(modelconfig.DeepDocModelRef, "ocr"),
	} {
		status, _, body := w.post(t, wireToken, "/v1/call/"+string(protocol.KindEmbed), protocol.CallRequest{Caller: caller, Target: target, Request: json.RawMessage(`{"texts":["first"]}`)})
		answered := failure(t, body)
		if status != http.StatusBadRequest || answered.Code != protocol.CodeBadRequest || !strings.Contains(answered.Message, "the gateway describes it and makes no call to it") {
			t.Errorf("a call to %s is %d %s, want 400 that says the main service makes the call", name, status, body)
		}
	}
}

// keyNames lists the fields of a document, at any depth, that name a credential.
func keyNames(document any) []string {
	var names []string
	switch typed := document.(type) {
	case map[string]any:
		for name, value := range typed {
			if lower := strings.ToLower(name); strings.Contains(lower, "api_key") || strings.Contains(lower, "apikey") || lower == "secret" || lower == "password" {
				names = append(names, name)
			}
			names = append(names, keyNames(value)...)
		}
	case []any:
		for _, value := range typed {
			names = append(names, keyNames(value)...)
		}
	}
	return names
}

func TestWireThinkingDialectReachesTheProvider(t *testing.T) {
	w := newWire(t)
	events := captureEvents(t)
	on, off := true, false
	// The driver of this provider maps a thinking switch into a "thinking"
	// field of its own, as it does in the main service's process. A dialect
	// adds its fields on top of that, and nothing else does.
	thinking := func(enabled bool) map[string]any {
		return map[string]any{"thinking": map[string]any{"type": map[bool]string{true: "enabled", false: "disabled"}[enabled]}}
	}

	for _, tc := range []struct {
		name     string
		model    string
		thinking *bool
		want     map[string]any
	}{
		{name: "qwen on", model: "model-qwen", thinking: &on, want: map[string]any{
			"enable_thinking": true, "chat_template_kwargs": map[string]any{"enable_thinking": true}, "thinking": thinking(true)["thinking"]}},
		{name: "qwen off", model: "model-qwen", thinking: &off, want: map[string]any{
			"enable_thinking": false, "chat_template_kwargs": map[string]any{"enable_thinking": false}, "thinking": thinking(false)["thinking"]}},
		{name: "zhipu on", model: "model-zhipu", thinking: &on, want: thinking(true)},
		{name: "zhipu off", model: "model-zhipu", thinking: &off, want: thinking(false)},
		// A model with no dialect leaves the switch to its driver alone.
		{name: "no dialect", model: "model-plain", thinking: &on, want: thinking(true)},
		// A request that says nothing about thinking adds nothing.
		{name: "nothing asked", model: "model-qwen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver, _ := w.driver(t, wireUser, tc.model)
			if _, err := driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, &models.ChatConfig{Thinking: tc.thinking}, nil); err != nil {
				t.Fatalf("the completion: %v", err)
			}
			body, _ := w.vendor.last(t)
			for _, field := range []string{"thinking", "enable_thinking", "chat_template_kwargs", "reasoning"} {
				if !reflect.DeepEqual(body[field], tc.want[field]) {
					t.Errorf("%s = %#v in the provider's request, want %#v", field, body[field], tc.want[field])
				}
			}
		})
	}

	// The record of each call keeps what it asked of the model.
	if len(*events) != 6 {
		t.Fatalf("%d audit events were written, want 6", len(*events))
	}
	for i, asked := range []any{true, false, true, false, true, nil} {
		var detail map[string]any
		if err := json.Unmarshal((*events)[i].Detail, &detail); err != nil {
			t.Fatalf("read the audit detail: %v", err)
		}
		if detail["thinking"] != asked {
			t.Errorf("audit event %d says the call asked %v of the model, want %v", i, detail["thinking"], asked)
		}
	}
}

func TestWireInlineModelIsTheCallers(t *testing.T) {
	w := newWire(t)
	inline := protocol.InlineTarget(protocol.Inline{Provider: "OpenAI-API-Compatible", ModelName: "vendor-chat", BaseURL: w.endpoint})
	resolved, err := w.client.Resolve(t.Context(), w.as(wireUser), inline)
	if err != nil {
		t.Fatalf("resolve a model given inline: %v", err)
	}
	if !resolved.Inline || resolved.Info.Name != "vendor-chat" || resolved.Info.ID != "" {
		t.Errorf("a model given inline resolves to %+v, want one with no record", *resolved)
	}
	driver := w.client.NewDriver(w.as(wireUser), inline, resolved)
	if _, err := driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil); err != nil {
		t.Fatalf("a completion on a model given inline: %v", err)
	}

	// A quota on every model holds a model given inline too, though it has
	// no id for a quota to name.
	if err := w.svc.SetQuota(t.Context(), &entity.ModelQuota{TenantID: wireTeam, Period: entity.QuotaPeriodDay, MaxCalls: 1}); err != nil {
		t.Fatalf("set a quota: %v", err)
	}
	_, err = driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil)
	if !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("a second completion got %v, want ErrQuotaExceeded", err)
	}
	if failure := client.AsError(err); failure.Quota == nil || failure.Quota.ModelID != "" || failure.Quota.TenantID != wireTeam {
		t.Errorf("the quota that held the call = %+v, want the team's on every model", failure.Quota)
	}

	want := entity.ModelUsage{
		TenantID: wireTeam, UserID: wireUser, ModelID: "", ModelName: "vendor-chat",
		ProviderName: "OpenAI-API-Compatible", ModelType: "chat", Succeeded: true, Calls: 1, PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18,
	}
	if rows := w.usageRows(t); len(rows) != 1 || !reflect.DeepEqual(counted(rows[0]), want) {
		t.Fatalf("the usage rows = %+v, want the caller's %+v", rows, want)
	}
}

func TestWireProviderOperations(t *testing.T) {
	w := newWire(t)
	inline := protocol.InlineProvider(protocol.Inline{Provider: "OpenAI-API-Compatible", ModelName: "vendor-chat", BaseURL: w.endpoint})

	listed, err := w.client.ListModels(t.Context(), inline)
	if err != nil || len(listed) != 1 || listed[0].Name != "vendor-chat" {
		t.Fatalf("the models a provider serves = (%+v, %v), want vendor-chat", listed, err)
	}
	if err := w.client.CheckConnection(t.Context(), inline); err != nil {
		t.Errorf("the provider could not be reached: %v", err)
	}
	// A saved provider instance is run with the credential the gateway keeps
	// for it: the request names the instance and carries no key. The provider
	// is asked with the stored one, and the answer never carries it back.
	savedInstance := protocol.SavedProvider(protocol.Saved{InstanceID: "instance-openai"})
	if err := w.client.CheckConnection(t.Context(), savedInstance); err != nil {
		t.Fatalf("the saved instance could not be reached: %v", err)
	}
	w.vendor.mu.Lock()
	authorization := w.vendor.auth[len(w.vendor.auth)-1]
	w.vendor.mu.Unlock()
	if authorization != "Bearer "+storedKey {
		t.Errorf("the saved instance reached the provider as %q, want its stored key", authorization)
	}
	endpoint := w.endpoint + "/"
	if listed, err := w.client.ListModels(t.Context(), protocol.SavedProvider(protocol.Saved{InstanceID: "instance-openai", BaseURL: &endpoint})); err != nil || len(listed) != 1 {
		t.Errorf("the saved instance at the endpoint sent for the run serves (%+v, %v), want vendor-chat", listed, err)
	}
	status, _, body := w.post(t, wireToken, "/v1/provider/"+string(protocol.OpListModels), protocol.ProviderRequest{
		ProviderTarget: protocol.ProviderTarget{Saved: &protocol.Saved{InstanceID: "instance-none"}},
	})
	if failure := failure(t, body); status != http.StatusNotFound || failure.Code != protocol.CodeNotFound {
		t.Errorf("an instance that is not saved is %d %s, want 404", status, body)
	}
	// A target is one model, inline or saved.
	status, _, body = w.post(t, wireToken, "/v1/provider/"+string(protocol.OpListModels), protocol.ProviderRequest{
		ProviderTarget: protocol.ProviderTarget{Inline: &protocol.Inline{Provider: "OpenAI"}, Saved: &protocol.Saved{InstanceID: "instance-openai"}},
	})
	if failure := failure(t, body); status != http.StatusBadRequest || failure.Code != protocol.CodeBadRequest {
		t.Errorf("a target that is both inline and saved is %d %s, want 400", status, body)
	}

	before := len(w.vendor.hits)
	saved, _ := w.driver(t, wireUser, "model-chat")
	if err := saved.CheckConnection(t.Context(), &models.APIConfig{ApiKey: ref("a-key-the-caller-holds")}); err == nil {
		t.Error("a saved model's connection was tried, want a refusal")
	}
	if len(w.vendor.hits) != before {
		t.Error("trying a saved model's connection reached the provider")
	}
	if rows := w.usageRows(t); len(rows) != 0 {
		t.Errorf("a provider's operations were counted as calls: %+v", rows)
	}
}

func TestWireGatewayThatCannotBeReached(t *testing.T) {
	// A gateway that is not there.
	w := newWire(t)
	address := w.server.URL
	w.server.Close()

	away := client.New(client.Options{BaseURL: address, Token: wireToken})
	driver := away.NewDriver(w.as(wireUser), protocol.RefTarget("model-chat", ""), nil)
	if _, err := driver.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil); !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a gateway that cannot be reached gave %v, want ErrGatewayUnavailable", err)
	}
	if _, _, err := away.Chat(t.Context(), w.as(wireUser), protocol.RefTarget("model-chat", ""), nil, hello()); !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a completion on a gateway that cannot be reached gave %v, want ErrGatewayUnavailable", err)
	}
	if _, err := away.Resolve(t.Context(), w.as(wireUser), protocol.RefTarget("model-chat", "")); !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a resolve on a gateway that cannot be reached gave %v, want ErrGatewayUnavailable", err)
	}

	// A process that was not told where the gateway is has none.
	unconfigured := client.New(client.Options{})
	if _, err := unconfigured.Resolve(t.Context(), w.as(wireUser), protocol.RefTarget("model-chat", "")); !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a client with no gateway gave %v, want ErrGatewayUnavailable", err)
	}

	// A gateway whose store cannot be read cannot say what a model is. The
	// caller is told the gateway is unavailable, not that the model is not
	// there.
	other := newWire(t)
	owner, _ := other.driver(t, wireUser, "model-chat")
	sqlDB, err := other.db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}
	_, err = owner.ChatWithMessages(t.Context(), "ignored", hello(), nil, nil, nil)
	if !errors.Is(err, gateway.ErrGatewayUnavailable) || errors.Is(err, gateway.ErrModelNotFound) {
		t.Errorf("a gateway whose store is down gave %v, want ErrGatewayUnavailable and not ErrModelNotFound", err)
	}
	if failure := client.AsError(err); failure == nil || failure.Code != protocol.CodeUnavailable {
		t.Errorf("the client's error = %v, want the unavailable code", err)
	}
}

func TestWireCancellingACallStopsItUpstream(t *testing.T) {
	w := newWire(t)
	w.vendor.slow.Store(true)
	driver, _ := w.driver(t, wireUser, "model-chat")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type outcome struct {
		deltas int
		err    error
	}
	done := make(chan outcome, 1)
	first := make(chan struct{})
	go func() {
		count := outcome{}
		count.err = driver.ChatStreamlyWithSender(ctx, "ignored", hello(), nil, &models.ChatConfig{Stream: ref(true)}, nil, func(answer, reason *string) error {
			count.deltas++
			if count.deltas == 1 {
				close(first)
			}
			return nil
		})
		done <- count
	}()

	// The first delta arrives; then the caller gives up.
	select {
	case <-first:
	case ended := <-done:
		t.Fatalf("the call returned %v before its first delta", ended.err)
	case <-time.After(10 * time.Second):
		t.Fatal("the stream's first delta never arrived")
	}
	cancel()
	var ended outcome
	select {
	case ended = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not return once the caller cancelled it")
	}
	if !errors.Is(ended.err, context.Canceled) {
		t.Errorf("a cancelled call returned %v, want the caller's cancellation", ended.err)
	}
	if errors.Is(ended.err, gateway.ErrGatewayUnavailable) {
		t.Error("a caller that gave up was told the gateway is unavailable")
	}

	// The gateway gave the provider up too.
	for deadline := time.Now().Add(10 * time.Second); !w.vendor.gaveUp.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the provider was still streaming after the caller gave up")
		}
	}

	// What the call came to was recorded: one call, failed.
	rows := w.usageRows(t)
	if len(rows) != 1 || rows[0].Succeeded || rows[0].UserID != wireUser || rows[0].ModelID != "model-chat" {
		t.Fatalf("the usage rows = %+v, want one failed call", rows)
	}
}

func TestWireRunStopsWithItsContext(t *testing.T) {
	w := newWire(t)
	address := w.server.URL
	w.server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	serving := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- gateway.Run(ctx, w.svc, strings.TrimPrefix(address, "http://"), wireToken, func() { close(serving) })
	}()
	select {
	case <-serving:
	case err := <-done:
		t.Fatalf("Run returned before the gateway was listening: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway never started listening")
	}
	if _, err := client.New(client.Options{BaseURL: address, Token: wireToken}).
		Resolve(t.Context(), w.as(wireUser), protocol.RefTarget("model-chat", "")); err != nil {
		t.Errorf("resolve against a gateway started by Run: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run returned %v, want nil once its context was cancelled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return once its context was cancelled")
	}
}
