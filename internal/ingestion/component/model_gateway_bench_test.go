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

package component

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/permission"
)

// A test of a component that reaches a model has the server's two behind it: a
// store with the team's models, and the model gateway over it. Nothing of the
// model path is doubled. The gateway is the real one, asked over the wire, and
// it is asked for what; the provider's endpoint is a vendor the test writes the
// answers of and reads the requests off.

const (
	// benchTenant is the team of a bench: the "t1" a component test has always
	// run its documents for.
	benchTenant = "t1"
	benchUser   = "user-bench"
	// benchKey opens nothing.
	benchKey = "sk-testfixture-6a74db9bfd0a308b07e9b77"
)

// benchModel is a model the test's team saves.
type benchModel struct {
	// id is the saved model's ID; empty is "model-<n>".
	id string
	// name is the model as its provider knows it; empty is the id.
	name string
	// types is what the model can be used as; zero is a chat model.
	types entity.ModelType
	// status of the saved model; empty is active.
	status string
	// extra is the model's own settings, as JSON.
	extra string
}

// benchProvider is a provider the test's team configured, with the one
// instance its models are served by.
type benchProvider struct {
	name string
	// key is the instance's credential, as its provider's page saves it; empty
	// is benchKey.
	key string
	// baseURL is where the instance serves; empty is the vendor's address.
	baseURL string
	// noAddress saves the instance with no address of its own, as a provider's
	// page does where the address goes in its credential card.
	noAddress bool
	// status of the instance; empty is active.
	status string
}

// benchAsk is one request the gateway was asked, and the model it named.
type benchAsk struct {
	Method, Path string
	// Ref is the reference the request named. Named says whether it named one
	// at all: a request for the caller's default names none, and Ref is empty.
	Ref   string
	Named bool
	// Type is the model type the request asked for, as the gateway spells it.
	Type string
	// Purpose is how far a resolve was asked to go, as the gateway spells it:
	// a resolve that names no purpose is asking about a call.
	Purpose string
	// Poll says a relay was asked to make its request as a poll of an earlier
	// one: the reading of the result of a task that one gave the provider.
	Poll bool
	// Body is the request as the gateway read it.
	Body []byte
}

// bench is a team with its models behind the model gateway, for one test.
type bench struct {
	t         *testing.T
	db        *gorm.DB
	vendor    *benchVendor
	providers int
	models    int

	mu   sync.Mutex
	asks []benchAsk
}

// newBench makes the store, the vendor and the gateway, and the team's owner
// in it. The models are the test's to save.
func newBench(t *testing.T) *bench {
	t.Helper()
	// The vendor listens on the loopback interface, which a deployment keeps
	// cloud drivers from.
	t.Setenv(common.EnvAllowAnyHost, "1")
	b := &bench{t: t, db: openBenchDB(t), vendor: newBenchVendor(t)}
	b.serve()
	b.owner()
	return b
}

// benchSeq tells one bench's store from another's.
var benchSeq atomic.Uint64

// openBenchDB is the store of a bench, and no other bench's: a test that makes
// a second bench keeps the first one's rows as they are. It holds the team's
// models, and the tables the gateway authorizes, checks and counts a call in.
func openBenchDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:bench-%d?mode=memory&cache=shared", benchSeq.Add(1))),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open the bench's store: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire the bench's store: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&entity.User{}, &entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatalf("migrate the team and its models: %v", err)
	}
	gatewaytest.Migrate(t, db)
	return db
}

// owner saves the team, with the user who owns it.
func (b *bench) owner() {
	b.t.Helper()
	joined := entity.TenantMembershipStatusJoined
	b.create(&entity.UserTenant{
		ID: "ut-bench", UserID: benchUser, TenantID: benchTenant, Role: string(permission.RoleOwner), Status: &joined,
	})
}

