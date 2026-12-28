//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package component

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
)

// ScoredSwitch reached its model itself once: it read where the instance
// served and its key, and posted the request. The model gateway carries the
// request now. These tests hold what did not change: the vendor is asked the
// same thing, at the endpoint the instance's address selects, with the body
// the node builds and the instance's own credential, and the node gets the
// vendor's answer back.

const (
	scoringModelID = "4123456789abcdef0123456789abcdef"
	// scoringProvider is the provider the scoring models of these tests are
	// saved under, and scoringName the model as the vendor knows it.
	scoringProvider = "OpenAI-API-Compatible"
	scoringName     = "vendor-scoring"
	// scoringQuery is the case the requests of these tests carry.
	scoringQuery = "Where does this case go?"
)

// scoringChoice is the choice question the node asks by default.
func scoringChoice() map[string]any {
	return map[string]any{
		"type": "choice", "instructions": "Which option best matches the case?",
		"criteria": map[string]any{"billing": "Payments", "technical": "Bugs"},
	}
}

// scoringVendor answers a scoring request the way the node reads its answers:
// a choice request with billing the winner, a fields request with a text for
// each field.
func scoringVendor(w http.ResponseWriter, _ *http.Request, body map[string]any) {
	if fields, ok := body["fields"].(map[string]any); ok {
		answers := map[string]any{}
		for name := range fields {
			answers[name] = map[string]any{"type": "text", "value": "INV-2291", "guess": "INV-2291", "confidence": 1, "p_null": 0}
		}
		writeScoringAnswer(w, answers)
		return
	}
	questions, _ := body["questions"].(map[string]any)
	route, _ := questions["route"].(map[string]any)
	criteria, _ := route["criteria"].(map[string]any)
	probabilities := map[string]any{}
	for label := range criteria {
		probabilities[label] = 0.1
	}
	probabilities["billing"] = 0.9
	writeScoringAnswer(w, map[string]any{
		"route": map[string]any{"type": "choice", "choice": "billing", "probabilities": probabilities, "confidence": 0.9},
	})
}

func writeScoringAnswer(w http.ResponseWriter, answers map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"model": scoringName, "answers": answers, "usage": map[string]any{"input_tokens": 41, "output_tokens": 3},
	})
}

// scoringOptions is the option list of these tests; savedOptions is how a
// canvas saves it.
func scoringOptions() []scoredOption {
	return []scoredOption{
		{ID: "opt-a", Label: "billing", Description: "Payments", To: []string{"node-a"}},
		{ID: "opt-b", Label: "technical", Description: "Bugs", To: []string{"node-b"}},
	}
}

func savedOptions() []any {
	return []any{
		map[string]any{"name": "billing", "uuid": "opt-a", "description": "Payments", "to": []any{"node-a"}},
		map[string]any{"name": "technical", "uuid": "opt-b", "description": "Bugs", "to": []any{"node-b"}},
	}
}

// scoredVendorRequest is one scoring request as it reached the vendor.
type scoredVendorRequest struct {
	gatewaytest.Request
	// optIn is the value of the specimen's image opt-in header, and "" when
	// the request did not carry it.
	optIn string
}

// scoringRequests lists the scoring requests that reached the vendor from the
// n-th on.
func (g *modelGateway) scoringRequests(n int) []scoredVendorRequest {
	headers := g.vendor.Headers()
	requests := g.vendor.RequestsSince(n)
	out := make([]scoredVendorRequest, 0, len(requests))
	for i, request := range requests {
		out = append(out, scoredVendorRequest{Request: request, optIn: headers[n+i].Get(imageOptInHeaderName)})
	}
	return out
}

// scoringNode is a ScoredSwitch node built from a canvas's parameters, and
// seedScoringModel saves the scoring model it is on, served by an instance
// whose address is the vendor's at path.
func scoringNode(t *testing.T, params map[string]any) *ScoredSwitchComponent {
	t.Helper()
	built, err := New(componentNameScoredSwitch, params)
	if err != nil {
		t.Fatal(err)
	}
	return built.(*ScoredSwitchComponent)
}

func (g *modelGateway) seedScoringModel(t *testing.T, path, extra string) {
	t.Helper()
	g.seedModel(t, seededModel{
		ID: scoringModelID, Provider: scoringProvider, ModelName: scoringName, ModelType: entity.ModelTypeScoring,
		BaseURL: g.vendor.URL() + path, Extra: extra,
	})
}

