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
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
)

// A document parse the gateway runs, over the wire. MinerU is the provider
// whose parser is a decision: which of its three APIs is asked is settled by
// the instance's address and by what the service says of itself when it is
// asked with its credential, neither of which the caller has.

// parseZip is an archive with one file in it, as a MinerU service answers with.
func parseZip(t *testing.T, name, body string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	part, err := writer.Create(name)
	if err != nil {
		t.Fatalf("create %s in an archive: %v", name, err)
	}
	if _, err = part.Write([]byte(body)); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if err = writer.Close(); err != nil {
		t.Fatalf("close the archive: %v", err)
	}
	return buffer.Bytes()
}

// minerUThatSpeaksFileParse is a MinerU 3 service: no /v1 API, and a
// /file_parse that answers with archive.
func minerUThatSpeaksFileParse(archive []byte) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/file_parse":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}
}

var minerUDocument = protocol.ParseDocument{
	FileName: "report.pdf", Content: document, Language: "ch", FormulaEnable: true, TableEnable: true,
}

func parse(t *testing.T, b *relayBench, user string, ref string, document protocol.ParseDocument) (protocol.ParsedDocument, error) {
	t.Helper()
	parsed, _, err := b.client.ParseDocument(t.Context(), asRelayUser(user), protocol.RefTarget(ref, "ocr"), document)
	return parsed, err
}

// A service that answers nothing at /v1 is MinerU 3's. The document goes to
// its /file_parse in the form the caller's settings shape, proved with the
// instance's token, and the archive it answers with is the caller's whole.
func TestParseDocumentAsksTheFileParseAPI(t *testing.T) {
	b := newRelayBench(t)
	archive := parseZip(t, "full.md", "# Report\n")
	b.instance.Answer(minerUThatSpeaksFileParse(archive))
	events := captureEvents(t)

	parsed, err := parse(t, b, wireUser, "model-mineru", minerUDocument)
	if err != nil {
		t.Fatalf("the parse: %v", err)
	}
	if parsed.Mode != protocol.ParseModeFileParse || !bytes.Equal(parsed.Zip, archive) || parsed.Markdown != "" {
		t.Fatalf("the parsed document = mode %q, %d bytes of archive, markdown %q; want the %s archive whole", parsed.Mode, len(parsed.Zip), parsed.Markdown, protocol.ParseModeFileParse)
	}

	asked := b.instance.asked()
	if len(asked) != 2 {
		t.Fatalf("the service was asked for %d requests, want its health and the document: %+v", len(asked), asked)
	}
	health, sent := asked[0], asked[1]
	if health.Method != http.MethodGet || health.Target != "/v1/health" {
		t.Errorf("the first request was %s %s, want the health probe", health.Method, health.Target)
	}
	if health.Header.Get("Authorization") != "Bearer "+minerUToken {
		t.Errorf("the probe was made as %q, want the instance's token", health.Header.Get("Authorization"))
	}
	if sent.Method != http.MethodPost || sent.Target != "/file_parse" {
		t.Fatalf("the document was sent as %s %s, want POST /file_parse", sent.Method, sent.Target)
	}
	if sent.Header.Get("Authorization") != "Bearer "+minerUToken {
		t.Errorf("the document was sent as %q, want the instance's token", sent.Header.Get("Authorization"))
	}
	for field, want := range map[string]string{
		"backend": "pipeline", "parse_method": "auto", "lang_list": "ch",
		"formula_enable": "true", "table_enable": "true",
		"return_md": "true", "return_content_list": "true", "response_format_zip": "true",
	} {
		if got := formField(t, sent, field); got != want {
			t.Errorf("the form's %s = %q, want %q", field, got, want)
		}
	}
	if files := formField(t, sent, "files"); files != string(document) {
		t.Errorf("the document sent is %d bytes, want the %d the caller sent", len(files), len(document))
	}

	want := entity.ModelUsage{
		TenantID: wireTeam, UserID: wireUser, ModelID: "model-mineru", ModelName: "MinerU-model",
		ProviderName: "MinerU", ModelType: "parse_file", Succeeded: true, Calls: 1,
	}
	if rows := b.usageRows(t); len(rows) != 1 || counted(rows[0]) != want {
		t.Fatalf("the usage rows = %+v, want %+v", rows, want)
	}
	var recorded *audit.Event
	for i := range *events {
		if (*events)[i].Operation == "model.parse_file" {
			recorded = &(*events)[i]
		}
	}
	if recorded == nil {
		t.Fatalf("no document parse was recorded among %+v", events)
	}
	var detail map[string]any
	if err := json.Unmarshal(recorded.Detail, &detail); err != nil {
		t.Fatalf("read the record's detail %s: %v", recorded.Detail, err)
	}
	if detail["parse_mode"] != protocol.ParseModeFileParse || detail["succeeded"] != true {
		t.Errorf("the record's detail = %v, want the file_parse API and a parse that succeeded", detail)
	}
}

