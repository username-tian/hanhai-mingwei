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
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"net/http"
	"strings"
	"testing"

	"hanhai-mingwei/internal/agent/runtime"
)

func boolPtr(v bool) *bool        { return &v }
func floatPtr(v float64) *float64 { return &v }

func sampleOptions() []scoredOption {
	return []scoredOption{
		{ID: "opt-a", Label: "billing", Description: "Payments", To: []string{"node-a"}},
		{ID: "opt-b", Label: "technical", Description: "Bugs", To: []string{"node-b"}},
	}
}

func choicePayload(probs map[string]float64) []byte {
	body, err := json.Marshal(map[string]any{
		"model": "scoring-model",
		"answers": map[string]any{
			"route": map[string]any{
				"type":          "choice",
				"choice":        "billing",
				"probabilities": probs,
				"confidence":    0.81,
			},
		},
	})
	if err != nil {
		panic(err)
	}
	return body
}

type scriptPoster struct {
	status int
	body   []byte
	err    error
	calls  int
	got    scoringCall
}

func (s *scriptPoster) Post(_ context.Context, call scoringCall) ([]byte, int, error) {
	s.calls++
	s.got = call
	if s.err != nil {
		return nil, 0, s.err
	}
	status := s.status
	if status == 0 {
		status = http.StatusOK
	}
	return s.body, status, nil
}

// newTestSwitch builds the node on a scoring model the test answers for
// itself: the poster stands in for the model gateway, and the base path is
// the path of the instance the requests of these tests go to.
func newTestSwitch(p scoredSwitchParam, poster scoringPoster) *ScoredSwitchComponent {
	if p.ModelID == "" {
		p.ModelID = "scoring-model"
	}
	if p.Query == "" {
		p.Query = "Where does this case go?"
	}
	if len(p.Options) == 0 {
		p.Options = sampleOptions()
	}
	c := NewScoredSwitchComponent(p)
	c.poster = poster
	c.basePath = "/api/v1"
	return c
}

func TestParseScoringPayloadOfficialFixture(t *testing.T) {
	body := []byte(`{
		"model": "scoring-model",
		"answers": {
			"department": {
				"type": "choice",
				"choice": "billing",
				"probabilities": {"billing": 0.88, "technical": 0.12, "sales": 0.0},
				"confidence": 0.81
			}
		},
		"usage": {"input_tokens": 318, "output_tokens": 34}
	}`)
	parsed, err := parseScoringPayload(body)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Probabilities["billing"] != 0.88 || parsed.Probabilities["technical"] != 0.12 || parsed.Probabilities["sales"] != 0 {
		t.Fatalf("probabilities = %#v", parsed.Probabilities)
	}
	if !parsed.HasConfidence || parsed.Confidence != 0.81 {
		t.Fatalf("confidence = %v %v", parsed.HasConfidence, parsed.Confidence)
	}
}

func TestParseScoringPayloadOpenRouterFixture(t *testing.T) {
	body := []byte(`{
		"model": "cloudflare/clef-flash",
		"answers": {
			"color": {
				"type": "choice",
				"choice": "red",
				"probabilities": {"red": 0.9844, "green": 0.008, "blue": 0.0076},
				"confidence": 0.9536
			}
		}
	}`)
	parsed, err := parseScoringPayload(body)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(parsed.Probabilities["red"]-0.9844) > 1e-9 {
		t.Fatalf("red = %v", parsed.Probabilities["red"])
	}
}

func TestParseScoringPayloadChatEnvelope(t *testing.T) {
	inner := `{"answers":{"route":{"type":"choice","probabilities":{"billing":0.7,"technical":0.3}}}}`
	body, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"content": "```json\n" + inner + "\n```"}}},
	})
	parsed, err := parseScoringPayload(body)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Probabilities["billing"] != 0.7 {
		t.Fatalf("billing = %v", parsed.Probabilities["billing"])
	}
}

func TestParseScoringPayloadMalformed(t *testing.T) {
	cases := []string{
		`not-json`,
		`{"answers":{}}`,
		`{"answers":{"route":{"type":"choice","choice":"billing"}}}`,
		`{"answers":{"route":{"type":"noul","noul":0.4}}}`,
	}
	for _, body := range cases {
		if _, err := parseScoringPayload([]byte(body)); err == nil {
			t.Fatalf("expected error for %s", body)
		}
	}
}