// sortedKeys lists a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func TestScoredSwitchSendsThroughTheGatewayWhatItSentItself(t *testing.T) {
	// instance is the path the model's instance is saved with, on the vendor's
	// address. wantBody holds what the body holds under keys, and check what
	// holds of the rest.
	type shape struct {
		name      string
		instance  string
		extra     string
		params    map[string]any
		inputs    map[string]any
		wantPath  string
		wantOptIn bool
		wantBody  map[string]any
		// wantKeys is every key the body holds, when more than the ones
		// compared of wantBody.
		wantKeys   []string
		wantChosen string
		check      func(t *testing.T, body map[string]any)
	}
	shapes := []shape{
		{
			name: "choice in content parts", instance: "/api/v1",
			params:   map[string]any{"llm_id": scoringModelID, "query": scoringQuery, "options": savedOptions()},
			wantPath: "/api/alpha/decisions", wantChosen: "billing",
			wantBody: map[string]any{"model": scoringName, "state": scoringQuery, "questions": map[string]any{"route": scoringChoice()}},
		},
		{
			name: "choice as assets by the request format", instance: "/api/v1",
			params:   map[string]any{"llm_id": scoringModelID, "query": scoringQuery, "request_format": "assets", "options": savedOptions()},
			wantPath: "/api/v1/systemone", wantChosen: "billing",
			wantBody: map[string]any{"model": scoringName, "state": scoringQuery, "questions": map[string]any{"route": scoringChoice()}},
		},
		{
			// The model's row says it reads images; a row that does not say
			// so is not sent any.
			name: "choice as assets on a systemone instance", instance: "/api/v1/systemone", extra: `{"supports_image":true}`,
			params:   map[string]any{"llm_id": scoringModelID, "query": scoringQuery, "options": savedOptions()},
			inputs:   map[string]any{"image": tinyPNG(t)},
			wantPath: "/api/v1/systemone", wantOptIn: true, wantChosen: "billing",
			wantKeys: []string{"assets", "model", "questions", "state"},
			wantBody: map[string]any{"model": scoringName, "questions": map[string]any{
				"route": map[string]any{"type": "choice", "instructions": "Which option best matches the case in `case`?", "criteria": scoringChoice()["criteria"]},
			}},
			check: func(t *testing.T, body map[string]any) {
				state, _ := body["state"].(map[string]any)
				images, _ := state["images"].([]any)
				assets, _ := body["assets"].(map[string]any)
				if state["case"] != scoringQuery || len(images) != 1 || len(assets) != 1 {
					t.Fatalf("state = %s, assets = %d", gatewaytest.Encoded(t, body["state"]), len(assets))
				}
				asset, _ := assets[images[0].(string)].(map[string]any)
				if asset["type"] != "image" || asset["format"] != "png" {
					t.Errorf("asset = %s", gatewaytest.Encoded(t, asset))
				}
			},
		},
		{
			name: "fields on an instance at the root", instance: "", extra: `{"supports_fields":true,"supports_field_text":true}`,
			params:   map[string]any{"llm_id": scoringModelID, "query": "Invoice INV-2291", "tasks": []any{map[string]any{"id": "invoice_number", "type": "text"}}},
			wantPath: "/",
			wantBody: map[string]any{
				"model": scoringName, "state": "Invoice INV-2291",
				"fields": map[string]any{"invoice_number": map[string]any{"type": "text"}},
			},
		},
	}
	for _, s := range shapes {
		t.Run(s.name, func(t *testing.T) {
			g := startModelGateway(t)
			g.seedScoringModel(t, s.instance, s.extra)
			g.vendor.Script(scoringVendor)
			out, err := scoringNode(t, s.params).Invoke(gatewayRun(), g.db, s.inputs)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			requests := g.scoringRequests(0)
			if len(requests) != 1 {
				var lines []string
				for _, request := range requests {
					lines = append(lines, request.Method+" "+request.Path)
				}
				t.Fatalf("the vendor got %d requests: %s", len(requests), strings.Join(lines, ", "))
			}
			got := requests[0]
			// A POST of JSON that takes JSON, proved with the instance's own
			// credential under the scheme the driver proves with.
			if got.Method != http.MethodPost || got.Path != s.wantPath || got.ContentType != "application/json" || got.Auth != "Bearer" {
				t.Errorf("the vendor was asked %s %s (%s, %s), want POST %s as JSON with the instance's credential",
					got.Method, got.Path, got.ContentType, got.Auth, s.wantPath)
			}
			// The request's own headers, and the transport's: nothing of the
			// gateway's, and nothing of the node's but the image opt-in.
			wantHeaders := []string{"accept", "accept-encoding", "authorization", "content-length", "content-type", "user-agent"}
			if s.wantOptIn {
				wantHeaders = append(wantHeaders, strings.ToLower(imageOptInHeaderName))
				slices.Sort(wantHeaders)
				if got.optIn != "true" {
					t.Errorf("image opt-in header = %q, want %q", got.optIn, "true")
				}
			}
			if !slices.Equal(got.HeaderNames, wantHeaders) {
				t.Errorf("headers = %v, want %v", got.HeaderNames, wantHeaders)
			}
			body, _ := got.Body.(map[string]any)
			wantKeys := sortedKeys(s.wantBody)
			if s.wantKeys != nil {
				wantKeys = s.wantKeys
			}
			if !slices.Equal(sortedKeys(body), wantKeys) {
				t.Errorf("the body holds %v, want %v", sortedKeys(body), wantKeys)
			}
			for key, want := range s.wantBody {
				if !reflect.DeepEqual(body[key], want) {
					t.Errorf("%s: got %s, want %s", key, gatewaytest.Encoded(t, body[key]), gatewaytest.Encoded(t, want))
				}
			}
			if s.check != nil {
				s.check(t, body)
			}
			if chosen, _ := out["chosen_label"].(string); chosen != s.wantChosen {
				t.Errorf("chosen label = %q, want %q", chosen, s.wantChosen)
			}
		})
	}
}

