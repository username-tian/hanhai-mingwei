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
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	models "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/ingestion/testutil"
	"hanhai-mingwei/internal/parser/parser"
	"hanhai-mingwei/internal/permission"
)

// What a component's model call sends to the provider, shape by shape.
//
// The calls were made by the components themselves, with the provider's driver
// built in this process on the credential the model's instance had saved. They
// are made through the model gateway now, which holds the credential and makes
// the request itself. What reaches the provider is what a provider is paid
// for, so each shape was recorded before the old way of making it was taken
// out, and the gateway's way is held to send the same: the method, the place,
// the credential, and the body down to its fields.

// parityRequest is one request as the provider received it, in the form a call
// is compared by. A multipart body is its fields and its files, sorted: the
// boundary between the parts is the writer's own and differs from one request
// to the next.
type parityRequest struct {
	Method        string `json:"method"`
	Path          string `json:"path"`
	Authorization string `json:"authorization"`
	ContentType   string `json:"content_type"`
	Body          string `json:"body"`
}

// parityVendor is a provider's endpoint. It answers what each driver reads and
// keeps every request it was sent.
type parityVendor struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	sent   []parityRequest
}

func newParityVendor(t *testing.T) *parityVendor {
	t.Helper()
	vendor := &parityVendor{t: t}
	vendor.server = httptest.NewServer(http.HandlerFunc(vendor.serve))
	t.Cleanup(vendor.server.Close)
	return vendor
}

// URL is where the vendor listens, for a provider instance's base_url.
func (v *parityVendor) URL() string { return v.server.URL }

func (v *parityVendor) requests() []parityRequest {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]parityRequest(nil), v.sent...)
}

func (v *parityVendor) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	contentType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	v.mu.Lock()
	v.sent = append(v.sent, parityRequest{
		Method: r.Method, Path: r.URL.RequestURI(), Authorization: r.Header.Get("Authorization"),
		ContentType: contentType, Body: parityBody(raw, contentType, params),
	})
	v.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch path := r.URL.Path; {
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/chat/completions"):
		_, _ = io.WriteString(w, `{"id":"chatcmpl-parity","object":"chat.completion","model":"vendor","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Hello"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/audio/transcriptions"):
		_, _ = io.WriteString(w, `{"text":"transcribed"}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/ocr"):
		_, _ = io.WriteString(w, `{"model":"mistral-ocr-latest","pages":[{"index":0,"markdown":"# Title"}],"usage_info":{"pages_processed":1}}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/file_parse"):
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(parityArchive(v.t, "full.md", "# Title\n"))
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/parse/async"):
		_, _ = io.WriteString(w, `{"code":0,"message":"ok","data":{"task_id":"task-parity"}}`)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/parse/async_check"):
		// The recording compares the submission; the task is ended at its
		// first check so that nothing waits on it.
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"code":1,"message":"the recording ends the task at its first check"}`)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/v1/health"):
		w.WriteHeader(http.StatusNotFound)
	default:
		http.NotFound(w, r)
	}
}

// parityArchive is an archive with one markdown document in it, as a document
// parser answers with.
func parityArchive(t *testing.T, name, markdown string) []byte {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	part, err := writer.Create(name)
	if err != nil {
		t.Errorf("create %s in an archive: %v", name, err)
		return nil
	}
	if _, err = part.Write([]byte(markdown)); err != nil {
		t.Errorf("write %s: %v", name, err)
	}
	if err = writer.Close(); err != nil {
		t.Errorf("close an archive: %v", err)
	}
	return archive.Bytes()
}

// parityBody is a request's body as it is compared: a JSON document with its
// keys in order, a form as its fields in order, and a multipart body as its
// fields and its files in order.
func parityBody(raw []byte, contentType string, params map[string]string) string {
	switch contentType {
	case "application/json":
		var document any
		if json.Unmarshal(raw, &document) != nil {
			return string(raw)
		}
		canonical, err := json.Marshal(document)
		if err != nil {
			return string(raw)
		}
		return string(canonical)
	case "application/x-www-form-urlencoded":
		values, err := url.ParseQuery(string(raw))
		if err != nil {
			return string(raw)
		}
		return parityFields(values)
	case "multipart/form-data":
		form := multipart.NewReader(bytes.NewReader(raw), params["boundary"])
		fields, files := url.Values{}, []string{}
		for {
			part, err := form.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return "a multipart body that cannot be read: " + err.Error()
			}
			content, _ := io.ReadAll(part)
			if part.FileName() != "" {
				files = append(files, part.FormName()+":"+part.FileName()+"="+string(content))
				continue
			}
			fields.Set(part.FormName(), string(content))
		}
		sort.Strings(files)
		return strings.Join(append(strings.Split(parityFields(fields), "\n"), files...), "\n")
	}
	return string(raw)
}