// member adds a user to the team, who owns none of its configuration, and
// returns the context of a run they make.
func (b *bench) member(userID string) context.Context {
	b.t.Helper()
	joined := entity.TenantMembershipStatusJoined
	b.create(&entity.UserTenant{
		ID: "ut-" + userID, UserID: userID, TenantID: benchTenant, Role: string(permission.RoleNormal), Status: &joined,
	})
	return permission.WithIdentity(b.t.Context(), userID, benchTenant)
}

// serve puts the store where the code under test reads it, and the gateway
// over it where the process's client reaches. Both are put back when the test
// ends.
func (b *bench) serve() {
	t := b.t
	t.Helper()
	original := dao.DB
	dao.DB = b.db
	served := gateway.NewServer(gateway.New(b.db), benchToken)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.record(r)
		served.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { dao.DB = original })
	t.Cleanup(server.Close)
	t.Cleanup(client.Reset)
	client.Configure(server.URL, benchToken)
}

// benchToken is the secret the process's client and its gateway share in a
// test. It is made once and opens nothing but the gateways of tests.
var benchToken = common.GenerateToken()

// record keeps what the gateway was asked, and hands the request on whole.
func (b *bench) record(r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	var request struct {
		Target struct {
			Ref  *string `json:"ref"`
			Type string  `json:"type"`
		} `json:"target"`
		Purpose string `json:"purpose"`
		Poll    bool   `json:"poll"`
	}
	_ = json.Unmarshal(raw, &request)
	ask := benchAsk{Method: r.Method, Path: r.URL.Path, Type: request.Target.Type, Purpose: request.Purpose, Poll: request.Poll, Body: raw}
	// A reference given empty is the caller's default, which names no model.
	if request.Target.Ref != nil {
		ask.Ref = strings.TrimSpace(*request.Target.Ref)
		ask.Named = ask.Ref != ""
	}
	b.mu.Lock()
	b.asks = append(b.asks, ask)
	b.mu.Unlock()
	r.Body = io.NopCloser(bytes.NewReader(raw))
}

// asked lists what the gateway was asked, in order.
func (b *bench) asked() []benchAsk {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]benchAsk(nil), b.asks...)
}

// forget drops what the gateway was asked so far, for a test that reads what
// one run alone asked.
func (b *bench) forget() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asks = nil
}

// relayed is what a relay request the gateway was asked for named: the method
// and the place on the instance's address, and whether it was asked as a poll
// of an earlier request.
func (a benchAsk) relayed(t *testing.T) (method, path string, poll bool) {
	t.Helper()
	var request struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Poll   bool   `json:"poll"`
	}
	if err := json.Unmarshal(a.Body, &request); err != nil {
		t.Fatalf("read the relay request the gateway was asked for: %v", err)
	}
	return request.Method, request.Path, request.Poll
}

// relays is what the gateway was asked to relay, in order. Each is
// "call <METHOD> <path>", or "poll <METHOD> <path>" where it was asked as the
// reading of the result of a task an earlier request gave the provider.
func (b *bench) relays(t *testing.T) []string {
	t.Helper()
	var relays []string
	for _, ask := range b.asked() {
		if ask.Path != "/v1/relay" {
			continue
		}
		method, path, poll := ask.relayed(t)
		kind := "call"
		if poll {
			kind = "poll"
		}
		relays = append(relays, kind+" "+method+" "+path)
	}
	return relays
}

// wantRelays fails the test unless the gateway was asked to relay exactly
// these, in order, and nothing else. See relays for how each is written.
func wantRelays(t *testing.T, b *bench, want ...string) {
	t.Helper()
	if got := b.relays(t); !slices.Equal(got, want) {
		t.Fatalf("the gateway was asked to relay %q, want %q", got, want)
	}
}

// call is the first request the gateway was asked for at path, read as JSON.
func (b *bench) call(t *testing.T, path string) map[string]any {
	t.Helper()
	for _, ask := range b.asked() {
		if ask.Path != path {
			continue
		}
		var body map[string]any
		if err := json.Unmarshal(ask.Body, &body); err != nil {
			t.Fatalf("read the request the gateway was asked for at %s: %v", path, err)
		}
		return body
	}
	t.Fatalf("the gateway was asked for nothing at %s: %+v", path, b.asked())
	return nil
}

