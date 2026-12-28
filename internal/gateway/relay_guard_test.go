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
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/permission"
)

// What stands between a relayed request and what it must not do: reach an
// address the main service would not have, hand the instance's credential on in
// a provider's answer, or call a model that nothing can speak to.

// scoringKey is the credential of the instance of a scoring provider that has
// no driver. It opens nothing.
const scoringKey = "scoring-not-a-key-that-opens-anything"

// usageWhenRecorded is the usage of a relay whose answer the caller has read
// whole. The gateway writes the record as the exchange ends, on its own clock,
// so it is waited for rather than assumed.
func (b *relayBench) usageWhenRecorded(t *testing.T) []entity.ModelUsage {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows := b.usageRows(t)
		if len(rows) > 0 || time.Now().After(deadline) {
			return rows
		}
		time.Sleep(time.Millisecond)
	}
}

// A relay to a provider on the internet is held to the public-address rule:
// SoMark's, and one to a provider the catalog has no driver for. An address on
// this machine is refused before the provider is asked anything, unless the
// deployment allows any host.
func TestRelayKeepsThePublicAddressRule(t *testing.T) {
	for name, ref := range map[string]string{
		"SoMark":                    "model-somark",
		"a provider with no driver": "model-opendataloader",
	} {
		t.Run(name, func(t *testing.T) {
			b := newRelayBench(t)
			t.Setenv(common.EnvAllowAnyHost, "")
			_, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget(ref, "ocr"), http.MethodPost, "/file_parse", nil, document)
			if !refusedWith(t, err, protocol.CodeProviderError) || !strings.Contains(err.Error(), "non-public address") {
				t.Fatalf("the relay to an address on this machine = %v, want the public-address rule to refuse it", err)
			}
			if asked := b.instance.asked(); len(asked) != 0 {
				t.Fatalf("the provider was asked %+v, want nothing", asked)
			}
		})
	}
}

// The local-inference providers are asked where their owner runs them, on
// their own network: an address on this machine is where they usually are.
func TestRelayReachesALocalInferenceProviderWhereItRuns(t *testing.T) {
	b := newRelayBench(t)
	t.Setenv(common.EnvAllowAnyHost, "")
	t.Setenv(common.EnvMonkeyOCRv2ServerURL, b.address)
	for _, ref := range []string{"model-unlimited", "model-mineru", "model-monkeyocrv2"} {
		status, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget(ref, "ocr"), http.MethodPost, "/file_parse", nil, document)
		if err != nil || status != http.StatusOK {
			t.Errorf("the relay to %s = (%d, %v), want the provider's 200", ref, status, err)
		}
	}
}

