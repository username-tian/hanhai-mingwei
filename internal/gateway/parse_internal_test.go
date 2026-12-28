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

package gateway

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// parseArchive is an archive with the markdown of a document in it, as a
// MinerU service or the hosted site answers with.
func parseArchive(t *testing.T, markdown string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	part, err := writer.Create("full.md")
	if err != nil {
		t.Fatalf("create the markdown in an archive: %v", err)
	}
	if _, err = part.Write([]byte(markdown)); err != nil {
		t.Fatalf("write the markdown: %v", err)
	}
	if err = writer.Close(); err != nil {
		t.Fatalf("close the archive: %v", err)
	}
	return buffer.Bytes()
}

// The hosted site is told by its address, which no test can be given, so its
// branch of the parse is made where the decision has been taken: the document
// is submitted to the batch API, proved with the instance's token, and the
// result is waited for and fetched, as it was where the main service made
// these requests itself.
func TestParseMinerUWithTheCloudAPI(t *testing.T) {
	archive := parseArchive(t, "# Cloud\n")
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/file-urls/batch":
			if r.Header.Get("Authorization") != "Bearer a-cloud-token-that-opens-nothing" {
				t.Errorf("the batch was created as %q, want the instance's token", r.Header.Get("Authorization"))
			}
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok","data":{"batch_id":"batch-1","file_urls":["`+server.URL+`/upload"]}}`)
		case r.Method == http.MethodPut && r.URL.Path == "/upload":
			body, _ := io.ReadAll(r.Body)
			if string(body) != "%PDF-1.4\n" {
				t.Errorf("the document submitted = %q", body)
			}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/extract-results/batch/batch-1":
			_, _ = io.WriteString(w, `{"code":0,"data":{"extract_result":[{"state":"done","full_zip_url":"`+server.URL+`/zip"}]}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/zip":
			_, _ = w.Write(archive)
		default:
			t.Errorf("the site was asked for %s %s, which is not the batch API", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	token := "a-cloud-token-that-opens-nothing"
	target := &modelconfig.Target{ProviderName: "MinerU.Net", ModelName: "MinerU-model", APIConfig: &models.APIConfig{ApiKey: &token}}
	document := &protocol.ParseDocument{
		FileName: "doc.pdf", Content: []byte("%PDF-1.4\n"), Backend: "vlm-http-client", ParseMethod: "ocr", Language: "ch",
		FormulaEnable: true, TableEnable: true,
	}
	detail := map[string]any{}
	parsed, err := parseMinerUWith(t.Context(), protocol.ParseModeCloud, document, server.URL, target, detail)
	if err != nil {
		t.Fatalf("the cloud parse: %v", err)
	}
	if parsed.Mode != protocol.ParseModeCloud || !bytes.Equal(parsed.Zip, archive) || !strings.Contains(parsed.Markdown, "Cloud") {
		t.Fatalf("the parsed document = mode %q, %d bytes of archive, markdown %q; want the site's archive and its markdown", parsed.Mode, len(parsed.Zip), parsed.Markdown)
	}
	if detail["parse_mode"] != protocol.ParseModeCloud {
		t.Errorf("the record's parse_mode = %v, want the %s API", detail["parse_mode"], protocol.ParseModeCloud)
	}
}

// What the hosted site and MinerU 4 cannot be asked to do is refused before
// anything is sent, as the gateway's own refusal.
func TestParseMinerURefusesWhatTheAPICannotMake(t *testing.T) {
	target := &modelconfig.Target{ProviderName: "MinerU", ModelName: "MinerU-model", APIConfig: &models.APIConfig{}}
	for name, tc := range map[string]struct {
		mode     string
		document protocol.ParseDocument
	}{
		"the cloud, asked to leave formulas out": {protocol.ParseModeCloud, protocol.ParseDocument{FormulaEnable: false, TableEnable: true}},
		"the cloud, asked to leave tables out":   {protocol.ParseModeCloud, protocol.ParseDocument{FormulaEnable: true, TableEnable: false}},
		"V1, asked to leave formulas out":        {protocol.ParseModeV1, protocol.ParseDocument{FormulaEnable: false, TableEnable: true}},
		"V1, named an engine it has no use for":  {protocol.ParseModeV1, protocol.ParseDocument{FormulaEnable: true, TableEnable: true, Backend: "an-engine-nobody-has"}},
		"the cloud, named an engine it has no use for": {protocol.ParseModeCloud, protocol.ParseDocument{
			FormulaEnable: true, TableEnable: true, Backend: "an-engine-nobody-has"}},
	} {
		t.Run(name, func(t *testing.T) {
			// An address nothing listens on: were anything sent, the parse
			// would fail to reach it instead of being refused.
			_, err := parseMinerUWith(t.Context(), tc.mode, &tc.document, "http://127.0.0.1:1", target, map[string]any{})
			var refusal *Error
			if !errors.As(err, &refusal) || refusal.Code != CodeBadRequest {
				t.Fatalf("the parse = %v, want the gateway's bad_request", err)
			}
		})
	}
}

// What a /file_parse service answers a request it rejects is said with the
// status it rejected it with, and a page of HTML in its place is not quoted:
// it says the address is a site's front end and not its API.
func TestParseMinerUFileParseFailureCarriesTheStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		body     string
		want     string
		rejected bool
	}{
		"a rejection":      {http.StatusRequestEntityTooLarge, `{"code":413,"msg":"too large"}`, "too large", true},
		"a page of HTML":   {http.StatusNotFound, "<!doctype html><html>Not the API</html>", "HTML error page; the MinerU base URL is not an API endpoint", true},
		"a server failure": {http.StatusInternalServerError, `boom`, "boom", false},
		"an empty answer":  {http.StatusOK, ``, "empty response", false},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			card := `{"mineru_api_token":"a-token-that-opens-nothing"}`
			target := &modelconfig.Target{ProviderName: "MinerU", ModelName: "MinerU-model", APIConfig: &models.APIConfig{ApiKey: &card}}
			_, err := parseMinerUWith(t.Context(), protocol.ParseModeFileParse,
				&protocol.ParseDocument{FileName: "doc.pdf", Content: []byte("%PDF"), FormulaEnable: true, TableEnable: true},
				server.URL, target, map[string]any{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the parse of a %d answer = %v, want it to say %q", tc.status, err, tc.want)
			}
			if models.IsRequestRejected(err) != tc.rejected {
				t.Errorf("IsRequestRejected(%v) = %v, want %v: a rejected request is told from a service that failed", err, !tc.rejected, tc.rejected)
			}
		})
	}
}