// create saves a row, and fails the test when it cannot be saved.
func (b *bench) create(row any) {
	b.t.Helper()
	if err := b.db.Create(row).Error; err != nil {
		b.t.Fatalf("save %T: %v", row, err)
	}
}

// addProvider saves the team's provider with one instance, and the models the
// instance serves.
func (b *bench) addProvider(spec benchProvider, models ...benchModel) {
	b.t.Helper()
	b.providers++
	n := b.providers
	provider := &entity.TenantModelProvider{
		ID: fmt.Sprintf("provider-%d", n), UserID: benchUser, TenantID: benchTenant, ProviderName: spec.name,
	}
	b.create(provider)
	b.addInstanceRow(provider, fmt.Sprintf("instance-%d", n),
		benchInstance{name: "default", key: spec.key, baseURL: spec.baseURL, noAddress: spec.noAddress, status: spec.status}, models)
}

// benchInstance is one more instance of a provider the team configured, with
// its own credential and address.
type benchInstance struct {
	name string
	// key is the instance's credential, as its provider's page saves it; empty
	// is benchKey.
	key string
	// baseURL is where the instance serves; empty is the vendor's address.
	baseURL string
	// noAddress saves the instance with no address of its own.
	noAddress bool
	// status of the instance; empty is active.
	status string
}

// addInstance saves one more instance of the team's provider, and the models it
// serves.
func (b *bench) addInstance(providerName string, spec benchInstance, models ...benchModel) {
	b.t.Helper()
	var provider entity.TenantModelProvider
	if err := b.db.Where("tenant_id = ? AND provider_name = ?", benchTenant, providerName).First(&provider).Error; err != nil {
		b.t.Fatalf("the team has no provider %q to add an instance of: %v", providerName, err)
	}
	b.providers++
	b.addInstanceRow(&provider, fmt.Sprintf("instance-%d", b.providers), spec, models)
}

// addInstanceRow saves an instance of a provider, and the models it serves.
func (b *bench) addInstanceRow(provider *entity.TenantModelProvider, id string, spec benchInstance, models []benchModel) {
	b.t.Helper()
	if spec.key == "" {
		spec.key = benchKey
	}
	if spec.baseURL == "" {
		spec.baseURL = b.vendor.URL()
	}
	if spec.status == "" {
		spec.status = "active"
	}
	address := "{}"
	if !spec.noAddress {
		saved, err := json.Marshal(map[string]string{"base_url": spec.baseURL})
		if err != nil {
			b.t.Fatalf("write the instance's address: %v", err)
		}
		address = string(saved)
	}
	instance := &entity.TenantModelInstance{
		ID: id, ProviderID: provider.ID, InstanceName: spec.name,
		APIKey: spec.key, Status: spec.status, Extra: address,
	}
	b.create(instance)
	b.addModels(provider.ID, instance.ID, models)
}

// addModelsUnder saves models under the team's provider name, on its default
// instance.
func (b *bench) addModelsUnder(providerName string, models ...benchModel) {
	b.t.Helper()
	var provider entity.TenantModelProvider
	if err := b.db.Where("tenant_id = ? AND provider_name = ?", benchTenant, providerName).First(&provider).Error; err != nil {
		b.t.Fatalf("the team has no provider %q to save a model under: %v", providerName, err)
	}
	var instance entity.TenantModelInstance
	if err := b.db.Where("provider_id = ?", provider.ID).First(&instance).Error; err != nil {
		b.t.Fatalf("the provider %q has no instance to save a model on: %v", providerName, err)
	}
	b.addModels(provider.ID, instance.ID, models)
}

// addModels saves the models on an instance of a provider.
func (b *bench) addModels(providerID, instanceID string, models []benchModel) {
	b.t.Helper()
	for _, model := range models {
		b.models++
		if model.id == "" {
			model.id = fmt.Sprintf("model-%d", b.models)
		}
		if model.name == "" {
			model.name = model.id
		}
		if model.types == 0 {
			model.types = entity.ModelTypeChat
		}
		if model.status == "" {
			model.status = "active"
		}
		b.create(&entity.TenantModel{
			ID: model.id, ModelName: model.name, ProviderID: providerID, InstanceID: instanceID,
			ModelType: int(model.types), Status: model.status, Extra: model.extra,
		})
	}
}