// A model is asked for by the name its provider knows it by, whichever way
// the canvas named it: never by the reference the canvas saved.
func TestScoredSwitchAsksForTheModelAsItsProviderKnowsIt(t *testing.T) {
	g := startModelGateway(t)
	g.seedScoringModel(t, "/api/v1", "")
	g.vendor.Script(scoringVendor)
	refs := []string{scoringModelID, scoringName + "@default@" + scoringProvider, scoringName + "@" + scoringProvider}
	for _, ref := range refs {
		params := map[string]any{"llm_id": ref, "query": scoringQuery, "options": savedOptions()}
		if _, err := scoringNode(t, params).Invoke(gatewayRun(), g.db, nil); err != nil {
			t.Fatalf("%s: Invoke: %v", ref, err)
		}
	}
	requests := g.scoringRequests(0)
	if len(requests) != len(refs) {
		t.Fatalf("the vendor got %d requests, want %d", len(requests), len(refs))
	}
	for i, request := range requests {
		if model, _ := request.Body.(map[string]any)["model"].(string); model != scoringName {
			t.Errorf("%s: the vendor was asked for model %q, want %q", refs[i], model, scoringName)
		}
	}
}

// What a saved model takes is read off what the gateway says it was saved to
// take, for a model named by its row's id: a question it does not take is not
// asked, and an image it does not read is not sent. A model named by a
// composite name was never asked what it takes, and still is not: everything
// is sent.
func TestScoredSwitchSendsWhatTheSavedModelTakes(t *testing.T) {
	for _, tc := range []struct {
		name string
		ref  string
		// extra is what the model's row declares of what it takes.
		extra           string
		image           bool
		wantQuestionIDs []string
	}{
		{"row id, no box", scoringModelID, `{"supports_image":true}`, false, []string{"route"}},
		{"row id, box", scoringModelID, `{"supports_image":true,"supports_box":true}`, false, []string{"mug", "route"}},
		{"row id, no image", scoringModelID, `{"supports_box":true}`, true, []string{"mug", "route"}},
		{"composite name", scoringName + "@" + scoringProvider, `{"supports_image":true}`, false, []string{"mug", "route"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := startModelGateway(t)
			g.seedScoringModel(t, "/api/v1", tc.extra)
			g.vendor.Script(scoringVendor)
			c := scoringNode(t, map[string]any{
				"llm_id": tc.ref, "query": scoringQuery, "options": savedOptions(),
				"tasks": []any{map[string]any{"id": "mug", "type": "box", "instructions": "the mug"}},
			})
			var inputs map[string]any
			if tc.image {
				inputs = map[string]any{"image": tinyPNG(t)}
			}
			if _, err := c.Invoke(gatewayRun(), g.db, inputs); err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			requests := g.scoringRequests(0)
			if len(requests) != 1 {
				t.Fatalf("the vendor got %d requests", len(requests))
			}
			body, _ := requests[0].Body.(map[string]any)
			questions, _ := body["questions"].(map[string]any)
			if !slices.Equal(sortedKeys(questions), tc.wantQuestionIDs) {
				t.Errorf("questions = %v, want %v", sortedKeys(questions), tc.wantQuestionIDs)
			}
			// A box question is asked of an image the request has to opt into.
			wantOptIn := slices.Contains(tc.wantQuestionIDs, "mug")
			if got := requests[0].optIn != ""; got != wantOptIn {
				t.Errorf("image opt-in header sent = %t, want %t", got, wantOptIn)
			}
			_, assets := body["assets"]
			if state, isText := body["state"].(string); tc.image && (!isText || state != scoringQuery || assets) {
				t.Errorf("state = %s: the image was sent to a model that does not read it", gatewaytest.Encoded(t, body["state"]))
			}
		})
	}
}