func parityFields(values url.Values) string {
	var fields []string
	for name := range values {
		for _, value := range values[name] {
			fields = append(fields, name+"="+value)
		}
	}
	sort.Strings(fields)
	return strings.Join(fields, "\n")
}

const (
	parityTenant = "tenant-parity"
	parityUser   = "user-parity"
	// Keys of the instances. None opens anything.
	parityKey         = "sk-testfixture-fc1cb357480ac0373028abc6"
	parityMistralKey  = "parity-mistral-not-a-key-that-opens-anything"
	parityMinerUToken = "parity-mineru-not-a-token-that-opens-anything"
	paritySoMarkKey   = "parity-somark-not-a-key-that-opens-anything"
)

// parityMinerUCard is MinerU's credential as its provider UI saves it: the
// token, and the settings of its service with it.
func parityMinerUCard() string {
	raw, _ := json.Marshal(map[string]string{"mineru_api_token": parityMinerUToken, "mineru_backend": "pipeline"})
	return string(raw)
}

// parityBench is a store with a team's models behind the vendor, and the model
// gateway over that store: the way the server has both.
func parityBench(t *testing.T) (*gorm.DB, *parityVendor) {
	t.Helper()
	db := testutil.SetupTestDB(t,
		&entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	vendor := newParityVendor(t)
	joined := entity.TenantMembershipStatusJoined
	chatDefault, asrDefault, vlmDefault := "model-chat", "model-asr", "model-vlm"
	card := func(fields map[string]string) string {
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatalf("write an instance's card: %v", err)
		}
		return string(raw)
	}
	rows := []any{
		&entity.UserTenant{ID: "ut-parity", UserID: parityUser, TenantID: parityTenant, Role: "owner", Status: &joined,
			LLMID: "vendor-chat", TenantLLMID: &chatDefault, ASRID: "vendor-asr", TenantASRID: &asrDefault,
			Img2TxtID: "vendor-vlm", TenantImg2TxtID: &vlmDefault},
		&entity.TenantModelProvider{ID: "provider-compat", UserID: parityUser, TenantID: parityTenant, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-compat", ProviderID: "provider-compat", InstanceName: "default", APIKey: parityKey, Status: "active",
			Extra: card(map[string]string{"base_url": vendor.URL() + "/v1"})},
		&entity.TenantModel{ID: "model-chat", ProviderID: "provider-compat", InstanceID: "instance-compat", ModelName: "vendor-chat", ModelType: int(entity.ModelTypeChat), Status: "active"},
		&entity.TenantModel{ID: "model-vlm", ProviderID: "provider-compat", InstanceID: "instance-compat", ModelName: "vendor-vlm", ModelType: int(entity.ModelTypeImage2Text), Status: "active"},
		&entity.TenantModel{ID: "model-asr", ProviderID: "provider-compat", InstanceID: "instance-compat", ModelName: "vendor-asr", ModelType: int(entity.ModelTypeSpeech2Text), Status: "active"},
		&entity.TenantModelProvider{ID: "provider-mistral", UserID: parityUser, TenantID: parityTenant, ProviderName: "Mistral"},
		&entity.TenantModelInstance{ID: "instance-mistral", ProviderID: "provider-mistral", InstanceName: "default", APIKey: parityMistralKey, Status: "active",
			Extra: card(map[string]string{"base_url": vendor.URL()})},
		&entity.TenantModel{ID: "model-mistral", ProviderID: "provider-mistral", InstanceID: "instance-mistral", ModelName: "mistral-ocr-latest", ModelType: int(entity.ModelTypeOCR), Status: "active"},
		&entity.TenantModelProvider{ID: "provider-mineru", UserID: parityUser, TenantID: parityTenant, ProviderName: "MinerU"},
		&entity.TenantModelInstance{ID: "instance-mineru", ProviderID: "provider-mineru", InstanceName: "default", Status: "active",
			Extra:  card(map[string]string{"base_url": vendor.URL()}),
			APIKey: parityMinerUCard(),
		},
		&entity.TenantModel{ID: "model-mineru", ProviderID: "provider-mineru", InstanceID: "instance-mineru", ModelName: "MinerU-model", ModelType: int(entity.ModelTypeOCR), Status: "active"},
		&entity.TenantModelProvider{ID: "provider-somark", UserID: parityUser, TenantID: parityTenant, ProviderName: "SoMark"},
		&entity.TenantModelInstance{ID: "instance-somark", ProviderID: "provider-somark", InstanceName: "default", APIKey: paritySoMarkKey, Status: "active",
			Extra: card(map[string]string{"base_url": vendor.URL()})},
		&entity.TenantModel{ID: "model-somark", ProviderID: "provider-somark", InstanceID: "instance-somark", ModelName: "SoMark-model", ModelType: int(entity.ModelTypeOCR), Status: "active"},
	}
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	return db, vendor
}

