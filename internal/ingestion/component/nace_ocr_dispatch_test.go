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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/ingestion/component/schema"
)

// naceOCRKey is the credential of the Nace instances a test saves. It opens
// nothing; a test looks for it where it must reach.
const naceOCRKey = "nace-not-a-key-that-opens-anything"

// naceOCRTestModelID is a saved Nace model's ID, as a setup names it: a bare
// ID, with no "@provider" in it.
const naceOCRTestModelID = "7c1d2e3f4a5b46c7d8e9f0a1b2c3d4e5"

// A Nace NDI model picked as the PDF parser uploads the PDF, parses the
// configured pages and yields structured PDF items instead of falling through
// to the image2text VLM path, whichever setup field names it. A composite
// selector on an instance named like another parser (MinerU, PaddleOCR,
// SoMark, Unlimited-OCR) still reaches Nace. A result with Markdown but no
// layout blocks still yields its text.
func TestDispatch_PDFNaceOCR(t *testing.T) {
	var mu sync.Mutex
	var pageRanges []any
	blocksAnswer := `{"job_id":"job","status":"succeeded","result":{"document":{"page_count":1,` +
		`"markdown":"# Nace Title\n\nNace body.","blocks":[` +
		`{"type":"heading","content":"Nace Title","location":{"kind":"page_region","page":1,"polygons":[[[0.1,0.1],[0.6,0.15]]]}},` +
		`{"type":"text","content":"Nace body.","location":{"kind":"page_region","page":1,"polygons":[[[0.1,0.2],[0.9,0.3]]]}}]},` +
		`"disclosures":[]}}`
	parseAnswer := blocksAnswer
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/upload" && r.Header.Get("Authorization") != "Bearer "+naceOCRKey {
			t.Errorf("%s %s: Authorization=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/documents/upload-grants":
			_, _ = io.WriteString(w, `{"workspace_id":"ws","upload_url":"`+server.URL+`/upload","token":"tok"}`)
		case "POST /upload":
			_, _ = io.WriteString(w, `{"job_id":"up","status":"succeeded","result":{"file":{"file_id":"f","workspace_id":"ws"}}}`)
		case "POST /v1/documents/parse":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			pageRanges, _ = body["page_ranges"].([]any)
			answer := parseAnswer
			mu.Unlock()
			_, _ = io.WriteString(w, answer)
		case "DELETE /v1/documents/workspaces/ws/files/f", "DELETE /v1/documents/jobs/job":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	// The other parsers an instance of Nace's may be named after.
	instances := []string{"mineru-prod", "paddleocr-prod", "somark-prod", "unlimited-ocr-prod"}
	composites := map[string]bool{}
	for _, instance := range instances {
		composites["ndi-parse-low@"+instance+"@Nace"] = true
	}

	// parserBench is a team that saved the Nace models the forms name, served
	// by the fixture with its own credential: one by its ID, and one on each
	// instance named like another parser.
	parserBench := func(t *testing.T) *bench {
		t.Helper()
		b := newBench(t)
		b.addProvider(benchProvider{name: "Nace", key: naceOCRKey, baseURL: server.URL + "/v1"},
			benchModel{id: naceOCRTestModelID, name: "ndi-parse-low", types: entity.ModelTypeOCR})
		for _, instance := range instances {
			b.addInstance("Nace", benchInstance{name: instance, key: naceOCRKey, baseURL: server.URL + "/v1"},
				benchModel{name: "ndi-parse-low", types: entity.ModelTypeOCR})
		}
		return b
	}

	cases := map[string]struct {
		pdf        map[string]any
		pageRanges []any
		answer     string
		texts      []string
		// ref is the model the document is read for, as the gateway is asked.
		ref string
	}{
		"parse_method":      {pdf: map[string]any{"parse_method": naceOCRTestModelID}, ref: naceOCRTestModelID},
		"layout_recognizer": {pdf: map[string]any{"layout_recognizer": naceOCRTestModelID}, ref: naceOCRTestModelID},
		"pages": {
			pdf:        map[string]any{"parse_method": naceOCRTestModelID, "pages": []any{[]any{1, 2}, []any{5, 5}}},
			pageRanges: []any{map[string]any{"start": float64(1), "end": float64(2)}, map[string]any{"start": float64(5), "end": float64(5)}},
			ref:        naceOCRTestModelID,
		},
		"markdown without blocks": {
			pdf:    map[string]any{"parse_method": naceOCRTestModelID},
			answer: `{"job_id":"job","status":"succeeded","result":{"document":{"page_count":1,"markdown":"Scanned text only.","blocks":[]},"disclosures":[]}}`,
			texts:  []string{"Scanned text only."},
			ref:    naceOCRTestModelID,
		},
	}
	for composite := range composites {
		cases["layout_recognizer "+composite] = struct {
			pdf        map[string]any
			pageRanges []any
			answer     string
			texts      []string
			ref        string
		}{pdf: map[string]any{"layout_recognizer": composite}, ref: composite}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mu.Lock()
			parseAnswer = blocksAnswer
			if tc.answer != "" {
				parseAnswer = tc.answer
			}
			mu.Unlock()
			texts := tc.texts
			if texts == nil {
				texts = []string{"Nace Title", "Nace body."}
			}
			b := parserBench(t)
			setups := defaultSetups()
			for field, value := range tc.pdf {
				setups["pdf"][field] = value
			}
			c := &ParserComponent{setups: setups}
			out, err := c.Invoke(t.Context(), b.db, b.inputs(map[string]any{
				"binary":    []byte("%PDF-1.4"),
				"file_type": "pdf",
				"name":      "sample.pdf",
			}))
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			for _, text := range texts {
				requireJSONText(t, out, text)
			}
			// The document is read by the model the selector names, and no other.
			askedToRead(t, b, "/v1/call/ocr", tc.ref)
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(pageRanges, tc.pageRanges) {
				t.Fatalf("page_ranges=%v, want %v", pageRanges, tc.pageRanges)
			}
		})
	}
}