// A scoring model whose instance has no address is refused in so many words:
// nothing is sent, and the one who wrote the canvas is told what to configure.
func TestScoredSwitchRefusesAModelWithoutAServiceAddress(t *testing.T) {
	g := startModelGateway(t)
	g.seedScoringModel(t, "", "")
	// The instance is left without an address, and the catalog has none for
	// its provider.
	instance := g.instances[scoringProvider+"/default"]
	if err := g.db.Model(&entity.TenantModelInstance{}).Where("id = ?", instance).Update("extra", "{}").Error; err != nil {
		t.Fatal(err)
	}
	c := scoringNode(t, map[string]any{"llm_id": scoringModelID, "query": scoringQuery, "options": savedOptions()})
	_, err := c.Invoke(gatewayRun(), g.db, nil)
	var facing *runtime.UserFacingError
	if err == nil || !strings.Contains(err.Error(), "no service address configured") || !errors.As(err, &facing) {
		t.Fatalf("Invoke = %v, want the refusal, shown to the author of the canvas, of a model without a service address", err)
	}
	if g.vendor.Hits() != 0 {
		t.Fatalf("the vendor was asked %d times", g.vendor.Hits())
	}
}

// What the provider answers, whatever its status, is the node's to report: the
// status and what the provider said. It is not taken for the gateway's refusal.
func TestScoredSwitchReportsWhatTheProviderAnswered(t *testing.T) {
	g := startModelGateway(t)
	g.seedScoringModel(t, "/api/v1", "")
	g.vendor.Script(func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("unauthorized: the instance's credential was rejected"))
	})
	c := scoringNode(t, map[string]any{"llm_id": scoringModelID, "query": scoringQuery, "options": savedOptions()})
	_, err := c.Invoke(gatewayRun(), g.db, nil)
	var refusal *client.Error
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "credential was rejected") || errors.As(err, &refusal) {
		t.Fatalf("Invoke = %v, want the provider's 401 and what it said", err)
	}
}

// A model the caller may not use is the gateway's refusal, and it is passed on
// as it is: the vendor is not asked, and nothing stands in for the model.
func TestScoredSwitchPassesOnTheGatewaysRefusal(t *testing.T) {
	g := startModelGateway(t)
	g.seedScoringModel(t, "/api/v1", "")
	g.vendor.Script(scoringVendor)
	c := scoringNode(t, map[string]any{"llm_id": scoringModelID, "query": scoringQuery, "options": savedOptions()})
	_, err := c.Invoke(stateWithTenant("another-team"), g.db, nil)
	var refusal *client.Error
	if err == nil || !errors.As(err, &refusal) {
		t.Fatalf("Invoke = %v, want the gateway's refusal", err)
	}
	if got, want := string(refusal.Code), "not_found"; got != want {
		t.Errorf("refusal code = %q, want %q", got, want)
	}
	if g.vendor.Hits() != 0 {
		t.Fatalf("the vendor was asked %d times", g.vendor.Hits())
	}
}