func TestAlignAndNormalizePreservesDistribution(t *testing.T) {
	options := append(sampleOptions(), scoredOption{ID: "opt-c", Label: "sales"})
	raw := map[string]float64{"billing": 0.88, "technical": 0.12, "sales": 0}
	got, err := alignAndNormalize(options, raw)
	if err != nil {
		t.Fatal(err)
	}
	if got["billing"] != 0.88 || got["technical"] != 0.12 || got["sales"] != 0 {
		t.Fatalf("normalized official probabilities: %#v", got)
	}
}

func TestAlignAndNormalizeRawScores(t *testing.T) {
	got, err := alignAndNormalize(sampleOptions(), map[string]float64{"billing": 4, "technical": 1})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got["billing"]-0.8) > 1e-9 || math.Abs(got["technical"]-0.2) > 1e-9 {
		t.Fatalf("scores = %#v", got)
	}
}

func TestAlignAndNormalizeRejectsMissingOptions(t *testing.T) {
	if _, err := alignAndNormalize(sampleOptions(), map[string]float64{"other": 1}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRouteEnabledMarginEscalates(t *testing.T) {
	decision, err := routeScoredOptions(sampleOptions(), map[string]float64{"billing": 0.51, "technical": 0.49}, routePolicy{
		EscalateEnabled: true,
		MarginThreshold: defaultMarginThreshold,
		EscalateTo:      []string{"node-esc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Escalated || decision.Handle != scoredSwitchEscalateHandle || decision.ChosenID != "" || decision.ChosenLabel != "" {
		t.Fatalf("decision = %#v", decision)
	}
	if len(decision.Next) != 1 || decision.Next[0] != "node-esc" {
		t.Fatalf("next = %#v", decision.Next)
	}
	if math.Abs(decision.Margin-0.02) > 1e-9 {
		t.Fatalf("margin = %v", decision.Margin)
	}
}

func TestRouteErrorsWhenTargetMissing(t *testing.T) {
	_, err := routeScoredOptions(sampleOptions(), map[string]float64{"billing": 0.51, "technical": 0.49}, routePolicy{
		EscalateEnabled: true,
		MarginThreshold: defaultMarginThreshold,
	})
	if err == nil || !strings.Contains(err.Error(), "escalate") {
		t.Fatalf("escalate err = %v", err)
	}
	disconnected := sampleOptions()
	disconnected[0].To = nil
	_, err = routeScoredOptions(disconnected, map[string]float64{"billing": 0.9, "technical": 0.1}, routePolicy{
		EscalateEnabled: false,
	})
	if err == nil || !strings.Contains(err.Error(), "billing") {
		t.Fatalf("option err = %v", err)
	}
}

func TestRouteEnabledTieEscalates(t *testing.T) {
	decision, err := routeScoredOptions(sampleOptions(), map[string]float64{"billing": 0.5, "technical": 0.5}, routePolicy{
		EscalateEnabled: true,
		MarginThreshold: 0,
		EscalateTo:      []string{"node-esc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Escalated || decision.Handle != scoredSwitchEscalateHandle {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestRouteEnabledMinScoreEscalates(t *testing.T) {
	decision, err := routeScoredOptions(sampleOptions(), map[string]float64{"billing": 0.62, "technical": 0.38}, routePolicy{
		EscalateEnabled: true,
		MarginThreshold: 0,
		MinTopScore:     0.7,
		EscalateTo:      []string{"node-esc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Escalated {
		t.Fatal("expected escalation")
	}
}

func TestRouteDisabledTiePicksEarliest(t *testing.T) {
	options := []scoredOption{
		{ID: "opt-a", Label: "billing", To: []string{"node-a"}},
		{ID: "opt-b", Label: "technical", To: []string{"node-b"}},
		{ID: "opt-c", Label: "sales", To: []string{"node-c"}},
	}
	decision, err := routeScoredOptions(options, map[string]float64{"billing": 0.4, "technical": 0.4, "sales": 0.2}, routePolicy{
		EscalateEnabled: false,
		MarginThreshold: 0,
		EscalateTo:      []string{"node-esc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Escalated || decision.Handle == scoredSwitchEscalateHandle || decision.ChosenID != "opt-a" || decision.ChosenLabel != "billing" {
		t.Fatalf("decision = %+v", decision)
	}
	if len(decision.Next) != 1 || decision.Next[0] != "node-a" {
		t.Fatalf("next = %#v", decision.Next)
	}
	if decision.Scores["sales"] != 0.2 {
		t.Fatalf("scores = %#v", decision.Scores)
	}
}

func TestRouteDisabledTinyMarginPicksWinner(t *testing.T) {
	decision, err := routeScoredOptions(sampleOptions(), map[string]float64{"billing": 0.51, "technical": 0.49}, routePolicy{
		EscalateEnabled: false,
		MarginThreshold: 0.9,
		MinTopScore:     0.99,
		EscalateTo:      []string{"node-esc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Escalated || decision.ChosenLabel != "billing" || decision.Handle != "opt-a" {
		t.Fatalf("decision = %+v", decision)
	}
	if len(decision.Next) != 1 || decision.Next[0] != "node-a" {
		t.Fatalf("next = %#v", decision.Next)
	}
}

func TestRouteSingleWinnerAndEqualMargin(t *testing.T) {
	decision, err := routeScoredOptions(sampleOptions(), map[string]float64{"billing": 0.88, "technical": 0.12}, routePolicy{
		EscalateEnabled: true,
		MarginThreshold: defaultMarginThreshold,
	})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Escalated || decision.ChosenLabel != "billing" {
		t.Fatalf("decision = %+v", decision)
	}
	tiedMargin, err := routeScoredOptions(sampleOptions(), map[string]float64{"billing": 0.6, "technical": 0.4}, routePolicy{
		EscalateEnabled: true,
		MarginThreshold: 0.2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tiedMargin.Escalated {
		t.Fatal("margin equal to the threshold must not escalate")
	}
}

func TestScoredSwitchDefaults(t *testing.T) {
	comp, err := New(componentNameScoredSwitch, map[string]any{
		"llm_id": "scoring-model",
		"options": []any{
			map[string]any{"name": "billing", "uuid": "opt-a"},
			map[string]any{"name": "technical", "uuid": "opt-b"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := comp.(*ScoredSwitchComponent)
	if got.Name() != componentNameScoredSwitch {
		t.Fatalf("name = %s", got.Name())
	}
	policy := got.param.routePolicy()
	if !policy.EscalateEnabled || policy.MarginThreshold != defaultMarginThreshold || policy.MinTopScore != 0 {
		t.Fatalf("policy = %+v", policy)
	}
	format, err := normalizeRequestFormat(got.param.RequestFormat)
	if err != nil || format != requestFormatContentParts {
		t.Fatalf("format = %s err=%v", format, err)
	}
}

// TestScoringEndpoint pins where a choice request goes on its model's instance
// to what the node computed as a whole URL before the gateway carried its
// requests: for each instance path and request format, the old rule was run
// and its path is the one wanted here. The instance's base path says which
// endpoint it was configured for, and the wire is the shape it takes.
func TestScoringEndpoint(t *testing.T) {
	cases := []struct {
		base, format  string
		path, wireFmt string
	}{
		{"", "", "/decisions", requestFormatContentParts},
		{"", requestFormatAssets, "/systemone", requestFormatAssets},
		{"/", "", "/decisions", requestFormatContentParts},
		{"/chat/completions", "", "/decisions", requestFormatContentParts},
		{"/chat/completions", requestFormatAssets, "/systemone", requestFormatAssets},
		{"/api/v1", "", "/api/alpha/decisions", requestFormatContentParts},
		{"/api/v1", requestFormatAssets, "/api/v1/systemone", requestFormatAssets},
		{"/api/v1/", "", "/api/alpha/decisions", requestFormatContentParts},
		{"/api/v1/", requestFormatAssets, "/api/v1/systemone", requestFormatAssets},
		{"/api/v1/chat/completions", "", "/api/alpha/decisions", requestFormatContentParts},
		{"/api/v1/chat/completions", requestFormatAssets, "/api/v1/systemone", requestFormatAssets},
		{"/api/v1/chat/completions/", requestFormatAssets, "/api/v1/systemone", requestFormatAssets},
		{"/v1", "", "/alpha/decisions", requestFormatContentParts},
		{"/v1/", "", "/alpha/decisions", requestFormatContentParts},
		{"/x/v1/chat/completions", "", "/x/alpha/decisions", requestFormatContentParts},
		{"/a/api/v1", "", "/a/api/alpha/decisions", requestFormatContentParts},
		{"/gateway/scoring/v2", "", "/gateway/scoring/v2/decisions", requestFormatContentParts},
		{"/gateway/scoring/v2", requestFormatAssets, "/gateway/scoring/v2/systemone", requestFormatAssets},
		{"/api/alpha", "", "/api/alpha/decisions", requestFormatContentParts},
		{"/api/alpha", requestFormatAssets, "/api/alpha/systemone", requestFormatAssets},
		{"/my%20path/v1", "", "/my%20path/alpha/decisions", requestFormatContentParts},
		// A provider that versions its API under a path of another case.
		{"/API/V1/Chat/Completions", "", "/api/alpha/decisions", requestFormatContentParts},
		{"/API/V1/Chat/Completions", requestFormatAssets, "/API/V1/systemone", requestFormatAssets},
		// An instance saved on one of the scoring endpoints is asked there, as it is.
		{"/systemone", "", "/systemone", requestFormatAssets},
		{"/v1/systemone", "", "/v1/systemone", requestFormatAssets},
		{"/api/v1/systemone", "", "/api/v1/systemone", requestFormatAssets},
		{"/api/v1/systemone/", "", "/api/v1/systemone", requestFormatAssets},
		{"/decisions", requestFormatAssets, "/decisions", requestFormatContentParts},
		{"/api/v1/decisions", requestFormatAssets, "/api/v1/decisions", requestFormatContentParts},
		{"/api/alpha/decisions", "", "/api/alpha/decisions", requestFormatContentParts},
		{"/api/alpha/decisions/", requestFormatAssets, "/api/alpha/decisions", requestFormatContentParts},
	}
	for _, tc := range cases {
		path, wire := scoringEndpoint(tc.base, tc.format)
		if path != tc.path || wire != tc.wireFmt {
			t.Errorf("base %q format %q => %q %q, want %q %q", tc.base, tc.format, path, wire, tc.path, tc.wireFmt)
		}
	}
}

// TestFieldsEndpoint pins where a fields request goes to what the old rule
// computed as a whole URL: the instance's path, less an OpenAI-compatible
// /chat/completions suffix. An instance at the root of its host is asked at
// "/", which is where the old URL went.
func TestFieldsEndpoint(t *testing.T) {
	cases := []struct{ base, path string }{
		{"", "/"},
		{"/", "/"},
		{"/chat/completions", "/"},
		{"/api/v1", "/api/v1"},
		{"/api/v1/", "/api/v1"},
		{"/api/v1/chat/completions", "/api/v1"},
		{"/api/v1/chat/completions/", "/api/v1/chat/completions"},
		{"/x/v1/chat/completions", "/x/v1"},
		{"/API/V1/Chat/Completions", "/API/V1"},
		{"/my%20path/v1", "/my%20path/v1"},
		{"/api/v1/systemone", "/api/v1/systemone"},
		{"/api/alpha/decisions", "/api/alpha/decisions"},
		{"/api/alpha/decisions/", "/api/alpha/decisions"},
	}
	for _, tc := range cases {
		if path := fieldsEndpoint(tc.base); path != tc.path {
			t.Errorf("base %q => %q, want %q", tc.base, path, tc.path)
		}
	}
}

func TestScoredSwitchInvokeEnabledMargin(t *testing.T) {
	poster := &scriptPoster{body: choicePayload(map[string]float64{"billing": 0.51, "technical": 0.49})}
	c := newTestSwitch(scoredSwitchParam{EscalateTo: []string{"node-esc"}}, poster)
	out, err := c.Invoke(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if poster.calls != 1 {
		t.Fatalf("calls = %d", poster.calls)
	}
	if out["escalated"] != true || out["chosen_id"] != "" || out["chosen_label"] != "" || out["selected_handle"] != scoredSwitchEscalateHandle {
		t.Fatalf("out = %#v", out)
	}
	next, _ := out["_next"].([]any)
	if len(next) != 1 || next[0] != "node-esc" {
		t.Fatalf("next = %#v", next)
	}
	var body map[string]any
	if err := json.Unmarshal(poster.got.Body, &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["temperature"]; ok {
		t.Fatal("temperature must not be sent")
	}
	if poster.got.Path != "/api/alpha/decisions" {
		t.Fatalf("path = %s", poster.got.Path)
	}
	questions := body["questions"].(map[string]any)
	route := questions["route"].(map[string]any)
	if route["type"] != "choice" {
		t.Fatalf("question = %#v", route)
	}
	criteria := route["criteria"].(map[string]any)
	if _, ok := criteria["billing"]; !ok {
		t.Fatalf("criteria = %#v", criteria)
	}
	if _, ok := criteria["technical"]; !ok {
		t.Fatalf("criteria = %#v", criteria)
	}
}

func TestScoredSwitchInvokeDisabledTie(t *testing.T) {
	poster := &scriptPoster{body: choicePayload(map[string]float64{"billing": 0.5, "technical": 0.5})}
	c := newTestSwitch(scoredSwitchParam{
		EscalateEnabled: boolPtr(false),
		EscalateTo:      []string{"node-esc"},
		MarginThreshold: floatPtr(0.9),
		MinTopScore:     floatPtr(0.99),
	}, poster)
	out, err := c.Invoke(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out["escalated"] != false || out["chosen_id"] != "opt-a" || out["chosen_label"] != "billing" || out["selected_handle"] != "opt-a" {
		t.Fatalf("out = %#v", out)
	}
	next, _ := out["_next"].([]any)
	if len(next) != 1 || next[0] != "node-a" {
		t.Fatalf("next = %#v", next)
	}
	if _, ok := out["scores"].(map[string]float64)["technical"]; !ok {
		t.Fatalf("scores = %#v", out["scores"])
	}
}

func TestScoredSwitchInvokeDefaultTieEscalates(t *testing.T) {
	poster := &scriptPoster{body: choicePayload(map[string]float64{"billing": 0.5, "technical": 0.5})}
	c := newTestSwitch(scoredSwitchParam{EscalateTo: []string{"node-esc"}}, poster)
	out, err := c.Invoke(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out["escalated"] != true || out["selected_handle"] != scoredSwitchEscalateHandle {
		t.Fatalf("out = %#v", out)
	}
}

func TestScoredSwitchInvokeMalformedAnswer(t *testing.T) {
	poster := &scriptPoster{body: []byte(`{"answers":{}}`)}
	c := newTestSwitch(scoredSwitchParam{}, poster)
	if _, err := c.Invoke(t.Context(), nil, nil); err == nil || !strings.Contains(err.Error(), "unparseable") {
		t.Fatalf("err = %v", err)
	}
}

func TestScoredSwitchInvokeMissingImageDoesNotCallModel(t *testing.T) {
	poster := &scriptPoster{body: choicePayload(map[string]float64{"billing": 1, "technical": 0})}
	state := runtime.NewCanvasState("run", "session")
	ctx := runtime.WithState(t.Context(), state)
	c := newTestSwitch(scoredSwitchParam{Image: "sys.files"}, poster)
	if _, err := c.Invoke(ctx, nil, nil); err == nil || !strings.Contains(err.Error(), "image") {
		t.Fatalf("err = %v", err)
	}
	if poster.calls != 0 {
		t.Fatalf("calls = %d", poster.calls)
	}
}

func tinyPNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestScoredSwitchInvokeContentPartImage(t *testing.T) {
	poster := &scriptPoster{body: choicePayload(map[string]float64{"billing": 0.9, "technical": 0.1})}
	c := newTestSwitch(scoredSwitchParam{}, poster)
	out, err := c.Invoke(t.Context(), nil, map[string]any{"image": tinyPNG(t)})
	if err != nil {
		t.Fatal(err)
	}
	if out["chosen_label"] != "billing" {
		t.Fatalf("out = %#v", out)
	}
	var body map[string]any
	if err := json.Unmarshal(poster.got.Body, &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["assets"]; ok {
		t.Fatal("content parts request must not send assets")
	}
	state, ok := body["state"].([]any)
	if !ok || len(state) != 2 {
		t.Fatalf("state = %#v", body["state"])
	}
	part := state[1].(map[string]any)
	if part["type"] != "image_url" {
		t.Fatalf("part = %#v", part)
	}
}

func TestScoredSwitchInvokeAssetImage(t *testing.T) {
	poster := &scriptPoster{body: choicePayload(map[string]float64{"billing": 0.9, "technical": 0.1})}
	c := newTestSwitch(scoredSwitchParam{}, poster)
	c.basePath = "/api/v1/systemone"
	if _, err := c.Invoke(t.Context(), nil, map[string]any{"image": tinyPNG(t)}); err != nil {
		t.Fatal(err)
	}
	if poster.got.Path != "/api/v1/systemone" {
		t.Fatalf("path = %s", poster.got.Path)
	}
	if poster.got.Headers[imageOptInHeaderName] != "true" {
		t.Fatalf("headers = %#v", poster.got.Headers)
	}
	var body map[string]any
	if err := json.Unmarshal(poster.got.Body, &body); err != nil {
		t.Fatal(err)
	}
	assets, ok := body["assets"].(map[string]any)
	if !ok || len(assets) != 1 {
		t.Fatalf("assets = %#v", body["assets"])
	}
	state := body["state"].(map[string]any)
	if state["case"] == "" {
		t.Fatalf("state = %#v", state)
	}
}

func TestValidateScoredOptions(t *testing.T) {
	if err := validateScoredOptions(normalizeScoredOptions(sampleOptions())); err != nil {
		t.Fatal(err)
	}
	if err := validateScoredOptions(normalizeScoredOptions([]scoredOption{{Label: "only"}})); err == nil {
		t.Fatal("expected at least two options")
	}
	dupes := sampleOptions()
	dupes[1].Label = dupes[0].Label
	if err := validateScoredOptions(normalizeScoredOptions(dupes)); err == nil {
		t.Fatal("expected duplicate label error")
	}
}