// A provider that fails a request may say in its answer the credential that
// proved it. The answer reaches the caller with its status and what it said of
// the failure, and without the credential: out of the fields a credential is
// carried in, and out of the text wherever the answer has it. What the record
// of the call keeps says the status alone.
func TestRelayTakesTheCredentialOutOfAFailingAnswer(t *testing.T) {
	b := newRelayBench(t)
	events := captureEvents(t)
	for name, tc := range map[string]struct {
		ref    string
		answer string
	}{
		"fields of a JSON answer": {"model-somark", `{"error":{"message":"the key ` + somarkKey + " is not allowed for this route\",\"type\":\"authorization_error\",\"api_key\":\"" + somarkKey + `","token":"` + somarkKey + `"},"request_id":"req-7"}`},
		"the text of an answer":   {"model-opendataloader", "Unauthorized: the token " + opendataloaderKey + " was revoked\n"},
		"a token of a card":       {"model-mineru", `{"detail":"invalid token ` + minerUToken + `","access_token":"` + minerUToken + `","nested":{"refresh_token":"` + minerUToken + `","code":401}}`},
	} {
		t.Run(name, func(t *testing.T) {
			b.instance.Answer(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, tc.answer)
			})
			status, _, answered, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget(tc.ref, "ocr"), http.MethodPost, "/file_parse", nil, document)
			if err != nil || status != http.StatusUnauthorized {
				t.Fatalf("the relay = (%d, %v), want the provider's 401 and its answer", status, err)
			}
			for _, secret := range []string{somarkKey, minerUToken, unlimitedToken, opendataloaderKey, scoringKey} {
				if bytes.Contains(answered, []byte(secret)) {
					t.Errorf("the answer carries the credential of an instance: %s", answered)
				}
				for _, event := range *events {
					if strings.Contains(event.Error, secret) || strings.Contains(string(event.Detail), secret) {
						t.Errorf("the record of %s keeps the credential: error %q, detail %s", event.Operation, event.Error, event.Detail)
					}
				}
			}
			// What the provider said of the failure is the caller's.
			switch tc.ref {
			case "model-somark":
				var answer struct {
					Error struct {
						Message string `json:"message"`
						Type    string `json:"type"`
						APIKey  string `json:"api_key"`
						Token   any    `json:"token"`
					} `json:"error"`
					RequestID string `json:"request_id"`
				}
				if err := json.Unmarshal(answered, &answer); err != nil {
					t.Fatalf("the answer no longer reads as JSON: %v", err)
				}
				if answer.Error.Type != "authorization_error" || answer.RequestID != "req-7" ||
					answer.Error.APIKey != "[redacted]" || answer.Error.Token != "[redacted]" ||
					answer.Error.Message != "the key [redacted] is not allowed for this route" {
					t.Errorf("the answer = %s, want the failure kept and the credential taken out", answered)
				}
			case "model-opendataloader":
				if string(answered) != "Unauthorized: the token [redacted] was revoked\n" {
					t.Errorf("the answer = %q, want the failure kept and the token taken out", answered)
				}
			case "model-mineru":
				if !strings.Contains(string(answered), `"detail":"invalid token [redacted]"`) ||
					!strings.Contains(string(answered), `"access_token":"[redacted]"`) ||
					!strings.Contains(string(answered), `"refresh_token":"[redacted]"`) ||
					!strings.Contains(string(answered), `"code":401`) {
					t.Errorf("the answer = %s, want the failure kept and the tokens taken out", answered)
				}
			}
		})
	}
	// The records say what status the provider answered with, and no more.
	for _, event := range *events {
		if event.Operation == "model.relay" && (event.StatusCode != http.StatusUnauthorized || !strings.Contains(event.Error, "HTTP 401")) {
			t.Errorf("the record = status %d, error %q, want the provider's 401", event.StatusCode, event.Error)
		}
	}
}

// What a provider says of a failure that names no credential is the caller's as
// it was, byte for byte.
func TestRelayPassesAFailingAnswerThroughAsItWas(t *testing.T) {
	b := newRelayBench(t)
	events := captureEvents(t)
	answer := `{"code":400,"message":"the form has no file in it","usage":{"prompt_tokens":12,"completion_tokens":0,"total_tokens":12}}`
	b.instance.Answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, answer)
	})
	status, contentType, answered, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-relay", ""), http.MethodPost, "/file_parse", nil, document)
	if err != nil || status != http.StatusBadRequest || contentType != "application/json" || string(answered) != answer {
		t.Fatalf("the relay = (%d, %q, %q, %v), want the provider's 400 and its answer as it was", status, contentType, answered, err)
	}
	if rows := b.usageRows(t); len(rows) != 1 || rows[0].Succeeded || rows[0].Calls != 1 {
		t.Fatalf("the usage rows = %+v, want one failed relay", rows)
	}
	// The record says the status the provider answered with, and not a word of
	// what it said.
	for _, event := range *events {
		if event.Operation == "model.relay" && (event.StatusCode != http.StatusBadRequest || event.Error != "the provider answered HTTP 400") {
			t.Errorf("the record = status %d, error %q, want the provider's 400 and nothing of its answer", event.StatusCode, event.Error)
		}
		if strings.Contains(string(event.Detail), "the form has no file") {
			t.Errorf("the record of %s keeps the provider's answer: %s", event.Operation, event.Detail)
		}
	}
}