// A parser is named by the model or the provider segment of a composite
// selector, never by its instance; a bare parse_method or layout_recognizer
// keeps its own rule (a layout_recognizer may start with the name).
func TestSelectorNamesParser(t *testing.T) {
	for _, tc := range []struct {
		value string
		model bool
		want  bool
	}{
		{"mineru", false, false},
		{"mineru", true, true},
		{"mineru-pipeline", true, true},
		{"mineru-pipeline", false, false},
		{"deepdoc", true, false},
		{"mineru-model@default@mineru", false, true},
		{"mineru-model@default@mineru", true, true},
		{"mineru-model@mineru.net", true, true},
		{"mineru-model@default@giteeai", true, true},
		{"mineru-model@default@giteeai", false, false},
		{"ndi-parse-low@mineru-prod@nace", true, false},
		{"ndi-parse-low@mineru-prod@nace", false, false},
		{"@b@mineru", false, true},
	} {
		if got := selectorNamesParser(tc.value, tc.model, parserPrefix("mineru")); got != tc.want {
			t.Errorf("selectorNamesParser(%q, %v)=%v, want %v", tc.value, tc.model, got, tc.want)
		}
	}
}

// pdfParserRoutes are the parsers a PDF selector can name, and how each is
// told from what it asked the model gateway: the provider it asked the team's
// model of, the model it asked a call or a relay for, and the refusal it
// gives for a model the team has not saved. They are in the order a reference
// is read for them: Nace's models sit on instances named like the others, and
// MonkeyOCRv2's name begins with MonkeyOCR's.
var pdfParserRoutes = []struct {
	// route is the parser's name in this test.
	route string
	// provider is the team's provider of it, and id the ID of the model the
	// team saved, which a selector names bare.
	provider, id, model string
	// refused is what the parser says of a selector that names no model of it
	// the team saved.
	refused string
}{
	{"nace", "Nace", "", "ndi-parse-low", "Nace model:"},
	{"mineru", "MinerU", "uuid-mineru", "MinerU-pipeline", "MinerU model:"},
	{"paddleocr", "PaddleOCR", "uuid-paddleocr", "PaddleOCR-VL-1.5", "PaddleOCR model:"},
	{"somark", "SoMark", "uuid-somark", "SoMark-v1", "SoMark model"},
	{"unlimited-ocr-2", "Unlimited-OCR-2", "uuid-unlimited-ocr-2", "Unlimited-OCR-2", "Unlimited-OCR-2"},
	{"monkeyocrv2", "MonkeyOCRv2", "uuid-monkeyocrv2", "MonkeyOCRv2-3B", "MonkeyOCRv2"},
	{"monkeyocr", "MonkeyOCR", "uuid-monkeyocr", "MonkeyOCR-pro", "MonkeyOCR model:"},
}

