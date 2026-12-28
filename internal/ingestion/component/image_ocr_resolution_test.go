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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/parser/parser"
	"hanhai-mingwei/internal/permission"
)

// setImageOCRCloudDefault points the catalog's default address of PaddleOCR at
// baseURL, and restores the shared catalog before the test ends. Callers must
// not run in parallel because the catalog is process-wide.
func setImageOCRCloudDefault(t *testing.T, baseURL string) {
	t.Helper()
	provider := dao.GetModelProviderManager().FindProvider("PaddleOCR")
	if provider == nil || provider.URL == nil {
		t.Fatal("PaddleOCR catalog URL missing")
	}
	previous, existed := provider.URL["default"]
	provider.URL["default"] = baseURL
	t.Cleanup(func() {
		if existed {
			provider.URL["default"] = previous
		} else {
			delete(provider.URL, "default")
		}
	})
}

// TestImageOCRSelectedModelIsHadFromTheGatewayOnce checks that cloud and local
// image OCR look no model up themselves: the gateway is asked to resolve the
// selected model once, and to make the one OCR call.
func TestImageOCRSelectedModelIsHadFromTheGatewayOnce(t *testing.T) {
	for _, provider := range []string{"PaddleOCR.local", "PaddleOCR"} {
		t.Run(provider, func(t *testing.T) {
			b, _ := imageOCRFixture(t, provider, false)
			asksBefore := len(b.asked())
			text, err := extractSelectedImageOCR(t.Context(), b.db, benchTenant, "model-b", picturePNG(t))
			if err != nil || text != "Selected instance B." {
				t.Fatalf("selected OCR failed: text=%q err=%v", text, err)
			}
			var resolved, called int
			asks := b.asked()[asksBefore:]
			for _, ask := range asks {
				switch {
				case ask.Path == "/v1/resolve":
					resolved++
				case strings.HasPrefix(ask.Path, "/v1/call/"):
					called++
				}
			}
			if resolved != 1 || called != 1 {
				t.Fatalf("the gateway was asked to resolve the model %d time(s) and to call it %d time(s), want once each: %+v",
					resolved, called, asks)
			}
		})
	}
}

// TestImageOCRInaccessibleSelectionProgressDoesNotRevealModelState compares
// actual Parser progress warnings for a selection whose records belong to
// another team, in each state they can be in. That state must not alter the
// message or reveal the owner, and no OCR request may be sent; rejection must
// still preserve the image attachment.
func TestImageOCRInaccessibleSelectionProgressDoesNotRevealModelState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*bench) error
	}{
		{name: "active foreign model"},
		{name: "disabled foreign model", mutate: func(b *bench) error {
			return b.db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("status", "inactive").Error
		}},
		{name: "wrong foreign model type", mutate: func(b *bench) error {
			return b.db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("model_type", int(entity.ModelTypeChat)).Error
		}},
		{name: "missing foreign instance", mutate: func(b *bench) error {
			return b.db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("instance_id", "missing-instance").Error
		}},
		{name: "disabled foreign instance", mutate: func(b *bench) error {
			return selectedInstance(b).Update("status", "inactive").Error
		}},
		{name: "mismatched foreign instance provider", mutate: func(b *bench) error {
			return selectedInstance(b).Update("provider_id", "other-provider").Error
		}},
		{name: "missing foreign provider", mutate: func(b *bench) error {
			return b.db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("provider_id", "missing-provider").Error
		}},
		{name: "unknown foreign driver", mutate: func(b *bench) error {
			return b.db.Model(&entity.TenantModelProvider{}).Where("provider_name = ?", "PaddleOCR.local").Update("provider_name", "missing-driver").Error
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, requests := imageOCRFixture(t, "PaddleOCR.local", false)
			// The reader's document belongs to a team of its own, which the
			// selection's records are not.
			joined := entity.TenantMembershipStatusJoined
			b.create(&entity.UserTenant{
				ID: "ut-reader", UserID: "user-reader", TenantID: "tenant-2", Role: string(permission.RoleOwner), Status: &joined,
			})
			data := picturePNG(t)
			warningFor := func(ref string) string {
				t.Helper()
				component, err := NewParserComponent(map[string]any{
					"image": map[string]any{"ocr_enabled": true, "ocr_model_id": ref},
				})
				if err != nil {
					t.Fatal(err)
				}
				var warnings []string
				ctx := runtime.WithProgressMessageCallback(t.Context(), func(_ string, message string) {
					if strings.HasPrefix(message, "WARNING: image OCR unavailable:") {
						warnings = append(warnings, message)
					}
				})
				out, err := component.Invoke(ctx, b.db, map[string]any{
					"name": "invoice.png", "binary": data, "tenant_id": "tenant-2",
				})
				if err != nil {
					t.Fatal(err)
				}
				item := out["json"].([]parser.DocItem)[0].ToMap()
				if item["text"] != "" || item["image"] == "" || item["image"] == nil {
					t.Fatalf("rejection lost the image or substituted OCR text: %+v", item)
				}
				if len(warnings) != 1 {
					t.Fatalf("expected one actual Parser warning, got %q", warnings)
				}
				return warnings[0]
			}
			// What the progress says while the records are sound is what it must
			// say of them in every other state, and of a model that is not there.
			want := warningFor("model-b")
			if tc.mutate != nil {
				if err := tc.mutate(b); err != nil {
					t.Fatal(err)
				}
			}
			got := warningFor("model-b")
			if got != want || warningFor("missing-model") != want || !strings.Contains(strings.ToLower(got), "not found") {
				t.Errorf("the state of a model of another team shows in the progress: got %q, want %q", got, want)
			}
			if strings.Contains(got, benchTenant) || strings.Contains(got, "model-b") {
				t.Errorf("the owner or the record shows in the progress: %q", got)
			}
			if len(requests.list()) != 0 {
				t.Fatalf("inaccessible selection sent an OCR request: %v", requests.list())
			}
		})
	}
}