// selectedInstance is the instance a fixture named "b": the one it has the
// team's selection land on. It is for a test that changes what it saved.
func selectedInstance(b *bench) *gorm.DB {
	return b.db.Model(&entity.TenantModelInstance{}).Where("instance_name = ?", "b")
}

// setDefault makes the team's default model of a type the saved model id.
func (b *bench) setDefault(modelType entity.ModelType, id string) {
	b.t.Helper()
	var column string
	switch modelType {
	case entity.ModelTypeChat:
		column = "tenant_llm_id"
	case entity.ModelTypeImage2Text:
		column = "tenant_img2txt_id"
	case entity.ModelTypeSpeech2Text:
		column = "tenant_asr_id"
	case entity.ModelTypeOCR:
		column = "tenant_ocr_id"
	default:
		b.t.Fatalf("the bench names no default slot for a %s model", modelType)
	}
	if err := b.db.Model(&entity.UserTenant{}).Where("id = ?", "ut-bench").Update(column, id).Error; err != nil {
		b.t.Fatalf("make %s the team's default %s model: %v", id, modelType, err)
	}
}

// inputs is what a run of a document of the team carries, with what the test
// adds.
func (b *bench) inputs(extra map[string]any) map[string]any {
	inputs := map[string]any{"tenant_id": benchTenant}
	for name, value := range extra {
		inputs[name] = value
	}
	return inputs
}

// answer makes the vendor hand every request to answer.
func (b *bench) answer(answer benchAnswer) {
	b.vendor.set(answer)
}

// visionAnswer answers one completion a vision model was asked for, with the
// messages it was asked. It is what a test writes in place of a vision model.
type visionAnswer func(ctx context.Context, messages []modelModule.Message) (*modelModule.ChatResponse, error)

// visionThrough makes the team's default vision model a vendor's whose every
// completion is handed to answer, with the messages it carries. An answer that
// fails makes the vendor say so, as a provider does.
func (b *bench) visionThrough(answer visionAnswer) {
	b.t.Helper()
	b.visionModel("vision", "vendor-vision", answer)
	b.setDefault(entity.ModelTypeImage2Text, "vision")
}

// visionModel makes the team's saved vision model id, which its provider
// serves as vendorName, answer every completion through answer. It is the
// model a setup names by its ID, and it is nobody's default.
func (b *bench) visionModel(id, vendorName string, answer visionAnswer) {
	b.t.Helper()
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"},
		benchModel{id: id, name: vendorName, types: entity.ModelTypeImage2Text})
	b.answer(visionAnswerOf(answer))
}

// visionAnswerOf is how the vendor answers a completion for a vision model:
// with what answer makes of the messages it was asked, and with a failure of
// answer's as a provider's own.
func visionAnswerOf(answer visionAnswer) benchAnswer {
	return func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var request struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, "a completion whose messages cannot be read", http.StatusBadRequest)
			return
		}
		raw, err := json.Marshal(request.Messages)
		if err != nil {
			http.Error(w, "messages that cannot be handed over", http.StatusBadRequest)
			return
		}
		var messages []modelModule.Message
		if err := json.Unmarshal(raw, &messages); err != nil {
			http.Error(w, "messages that cannot be read", http.StatusBadRequest)
			return
		}
		response, err := answer(r.Context(), messages)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"message": err.Error(), "type": "server_error"},
			})
			return
		}
		content := ""
		if response != nil && response.Answer != nil {
			content = *response.Answer
		}
		chatAnswer(content)(w, r, body)
	}
}

// vision makes the team's default vision model a vendor's, answering every
// completion with content.
func (b *bench) vision(content string) {
	b.t.Helper()
	b.visionThrough(func(context.Context, []modelModule.Message) (*modelModule.ChatResponse, error) {
		return &modelModule.ChatResponse{Answer: &content}, nil
	})
}