// routeOfRef is the parser a reference the gateway was asked for a call or a
// relay names: the one in its ID, its model or its provider, as the forms of
// this test write them. Nace is read first: its models sit on instances named
// like the other parsers.
func routeOfRef(ref string) string {
	lower := strings.ToLower(ref)
	for _, parser := range pdfParserRoutes {
		if strings.Contains(lower, parser.route) {
			return parser.route
		}
	}
	return ""
}

// routeOfRefusal is the parser that refused a selector for a model the team
// has not saved.
func routeOfRefusal(text string) string {
	for _, parser := range pdfParserRoutes {
		if strings.Contains(text, parser.refused) {
			return parser.route
		}
	}
	if strings.Contains(text, "pdf vision render") {
		return "vlm"
	}
	return ""
}

// dispatchPDFBackend picks a parser from every form of its name that it took
// before: bare name, tenant model UUID, model@provider,
// model@instance@provider in any case, and a parser-named model served by
// another provider. An NDI model on an instance named like a parser goes to
// NDI.
//
// The branch that took a selector is read off what it asked the model gateway:
// the provider it asked the team's model of, the kind of request it made for
// the model, or else its own refusal of a model the team has not saved. The
// service addresses the deployment could name are cleared, and the team's
// instances are served by a vendor that answers nothing, so no branch gets
// further than its first request.
func TestDispatchPDFBackendParserNameForms(t *testing.T) {
	b := newBench(t)
	// The team saved one model of each parser under the ID the forms name, and
	// a Nace model on each instance named like another parser.
	for _, parser := range pdfParserRoutes {
		if parser.route == "nace" {
			b.addProvider(benchProvider{name: parser.provider}, benchModel{name: parser.model, types: entity.ModelTypeOCR})
			continue
		}
		b.addProvider(benchProvider{name: parser.provider},
			benchModel{id: parser.id, name: parser.model, types: entity.ModelTypeOCR})
		b.addInstance("Nace", benchInstance{name: parser.route + "-prod"},
			benchModel{name: pdfParserRoutes[0].model, types: entity.ModelTypeOCR})
	}

	// A parser branch falls back to its service URL from the environment when
	// the team has no model for it, so clear those URLs: no probe may send a
	// request.
	for _, name := range []string{
		common.EnvMonkeyOCRv2ServerURL, common.EnvMonkeyOCRServerURL, common.EnvMonkeyOCRAPIServer,
		common.EnvUnlimitedOCRServerURL, common.EnvUnlimitedOCRAPIServer,
	} {
		t.Setenv(name, "")
	}

	// route names the branch that took the selector.
	route := func(field, value string) string {
		b.forget()
		_, handled, err := dispatchPDFBackend(t.Context(), b.db, "sample.pdf", []byte("%PDF-1.4"), benchTenant,
			schema.ParserSetup{"monkeyocr_backend": "pipeline", field: value})
		text := ""
		if err != nil {
			text = err.Error()
		}
		var providers []string
		for _, ask := range b.asked() {
			switch {
			case ask.Path == "/v1/parse_document":
				return "mineru"
			case ask.Path == "/v1/call/ocr" || ask.Path == "/v1/relay":
				return routeOfRef(ask.Ref)
			case ask.Path == "/v1/resolve" && strings.HasPrefix(ask.Ref, "provider:"):
				// The parser asked for the team's model of its provider.
				providers = append(providers, routeOfRef(strings.TrimPrefix(ask.Ref, "provider:")))
			}
		}
		if len(providers) > 0 && providers[0] != "" {
			return providers[0]
		}
		if route := routeOfRefusal(text); route != "" {
			return route
		}
		return fmt.Sprintf("handled=%v err=%v asks=%+v", handled, err, b.asked())
	}
	type form struct{ field, value, want string }
	var forms []form
	for _, p := range []struct{ route, bare, model, provider, providerAlias string }{
		{"mineru", "mineru", "MinerU-pipeline", "MinerU", "MinerU.Net"},
		{"paddleocr", "paddleocr", "PaddleOCR-VL-1.5", "PaddleOCR", "PaddleOCR.local"},
		{"somark", "somark", "SoMark-v1", "SoMark", "SoMark"},
		{"unlimited-ocr-2", "unlimited-ocr-2", "Unlimited-OCR-2", "Unlimited-OCR-2", "unlimited_ocr"},
		{"monkeyocr", "monkeyocr", "MonkeyOCR-pro", "MonkeyOCR", "MonkeyOCR"},
		{"monkeyocrv2", "monkeyocrv2", "MonkeyOCRv2-3B", "MonkeyOCRv2", "MonkeyOCRv2"},
	} {
		forms = append(forms,
			form{"parse_method", p.bare, p.route},
			form{"parse_method", strings.ToUpper(p.bare), p.route},
			form{"parse_method", "uuid-" + p.route, p.route},
			form{"layout_recognizer", "uuid-" + p.route, p.route},
			form{"layout_recognizer", p.model + "@" + p.provider, p.route},
			form{"layout_recognizer", p.model + "@default@" + p.provider, p.route},
			form{"layout_recognizer", p.model + "@default@" + p.providerAlias, p.route},
			form{"layout_recognizer", strings.ToUpper(p.model + "@default@" + p.provider), p.route},
			form{"layout_recognizer", p.model + "@default@GiteeAI", p.route},
			form{"layout_recognizer", p.model + "@default@OpenAI-API-Compatible", p.route},
			form{"layout_recognizer", "ndi-parse-low@" + p.bare + "-prod@Nace", "nace"},
			form{"parse_method", "ndi-parse-low@" + p.bare + "-prod@Nace", "nace"},
		)
	}
	forms = append(forms,
		form{"parse_method", "unlimited_ocr", "unlimited-ocr-2"},
		form{"layout_recognizer", "unlimited_ocr", "unlimited-ocr-2"},
		form{"layout_recognizer", "other-model@unlimited-ocr-prod@OpenAI", "vlm"},
		form{"layout_recognizer", "other-model@paddleocr-prod@OpenAI", "vlm"},
	)
	for _, f := range forms {
		if got := route(f.field, f.value); got != f.want {
			t.Errorf("%s=%q: route %s, want %s", f.field, f.value, got, f.want)
		}
	}
}