// A service that says it speaks MinerU 4's API is asked that way: the document
// is uploaded, a parse job is made for it and its output is fetched, and the
// /file_parse of MinerU 3 is never asked.
func TestParseDocumentAsksTheV1API(t *testing.T) {
	b := newRelayBench(t)
	archive := parseZip(t, "full.md", "# Report\n")
	markdown := "# Report\n"
	b.instance.Answer(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
			_, _ = io.WriteString(w, `{"version":"4.0.12"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/uploads":
			if r.Header.Get("Authorization") != "Bearer "+minerUToken {
				t.Errorf("the upload was created as %q, want the instance's token", r.Header.Get("Authorization"))
			}
			_, _ = io.WriteString(w, `{"id":"upload-1","status":"completed","file":{"id":"file-1"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/parse/jobs":
			_, _ = io.WriteString(w, `{"job_id":"job-1","status":"completed","files":[{"status":"completed","output_files":{"zip":{"file_id":"art-zip"},"markdown":{"file_id":"art-md"}}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/files/art-zip/content":
			_, _ = w.Write(archive)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/files/art-md/content":
			_, _ = io.WriteString(w, markdown)
		default:
			t.Errorf("the service was asked for %s %s, which is not the V1 API", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})

	parsed, err := parse(t, b, wireUser, "model-mineru", minerUDocument)
	if err != nil {
		t.Fatalf("the parse: %v", err)
	}
	if parsed.Mode != protocol.ParseModeV1 || parsed.Markdown != markdown || !bytes.Equal(parsed.Zip, archive) {
		t.Fatalf("the parsed document = mode %q, markdown %q, %d bytes of archive; want the %s API's answer", parsed.Mode, parsed.Markdown, len(parsed.Zip), protocol.ParseModeV1)
	}
	for _, sent := range b.instance.asked() {
		if sent.Method == http.MethodPost && sent.Target == "/v1/parse/jobs" && !strings.Contains(string(sent.Body), `"file_id":"file-1"`) {
			t.Errorf("the parse job was made for %s, want the uploaded file", sent.Body)
		}
	}
}

// What the caller's document settings ask has to be something the API can do.
// MinerU 4's job request has no switch for leaving formulas or tables out, so
// a document that asks it is refused once the service has said it speaks that
// API, before anything is uploaded. The refusal is the gateway's own: another
// instance of the same model would be asked the same way.
func TestParseDocumentRefusesAChoiceTheAPICannotMake(t *testing.T) {
	b := newRelayBench(t)
	b.instance.Answer(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/health" {
			_, _ = io.WriteString(w, `{"version":"4.0.12"}`)
			return
		}
		t.Errorf("the service was asked for %s %s after the request was refused", r.Method, r.URL.RequestURI())
		http.NotFound(w, r)
	})
	document := minerUDocument
	document.FormulaEnable = false

	_, err := parse(t, b, wireUser, "model-mineru", document)
	if !refusedWith(t, err, protocol.CodeBadRequest) {
		t.Fatalf("a parse that asks the V1 API to leave formulas out = %v, want bad_request", err)
	}
	if failure := client.AsError(err); !strings.Contains(failure.Message, "does not support disabling formula or table extraction") {
		t.Errorf("the refusal says %q, want it to name the choice the API cannot make", failure.Message)
	}
	// The service said what it is; the caller is told why nothing more was
	// asked of it, and that is all that happened.
	if asked := b.instance.asked(); len(asked) != 1 || asked[0].Target != "/v1/health" {
		t.Fatalf("the service was asked for %+v, want its health alone", asked)
	}
	var calls int64
	for _, row := range b.usageRows(t) {
		calls += row.Calls
	}
	if calls != 1 {
		t.Errorf("the usage counts %d calls, want one: the probe was made and the parse it decided on was refused", calls)
	}
}

// Only MinerU's parser is run by the gateway. A model of another provider is
// refused by name, before the provider is asked anything and before anything
// is counted.
func TestParseDocumentRefusesAModelThatIsNotMinerU(t *testing.T) {
	b := newRelayBench(t)
	for ref, modelType := range map[string]string{"model-relay": "chat", "model-somark": "ocr", "model-unlimited": "ocr"} {
		_, _, err := b.client.ParseDocument(t.Context(), asRelayUser(wireUser), protocol.RefTarget(ref, modelType), minerUDocument)
		if !refusedWith(t, err, protocol.CodeBadRequest) {
			t.Fatalf("a parse with %s = %v, want bad_request", ref, err)
		}
	}
	if asked := b.instance.asked(); len(asked) != 0 {
		t.Fatalf("the provider was asked for %d requests, want none", len(asked))
	}
	if rows := b.usageRows(t); len(rows) != 0 {
		t.Fatalf("the usage rows = %+v, want none", rows)
	}
}

// A document parse is held to what any call is. A user who is not on the
// model's allow list is refused, and so is a team whose quota is used up,
// before the provider is asked anything.
func TestParseDocumentIsHeldToWhatACallIs(t *testing.T) {
	b := newRelayBench(t)
	b.instance.Answer(minerUThatSpeaksFileParse(parseZip(t, "full.md", "# Report\n")))
	rows := []any{
		&entity.TenantModel{ID: "model-mineru-listed", ProviderID: "provider-mineru", InstanceID: "instance-mineru", ModelName: "MinerU-listed",
			ModelType: int(entity.ModelTypeOCR), Status: "active", Extra: "{}"},
		&entity.ModelAllowedUser{ID: "allow-mineru", ModelID: "model-mineru-listed", UserID: wireOwner},
	}
	for _, row := range rows {
		if err := b.db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	if _, err := parse(t, b, wireUser, "model-mineru-listed", minerUDocument); !errors.Is(err, gateway.ErrModelNotAllowed) {
		t.Fatalf("a parse by a user off the allow list = %v, want ErrModelNotAllowed", err)
	}

	// One parse a day for the whole team, on every model. The owner is not
	// held by the list, and the team's one parse is the owner's; the next is
	// over the quota.
	if err := gateway.New(b.db).SetQuota(t.Context(), &entity.ModelQuota{TenantID: wireTeam, Period: entity.QuotaPeriodDay, MaxCalls: 1}); err != nil {
		t.Fatalf("set a quota: %v", err)
	}
	if _, err := parse(t, b, wireOwner, "model-mineru-listed", minerUDocument); err != nil {
		t.Fatalf("the owner's parse: %v", err)
	}
	if _, err := parse(t, b, wireOwner, "model-mineru-listed", minerUDocument); !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("a parse past the quota = %v, want ErrQuotaExceeded", err)
	}
	// The one parse made asked the service what it is and sent it the
	// document. The refused ones asked nothing.
	if asked := b.instance.asked(); len(asked) != 2 {
		t.Fatalf("the provider was asked for %d requests, want the health and the one parse the quota allowed", len(asked))
	}
	var calls int64
	for _, row := range b.usageRows(t) {
		calls += row.Calls
	}
	if calls != 1 {
		t.Fatalf("the usage counts %d calls, want 1: a refused parse is not a call", calls)
	}
}

// What the provider answers a request the gateway makes is the caller's, as it
// is for a relay: a request the provider rejects carries the status it was
// rejected with, which is what tells a caller that asking again would come to
// the same, and it is recorded as a call that failed.
func TestParseDocumentPassesAProvidersFailureThrough(t *testing.T) {
	for status, rejected := range map[int]bool{http.StatusBadRequest: true, http.StatusInternalServerError: false} {
		b := newRelayBench(t)
		b.instance.Answer(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/v1/health" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"code":`+strconv.Itoa(status)+`,"msg":"the document cannot be read"}`)
		})

		_, err := parse(t, b, wireUser, "model-mineru", minerUDocument)
		failure := client.AsError(err)
		if failure == nil || failure.Code != protocol.CodeProviderError || failure.Status != status {
			t.Fatalf("a parse the provider answered %d = %+v, want provider_error with that status", status, err)
		}
		if models.IsRequestRejected(err) != rejected {
			t.Errorf("a parse the provider answered %d: IsRequestRejected = %v, want %v", status, !rejected, rejected)
		}
		rows := b.usageRows(t)
		if len(rows) != 1 || rows[0].Succeeded || rows[0].ModelType != "parse_file" {
			t.Fatalf("the usage rows = %+v, want one parse_file call that failed", rows)
		}
	}
}

// The parse is made through the client's driver too, for the code that holds
// one, and says in its error what it was that failed.
func TestParseDocumentIsMadeThroughTheClientsDriver(t *testing.T) {
	b := newRelayBench(t)
	archive := parseZip(t, "full.md", "# Report\n")
	b.instance.Answer(minerUThatSpeaksFileParse(archive))
	driver := b.driver(t, wireUser, "model-mineru")
	parsed, err := driver.ParseDocument(t.Context(), minerUDocument)
	if err != nil || parsed.Mode != protocol.ParseModeFileParse || !bytes.Equal(parsed.Zip, archive) {
		t.Fatalf("the driver's parse = (%+v, %v), want the archive", parsed, err)
	}

	// A model whose parser the gateway does not run is refused, and the error
	// says what was being made of it.
	_, err = b.driver(t, wireUser, "model-somark").ParseDocument(t.Context(), minerUDocument)
	if failure := client.AsError(err); failure == nil || failure.Code != protocol.CodeBadRequest || !strings.HasPrefix(err.Error(), "parser: MinerU: ") {
		t.Fatalf("a parse that is refused through the driver = %v, want the parser's own account of it", err)
	}
}

// driver is the client's driver of a model of the bench, as the main service
// is handed one.
func (b *relayBench) driver(t *testing.T, user, modelID string) *client.Driver {
	t.Helper()
	target := protocol.RefTarget(modelID, "ocr")
	resolved, err := b.client.Resolve(t.Context(), asRelayUser(user), target)
	if err != nil {
		t.Fatalf("resolve %s: %v", modelID, err)
	}
	return b.client.NewDriver(asRelayUser(user), target, resolved)
}
