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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	doctype "hanhai-mingwei/internal/deepdoc/parser/type"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/ingestion/component/schema"
	"hanhai-mingwei/internal/utility"
)

type pdfParserRequest struct {
	Path          string
	Authorization string
	Key           string
	Formats       string
	Features      string
}

// tenantPDFParserFixture puts the team's parser models behind the model gateway,
// as the server has them: a reference is resolved by the gateway, and each
// request is made by it, to the instance's address and with its credential. The
// parser's service is the only thing doubled, with a decoy instance that must
// never be selected.
func tenantPDFParserFixture(t *testing.T, provider string) (*bench, string, chan pdfParserRequest) {
	t.Helper()
	b := newBench(t)
	requests := make(chan pdfParserRequest, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Content-Type"), "multipart") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart: %v", err)
				http.Error(w, "invalid fixture request", http.StatusBadRequest)
				return
			}
			defer r.MultipartForm.RemoveAll()
		} else {
			_ = r.ParseForm()
		}
		requests <- pdfParserRequest{
			Path: r.URL.Path, Authorization: r.Header.Get("Authorization"),
			Key: r.FormValue("api_key"), Formats: r.FormValue("element_formats"),
			Features: r.FormValue("feature_config"),
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/parse/async":
			_, _ = w.Write([]byte(`{"code":0,"data":{"task_id":"local-task"}}`))
		case "/parse/async_check":
			_, _ = w.Write([]byte(`{"code":0,"data":{"status":"SUCCESS","result":{"outputs":{"json":{"pages":[{"blocks":[{"type":"text","content":"Selected instance B."}]}]}}}}}`))
		case "/file_parse":
			_, _ = w.Write([]byte(`{"json_doc":{"type":"text","content":"Selected instance B."}}`))
		default:
			t.Errorf("unexpected parser route %s", r.URL.Path)
			http.Error(w, "unexpected fixture route", http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("another instance was selected: %s", r.URL.Path)
		http.Error(w, "wrong instance", http.StatusBadRequest)
	}))
	t.Cleanup(decoy.Close)

	saved := func(id string) benchModel {
		return benchModel{id: id, name: provider + "-model", types: entity.ModelTypeOCR,
			extra: `{"somark_image_format":"base64","somark_enable_inline_image":false}`}
	}
	b.addProvider(benchProvider{name: provider, key: "fixture-key-a", baseURL: decoy.URL}, saved("model-a"))
	b.addInstance(provider, benchInstance{name: "b", key: "fixture-key-b", baseURL: server.URL}, saved("model-b"))
	if provider == "OpenDataLoader" {
		// OpenDataLoader's page saves the address of its service, and its key, in
		// the credential card of an instance, and nothing in its own address.
		for name, key := range map[string]string{"default": "fixture-key-a", "b": "fixture-key-b"} {
			instance, err := instanceNamed(b, name)
			if err != nil {
				t.Fatal(err)
			}
			var address map[string]string
			if err := json.Unmarshal([]byte(instance.Extra), &address); err != nil {
				t.Fatal(err)
			}
			if err := namedInstance(b, name).Updates(map[string]any{
				"api_key": openDataLoaderCard(address["base_url"], key), "extra": "{}",
			}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	return b, provider + "-model@b@" + provider, requests
}

// namedInstance is the row of the fixture's instance of a name, for a test that
// changes what it saved.
func namedInstance(b *bench, name string) *gorm.DB {
	return b.db.Model(&entity.TenantModelInstance{}).Where("instance_name = ?", name)
}

// instanceNamed reads the fixture's instance of a name as it was saved.
func instanceNamed(b *bench, name string) (*entity.TenantModelInstance, error) {
	var instance entity.TenantModelInstance
	if err := b.db.Where("instance_name = ?", name).Take(&instance).Error; err != nil {
		return nil, err
	}
	return &instance, nil
}

// openDataLoaderCard is the credential card of an instance of OpenDataLoader,
// as its page saves it.
func openDataLoaderCard(endpoint, key string) string {
	return fmt.Sprintf(`{"api_key":{"opendataloader_apiserver":%q,"opendataloader_api_key":%q}}`, endpoint, key)
}

// openDataLoaderEndpoint is the address of its service that the credential card
// of an instance of OpenDataLoader names.
func openDataLoaderEndpoint(card string) (string, error) {
	var saved struct {
		APIKey struct {
			Endpoint string `json:"opendataloader_apiserver"`
		} `json:"api_key"`
	}
	if err := json.Unmarshal([]byte(card), &saved); err != nil {
		return "", err
	}
	return saved.APIKey.Endpoint, nil
}

// TestTenantPDFParserModelSelection prevents UUID and composite references from
// being ignored, substituted with another instance or sent to generic VLM chat.
func TestTenantPDFParserModelSelection(t *testing.T) {
	originalRenderer := pdfVisionPageRenderer
	pdfVisionPageRenderer = func([]byte, [][]int) ([]pdfVisionPage, error) {
		return nil, fmt.Errorf("unexpected generic VLM path")
	}
	t.Cleanup(func() { pdfVisionPageRenderer = originalRenderer })
	for _, provider := range []string{"SoMark", "OpenDataLoader"} {
		for _, field := range []string{"parse_method", "layout_recognizer"} {
			for _, form := range []string{"id", "composite"} {
				t.Run(provider+"/"+field+"/"+form, func(t *testing.T) {
					b, composite, requests := tenantPDFParserFixture(t, provider)
					ref := composite
					if form == "id" {
						ref = "model-b"
					}
					setup := schema.ParserSetup{"parse_method": "deepdoc", field: ref}
					before, _ := json.Marshal(setup)
					res, handled, err := maybeDispatchPDFVision(t.Context(), b.db, utility.FileTypePDF,
						"sample.pdf", []byte("%PDF local protocol fixture"), b.inputs(nil),
						map[string]schema.ParserSetup{"pdf": setup})
					if err != nil || !handled || res.Err != nil {
						t.Fatalf("selected parser was not used: handled=%v err=%v result=%v", handled, err, res.Err)
					}
					body, _ := json.Marshal(res.JSON)
					if !strings.Contains(string(body), "Selected instance B.") {
						t.Fatalf("selected parser output missing: %s", body)
					}
					after, _ := json.Marshal(setup)
					if !reflect.DeepEqual(before, after) {
						t.Fatal("runtime credentials/options mutated saved setup")
					}
					if len(requests) == 0 {
						t.Fatal("selected parser never received an HTTP request")
					}
					for len(requests) > 0 {
						request := <-requests
						if provider == "SoMark" && request.Key != "fixture-key-b" {
							t.Fatalf("wrong SoMark instance credentials")
						}
						if provider == "OpenDataLoader" && request.Authorization != "Bearer fixture-key-b" {
							t.Fatalf("wrong OpenDataLoader instance credentials")
						}
					}
				})
			}
		}
	}
}

// TestTenantPDFParserRejectsInvalidSelection checks real stored records; a bad
// explicit selection must fail without an HTTP request or a different model.
func TestTenantPDFParserRejectsInvalidSelection(t *testing.T) {
	for _, provider := range []string{"SoMark", "OpenDataLoader"} {
		for _, tc := range []struct {
			name   string
			mutate func(*bench) error
			tenant string
		}{
			{"wrong-tenant", nil, "tenant-2"},
			{"missing-tenant", nil, ""},
			{"disabled-model", func(b *bench) error {
				return b.db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("status", "inactive").Error
			}, benchTenant},
			{"wrong-type", func(b *bench) error {
				return b.db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("model_type", int(entity.ModelTypeImage2Text)).Error
			}, benchTenant},
			{"disabled-instance", func(b *bench) error {
				return selectedInstance(b).Update("status", "inactive").Error
			}, benchTenant},
			{"missing-instance", func(b *bench) error {
				return selectedInstance(b).Delete(&entity.TenantModelInstance{}).Error
			}, benchTenant},
			{"wrong-provider", func(b *bench) error {
				return selectedInstance(b).Update("provider_id", "other-provider").Error
			}, benchTenant},
			{"missing-endpoint", func(b *bench) error {
				return selectedInstance(b).Updates(map[string]any{"extra": "{}", "api_key": ""}).Error
			}, benchTenant},
			{"malformed-instance", func(b *bench) error {
				return selectedInstance(b).Update("extra", "{").Error
			}, benchTenant},
		} {
			for _, form := range []string{"id", "composite"} {
				t.Run(provider+"/"+tc.name+"/"+form, func(t *testing.T) {
					b, ref, requests := tenantPDFParserFixture(t, provider)
					if tc.mutate != nil {
						if err := tc.mutate(b); err != nil {
							t.Fatal(err)
						}
					}
					if form == "id" {
						ref = "model-b"
					}
					_, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("pdf"),
						tc.tenant, schema.ParserSetup{"parse_method": ref})
					if !handled || err == nil {
						t.Fatalf("bad selection did not fail: handled=%v err=%v", handled, err)
					}
					if len(requests) != 0 {
						t.Fatal("invalid selection sent a parser request")
					}
				})
			}
		}
	}
}

// TestTenantPDFParserMissingModelIDIsHandled keeps a well-formed but absent
// explicit reference terminal, rather than treating it as an unselected parser.
func TestTenantPDFParserMissingModelIDIsHandled(t *testing.T) {
	const missingModelID = "7f4e7a5ce0fa4abda74cd99b6a2f89c1"
	for _, provider := range []string{"SoMark", "OpenDataLoader"} {
		for _, field := range []string{"parse_method", "layout_recognizer"} {
			t.Run(provider+"/"+field, func(t *testing.T) {
				b, _, requests := tenantPDFParserFixture(t, provider)
				setup := schema.ParserSetup{"parse_method": "deepdoc", field: missingModelID}
				before, err := json.Marshal(setup)
				if err != nil {
					t.Fatal(err)
				}
				_, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("%PDF fixture"),
					benchTenant, setup)
				if !handled {
					t.Error("missing explicit model was left for another parser")
				}
				// The gateway said the reference names no model, and the parser says
				// it was the PDF model it asked for.
				if !errors.Is(err, gateway.ErrModelNotFound) || !strings.Contains(err.Error(), "tenant PDF model") {
					t.Errorf("missing explicit model must return a PDF model lookup error, got %v", err)
				}
				if len(requests) != 0 {
					t.Error("missing explicit model sent a parser request")
				}
				after, err := json.Marshal(setup)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, after) {
					t.Error("failed lookup mutated the saved setup")
				}
			})
		}
	}
}