func TestIsNaceOCRModelSelector(t *testing.T) {
	b := newBench(t)
	b.addProvider(benchProvider{name: "Nace"},
		benchModel{id: naceOCRTestModelID, name: "ndi-parse-low", types: entity.ModelTypeOCR})
	b.addProvider(benchProvider{name: "MiniCPM-OCR"},
		benchModel{id: minicpmOCRTestModelID, name: "MiniCPM-OCR-1.0", types: entity.ModelTypeOCR})

	for _, tc := range []struct {
		selector string
		want     bool
	}{
		{"ndi-parse-low@default@Nace", true},
		{"ndi-parse-high@Nace", true},
		{"MiniCPM-OCR-1.0@default@MiniCPM-OCR", false},
		{"PaddleOCR-VL-1.6@default@PaddleOCR", false},
		// A bare model ID names the team's saved model, and is resolved within
		// the team to tell.
		{naceOCRTestModelID, true},
		{minicpmOCRTestModelID, false},
	} {
		if got := isNaceOCRModelSelector(t.Context(), b.db, benchTenant, tc.selector); got != tc.want {
			t.Errorf("selector %q: got %v, want %v", tc.selector, got, tc.want)
		}
	}
	// With no store there is nothing to resolve a bare ID within.
	if isNaceOCRModelSelector(t.Context(), nil, benchTenant, naceOCRTestModelID) {
		t.Error("a bare model ID was resolved without a store")
	}
}

func TestDispatchNaceOCRPDFRejectsOtherDrivers(t *testing.T) {
	// The selector names a model another provider serves.
	b := newBench(t)
	b.addProvider(benchProvider{name: "PaddleOCR.local"},
		benchModel{name: "PaddleOCR-VL-1.6", types: entity.ModelTypeOCR})

	_, err := dispatchNaceOCRPDF(t.Context(), b.db, "sample.pdf", []byte("%PDF-1.4"), benchTenant, "PaddleOCR-VL-1.6@default@PaddleOCR.local", nil)
	if err == nil || !strings.Contains(err.Error(), "requires a Nace OCR model") {
		t.Fatalf("err=%v", err)
	}
	if _, err = dispatchNaceOCRPDF(t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"), "", "model", nil); err == nil || !strings.Contains(err.Error(), "requires tenant_id") {
		t.Fatalf("missing tenant err=%v", err)
	}
}