func parityContext(t *testing.T) context.Context {
	t.Helper()
	return permission.WithIdentity(t.Context(), parityUser, parityTenant)
}

var parityDocument = []byte("%PDF-1.4\n parity \n%%EOF\n")

// parityRecording lays a recording down as a file, which is what a transcription
// driver takes. Its name is the same each time: the driver sends it, and what
// is sent is compared.
func parityRecording(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "parity.wav")
	if err := os.WriteFile(file, []byte("RIFF....WAVEparity"), 0o600); err != nil {
		t.Fatalf("lay the recording down: %v", err)
	}
	return file
}

func parityNumber(value float64) *float64 { return &value }
func parityFlag(value bool) *bool         { return &value }
func parityCount(value int) *int          { return &value }

// parityChatConfig is a completion's configuration with something set in every
// field a provider reads.
func parityChatConfig(vision bool) *models.ChatConfig {
	stop := []string{"\n\n"}
	return &models.ChatConfig{
		Vision: parityFlag(vision), MaxTokens: parityCount(64), Temperature: parityNumber(0.3), TopP: parityNumber(0.9),
		Stop: &stop, JSONMode: parityFlag(false),
	}
}

func parityMessages(vision bool) []models.Message {
	content := []any{map[string]any{"type": "text", "text": "Describe the table."}}
	if vision {
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,cGFyaXR5"}})
	}
	return []models.Message{{Role: "system", Content: "You read documents."}, {Role: "user", Content: content}}
}

// parityShape is one kind of call: how it is made through the model gateway,
// what the provider was recorded to receive, and which of the gateway's
// requests stand for what was recorded.
type parityShape struct {
	name string
	// through makes the call through the model gateway.
	through func(t *testing.T, ctx context.Context) error
	// recorded is what the call sent before it was made through the gateway:
	// the model_gateway_parity_golden of the shape.
	recorded string
	// compared says which of the gateway's requests stand for the recorded
	// ones. It is nil where every request does.
	compared func(parityRequest) bool
}