// TestImageOCRSelectedInstanceAddressWinsOverTheCatalogs checks, for both
// drivers, that the selected instance is asked where its own address says: the
// one it saved, or the one its credential card names where it saved none. The
// catalog's default address for the provider is not used in their place.
func TestImageOCRSelectedInstanceAddressWinsOverTheCatalogs(t *testing.T) {
	for _, provider := range []string{"PaddleOCR.local", "PaddleOCR"} {
		for _, source := range []string{"extra", "api_key_json", "extra_over_api_key_json"} {
			t.Run(provider+"/"+source, func(t *testing.T) {
				b, requests := imageOCRFixture(t, provider, false)
				instance, err := instanceNamed(b, "b")
				if err != nil {
					t.Fatal(err)
				}
				var extra struct {
					BaseURL string `json:"base_url"`
				}
				if err := json.Unmarshal([]byte(instance.Extra), &extra); err != nil || extra.BaseURL == "" {
					t.Fatalf("the fixture's instance saved no address: %v", err)
				}
				fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					t.Error("the catalog's default address was used in place of the instance's own")
					http.Error(w, "unexpected catalog fallback", http.StatusBadRequest)
				}))
				t.Cleanup(fallback.Close)
				setImageOCRCloudDefault(t, fallback.URL)
				cardFor := func(address string) string {
					return fmt.Sprintf(`{"api_key":{"PADDLEOCR_BASE_URL":%q,"PADDLEOCR_ACCESS_TOKEN":"fixture-key-b"}}`, address)
				}
				switch source {
				case "api_key_json":
					if err := selectedInstance(b).Updates(map[string]any{"api_key": cardFor(extra.BaseURL), "extra": "{}"}).Error; err != nil {
						t.Fatal(err)
					}
				case "extra_over_api_key_json":
					if err := selectedInstance(b).Update("api_key", cardFor(fallback.URL)).Error; err != nil {
						t.Fatal(err)
					}
				}
				text, err := extractSelectedImageOCR(t.Context(), b.db, benchTenant, "model-b", picturePNG(t))
				if err != nil || text != "Selected instance B." {
					t.Fatalf("the instance's own address failed: text=%q err=%v", text, err)
				}
				got := requests.list()
				if len(got) == 0 || got[0].auth != "Bearer fixture-key-b" {
					t.Fatalf("the selected instance's address or key was not used: %v", got)
				}
			})
		}
	}
}

// TestImageOCRInstanceWithoutAnAddressIsServedByTheDeployments pins the
// provider driver's rule for an instance that saved no address, which is the
// rule for every caller of it through the gateway: the request goes to the
// deployment's own address for the provider, proved with the instance's key.
func TestImageOCRInstanceWithoutAnAddressIsServedByTheDeployments(t *testing.T) {
	for _, provider := range []string{"PaddleOCR.local", "PaddleOCR"} {
		t.Run(provider, func(t *testing.T) {
			b, requests := imageOCRFixture(t, provider, false)
			setImageOCRCloudDefault(t, "")
			if err := selectedInstance(b).Update("extra", "{}").Error; err != nil {
				t.Fatal(err)
			}
			deployments := &imageOCRRequests{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				deployments.append(imageOCRRequest{path: r.URL.Path, auth: r.Header.Get("Authorization")})
				http.Error(w, "deployment OCR unavailable", http.StatusServiceUnavailable)
			}))
			t.Cleanup(server.Close)
			t.Setenv(common.EnvPaddleOCRBaseUrl, server.URL)
			t.Setenv(common.EnvPaddleOCRAPIURL, server.URL)
			_, err := extractSelectedImageOCR(t.Context(), b.db, benchTenant, "model-b", picturePNG(t))
			if err == nil || !strings.Contains(err.Error(), "deployment OCR unavailable") {
				t.Fatalf("the deployment's address was not the one asked: err=%v", err)
			}
			if got := deployments.list(); len(got) != 1 || got[0].auth != "Bearer fixture-key-b" {
				t.Fatalf("the deployment's address was asked %+v, want once and proved with the instance's key", got)
			}
			if len(requests.list()) != 0 {
				t.Fatalf("an instance with no address of its own was asked somewhere: %v", requests.list())
			}
		})
	}
}