// TestTenantPDFParserMissingModelIDInvokeDoesNotFallback exercises the real
// component with reloaded canvas params. Missing selections must neither reach
// another parser nor rewrite the persisted or in-memory setup.
func TestTenantPDFParserMissingModelIDInvokeDoesNotFallback(t *testing.T) {
	const missingModelID = "7f4e7a5ce0fa4abda74cd99b6a2f89c1"
	for _, tc := range []struct {
		field  string
		method string
	}{
		{"parse_method", "deepdoc"},
		{"layout_recognizer", "deepdoc"},
		{"layout_recognizer", "somark"},
		{"layout_recognizer", "opendataloader"},
	} {
		t.Run(tc.field+"/"+tc.method, func(t *testing.T) {
			b, _, requests := tenantPDFParserFixture(t, "SoMark")
			var httpCalls, genericCalls atomic.Int64
			fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"code":1,"message":"unexpected parser fallback"}`))
			}))
			t.Cleanup(fallback.Close)
			t.Setenv(common.EnvSOMarkBaseUrl, fallback.URL+"/environment/somark")
			t.Setenv(common.EnvSOMarkAPIKey, "environment-key-must-not-be-used")
			t.Setenv(common.EnvOpenDataLoaderAPIServer, fallback.URL+"/environment/opendataloader")
			t.Setenv(common.EnvOpenDataLoaderAPIKey, "environment-key-must-not-be-used")

			originalRenderer, originalPromptLoader := pdfVisionPageRenderer, pdfVisionPromptLoader
			originalAnalyzerFactory := doctype.NativeDocAnalyzerFactory
			t.Cleanup(func() {
				pdfVisionPageRenderer, pdfVisionPromptLoader = originalRenderer, originalPromptLoader
				doctype.SetNativeDocAnalyzerFactory(originalAnalyzerFactory)
			})
			var renderCalls, promptCalls, chatCalls int
			// Let an erroneous VLM detour reach chat without native rendering: the
			// team has a vision model, and the vendor counts what it is asked.
			pdfVisionPageRenderer = func([]byte, [][]int) ([]pdfVisionPage, error) {
				renderCalls++
				return []pdfVisionPage{{PageNumber: 1, WidthPts: 100, HeightPts: 200, ImageURL: "data:image/png;base64,fixture"}}, nil
			}
			pdfVisionPromptLoader = func(string) (string, error) {
				promptCalls++
				return "Transcribe page {{ page }}.", nil
			}
			b.visionThrough(func(context.Context, []modelModule.Message) (*modelModule.ChatResponse, error) {
				chatCalls++
				return nil, errors.New("unexpected generic VLM fallback")
			})
			doctype.SetNativeDocAnalyzerFactory(func() (doctype.DocAnalyzer, bool) {
				genericCalls.Add(1)
				return nil, false
			})
			asksBefore := len(b.asked())

			setup := map[string]any{
				"parse_method": tc.method, tc.field: missingModelID,
				"somark_base_url": fallback.URL + "/setup/somark", "somark_api_key": "setup-key-must-not-be-used",
				"opendataloader_apiserver": fallback.URL + "/setup/opendataloader",
				"opendataloader_api_key":   "setup-key-must-not-be-used",
			}
			if err := b.db.AutoMigrate(&entity.UserCanvas{}); err != nil {
				t.Fatal(err)
			}
			canvas := entity.UserCanvas{
				ID: "parser-canvas", UserID: benchUser, CanvasCategory: "dataflow_canvas",
				DSL: entity.JSONMap{"components": map[string]any{
					"Parser:fixture": map[string]any{"obj": map[string]any{
						"component_name": "Parser", "params": map[string]any{"pdf": setup},
					}},
				}},
			}
			if err := b.db.Create(&canvas).Error; err != nil {
				t.Fatal(err)
			}
			var reloaded entity.UserCanvas
			if err := b.db.Where("id = ?", canvas.ID).Take(&reloaded).Error; err != nil {
				t.Fatal(err)
			}
			saved, err := json.Marshal(reloaded.DSL)
			if err != nil {
				t.Fatal(err)
			}
			node := reloaded.DSL["components"].(map[string]any)["Parser:fixture"].(map[string]any)
			params := node["obj"].(map[string]any)["params"].(map[string]any)
			component, err := NewParserComponent(params)
			if err != nil {
				t.Fatal(err)
			}
			parserComponent := component.(*ParserComponent)
			runtimeSetup, err := json.Marshal(parserComponent.setups)
			if err != nil {
				t.Fatal(err)
			}
			out, err := component.Invoke(t.Context(), b.db, b.inputs(map[string]any{
				"binary": []byte("%PDF synthetic fixture"), "file_type": "pdf",
				"name": "sample.pdf",
			}))
			if !errors.Is(err, gateway.ErrModelNotFound) || !strings.Contains(err.Error(), "tenant PDF model") {
				t.Errorf("Invoke must report the missing PDF model, got %v", err)
			}
			if out != nil {
				t.Error("missing explicit model produced parser output")
			}
			if renderCalls != 0 || promptCalls != 0 || chatCalls != 0 || genericCalls.Load() != 0 {
				t.Errorf("missing explicit model entered fallback: render=%d prompt=%d chat=%d generic=%d",
					renderCalls, promptCalls, chatCalls, genericCalls.Load())
			}
			// The gateway was asked for the PDF model alone, and for no vision model.
			for _, ask := range b.asked()[asksBefore:] {
				if ask.Named && ask.Ref != missingModelID {
					t.Errorf("the gateway was asked for %+v, want the missing PDF model %s alone", ask, missingModelID)
				}
			}
			if httpCalls.Load() != 0 || len(requests) != 0 {
				t.Errorf("missing explicit model sent HTTP requests: fallback=%d tenant=%d", httpCalls.Load(), len(requests))
			}
			after, err := json.Marshal(reloaded.DSL)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved, after) {
				t.Error("failed invocation mutated reloaded canvas params")
			}
			after, err = json.Marshal(parserComponent.setups)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(runtimeSetup, after) {
				t.Error("failed invocation mutated the component setup")
			}
			var stored entity.UserCanvas
			if err := b.db.Where("id = ?", canvas.ID).Take(&stored).Error; err != nil {
				t.Fatal(err)
			}
			after, err = json.Marshal(stored.DSL)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved, after) {
				t.Error("failed invocation changed the persisted canvas")
			}
		})
	}
}

// TestTenantPDFParserEnvironmentIsolation protects optional anonymous keys and
// explicit false model options from unrelated global environment configuration.
func TestTenantPDFParserEnvironmentIsolation(t *testing.T) {
	t.Setenv(common.EnvSOMarkAPIKey, "global-secret-must-not-be-used")
	t.Setenv(common.EnvSOMarkEnableInlineImage, "true")
	t.Setenv(common.EnvOpenDataLoaderAPIKey, "global-secret-must-not-be-used")
	for _, provider := range []string{"SoMark", "OpenDataLoader"} {
		t.Run(provider, func(t *testing.T) {
			b, ref, requests := tenantPDFParserFixture(t, provider)
			// The selected instance is saved with no credential at all. For
			// OpenDataLoader, the address of its service moves to the instance's
			// own address on the way.
			updates := map[string]any{"api_key": ""}
			if provider == "OpenDataLoader" {
				instance, err := instanceNamed(b, "b")
				if err != nil {
					t.Fatal(err)
				}
				endpoint, err := openDataLoaderEndpoint(instance.APIKey)
				if err != nil {
					t.Fatal(err)
				}
				updates["extra"] = fmt.Sprintf(`{"base_url":%q}`, endpoint)
			}
			if err := selectedInstance(b).Updates(updates).Error; err != nil {
				t.Fatal(err)
			}
			res, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("pdf"),
				benchTenant, schema.ParserSetup{"parse_method": ref})
			if !handled || err != nil || res.Err != nil {
				t.Fatalf("anonymous selected instance: %v", err)
			}
			for len(requests) > 0 {
				request := <-requests
				if request.Key != "" || request.Authorization != "" {
					t.Fatal("selected anonymous instance borrowed global credentials")
				}
				if request.Path == "/parse/async" && !strings.Contains(request.Features, `"enable_inline_image":false`) {
					t.Fatalf("environment overrode explicit false: %s", request.Features)
				}
			}
		})
	}
}

// TestTenantPDFParserKeepsSSRFGuard proves explicit instance selection does not
// bypass the repository's production transport policy.
func TestTenantPDFParserKeepsSSRFGuard(t *testing.T) {
	b, ref, requests := tenantPDFParserFixture(t, "SoMark")
	t.Setenv(common.EnvAllowAnyHost, "")
	_, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("pdf"),
		benchTenant, schema.ParserSetup{"parse_method": ref})
	if !handled || err == nil || !strings.Contains(err.Error(), "non-public address") || len(requests) != 0 {
		t.Fatalf("SSRF policy not preserved: handled=%v err=%v", handled, err)
	}
}

// TestTenantPDFParserResultReadsArePolls: SoMark answers a document later. The
// request that gives it the document is the call, and each request that asks
// for the result is a poll of it, which the gateway counts as no call. A parser
// that answers as it is asked, as OpenDataLoader, makes no poll.
func TestTenantPDFParserResultReadsArePolls(t *testing.T) {
	for _, tc := range []struct {
		provider string
		want     []string
	}{
		{"SoMark", []string{"call POST /parse/async", "poll POST /parse/async_check"}},
		{"OpenDataLoader", []string{"call POST /file_parse"}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			b, ref, _ := tenantPDFParserFixture(t, tc.provider)
			res, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("pdf"),
				benchTenant, schema.ParserSetup{"parse_method": ref})
			if !handled || err != nil || res.Err != nil {
				t.Fatalf("handled=%v err=%v result error=%v", handled, err, res.Err)
			}
			wantRelays(t, b, tc.want...)
		})
	}
}

// TestTenantPDFParserConfigRoundTripAndRotation exercises normal component
// construction and output after a persisted reference is reloaded. Credentials
// are looked up again on each invocation, not cached or written into params.
func TestTenantPDFParserConfigRoundTripAndRotation(t *testing.T) {
	for _, provider := range []string{"SoMark", "OpenDataLoader"} {
		t.Run(provider, func(t *testing.T) {
			b, ref, requests := tenantPDFParserFixture(t, provider)
			params := map[string]any{"pdf": map[string]any{"parse_method": ref}}
			saved, _ := json.Marshal(params)
			var reloaded map[string]any
			if err := json.Unmarshal(saved, &reloaded); err != nil {
				t.Fatal(err)
			}
			component, err := NewParserComponent(reloaded)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"fixture-key-b", "rotated-fixture-key"} {
				if key == "rotated-fixture-key" {
					if err := rotateParserInstanceKey(b, provider, key); err != nil {
						t.Fatal(err)
					}
				}
				out, err := component.Invoke(t.Context(), b.db, b.inputs(map[string]any{
					"binary": []byte("%PDF local fixture"), "file_type": "pdf",
					"name": "sample.pdf",
				}))
				if err != nil {
					t.Fatal(err)
				}
				body, _ := json.Marshal(out)
				if !strings.Contains(string(body), "Selected instance B.") || strings.Contains(string(body), key) {
					t.Fatalf("component output missing text or exposing credentials: %s", body)
				}
				if len(requests) == 0 {
					t.Fatal("missing runtime parser request")
				}
				for len(requests) > 0 {
					request := <-requests
					if provider == "SoMark" && request.Key != key ||
						provider == "OpenDataLoader" && request.Authorization != "Bearer "+key {
						t.Fatal("runtime used stale or wrong credentials")
					}
				}
			}
			after, _ := json.Marshal(reloaded)
			if !reflect.DeepEqual(saved, after) {
				t.Fatal("component mutated persisted configuration")
			}
		})
	}
}

// rotateParserInstanceKey changes the credential of the fixture's selected
// instance to key, as an owner rotating a key does, and nothing else of what it
// saved.
func rotateParserInstanceKey(b *bench, provider, key string) error {
	if provider != "OpenDataLoader" {
		return selectedInstance(b).Update("api_key", key).Error
	}
	instance, err := instanceNamed(b, "b")
	if err != nil {
		return err
	}
	endpoint, err := openDataLoaderEndpoint(instance.APIKey)
	if err != nil {
		return err
	}
	return selectedInstance(b).Update("api_key", openDataLoaderCard(endpoint, key)).Error
}

// TestTenantPDFParserBareEnginesAndOtherModels leaves existing named engines
// and other providers to their current dispatch paths.
func TestTenantPDFParserBareEnginesAndOtherModels(t *testing.T) {
	for _, selector := range []string{"", "somark", "OpenDataLoader", "deepdoc", "plain_text", "vision@b@OpenAI"} {
		_, handled, err := maybeDispatchTenantPDFParser(t.Context(), nil, "sample.pdf", []byte("pdf"),
			benchTenant, schema.ParserSetup{"parse_method": selector})
		if handled || err != nil {
			t.Fatalf("unrelated/bare selector %q intercepted: %v", selector, err)
		}
	}
	for _, selector := range []string{"SoMark-model@b@SoMark", "OpenDataLoader-model@b@OpenDataLoader", "@b@SoMark"} {
		_, handled, err := maybeDispatchTenantPDFParser(t.Context(), nil, "sample.pdf", []byte("pdf"),
			benchTenant, schema.ParserSetup{"parse_method": selector})
		if !handled || err == nil {
			t.Fatalf("explicit selection %q fell back without database: %v", selector, err)
		}
	}
}

// TestTenantPDFParserSelectorPrecedence shares the existing model-selector rule:
// a model in parse_method wins, otherwise layout_recognizer supplies the model.
func TestTenantPDFParserSelectorPrecedence(t *testing.T) {
	b, ref, requests := tenantPDFParserFixture(t, "SoMark")
	_, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("pdf"),
		benchTenant, schema.ParserSetup{"parse_method": ref, "layout_recognizer": "model-a"})
	if !handled || err != nil || len(requests) != 2 {
		t.Fatalf("parse_method model did not take precedence: handled=%v err=%v", handled, err)
	}
}

// TestTenantPDFParserExplicitOptions keeps non-secret overrides while ignoring
// pipeline endpoint/key values in favor of the explicitly selected instance.
func TestTenantPDFParserExplicitOptions(t *testing.T) {
	b, ref, requests := tenantPDFParserFixture(t, "SoMark")
	setup := schema.ParserSetup{
		"parse_method": ref, "somark_image_format": "none", "somark_enable_inline_image": true,
		"somark_base_url": "https://not-the-selected-instance.invalid", "somark_api_key": "not-the-selected-key",
	}
	_, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("pdf"), benchTenant, setup)
	if !handled || err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if request.Key != "fixture-key-b" || !strings.Contains(request.Formats, `"image":"none"`) ||
		!strings.Contains(request.Features, `"enable_inline_image":true`) {
		t.Fatalf("instance credentials / pipeline option precedence mismatch: %#v", request)
	}
}

// TestTenantPDFParserFailureDoesNotFallback returns the selected backend's
// failure rather than silently trying another instance or a VLM.
func TestTenantPDFParserFailureDoesNotFallback(t *testing.T) {
	for _, provider := range []string{"SoMark", "OpenDataLoader"} {
		t.Run(provider, func(t *testing.T) {
			b, ref, otherRequests := tenantPDFParserFixture(t, provider)
			calls := make(chan struct{}, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls <- struct{}{}
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"code":1,"message":"fixture backend unavailable"}`))
			}))
			defer server.Close()
			if err := selectedInstance(b).Updates(map[string]any{
				"extra": fmt.Sprintf(`{"base_url":%q}`, server.URL), "api_key": "fixture-key-b",
			}).Error; err != nil {
				t.Fatal(err)
			}
			_, handled, err := maybeDispatchTenantPDFParser(t.Context(), b.db, "sample.pdf", []byte("pdf"), benchTenant,
				schema.ParserSetup{"parse_method": ref})
			if !handled || err == nil || len(calls) != 1 || len(otherRequests) != 0 {
				t.Fatalf("selected backend failure fell back: handled=%v err=%v", handled, err)
			}
		})
	}
}