// The shapes. Each was recorded before the chain that built a provider's driver
// in this process was taken out, and the recording is what the gateway's way is
// held to.
func TestModelCallsReachTheProviderAsTheyDid(t *testing.T) {
	shapes := []*parityShape{
		{
			name:     "chat, not streamed",
			recorded: goldenChat,
			through: func(t *testing.T, ctx context.Context) error {
				model, err := client.NewFactory().NewChatModel(modelCtx(ctx, parityTenant), "model-chat")
				if err != nil {
					return err
				}
				_, err = model.ChatWithMessages(ctx, parityMessages(false), parityChatConfig(false), nil)
				return err
			},
		},
		{
			name:     "chat with an image",
			recorded: goldenChatWithImage,
			through: func(t *testing.T, ctx context.Context) error {
				// A vision model is asked for as one, and spoken to as a chat model is.
				driver, err := client.NewFactory().Driver(modelCtx(ctx, parityTenant), entity.ModelTypeImage2Text, "model-vlm")
				if err != nil {
					return err
				}
				_, err = models.NewChatModel(driver, modelName(driver), nil).ChatWithMessages(ctx, parityMessages(true), parityChatConfig(true), nil)
				return err
			},
		},
		{
			name:     "the caller's default chat model",
			recorded: goldenDefaultChat,
			through: func(t *testing.T, ctx context.Context) error {
				model, err := client.NewFactory().NewDefaultChatModel(modelCtx(ctx, parityTenant))
				if err != nil {
					return err
				}
				_, err = model.ChatWithMessages(ctx, parityMessages(false), parityChatConfig(false), nil)
				return err
			},
		},
		{
			name:     "a recording transcribed",
			recorded: goldenTranscription,
			through: func(t *testing.T, ctx context.Context) error {
				model, err := client.NewFactory().NewASRModel(modelCtx(ctx, parityTenant), "model-asr")
				if err != nil {
					return err
				}
				file := parityRecording(t)
				_, err = model.Transcribe(ctx, &file, nil, nil)
				return err
			},
		},
		{
			name:     "a document read by an OCR model",
			recorded: goldenDocumentRead,
			through: func(t *testing.T, ctx context.Context) error {
				driver, err := client.NewFactory().Driver(modelCtx(ctx, parityTenant), entity.ModelTypeOCR, "model-mistral")
				if err != nil {
					return err
				}
				_, err = driver.OCRFile(ctx, modelName(driver), parityDocument, nil, nil, &models.OCRConfig{Pages: [][]int{{1, 3}}}, nil)
				return err
			},
		},
		{
			name:     "a document parsed by MinerU's /file_parse",
			recorded: goldenMinerUFileParse,
			through: func(t *testing.T, ctx context.Context) error {
				driver, err := client.NewFactory().Driver(modelCtx(ctx, parityTenant), entity.ModelTypeOCR, "model-mineru")
				if err != nil {
					return err
				}
				_, err = driver.ParseDocument(ctx, protocol.ParseDocument{
					FileName: "document.pdf", Content: parityDocument, ParseMethod: "ocr", Language: "ch",
					Backend: "pipeline", FormulaEnable: true, TableEnable: true, TimeoutSeconds: 60,
				})
				return err
			},
			// The gateway asks the service which of MinerU's APIs it speaks
			// before it sends the document; the document is what was recorded.
			compared: func(request parityRequest) bool { return request.Method == http.MethodPost },
		},
		{
			name:     "a document submitted to SoMark",
			recorded: goldenSoMarkSubmit,
			through: func(t *testing.T, ctx context.Context) error {
				driver, err := client.NewFactory().Driver(modelCtx(ctx, parityTenant), entity.ModelTypeOCR, "model-somark")
				if err != nil {
					return err
				}
				pdf := parser.NewPDFParser()
				pdf.ParseMethod, pdf.UseTenantModelConfig = "somark", true
				// The form says where the key goes, and the gateway puts the
				// instance's in its place.
				pdf.SoMarkAPIKey = protocol.RelayCredential
				pdf.Do = relayTransport(driver)
				_ = pdf.ParseWithResult(ctx, "document.pdf", parityDocument)
				return nil
			},
		},
	}
	// The vendor listens on the loopback interface, which the drivers of the
	// hosted providers are kept from unless the deployment allows it.
	t.Setenv(common.EnvAllowAnyHost, "1")
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			_, vendor := parityBench(t)
			want := parityRecorded(t, shape.recorded)
			if err := shape.through(t, parityContext(t)); err != nil {
				t.Fatalf("the call through the model gateway: %v", err)
			}
			var sent []parityRequest
			for _, request := range vendor.requests() {
				if shape.compared == nil || shape.compared(request) {
					sent = append(sent, request)
				}
			}
			if !reflect.DeepEqual(sent, want) {
				t.Fatalf("the gateway sends\n%s\nwhere the call was recorded to send\n%s", parityJSON(t, sent), parityJSON(t, want))
			}
		})
	}
}

// modelName is the model as its provider knows it, as the gateway described it.
func modelName(driver *client.Driver) *string {
	name := driver.Resolution().Info.Name
	return &name
}

func parityJSON(t *testing.T, requests []parityRequest) string {
	t.Helper()
	raw, err := json.MarshalIndent(requests, "", " ")
	if err != nil {
		t.Fatalf("write the requests: %v", err)
	}
	return string(raw)
}