// A model of a provider the catalog has no driver for is had through the
// factory's driver all the same, for the relayed requests alone that reach it.
// Nothing is built to speak to it; what the caller may read of it says where on
// the address of its instance a request lands; and the relay is held to
// everything a call is: the allow list, the quotas and the record.
func TestFactoryDriverRelaysToAScoringModelOfAProviderWithoutADriver(t *testing.T) {
	b := newRelayBench(t)
	rows := []any{
		&entity.TenantModelProvider{ID: "provider-scoring-service", UserID: wireOwner, TenantID: wireTeam, ProviderName: "ScoringService"},
		&entity.TenantModelInstance{ID: "instance-scoring-service", ProviderID: "provider-scoring-service", InstanceName: "default",
			APIKey: scoringKey, Status: "active", Extra: `{"base_url":"` + b.address + `/score/api"}`},
		&entity.TenantModel{ID: "model-scoring-service", ProviderID: "provider-scoring-service", InstanceID: "instance-scoring-service",
			ModelName: "vendor-scoring", ModelType: int(entity.ModelTypeScoring), Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := b.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	ctx := permission.WithIdentity(t.Context(), wireUser, wireTeam)
	// The factory reaches the gateway through the process's client.
	client.Configure(b.server.URL, wireToken)
	t.Cleanup(client.Reset)
	driver, err := client.NewFactory().Driver(ctx, entity.ModelTypeScoring, "model-scoring-service")
	if err != nil {
		t.Fatalf("the driver of a scoring model whose provider has no driver: %v", err)
	}
	if resolved := driver.Resolution(); resolved == nil || resolved.Info == nil || resolved.Info.Name != "vendor-scoring" || resolved.DriverName != "" {
		t.Fatalf("the model was resolved to %+v, want the saved scoring model with no driver", resolved)
	}
	if path := driver.Resolution().Options["base_path"]; path != "/score/api" {
		t.Errorf("base_path = %q, want the path of the address its instance saved", path)
	}

	status, _, answered, err := driver.Relay(ctx, http.MethodPost, "decide", http.Header{"Content-Type": {"application/json"}}, []byte(`{"query":"which"}`))
	if err != nil {
		t.Fatalf("the relay through the driver: %v", err)
	}
	// The exchange ends once the answer has been read whole, and the gateway
	// counts the call as it ends.
	raw, readErr := io.ReadAll(answered)
	_ = answered.Close()
	if readErr != nil || status != http.StatusOK {
		t.Fatalf("the answer = (%d, %q, %v), want 200 read whole", status, raw, readErr)
	}
	asked := b.instance.asked()
	if len(asked) != 1 || asked[0].Target != "/score/api/decide" || asked[0].Header.Get("Authorization") != "Bearer "+scoringKey {
		t.Fatalf("the provider was asked %+v, want one POST /score/api/decide as the instance's key", asked)
	}
	usage := b.usageWhenRecorded(t)
	if len(usage) != 1 || usage[0].ModelID != "model-scoring-service" || !usage[0].Succeeded || usage[0].UserID != wireUser {
		t.Fatalf("the usage rows = %+v, want the relay counted for the caller under the model", usage)
	}

	// Nothing speaks to the provider for a typed call: a model of a provider
	// with no driver is reached by relayed requests alone.
	driverless, err := client.NewFactory().Driver(ctx, entity.ModelTypeOCR, "model-opendataloader")
	if err != nil {
		t.Fatalf("the driver of a model whose provider has no driver: %v", err)
	}
	if _, err := driverless.OCRFile(ctx, nil, document, nil, nil, nil, nil); !refusedWith(t, err, protocol.CodeBadRequest) || !strings.Contains(err.Error(), "no driver") {
		t.Fatalf("a typed call to a model with no driver = %v, want bad_request saying it has no driver", err)
	}

	// The model is for the users on its list, and the list names nobody of this
	// team but its owner.
	if err := b.db.Create(&entity.ModelAllowedUser{ID: "allow-scoring-service", ModelID: "model-scoring-service", UserID: wireOwner}).Error; err != nil {
		t.Fatalf("seed the allow list: %v", err)
	}
	if _, _, _, err := driver.Relay(ctx, http.MethodPost, "decide", nil, nil); !errors.Is(err, gateway.ErrModelNotAllowed) || len(b.instance.asked()) != 1 {
		t.Fatalf("a user off the allow list relayed = %v, want gateway.ErrModelNotAllowed and no request", err)
	}

	// A quota on the owner is applied to a relay as to any call.
	if err := b.db.Create(&entity.ModelAllowedUser{ID: "allow-scoring-user", ModelID: "model-scoring-service", UserID: wireUser}).Error; err != nil {
		t.Fatalf("seed the allow list: %v", err)
	}
	if err := b.db.Create(&entity.ModelQuota{ID: "quota-scoring-service", TenantID: wireTeam, UserID: wireUser, ModelID: "model-scoring-service",
		Period: entity.QuotaPeriodDay, MaxCalls: 1}).Error; err != nil {
		t.Fatalf("seed the quota: %v", err)
	}
	if _, _, _, err := driver.Relay(ctx, http.MethodPost, "decide", nil, nil); !errors.Is(err, gateway.ErrQuotaExceeded) || len(b.instance.asked()) != 1 {
		t.Fatalf("a relay over the quota = %v, want gateway.ErrQuotaExceeded and no request", err)
	}
}

// The address MonkeyOCR is relayed to is the one its credential card names
// first, then the instance's own, and the deployment's own for it is the last
// resort.
func TestRelayAsksMonkeyOCRWhereItsCardSays(t *testing.T) {
	b := newRelayBench(t)
	elsewhere := &instance{}
	served := httptest.NewServer(elsewhere)
	t.Cleanup(served.Close)
	rows := []any{
		&entity.TenantModelProvider{ID: "provider-monkeyocr", UserID: wireOwner, TenantID: wireTeam, ProviderName: "MonkeyOCR"},
		&entity.TenantModelInstance{ID: "instance-monkeyocr", ProviderID: "provider-monkeyocr", InstanceName: "default", Status: "active",
			APIKey: `{"monkeyocr_apiserver":"` + b.address + `"}`, Extra: `{"base_url":"` + served.URL + `"}`},
		&entity.TenantModel{ID: "model-monkeyocr", ProviderID: "provider-monkeyocr", InstanceID: "instance-monkeyocr",
			ModelName: "MonkeyOCR", ModelType: int(entity.ModelTypeOCR), Status: "active", Extra: "{}"},
	}
	for _, row := range rows {
		if err := b.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	target := protocol.RefTarget("model-monkeyocr", "ocr")
	// relay makes the request and checks that the address the card names was
	// asked wantHere times and the instance's own wantElsewhere times.
	relay := func(wantHere, wantElsewhere int) {
		t.Helper()
		status, _, _, err := b.relay(t, asRelayUser(wireUser), target, http.MethodPost, "file_parse", nil, document)
		if err != nil || status != http.StatusOK {
			t.Fatalf("the relay = (%d, %v), want the provider's 200", status, err)
		}
		if here, there := len(b.instance.asked()), len(elsewhere.asked()); here != wantHere || there != wantElsewhere {
			t.Fatalf("the address the card names was asked %d times and the instance's own %d, want %d and %d",
				here, there, wantHere, wantElsewhere)
		}
	}
	relay(1, 0)

	// With no address in the card, the instance's own is asked.
	if err := b.db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-monkeyocr").Update("api_key", "").Error; err != nil {
		t.Fatal(err)
	}
	relay(1, 1)

	// With neither, the deployment's own for it.
	t.Setenv(common.EnvMonkeyOCRAPIServer, b.address)
	if err := b.db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-monkeyocr").Update("extra", "{}").Error; err != nil {
		t.Fatal(err)
	}
	relay(2, 1)
}

// A caller that writes its form itself escapes the marker the way a form
// escapes braces. The gateway reads it there all the same, and puts the
// instance's key in its place, escaped as the field would have carried it.
func TestRelayPutsTheCredentialWhereAnEscapedMarkerStands(t *testing.T) {
	b := newRelayBench(t)
	body := []byte("api_key=" + url.QueryEscape(protocol.RelayCredential) + "&task=42")
	if !strings.Contains(string(body), "%7B%7B") {
		t.Fatalf("the marker is not escaped as a form escapes it: %s", body)
	}
	header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	if _, _, _, err := b.relay(t, asRelayUser(wireUser), protocol.RefTarget("model-somark", "ocr"), http.MethodPost, "/parse/async", header, body); err != nil {
		t.Fatalf("the relay: %v", err)
	}
	asked := b.instance.asked()
	if len(asked) != 1 {
		t.Fatalf("the provider was asked %+v, want one request", asked)
	}
	fields, err := url.ParseQuery(string(asked[0].Body))
	if err != nil {
		t.Fatalf("the form the provider was asked does not read: %v", err)
	}
	if fields.Get("api_key") != somarkKey || fields.Get("task") != "42" || strings.Contains(string(asked[0].Body), "model-gateway-credential") {
		t.Fatalf("the form the provider was asked = %s, want the instance's key where the marker stood", asked[0].Body)
	}
}
