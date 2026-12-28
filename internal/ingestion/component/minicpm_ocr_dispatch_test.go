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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity"
)

// minicpmOCRKey is the credential of the MiniCPM-OCR instance a test saves. It
// opens nothing; a test looks for it where it must reach.
const minicpmOCRKey = "minicpm-ocr-not-a-key-that-opens-anything"

// minicpmOCRTestModelID is a saved MiniCPM-OCR model's ID, as a setup names it:
// a bare ID, with no "@provider" in it.
const minicpmOCRTestModelID = "5b6f1d0c8a2e4f3b9c7d1e2f3a4b5c6d"

// minicpmOCRTestServer is a MiniCPM-OCR service that answers a document with
// one page of two blocks, to whoever proves with the test instance's key.
func minicpmOCRTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/document-parse/jobs" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+minicpmOCRKey {
			t.Errorf("Authorization=%q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"ocr_1","status":"Success","pages":[{"metadata":{"page_index":0},` +
			`"choices":[{"message":{"content":"# MiniCPM Title\n\nMiniCPM body."}}],` +
			`"ocr":{"image_width":1240,"image_height":1754,"blocks":[` +
			`{"order":0,"label":"doc_title","bbox":[100,80,800,150],"content":"MiniCPM Title","status":"ok"},` +
			`{"order":1,"label":"text","bbox":[100,200,1000,260],"content":"MiniCPM body.","status":"ok"}]}}]}`))
	}))
}

// A tenant model UUID picked as the PDF parser runs a MiniCPM-OCR job and
// yields structured PDF items instead of falling through to the image2text
// VLM path. The model is found the way that path finds its own: parse_method
// first, then layout_recognizer.
func TestDispatch_PDFMiniCPMOCR_ModelUUID(t *testing.T) {
	server := minicpmOCRTestServer(t)
	defer server.Close()

	for name, pdf := range map[string]map[string]string{
		"parse_method":      {"parse_method": minicpmOCRTestModelID},
		"layout_recognizer": {"layout_recognizer": minicpmOCRTestModelID},
		"parse_method beside a built-in layout_recognizer":    {"parse_method": minicpmOCRTestModelID, "layout_recognizer": "deepdoc"},
		"parse_method beside another layout_recognizer model": {"parse_method": minicpmOCRTestModelID, "layout_recognizer": "0f9e8d7c6b5a49382716051423324150"},
	} {
		t.Run(name, func(t *testing.T) {
			// The team saved the model the setup names by its ID, served by
			// the fixture with its own credential.
			b := newBench(t)
			b.addProvider(benchProvider{name: "MiniCPM-OCR", key: minicpmOCRKey, baseURL: server.URL + "/v1"},
				benchModel{id: minicpmOCRTestModelID, name: "MiniCPM-OCR-1.0", types: entity.ModelTypeOCR})

			setups := defaultSetups()
			for field, value := range pdf {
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
			requireJSONText(t, out, "MiniCPM Title")
			requireJSONText(t, out, "MiniCPM body.")
			// The document is read by the team's model the ID names.
			askedToRead(t, b, "/v1/call/ocr", minicpmOCRTestModelID)
		})
	}
}

func TestIsMiniCPMOCRModelSelector(t *testing.T) {
	b := newBench(t)
	b.addProvider(benchProvider{name: "MiniCPM-OCR"},
		benchModel{id: minicpmOCRTestModelID, name: "MiniCPM-OCR-1.0", types: entity.ModelTypeOCR})
	b.addProvider(benchProvider{name: "PaddleOCR.local"},
		benchModel{id: paddleOCRTestModelID, name: "PaddleOCR-VL-1.6", types: entity.ModelTypeOCR})

	for _, tc := range []struct {
		selector string
		want     bool
	}{
		{"MiniCPM-OCR-1.0@default@MiniCPM-OCR", true},
		{"MiniCPM-OCR-1.0@MiniCPM-OCR", true},
		{"PaddleOCR-VL-1.6@default@PaddleOCR", false},
		// A bare model ID names the team's saved model, and is resolved within
		// the team to tell.
		{minicpmOCRTestModelID, true},
		{paddleOCRTestModelID, false},
	} {
		if got := isMiniCPMOCRModelSelector(t.Context(), b.db, benchTenant, tc.selector); got != tc.want {
			t.Errorf("selector %q: got %v, want %v", tc.selector, got, tc.want)
		}
	}
	// With no store there is nothing to resolve a bare ID within.
	if isMiniCPMOCRModelSelector(t.Context(), nil, benchTenant, minicpmOCRTestModelID) {
		t.Error("a bare model ID was resolved without a store")
	}
}

func TestDispatchMiniCPMOCRPDFRejectsOtherDrivers(t *testing.T) {
	// The selector names a model another provider serves.
	b := newBench(t)
	b.addProvider(benchProvider{name: "PaddleOCR.local"},
		benchModel{name: "PaddleOCR-VL-1.6", types: entity.ModelTypeOCR})

	_, err := dispatchMiniCPMOCRPDF(t.Context(), b.db, "sample.pdf", []byte("%PDF-1.4"), benchTenant, "PaddleOCR-VL-1.6@default@PaddleOCR.local")
	if err == nil || !strings.Contains(err.Error(), "requires a MiniCPM-OCR OCR model") {
		t.Fatalf("err=%v", err)
	}
	if _, err = dispatchMiniCPMOCRPDF(t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"), "", "model"); err == nil || !strings.Contains(err.Error(), "requires tenant_id") {
		t.Fatalf("missing tenant err=%v", err)
	}
}
