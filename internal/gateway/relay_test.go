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
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// A relay over the gateway's own wire: the server on an httptest listener, the
// client over HTTP, a store with saved models, and a provider's instance that
// keeps each request it was sent whole.

// Keys of the saved instances. None opens anything; the tests look for each
// where it must appear, and for none of them where it must not.
const (
	somarkKey         = "somark-not-a-key-that-opens-anything"
	minerUToken       = "mineru-not-a-token-that-opens-anything"
	unlimitedToken    = "unlimited-not-a-token-that-opens-anything"
	opendataloaderKey = "opendataloader-not-a-key-that-opens-anything"
)

// relayed is one request as the provider's instance received it.
type relayed struct {
	Method string
	// Target is the request's target as it was sent: the path and the query.
	Target string
	Header http.Header
	Body   []byte
}

// instance is a provider's endpoint for a relay. It keeps what it was asked
// and answers what the test set, or a document saying yes.
type instance struct {
	mu       sync.Mutex
	requests []relayed
	answer   func(http.ResponseWriter, *http.Request)
}

func (v *instance) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	v.mu.Lock()
	v.requests = append(v.requests, relayed{Method: r.Method, Target: r.URL.RequestURI(), Header: r.Header.Clone(), Body: body})
	answer := v.answer
	v.mu.Unlock()
	if answer != nil {
		answer(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"ok":true}`)
}

// Answer makes the endpoint answer with answer from now on. Nil answers a
// document saying yes.
func (v *instance) Answer(answer func(http.ResponseWriter, *http.Request)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.answer = answer
}

func (v *instance) asked() []relayed {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]relayed(nil), v.requests...)
}

// relayBench is the gateway served over a store, in front of a provider's
// instance, and the client that reaches it.
type relayBench struct {
	db       *gorm.DB
	instance *instance
	// address is where the instance listens, the address saved on its rows.
	address string
	server  *httptest.Server
	client  *client.Client
}

func newRelayBench(t *testing.T) *relayBench {
	t.Helper()
	// The instance is this test's own server on 127.0.0.1. SoMark and a
	// provider with no driver are held to the public-address rule, which
	// refuses it unless the deployment allows any host; a test of the rule
	// itself takes the allowance away.
	t.Setenv(common.EnvAllowAnyHost, "true")
	endpoint := &instance{}
	served := httptest.NewServer(endpoint)
	t.Cleanup(served.Close)
	db := openWireStore(t)
	seedRelay(t, db, served.URL)
	b := &relayBench{db: db, instance: endpoint, address: served.URL}
	b.server = httptest.NewServer(gateway.NewServer(gateway.New(db), wireToken))
	t.Cleanup(b.server.Close)
	b.client = client.New(client.Options{BaseURL: b.server.URL, Token: wireToken})
	return b
}

// seedRelay gives the team a provider behind the endpoint per way a relay
// reaches one, and a model on each: a provider whose driver proves the
// credential with a plain key, ones that read a token out of a card, one that
// takes its credential from a form field, one whose instance has no address,
// and one that has no driver at all.
func seedRelay(t *testing.T, db *gorm.DB, endpoint string) {
	t.Helper()
	joined := entity.TenantMembershipStatusJoined
	at := func(fields map[string]string) string {
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatalf("write an instance's settings: %v", err)
		}
		return string(raw)
	}
	address := at(map[string]string{"base_url": endpoint})
	rows := []any{
		&entity.UserTenant{ID: "ut-owner", UserID: wireOwner, TenantID: wireTeam, Role: string(permission.RoleOwner), Status: &joined},
		&entity.UserTenant{ID: "ut-user", UserID: wireUser, TenantID: wireTeam, Role: string(permission.RoleNormal), Status: &joined},
		&entity.TenantModelProvider{ID: "provider-relay", UserID: wireOwner, TenantID: wireTeam, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-relay", ProviderID: "provider-relay", InstanceName: "default", APIKey: storedKey, Status: "active", Extra: address},
		&entity.TenantModelProvider{ID: "provider-somark", UserID: wireOwner, TenantID: wireTeam, ProviderName: "SoMark"},
		&entity.TenantModelInstance{ID: "instance-somark", ProviderID: "provider-somark", InstanceName: "default", APIKey: somarkKey, Status: "active", Extra: address},
		&entity.TenantModelProvider{ID: "provider-mineru", UserID: wireOwner, TenantID: wireTeam, ProviderName: "MinerU"},
		&entity.TenantModelInstance{ID: "instance-mineru", ProviderID: "provider-mineru", InstanceName: "default", Status: "active", Extra: address,
			APIKey: at(map[string]string{"mineru_api_token": minerUToken, "mineru_backend": "pipeline"})},
		&entity.TenantModelProvider{ID: "provider-unlimited", UserID: wireOwner, TenantID: wireTeam, ProviderName: "Unlimited-OCR-2"},
		&entity.TenantModelInstance{ID: "instance-unlimited", ProviderID: "provider-unlimited", InstanceName: "default", Status: "active", Extra: address,
			APIKey: at(map[string]string{"unlimited_ocr_api_key": unlimitedToken})},
		&entity.TenantModelProvider{ID: "provider-monkeyocrv2", UserID: wireOwner, TenantID: wireTeam, ProviderName: "MonkeyOCRv2"},
		&entity.TenantModelInstance{ID: "instance-monkeyocrv2", ProviderID: "provider-monkeyocrv2", InstanceName: "default", Status: "active", Extra: "{}"},
		// A provider the catalog has no driver for, as OpenDataLoader has none.
		&entity.TenantModelProvider{ID: "provider-opendataloader", UserID: wireOwner, TenantID: wireTeam, ProviderName: "OpenDataLoader"},
		&entity.TenantModelInstance{ID: "instance-opendataloader", ProviderID: "provider-opendataloader", InstanceName: "default", APIKey: opendataloaderKey, Status: "active", Extra: address},
	}
	model := func(id, name, provider string, modelType entity.ModelType) {
		rows = append(rows, &entity.TenantModel{
			ID: id, ProviderID: "provider-" + provider, InstanceID: "instance-" + provider,
			ModelName: name, ModelType: int(modelType), Status: "active", Extra: "{}",
		})
	}
	model("model-relay", "vendor-relay", "relay", entity.ModelTypeChat)
	model("model-listed", "vendor-relay", "relay", entity.ModelTypeChat)
	model("model-scoring", "vendor-scoring", "relay", entity.ModelTypeScoring)
	model("model-decision", "vendor-decision", "relay", entity.ModelTypeDecision)
	model("model-somark", "SoMark-model", "somark", entity.ModelTypeOCR)
	model("model-mineru", "MinerU-model", "mineru", entity.ModelTypeOCR)
	model("model-unlimited", "Unlimited-OCR-2", "unlimited", entity.ModelTypeOCR)
	model("model-monkeyocrv2", "MonkeyOCRv2-Parsing", "monkeyocrv2", entity.ModelTypeOCR)
	model("model-opendataloader", "OpenDataLoader-model", "opendataloader", entity.ModelTypeOCR)
	// One model is for the users on its list, and the list names nobody of
	// this team but its owner.
	rows = append(rows, &entity.ModelAllowedUser{ID: "allow-relay", ModelID: "model-listed", UserID: wireOwner})
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
}

func asRelayUser(user string) modelconfig.Caller {
	return modelconfig.Caller{UserID: user, TenantID: wireTeam}
}

func (b *relayBench) usageRows(t *testing.T) []entity.ModelUsage {
	t.Helper()
	var rows []entity.ModelUsage
	if err := b.db.Order("model_id, user_id, succeeded DESC").Find(&rows).Error; err != nil {
		t.Fatalf("read the usage: %v", err)
	}
	return rows
}

// relay is one request through the client, read whole.
func (b *relayBench) relay(t *testing.T, caller modelconfig.Caller, target protocol.Target, method, path string, header http.Header, body []byte) (int, string, []byte, error) {
	t.Helper()
	status, contentType, answered, err := b.client.Relay(t.Context(), caller, target, method, path, header, body)
	if err != nil {
		return 0, "", nil, err
	}
	defer answered.Close()
	raw, err := io.ReadAll(answered)
	if err != nil {
		t.Fatalf("read the relayed answer of %s %s: %v", method, path, err)
	}
	return status, contentType, raw, nil
}

func relayForm(t *testing.T, fields map[string]string, file string, content []byte) (http.Header, []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatalf("write the %s field: %v", name, err)
		}
	}
	if file != "" {
		part, err := writer.CreateFormFile(file, "document.pdf")
		if err != nil {
			t.Fatalf("write the %s file: %v", file, err)
		}
		_, _ = part.Write(content)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close the form: %v", err)
	}
	return http.Header{"Content-Type": {writer.FormDataContentType()}}, body.Bytes()
}

func formField(t *testing.T, r relayed, name string) string {
	t.Helper()
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("read the content type of %s: %v", r.Target, err)
	}
	form := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"])
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			t.Fatalf("the form of %s has no %s field; it has %q", r.Target, name, r.Body)
		}
		if err != nil {
			t.Fatalf("read the form of %s: %v", r.Target, err)
		}
		if part.FormName() == name {
			value, _ := io.ReadAll(part)
			return string(value)
		}
	}
}

// A path names a place on the instance and nothing else. Whatever spelling of
// another host, or of a way out of the instance's directory, is refused before
// the provider is asked anything, whether the path is read from the root of the
// instance's address or appended to it.
func TestRelayRefusesAPathThatNamesMoreThanTheInstance(t *testing.T) {
	b := newRelayBench(t)
	target := protocol.RefTarget("model-relay", "")
	for name, path := range map[string]string{
		"an absolute URL":                      "http://elsewhere.example/parse",
		"a host after slashes":                 "//elsewhere.example/parse",
		"a host after a slash and a backslash": "/\\elsewhere.example/parse",
		"no path at all":                       "",
		"a parent directory":                   "/tasks/../../admin",
		"an encoded parent":                    "/tasks/%2e%2e/admin",
		"a doubly encoded parent":              "/tasks/%252e%252e/admin",
		"a fragment":                           "/parse#x",
		"a space":                              "/parse a",
		"a control character":                  "/parse\nHost: elsewhere.example",
		"a backslash":                          "/parse\\x",
		"a scheme without a host":              "https:parse",
		"a scheme in the first segment":        "elsewhere.example:parse",
		"a relative parent directory":          "tasks/../admin",
		"a relative encoded parent":            "tasks/%2e%2e/admin",
		"a relative fragment":                  "tasks/42#x",
		"a relative space":                     "tasks/42 a",
		"a relative backslash":                 "tasks\\42",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := b.relay(t, asRelayUser(wireUser), target, http.MethodPost, path, nil, []byte("x"))
			if !refusedWith(t, err, protocol.CodeBadRequest) {
				t.Fatalf("a relay to %q = %v, want bad_request", path, err)
			}
		})
	}
	for _, method := range []string{"", "CONNECT", "TRACE", "not a method"} {
		_, _, _, err := b.relay(t, asRelayUser(wireUser), target, method, "/parse", nil, nil)
		if !refusedWith(t, err, protocol.CodeBadRequest) {
			t.Fatalf("a %q relay = %v, want bad_request", method, err)
		}
	}
	if asked := b.instance.asked(); len(asked) != 0 {
		t.Fatalf("the provider was asked for %d requests, want none", len(asked))
	}
	if rows := b.usageRows(t); len(rows) != 0 {
		t.Fatalf("the usage rows = %+v, want none: nothing was relayed", rows)
	}
}

// refusedWith reports whether err is the gateway's refusal of a code, and
// fails the test when it is not an error at all.
func refusedWith(t *testing.T, err error, code protocol.Code) bool {
	t.Helper()
	if err == nil {
		return false
	}
	refusal := client.AsError(err)
	return refusal != nil && refusal.Code == code
}

// Where a request goes on the instance depends on how its path begins. One
// that starts with "/" is read from the root of the instance's address and
// takes the place of the path the address was saved with; one that does not is
// appended to that address. The scheme and the host are the instance's either
// way, and nothing but the path differs between the two.
func TestRelayPutsThePathOnTheInstanceAddress(t *testing.T) {
	b := newRelayBench(t)
	// An instance saved under a path of its own, as one served behind a prefix
	// is, on the team's provider that proves its credential with a plain key.
	rows := []any{
		&entity.TenantModelInstance{ID: "instance-prefixed", ProviderID: "provider-relay", InstanceName: "prefixed", APIKey: storedKey, Status: "active",
			Extra: `{"base_url":"` + b.address + `/api/v1"}`},
		&entity.TenantModel{ID: "model-prefixed", ProviderID: "provider-relay", InstanceID: "instance-prefixed", ModelName: "vendor-prefixed",
			ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := b.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	target := protocol.RefTarget("model-prefixed", "")
	requests := []struct{ path, want string }{
		{"tasks/42", "/api/v1/tasks/42"},
		{"tasks/42?page=2", "/api/v1/tasks/42?page=2"},
		{"/v2/tasks/42", "/v2/tasks/42"},
		{"/parse?format=zip", "/parse?format=zip"},
	}
	for _, request := range requests {
		status, _, _, err := b.relay(t, asRelayUser(wireUser), target, http.MethodGet, request.path, nil, nil)
		if err != nil || status != http.StatusOK {
			t.Fatalf("the relay to %q = (%d, %v), want the provider's 200", request.path, status, err)
		}
	}
	asked := b.instance.asked()
	if len(asked) != len(requests) {
		t.Fatalf("the provider was asked for %d requests, want %d", len(asked), len(requests))
	}
	seen := map[string]bool{}
	for _, sent := range asked {
		seen[sent.Target] = true
		if got := sent.Header.Get("Authorization"); got != "Bearer "+storedKey {
			t.Errorf("the request to %s was made as %q, want the instance's key", sent.Target, got)
		}
	}
	for _, request := range requests {
		if !seen[request.want] {
			t.Errorf("no request reached %s for the path %q; the provider saw %v", request.want, request.path, asked)
		}
	}
}

// The caller's headers travel with its request but for the credentials in
// them: the instance's own is sent in their place, and the one the caller made
// up reaches nobody.
func TestRelaySendsTheInstancesCredentialAndNotTheCallers(t *testing.T) {
	b := newRelayBench(t)
	header := http.Header{
		"Authorization":               {"Bearer a-key-the-caller-made-up"},
		"Api-Key":                     {"a-key-the-caller-made-up"},
		"X-Goog-Api-Key":              {"a-key-the-caller-made-up"},
		"Proxy-Authorization":         {"Basic Y2FsbGVy"},
		"Cookie":                      {"session=a-session-the-caller-made-up"},
		"Accept-Encoding":             {"gzip"},
		"TypeSafe-Danger-Zone-Images": {"images"},
		"X-Custom":                    {"kept"},
		"Accept":                      {"application/zip"},
	}
	status, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodGet, "/tasks/42/result?page=2", header, nil)
	if err != nil || status != http.StatusOK {
		t.Fatalf("the relay = (%d, %v), want the provider's 200", status, err)
	}
	asked := b.instance.asked()
	if len(asked) != 1 {
		t.Fatalf("the provider was asked for %d requests, want one", len(asked))
	}
	sent := asked[0]
	if sent.Method != http.MethodGet || sent.Target != "/tasks/42/result?page=2" {
		t.Errorf("the request was %s %s, want GET /tasks/42/result?page=2", sent.Method, sent.Target)
	}
	if got := sent.Header.Get("Authorization"); got != "Bearer "+storedKey {
		t.Errorf("the provider was asked as %q, want the instance's key", got)
	}
	for _, kept := range []string{"Authorization", "Api-Key", "X-Goog-Api-Key", "Proxy-Authorization", "Cookie", "Accept-Encoding"} {
		if values := sent.Header.Values(kept); len(values) > 1 {
			t.Errorf("the provider was sent %d %s headers, want the gateway's alone: %q", len(values), kept, values)
		}
	}
	if values := sent.Header.Values("TypeSafe-Danger-Zone-Images"); len(values) != 1 || values[0] != "images" {
		t.Errorf("the custom header = %q, want it to pass", values)
	}
	if sent.Header.Get("X-Custom") != "kept" || sent.Header.Get("Accept") != "application/zip" {
		t.Errorf("the caller's headers = %v, want them to pass", sent.Header)
	}
	for name, values := range sent.Header {
		for _, value := range values {
			if strings.Contains(value, "the-caller-made-up") {
				t.Errorf("the caller's %s reached the provider: %q", name, value)
			}
		}
	}
}

// What a provider reads its credential from is not always a header. Where the
// caller puts the marker in a form, the gateway puts the instance's key in its
// place, and nothing of it is left for the provider to see as a header.
func TestRelayPutsTheCredentialWhereTheProviderReadsIt(t *testing.T) {
	b := newRelayBench(t)
	events := captureEvents(t)
	header, body := relayForm(t, map[string]string{"api_key": protocol.RelayCredential, "task": "42"}, "file", document)
	_, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-somark", "ocr"), http.MethodPost, "/parse/async", header, body)
	if err != nil {
		t.Fatalf("the relay: %v", err)
	}
	asked := b.instance.asked()
	if len(asked) != 1 {
		t.Fatalf("the provider was asked for %d requests, want one", len(asked))
	}
	if got := formField(t, asked[0], "api_key"); got != somarkKey {
		t.Errorf("the api_key field = %q, want the instance's key", got)
	}
	if asked[0].Header.Get("Authorization") != "" {
		t.Errorf("the provider was asked as %q, want no header: SoMark reads its key from the form", asked[0].Header.Get("Authorization"))
	}
	if bytes.Contains(asked[0].Body, []byte(protocol.RelayCredential)) {
		t.Error("the marker reached the provider: it was not replaced")
	}
	// Neither the marker nor what took its place is kept anywhere but the
	// request.
	for _, event := range *events {
		if strings.Contains(string(event.Detail), protocol.RelayCredential) || strings.Contains(string(event.Detail), somarkKey) {
			t.Errorf("the record of %s keeps the marker or the key: %s", event.Operation, event.Detail)
		}
	}
}

// The instance's credential is put where the marker stands in the body of the
// request, and nowhere else. A marker in the path, in what it asks for, or in
// a header is refused before the provider is asked anything.
func TestRelayRefusesTheCredentialMarkerOutsideTheBody(t *testing.T) {
	b := newRelayBench(t)
	target := protocol.RefTarget("model-somark", "ocr")
	for name, tc := range map[string]struct {
		path   string
		header http.Header
	}{
		"in the path":       {path: "/parse/" + protocol.RelayCredential},
		"in the query":      {path: "/parse?api_key=" + protocol.RelayCredential},
		"in a header name":  {path: "/parse", header: http.Header{"X-" + protocol.RelayCredential: {"1"}}},
		"in a header value": {path: "/parse", header: http.Header{"X-Api-Key": {protocol.RelayCredential}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := b.relay(t, asRelayUser(wireUser), target, http.MethodPost, tc.path, tc.header, nil)
			if !refusedWith(t, err, protocol.CodeBadRequest) {
				t.Fatalf("a relay with the marker %s = %v, want bad_request", name, err)
			}
		})
	}
	if asked := b.instance.asked(); len(asked) != 0 {
		t.Fatalf("the provider was asked for %d requests, want none", len(asked))
	}
	if rows := b.usageRows(t); len(rows) != 0 {
		t.Fatalf("the usage rows = %+v, want none: nothing was relayed", rows)
	}
}

// Each provider's driver proves its requests its own way, and so does a relay
// made to one of its models.
func TestRelayProvesTheRequestTheWayTheDriverDoes(t *testing.T) {
	b := newRelayBench(t)
	for name, tc := range map[string]struct {
		ref    string
		signed string
	}{
		"a plain key":                {"model-relay", "Bearer " + storedKey},
		"a token read out of a card": {"model-mineru", "Bearer " + minerUToken},
		"another provider's card":    {"model-unlimited", "Bearer " + unlimitedToken},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget(tc.ref, ""), http.MethodGet, "/health", nil, nil); err != nil {
				t.Fatalf("the relay: %v", err)
			}
			asked := b.instance.asked()
			if got := asked[len(asked)-1].Header.Get("Authorization"); got != tc.signed {
				t.Fatalf("the provider was asked as %q, want %q", got, tc.signed)
			}
		})
	}
}

// An answer that is not text, of any size, comes back as it was sent: byte for
// byte, with the status and the type the provider gave.
func TestRelayPassesABinaryAnswerThroughUnchanged(t *testing.T) {
	b := newRelayBench(t)
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	for _, name := range []string{"a.md", "images/b.png", "c.json"} {
		part, err := zipped.Create(name)
		if err != nil {
			t.Fatalf("write %s into the archive: %v", name, err)
		}
		// Well past what the relay reads at a time, and not text.
		_, _ = part.Write(bytes.Repeat([]byte{0x00, 0xFF, 0x80, 'P', 0x0D, 0x0A}, 24<<10))
	}
	if err := zipped.Close(); err != nil {
		t.Fatalf("close the archive: %v", err)
	}
	b.instance.Answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(archive.Bytes())
	})

	status, contentType, answered, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodPost, "/file_parse", http.Header{"Content-Type": {"application/octet-stream"}}, document)
	if err != nil {
		t.Fatalf("the relay: %v", err)
	}
	if status != http.StatusOK || contentType != "application/zip" {
		t.Fatalf("the answer = (%d, %q), want (200, application/zip)", status, contentType)
	}
	if !bytes.Equal(answered, archive.Bytes()) {
		t.Fatalf("the answer has %d bytes and differs from the archive's %d", len(answered), archive.Len())
	}
}

// A stream of the provider's is a stream to the caller: the first piece is
// read while the provider is still working on the rest.
func TestRelayStreamsTheProvidersAnswerAsItComes(t *testing.T) {
	b := newRelayBench(t)
	release := make(chan struct{})
	var released atomic.Bool
	b.instance.Answer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = io.WriteString(w, "data: second\n\n")
	})
	status, contentType, answered, err := b.client.Relay(t.Context(), asRelayUser(wireUser), protocol.RefTarget("model-unlimited", ""), http.MethodGet, "/tasks/7/result", nil, nil)
	if err != nil {
		t.Fatalf("the relay: %v", err)
	}
	defer answered.Close()
	if status != http.StatusOK || contentType != "text/event-stream" {
		t.Fatalf("the answer = (%d, %q), want (200, text/event-stream)", status, contentType)
	}
	// Should the gateway hold the answer back until it is whole, this lets the
	// provider finish, and the first line is then read only after that.
	timer := time.AfterFunc(10*time.Second, func() { released.Store(true); close(release) })
	defer timer.Stop()
	first, err := bufio.NewReader(answered).ReadString('\n')
	if released.Load() {
		t.Fatal("the first line arrived only after the provider was let finish: the answer was not streamed")
	}
	if err != nil || first != "data: first\n" {
		t.Fatalf("the first line = %q, %v, want the provider's first piece", first, err)
	}
	close(release)
}

// A relay is a call: it is counted under the model, for the caller, as a
// relay, and the audit record says which request it was and what was answered.
func TestRelayIsRecordedAsARelay(t *testing.T) {
	b := newRelayBench(t)
	events := captureEvents(t)
	if _, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodPost, "/file_parse?token=not-for-the-record", nil, document); err != nil {
		t.Fatalf("the relay: %v", err)
	}

	want := entity.ModelUsage{
		TenantID: wireTeam, UserID: wireUser, ModelID: "model-relay", ModelName: "vendor-relay",
		ProviderName: "OpenAI-API-Compatible", ModelType: "relay", Succeeded: true, Calls: 1,
	}
	if rows := b.usageRows(t); len(rows) != 1 || counted(rows[0]) != want {
		t.Fatalf("the usage rows = %+v, want %+v", rows, want)
	}

	var recorded *audit.Event
	for i := range *events {
		if (*events)[i].Operation == "model.relay" {
			recorded = &(*events)[i]
		}
	}
	if recorded == nil {
		t.Fatalf("no relay was recorded among %+v", events)
	}
	var detail map[string]any
	if err := json.Unmarshal(recorded.Detail, &detail); err != nil {
		t.Fatalf("read the record's detail %s: %v", recorded.Detail, err)
	}
	for name, want := range map[string]any{
		"relay_method": "POST", "relay_path": "/file_parse", "upstream_status": float64(http.StatusOK), "succeeded": true,
	} {
		if detail[name] != want {
			t.Errorf("the record's %s = %v, want %v", name, detail[name], want)
		}
	}
	if _, has := detail["token"]; has {
		t.Error("the record keeps what the path asked for, which is not its business")
	}
	if strings.Contains(string(recorded.Detail), "not-for-the-record") {
		t.Error("the record keeps the query of the path")
	}
	if recorded.UserID != wireUser || recorded.TenantID != wireTeam || recorded.ResourceID != "model-relay" || recorded.StatusCode != http.StatusOK {
		t.Errorf("the record = %+v, want the caller's call on the model", *recorded)
	}
}

// The caller is held to what any call holds it to. A user who is not on the
// model's allow list, and a team whose quota is used up, are refused before
// the provider is asked anything.
func TestRelayRefusesBeforeTheProviderIsAsked(t *testing.T) {
	b := newRelayBench(t)

	_, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-listed", ""), http.MethodGet, "/health", nil, nil)
	if !errors.Is(err, gateway.ErrModelNotAllowed) {
		t.Fatalf("a relay by a user off the allow list = %v, want ErrModelNotAllowed", err)
	}
	// The team's owner manages its models, and is not held by the list.
	if _, _, _, err := b.relay(t, asRelayUser(wireOwner), protocol.RefTarget("model-listed", ""), http.MethodGet, "/health", nil, nil); err != nil {
		t.Fatalf("the owner's relay: %v", err)
	}

	// Two relays a day for the whole team, on every model. The owner's relay
	// already made one, so one more goes through and the next is over it. A
	// refusal makes no call: it counts nowhere.
	if err := gateway.New(b.db).SetQuota(t.Context(), &entity.ModelQuota{TenantID: wireTeam, Period: entity.QuotaPeriodDay, MaxCalls: 2}); err != nil {
		t.Fatalf("set a quota: %v", err)
	}
	if _, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodGet, "/health", nil, nil); err != nil {
		t.Fatalf("the relay the quota allows: %v", err)
	}
	_, _, _, err = b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodGet, "/health", nil, nil)
	if !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("a relay past the quota = %v, want ErrQuotaExceeded", err)
	}

	// The refusals kept their requests from being made, and from being counted.
	if asked := b.instance.asked(); len(asked) != 2 {
		t.Fatalf("the provider was asked for %d requests, want the owner's and the one the quota allowed", len(asked))
	}
	var calls int64
	for _, row := range b.usageRows(t) {
		calls += row.Calls
	}
	if calls != 2 {
		t.Fatalf("the usage counts %d calls, want 2: a refused relay is not a call", calls)
	}
}

// What a relay asks of a model is the caller's to know, and the gateway does
// not say a scoring or a decision model cannot take it.
func TestRelayTakesAModelOfAnyType(t *testing.T) {
	b := newRelayBench(t)
	for name, modelType := range map[string]entity.ModelType{
		"scoring":  entity.ModelTypeScoring,
		"decision": entity.ModelTypeDecision,
	} {
		t.Run(name, func(t *testing.T) {
			status, _, answered, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-"+name, modelType.String()), http.MethodPost, "/decide", http.Header{"Content-Type": {"application/json"}}, []byte(`{"state":{}}`))
			if err != nil || status != http.StatusOK || string(answered) != `{"ok":true}` {
				t.Fatalf("the relay = (%d, %q, %v), want the provider's answer", status, answered, err)
			}
		})
	}
}

// A model that names an instance with no address cannot be relayed to, and no
// address of the caller's may stand in for it. An inline model is the
// caller's own, address and all, and is relayed to as it is asked.
func TestRelayNeedsAnAddressAndTakesTheCallersOwnInline(t *testing.T) {
	b := newRelayBench(t)
	t.Setenv(common.EnvMonkeyOCRv2ServerURL, "")

	_, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-monkeyocrv2", "ocr"), http.MethodPost, "/parse", nil, document)
	if !refusedWith(t, err, protocol.CodeBadRequest) || !errors.Is(err, client.ErrNoEndpoint) {
		t.Fatalf("a relay to an instance with no address = %v, want bad_request and ErrNoEndpoint", err)
	}

	inline := protocol.InlineTarget(protocol.Inline{Provider: "MonkeyOCRv2", ModelName: "MonkeyOCRv2-Parsing", BaseURL: b.address})
	status, _, _, err := b.relay(t, asRelayUser(wireUser), inline, http.MethodPost, "/parse", nil, document)
	if err != nil || status != http.StatusOK {
		t.Fatalf("the inline relay = (%d, %v), want the provider's 200", status, err)
	}
	asked := b.instance.asked()
	if len(asked) != 1 || asked[0].Target != "/parse" {
		t.Fatalf("the provider was asked for %+v, want one POST /parse", asked)
	}
	// An inline model is nobody's saved one: the call is counted for the
	// caller, under no model.
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].ModelID != "" || rows[0].ModelType != "relay" || rows[0].UserID != wireUser || rows[0].TenantID != wireTeam {
		t.Fatalf("the usage rows = %+v, want the caller's relay under no model", rows)
	}
}

// A provider that has no driver names no model a typed call can be made to.
// Its instance is still one, with an address and a key, and a relay reaches it:
// the model is resolved for the caller with no driver named, and what the
// caller may read of it says where on the address of its instance a request
// lands.
func TestRelayReachesAProviderThatHasNoDriver(t *testing.T) {
	b := newRelayBench(t)
	caller := asRelayUser(wireUser)
	resolved, err := b.client.Resolve(t.Context(), caller, protocol.RefTarget("model-opendataloader", "ocr"))
	if err != nil {
		t.Fatalf("a model of a provider with no driver was not resolved: %v", err)
	}
	// The instance's address names no path, and what the caller may read of the
	// model says so: the root of the instance.
	if resolved.DriverName != "" || resolved.Info == nil || resolved.Info.Name != "OpenDataLoader-model" {
		t.Fatalf("the model resolved to %+v, want the saved model with no driver", resolved)
	}
	if path, named := resolved.Options["base_path"]; !named || path != "" {
		t.Fatalf("base_path = %q, named %t; want it named and empty for the root of the instance", path, named)
	}
	if _, _, _, err := b.relay(t, caller, protocol.RefTarget("model-opendataloader", "ocr"), http.MethodPost, "/file_parse", http.Header{"Content-Type": {"application/octet-stream"}}, document); err != nil {
		t.Fatalf("the relay to the provider with no driver: %v", err)
	}
	asked := b.instance.asked()
	if len(asked) != 1 || asked[0].Header.Get("Authorization") != "Bearer "+opendataloaderKey {
		t.Fatalf("the provider was asked %+v, want one request as the instance's key", asked)
	}
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].ModelID != "model-opendataloader" || !rows[0].Succeeded {
		t.Fatalf("the usage rows = %+v, want the relay counted under the model", rows)
	}
}

// What the provider answered is the caller's, whatever it was. A failure is
// passed on with its status and its body, and is recorded as a failed call.
func TestRelayPassesAProvidersFailureThrough(t *testing.T) {
	b := newRelayBench(t)
	events := captureEvents(t)
	b.instance.Answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "the parser is out of memory")
	})

	status, contentType, answered, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodPost, "/file_parse", nil, document)
	if err != nil || status != http.StatusInternalServerError || contentType != "text/plain" || string(answered) != "the parser is out of memory" {
		t.Fatalf("the relay = (%d, %q, %q, %v), want the provider's 500 and its body", status, contentType, answered, err)
	}
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].Succeeded || rows[0].Calls != 1 {
		t.Fatalf("the usage rows = %+v, want one failed relay", rows)
	}
	for _, event := range *events {
		if event.Operation == "model.relay" && (event.StatusCode != http.StatusInternalServerError || !strings.Contains(event.Error, "HTTP 500")) {
			t.Errorf("the record = status %d, error %q, want the provider's 500", event.StatusCode, event.Error)
		}
	}
}

// A provider that cannot be reached is the call's failure, said in the
// gateway's own words and before anything of an answer is written.
func TestRelayToAProviderThatCannotBeReached(t *testing.T) {
	b := newRelayBench(t)
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closed.Close()
	inline := protocol.InlineTarget(protocol.Inline{Provider: "OpenAI-API-Compatible", ModelName: "vendor-relay", BaseURL: closed.URL})
	_, _, _, err := b.relay(t, asRelayUser(wireUser), inline, http.MethodGet, "/health", nil, nil)
	if !refusedWith(t, err, protocol.CodeProviderError) {
		t.Fatalf("a relay to an address nothing listens on = %v, want provider_error", err)
	}
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].Succeeded {
		t.Fatalf("the usage rows = %+v, want one failed relay", rows)
	}
}

// A caller that stops waiting ends the request with it, and the provider is
// let off. What it had answered by then is its answer still.
func TestRelayStopsWhenTheCallerStopsWaiting(t *testing.T) {
	b := newRelayBench(t)
	providerDone := make(chan struct{})
	b.instance.Answer(func(w http.ResponseWriter, r *http.Request) {
		defer close(providerDone)
		w.Header().Set("Content-Type", "text/event-stream")
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := io.WriteString(w, "data: tick\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-ticker.C:
			case <-r.Context().Done():
				return
			}
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	status, _, answered, err := b.client.Relay(ctx, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodGet, "/events", nil, nil)
	if err != nil || status != http.StatusOK {
		t.Fatalf("the relay = (%d, %v), want the provider's 200", status, err)
	}
	defer answered.Close()
	if _, err := bufio.NewReader(answered).ReadString('\n'); err != nil {
		t.Fatalf("read the first piece: %v", err)
	}
	cancel()
	if _, err := bufio.NewReader(answered).ReadString('\n'); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("reading after the caller stopped = %v, want the read to be cut off", err)
	}
	select {
	case <-providerDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the provider was kept answering after the caller stopped waiting")
	}
	// The gateway writes its record once the call is over, which is just after
	// the provider let go.
	deadline := time.Now().Add(10 * time.Second)
	for len(b.usageRows(t)) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if rows := b.usageRows(t); len(rows) != 1 || !rows[0].Succeeded || rows[0].Calls != 1 {
		t.Fatalf("the usage rows = %+v, want the provider's answer counted once", rows)
	}
}

// The driver the client builds for a saved model relays for its caller, as it
// makes the other calls.
func TestRelayIsMadeThroughTheClientsDriver(t *testing.T) {
	b := newRelayBench(t)
	caller := asRelayUser(wireUser)
	target := protocol.RefTarget("model-relay", "")
	resolved, err := b.client.Resolve(t.Context(), caller, target)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	status, _, answered, err := b.client.NewDriver(caller, target, resolved).Relay(t.Context(), http.MethodGet, "/health", nil, nil)
	if err != nil {
		t.Fatalf("the relay through the driver: %v", err)
	}
	defer answered.Close()
	if status != http.StatusOK {
		t.Fatalf("the answer = %d, want 200", status)
	}
	if asked := b.instance.asked(); len(asked) != 1 || asked[0].Header.Get("Authorization") != "Bearer "+storedKey {
		t.Fatalf("the provider was asked %+v, want one request as the instance's key", asked)
	}
}

// Nothing a relay sends or is answered is written to a log, not even with
// LLM_DEBUG on. The request the gateway makes carries the instance's
// credential in the provider's own form, in a field of a multipart body that
// the log's redactor, which reads JSON, would not know to hide; the client the
// drivers use would write it out whole.
func TestRelayLogsNoCredentialWithLLMDebugOn(t *testing.T) {
	t.Setenv(common.EnvLLMDebug, "true")
	core, logs := observer.New(zapcore.InfoLevel)
	previous := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = previous })

	b := newRelayBench(t)
	header, body := relayForm(t, map[string]string{"api_key": protocol.RelayCredential, "task": "42"}, "file", document)
	if _, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-somark", "ocr"), http.MethodPost, "/parse", header, body); err != nil {
		t.Fatalf("the relay: %v", err)
	}
	asked := b.instance.asked()
	if len(asked) != 1 || formField(t, asked[0], "api_key") != somarkKey {
		t.Fatalf("the provider was asked %+v, want the form with the instance's key in it", asked)
	}
	entries := logs.All()
	if len(entries) != 0 {
		t.Fatalf("the relay was logged %d times with LLM_DEBUG on, want nothing: %+v", len(entries), entries)
	}
}
