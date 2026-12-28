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

// Package gatewaytest runs the model gateway for a test of the main service.
//
// The gateway is the real one: a gateway.Service over the test's own store,
// served by gateway.NewServer on an httptest listener and opened with a shared
// secret made for the test. Start points the process's client at it, so a
// client.Factory built by the code under test resolves and calls over the wire
// exactly as the server does. Nothing of the model path is doubled: a driver a
// test puts into the provider catalog is the one the gateway itself calls.
//
// Only tests import this package.
package gatewaytest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
)

// Tables are the tables the gateway keeps around a call: the allow list it
// authorizes a model by, the quotas it checks a call against, and the usage it
// counts the call into. A store that resolves a model for a call has all
// three, as the server's migration leaves it; a test's store that will have a
// model called through it migrates them beside tenant_model.
var Tables = []any{&entity.ModelAllowedUser{}, &entity.ModelQuota{}, &entity.ModelUsage{}}

// Migrate creates the gateway's tables in a test's store.
func Migrate(t testing.TB, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(Tables...); err != nil {
		t.Fatalf("migrate the model gateway's tables: %v", err)
	}
}

// Gateway is the model gateway a test runs: the client that reaches it, and
// what it was asked.
type Gateway struct {
	// Client is the gateway's client, pointed at this gateway.
	Client *client.Client

	mu    sync.Mutex
	paths []string
}

// Paths lists what the gateway was asked for, in order, each as its method and
// its path.
func (g *Gateway) Paths() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.paths...)
}

// Start serves the model gateway over db for the length of the test and points
// this process's client at it. It is called once the test's store is in place,
// since the gateway keeps the handle it is given: a test that changes store
// afterwards starts a gateway over the new one too. The client is put back
// when the test ends.
func Start(t testing.TB, db *gorm.DB) *Gateway {
	t.Helper()
	token := common.GenerateToken()
	served := gateway.NewServer(gateway.New(db), token)
	started := &Gateway{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.mu.Lock()
		started.paths = append(started.paths, r.Method+" "+r.URL.Path)
		started.mu.Unlock()
		served.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(client.Reset)
	started.Client = client.New(client.Options{BaseURL: server.URL, Token: token})
	client.Configure(server.URL, token)
	return started
}

// Vendor is a provider's endpoint for a test: an httptest server speaking
// what the OpenAI-compatible driver, the OpenAI driver and the Mistral OCR
// driver speak, with a completion, an embedding, a rerank, a speech
// synthesis, a transcription and a document reading answered, and every
// request kept. A test registers it as a provider's instance endpoint and
// reads back what reached it.
type Vendor struct {
	server *httptest.Server

	mu       sync.Mutex
	hits     []string
	bodies   []map[string]any
	auth     []string
	headers  []http.Header
	failWith int
	script   Script
}

// NewVendor starts the endpoint. It stops when the test ends.
func NewVendor(t testing.TB) *Vendor {
	t.Helper()
	vendor := &Vendor{}
	vendor.server = httptest.NewServer(http.HandlerFunc(vendor.serve))
	t.Cleanup(vendor.server.Close)
	return vendor
}

// URL is where the vendor listens, for a provider instance's base_url.
func (v *Vendor) URL() string {
	return v.server.URL
}

// Fail makes the vendor answer the next requests with the HTTP status, and
// a body that says why, until Fail is called with a status of zero.
func (v *Vendor) Fail(status int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.failWith = status
}

// Hits is how many requests reached the vendor.
func (v *Vendor) Hits() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.hits)
}

// Paths lists what the vendor was asked for, in order.
func (v *Vendor) Paths() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.hits...)
}

// Requests lists the JSON body of what the vendor was asked, in order.
func (v *Vendor) Requests() []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]map[string]any(nil), v.bodies...)
}

// Authorizations lists the credential each request carried, in order.
func (v *Vendor) Authorizations() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.auth...)
}

// Headers lists the headers of each request, in order, as the vendor read
// them. A credential a test wants kept out of a comparison is read from here
// and nowhere else.
func (v *Vendor) Headers() []http.Header {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]http.Header(nil), v.headers...)
}

func (v *Vendor) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if raw, err := io.ReadAll(r.Body); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	v.mu.Lock()
	v.hits = append(v.hits, r.Method+" "+r.URL.Path)
	v.bodies = append(v.bodies, body)
	v.auth = append(v.auth, r.Header.Get("Authorization"))
	v.headers = append(v.headers, r.Header.Clone())
	failing := v.failWith
	scripted := v.script
	v.mu.Unlock()

	if scripted != nil {
		scripted(w, r, body)
		return
	}

	if failing != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(failing)
		_, _ = io.WriteString(w, `{"error":{"message":"the vendor is out of service","type":"server_error"}}`)
		return
	}
	path := r.URL.Path
	model, _ := body["model"].(string)
	switch {
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/chat/completions"):
		if body["stream"] == true {
			v.stream(w, model)
			return
		}
		v.json(w, map[string]any{
			"id": "chatcmpl-vendor", "object": "chat.completion", "model": model,
			"choices": []any{map[string]any{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": "Hello from the vendor"}}},
			"usage":   map[string]any{"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18},
		})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/embeddings"):
		inputs, _ := body["input"].([]any)
		data := make([]any, 0, len(inputs))
		for i := range inputs {
			data = append(data, map[string]any{"index": i, "embedding": []float64{0.1, 0.2, 0.3}})
		}
		v.json(w, map[string]any{
			"id": "emb-vendor", "object": "list", "data": data,
			"usage": map[string]any{"prompt_tokens": 4, "total_tokens": 4},
		})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/rerank"):
		documents, _ := body["documents"].([]any)
		results := make([]any, 0, len(documents))
		for i := range documents {
			results = append(results, map[string]any{"index": i, "relevance_score": 0.9})
		}
		v.json(w, map[string]any{"id": "rr-vendor", "results": results, "usage": map[string]any{"prompt_tokens": 6, "total_tokens": 6}})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/audio/speech"):
		// A piece of audio: not text, and not valid UTF-8.
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte{0xFF, 0xFB, 0x90, 0x44, 'I', 'D', '3', 0x03, 0x00})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/audio/transcriptions"):
		// The recording arrives as a form, which is not JSON: only the path is kept.
		v.json(w, map[string]any{"text": "transcribed words"})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/ocr"):
		// Mistral's document reading: the pages it read off the document.
		v.json(w, map[string]any{"model": "mistral-ocr-2501", "pages": []any{map[string]any{"index": 0, "markdown": "# Title"}}})
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/models"):
		v.json(w, map[string]any{"object": "list", "data": []any{map[string]any{"id": "vendor-chat", "object": "model"}}})
	default:
		http.NotFound(w, r)
	}
}

// stream answers a streamed completion with two pieces of an answer and the
// usage, in the frames the OpenAI-compatible driver reads.
func (v *Vendor) stream(w http.ResponseWriter, model string) {
	w.Header().Set("Content-Type", "text/event-stream")
	frames := []string{
		`{"id":"chatcmpl-vendor","model":"` + model + `","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello "},"finish_reason":null}]}`,
		`{"id":"chatcmpl-vendor","model":"` + model + `","choices":[{"index":0,"delta":{"content":"from the vendor"},"finish_reason":"stop"}]}`,
		`{"id":"chatcmpl-vendor","model":"` + model + `","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`,
	}
	for _, frame := range frames {
		_, _ = io.WriteString(w, "data: "+frame+"\n\n")
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (v *Vendor) json(w http.ResponseWriter, document any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(document)
}