// hearing makes the team's default speech-to-text model a vendor's, answering
// every transcription with text.
func (b *bench) hearing(text string) {
	b.t.Helper()
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"},
		benchModel{id: "asr", name: "vendor-asr", types: entity.ModelTypeSpeech2Text})
	b.setDefault(entity.ModelTypeSpeech2Text, "asr")
	b.answer(transcriptionAnswer(text))
}

// benchAnswer answers one request the vendor was asked, with its body read.
type benchAnswer func(w http.ResponseWriter, r *http.Request, body []byte)

// benchRequest is one request the vendor was asked.
type benchRequest struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

// benchVendor is the provider's endpoint: it keeps every request, and answers
// as the test wrote, or not at all when it did not.
type benchVendor struct {
	server *httptest.Server
	mu     sync.Mutex
	sent   []benchRequest
	answer benchAnswer
}

func newBenchVendor(t *testing.T) *benchVendor {
	t.Helper()
	vendor := &benchVendor{}
	vendor.server = httptest.NewServer(http.HandlerFunc(vendor.serve))
	t.Cleanup(vendor.server.Close)
	return vendor
}

// URL is where the vendor listens, for a provider instance's base_url.
func (v *benchVendor) URL() string { return v.server.URL }

func (v *benchVendor) set(answer benchAnswer) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.answer = answer
}

// requests lists what the vendor was asked, in order.
func (v *benchVendor) requests() []benchRequest {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]benchRequest(nil), v.sent...)
}

// forget drops what the vendor was asked so far.
func (v *benchVendor) forget() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.sent = nil
}

func (v *benchVendor) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	v.mu.Lock()
	v.sent = append(v.sent, benchRequest{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	answer := v.answer
	v.mu.Unlock()
	if answer == nil {
		http.NotFound(w, r)
		return
	}
	answer(w, r, body)
}

// chatMessages is what the vendor was asked in its completions, as messages.
func (v *benchVendor) chatMessages(t *testing.T) []modelModule.Message {
	t.Helper()
	var messages []modelModule.Message
	for _, request := range v.requests() {
		if request.Method != http.MethodPost || !strings.HasSuffix(request.Path, "/chat/completions") {
			continue
		}
		var body struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(request.Body, &body); err != nil {
			t.Fatalf("read the completion the vendor was asked for: %v", err)
		}
		raw, err := json.Marshal(body.Messages)
		if err != nil {
			t.Fatalf("write the messages the vendor was asked: %v", err)
		}
		var sent []modelModule.Message
		if err := json.Unmarshal(raw, &sent); err != nil {
			t.Fatalf("read the messages the vendor was asked: %v", err)
		}
		messages = append(messages, sent...)
	}
	return messages
}

// chatRequest is the body of the first completion the vendor was asked for.
func (v *benchVendor) chatRequest(t *testing.T) map[string]any {
	t.Helper()
	for _, request := range v.requests() {
		if request.Method != http.MethodPost || !strings.HasSuffix(request.Path, "/chat/completions") {
			continue
		}
		var body map[string]any
		if err := json.Unmarshal(request.Body, &body); err != nil {
			t.Fatalf("read the completion the vendor was asked for: %v", err)
		}
		return body
	}
	t.Fatal("the vendor was asked for no completion")
	return nil
}

func writeBenchJSON(w http.ResponseWriter, document any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(document)
}

// chatAnswer makes the vendor answer every completion with content.
func chatAnswer(content string) benchAnswer {
	return func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		writeBenchJSON(w, map[string]any{
			"id": "chatcmpl-bench", "object": "chat.completion",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": content},
			}},
			"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}
}

// transcriptionAnswer makes the vendor answer every transcription with text.
func transcriptionAnswer(text string) benchAnswer {
	return func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/audio/transcriptions") {
			http.NotFound(w, r)
			return
		}
		writeBenchJSON(w, map[string]any{"text": text})
	}
}
