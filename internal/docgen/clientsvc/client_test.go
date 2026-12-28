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

package clientsvc_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
)

// content is a compose body as a test sends it.
var content = json.RawMessage(`{"theme":"navy","slides":[{"title":"A","bullets":["x"]}]}`)

// navy is the look a compose is asked for.
func navy() *clientsvc.Style {
	return &clientsvc.Style{Theme: "navy"}
}

func TestClientSpeaksTheServiceRoutes(t *testing.T) {
	service := clientsvctest.Start(t)
	client := clientsvc.Default()

	// The prompt sets are the service's answer, read as it is written.
	sets, err := client.PromptSets(t.Context())
	if err != nil {
		t.Fatalf("PromptSets: %v", err)
	}
	if sets.ServiceVersion != "0.1.0" || sets.PageMarker != "--page--" || len(sets.Sets) != 4 {
		t.Fatalf("the prompt sets read as version %q, marker %q, %d sets", sets.ServiceVersion, sets.PageMarker, len(sets.Sets))
	}
	template, ok := sets.Set(clientsvc.PromptTemplateSlides)
	if !ok || template.Output != "json" || template.Endpoint != "/v1/compose" || template.Field != "content" {
		t.Fatalf("template-slides read as %+v", template)
	}
	if strings.Join(template.Placeholders, ",") != "topic,audience,pages,requirements" || len(template.Messages) != 2 ||
		template.Messages[0].Role != "system" || template.Messages[1].Role != "user" ||
		!strings.Contains(template.Messages[1].Content, "{{topic}}") {
		t.Fatalf("template-slides asks for %v with messages %+v", template.Placeholders, template.Messages)
	}
	free, _ := sets.Set(clientsvc.PromptFreeSlides)
	if free.Output != "html" || free.Endpoint != "/v1/sanitize" || free.Field != "html" ||
		!strings.Contains(free.Messages[0].Content, `<section class="page"`) {
		t.Fatalf("free-slides read as %+v", free)
	}
	if sets.DesignSystem.Themes[0] != "navy" || len(sets.DesignSystem.CSS) != 2 || sets.DesignSystem.CSS["slides"] == "" {
		t.Fatalf("the design system read as %+v", sets.DesignSystem)
	}

	composed, err := client.Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides, Style: navy()})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if composed.HTML == "" || len(composed.Pages) != 1 || composed.Pages[0].Index != 1 || composed.Decisions[0].Page != 1 || composed.Recovered.Theme != "navy" {
		t.Fatalf("Compose answered %+v", composed)
	}
	compose := service.RequestsFor("/v1/compose")[0].JSON(t)
	for name, want := range map[string]any{"kind": clientsvc.KindSlides} {
		if compose[name] != want {
			t.Errorf("compose sent %s = %v, want %v", name, compose[name], want)
		}
	}
	if style, _ := compose["style"].(map[string]any); style["theme"] != "navy" {
		t.Errorf("compose sent style = %v, want the style object", compose["style"])
	}
	if sent, _ := compose["content"].(map[string]any); sent == nil || sent["theme"] != "navy" {
		t.Errorf("compose sent content = %v, want the content as it is", compose["content"])
	}
	// What was not set was not sent: the contract's optional fields are
	// absent, not null.
	for _, absent := range []string{"layout_hints", "cover", "toc", "header_footer", "pages"} {
		if _, sent := compose[absent]; sent {
			t.Errorf("compose sent %s although it was not set", absent)
		}
	}
	// A page count the request asked for goes with the content: the service
	// then adds no contents page of its own, and says when the deck comes out
	// with another number of pages.
	if _, err = client.Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides, Pages: 10}); err != nil {
		t.Fatalf("Compose with a page count: %v", err)
	}
	if asked := service.RequestsFor("/v1/compose")[1].JSON(t); asked["pages"] != float64(10) {
		t.Errorf("compose sent pages = %v, want 10", asked["pages"])
	}
	// The string a model answered is content too, and what it said of its
	// own answer comes back.
	answered, err := os.ReadFile("../testdata/deck-fenced.txt")
	if err != nil {
		t.Fatalf("read the prototype's answer: %v", err)
	}
	asString := json.RawMessage(strconv.Quote(string(answered)))
	composed, err = client.Compose(t.Context(), clientsvc.ComposeRequest{Content: asString, Kind: clientsvc.KindSlides})
	if err != nil || composed.Recovered.Theme != "navy" {
		t.Fatalf("Compose of a model's answer = %+v, %v", composed, err)
	}

	sanitized, err := client.Sanitize(t.Context(), `<html><body><section class="page"><h2>标题</h2><p>正文</p></section></body></html>`)
	if err != nil || sanitized.Pages != 1 || sanitized.Removed == nil || sanitized.Repaired == nil {
		t.Fatalf("Sanitize = %+v, %v", sanitized, err)
	}
	if body := service.RequestsFor("/v1/sanitize")[0].JSON(t); len(body) != 1 || body["html"] == "" {
		t.Errorf("sanitize sent %v, want only html", body)
	}

	rendered, err := client.Render(t.Context(), clientsvc.RenderRequest{HTML: composed.HTML, Formats: []string{clientsvc.FormatPPTXImages, clientsvc.FormatPDF}, Screenshot: boolPointer(true)})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(rendered.Pages) != 3 {
		t.Errorf("Render returned %d page screenshots, want the 3 of the manifest", len(rendered.Pages))
	}
	for _, format := range []string{clientsvc.FormatPPTXImages, clientsvc.FormatPDF} {
		if !bytes.Equal(rendered.Files[format], clientsvctest.FileBytes(format)) {
			t.Errorf("Render returned %s file %q, want the service's %q", format, rendered.Files[format], clientsvctest.FileBytes(format))
		}
	}
	manifest := rendered.Manifest
	if manifest.Kind != clientsvc.KindSlides || manifest.PageSize.Width != 1280 || manifest.PageSize.Height != 720 ||
		manifest.Thresholds.CharLimit != 220 || manifest.ServiceVersion != "0.1.0" || !manifest.Health.OK {
		t.Errorf("the manifest came back as %+v", manifest)
	}
	if len(manifest.Pages) != 3 || manifest.Pages[2].Index != 3 || manifest.Pages[2].File == nil || *manifest.Pages[2].File != "pages/003.png" {
		t.Errorf("the pages are not numbered and filed as the contract says: %+v", manifest.Pages)
	}
	render := service.RequestsFor("/v1/render")[0].JSON(t)
	if render["screenshot"] != true || render["formats"].([]any)[0] != clientsvc.FormatPPTXImages {
		t.Errorf("render sent %v, want the formats and the screenshot flag", render)
	}
	if _, sent := render["dpi"]; sent {
		t.Error("render sent dpi although it was not set")
	}

	// /healthz is asked without the token, and is answered by a client that
	// has none.
	bare := clientsvc.New(clientsvc.Options{BaseURL: service.URL()})
	status, err := bare.Health(t.Context())
	if err != nil || !status.OK || status.Version != "0.1.0" {
		t.Fatalf("Health without a token = %+v, %v", status, err)
	}

	// Each route was asked the way its contract says, and nothing else was
	// asked; every request but /healthz carried the shared secret.
	var routes []string
	for _, request := range service.Requests() {
		routes = append(routes, request.Method+" "+request.Path)
		if request.Path == "/healthz" {
			if request.Auth != "" {
				t.Errorf("healthz carried %q", request.Auth)
			}
		} else if request.Auth != "Bearer "+service.Token() {
			t.Errorf("%s carried %q", request.Method+" "+request.Path, request.Auth)
		}
	}
	want := []string{"GET /v1/prompt-sets", "POST /v1/compose", "POST /v1/compose", "POST /v1/compose", "POST /v1/sanitize", "POST /v1/render", "GET /healthz"}
	if strings.Join(routes, ",") != strings.Join(want, ",") {
		t.Errorf("the service was asked for %v, want %v", routes, want)
	}
}

func TestRenderScreenshotDecodesAndFollowsPageOrder(t *testing.T) {
	service := clientsvctest.Start(t)
	// Without screenshots a page has no file, and the answer holds no image.
	rendered, err := clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatDOCX}, Screenshot: boolPointer(false)})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(rendered.Pages) != 3 {
		t.Fatalf("Render returned %d pages, want the 3 of the manifest", len(rendered.Pages))
	}
	for i, page := range rendered.Pages {
		if page != nil || rendered.Manifest.Pages[i].File != nil {
			t.Errorf("page %d has a screenshot %d bytes and file %v without screenshots", i+1, len(page), rendered.Manifest.Pages[i].File)
		}
	}
	for _, file := range rendered.Manifest.Files {
		if file.Format == "png" {
			t.Errorf("the answer lists a screenshot %s although none was asked for", file.Path)
		}
	}

	// With screenshots the image of each page is in page order. A page whose
	// capture failed has none, and the issue says so.
	pages := clientsvctest.Pages(3)
	pages[1].File = nil
	service.Unhealthy(clientsvc.Health{OK: false, Issues: []clientsvc.Issue{{Page: 2, Code: clientsvc.IssueCaptureFailed, Detail: "screenshot timed out", Severity: clientsvc.SeverityError}}}, pages)
	rendered, err = clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatDOCX}})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for i, page := range rendered.Pages {
		if i == 1 {
			if page != nil {
				t.Errorf("the page whose capture failed has a screenshot of %d bytes", len(page))
			}
			continue
		}
		image, err := png.Decode(bytes.NewReader(page))
		if err != nil {
			t.Fatalf("page %d is not a PNG: %v", i+1, err)
		}
		if image.Bounds().Dx() != 1 {
			t.Errorf("page %d is %v wide, want the service's screenshot", i+1, image.Bounds().Dx())
		}
	}
	if rendered.Manifest.Pages[2].File == nil || *rendered.Manifest.Pages[2].File != clientsvctest.PageFile(2) {
		t.Errorf("page 3's screenshot is %v", rendered.Manifest.Pages[2].File)
	}
	// The screenshot flag the caller set is the one that was sent, and unset
	// it is not sent at all.
	if body := service.RequestsFor("/v1/render")[1].JSON(t); body["screenshot"] != nil {
		t.Errorf("render sent screenshot = %v, want it left out", body["screenshot"])
	}
	if body := service.RequestsFor("/v1/render")[0].JSON(t); body["screenshot"] != false {
		t.Errorf("render sent screenshot = %v, want false", body["screenshot"])
	}
}

func TestRenderNeedsTheFileOfEveryFormatAskedFor(t *testing.T) {
	service := clientsvctest.Start(t)
	// An answer that holds the manifest and a PDF, but not the Word file that
	// was asked for: it is refused, and never read as an empty document.
	service.Answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(clientsvctest.CannedZip(clientsvc.KindSlides, clientsvc.Health{OK: true}, nil, []string{clientsvc.FormatPDF}, false))
	})
	rendered, err := clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatDOCX, clientsvc.FormatPDF}})
	var failure *clientsvc.Error
	if !errors.As(err, &failure) || failure.Code != "MISSING_FILE" || !strings.Contains(err.Error(), clientsvc.FormatDOCX) {
		t.Fatalf("Render without the docx file = (%v, %v), want the MISSING_FILE error naming docx", rendered, err)
	}

	for name, answer := range map[string][]byte{
		"not a zip":                []byte("<html>a web page</html>"),
		"a zip without a manifest": zipOf(t, map[string][]byte{"document.pptx": []byte("x")}),
		"a manifest that is not JSON": zipOf(t, map[string][]byte{
			"manifest.json": []byte("not json"),
		}),
	} {
		t.Run(name, func(t *testing.T) {
			service.Answer(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/zip")
				_, _ = w.Write(answer)
			})
			rendered, err := clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatPPTX}})
			if err == nil || rendered != nil {
				t.Fatalf("Render over %s = (%v, %v), want a failure", name, rendered, err)
			}
		})
	}
}

func TestAManifestIsReadAsTheContractWritesIt(t *testing.T) {
	// A manifest as the service writes one: a page that is a cover, one whose
	// capture failed, issues of every severity, and one for the whole
	// document, whose page is 0.
	raw := `{"kind":"document","page_size":{"width":794,"height":1123},
	 "pages":[{"index":1,"layout":"cover","title":"试点总结","cover":true,"file":"pages/001.png","width":794,"height":1123,"chars":48,"density":0.03,
	           "overflows":[],"overlaps":[],"has":{"image":false,"table":false,"chart":false,"cards":false},"empty":false,"raw_json":false,"error":null},
	          {"index":2,"layout":"flow","title":"背景","cover":false,"file":null,"width":794,"height":1123,"chars":1500,"density":1.07,
	           "overflows":[{"selector":".callout","text":"结论","by":5,"kind":"spill"}],
	           "overlaps":[{"a":"h2","b":"p","aText":"标题","bText":"正文","w":120,"h":14,"kind":"text-text"}],
	           "has":{"image":false,"table":true,"chart":false,"cards":false},"empty":false,"raw_json":true,"error":"screenshot timed out"}],
	 "health":{"ok":false,"issues":[{"page":2,"code":"OVERFLOW","detail":"\"结论\" spills 5px out of its box (.callout)","severity":"error"},
	                                {"page":2,"code":"TOO_DENSE","detail":"1500 visible characters, more than the limit of 1400","severity":"warning"},
	                                {"page":0,"code":"PAGINATED","detail":"the service split the document into 5 pages","severity":"info"}]},
	 "files":[{"format":"png","path":"pages/001.png","bytes":9000},{"format":"docx","path":"document.docx","bytes":477000}],
	 "removed":[{"page":0,"what":"tag:script","count":1}],"repaired":[{"page":2,"what":"closed:div","count":1}],"blocked":[],
	 "thresholds":{"char_limit":1400,"min_font_px":10,"empty_page_chars":20},"timings_ms":{"sanitize":1,"load":20,"total":300},"service_version":"0.1.0"}`
	service := clientsvctest.Start(t)
	service.Answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipOf(t, map[string][]byte{"manifest.json": []byte(raw), "pages/001.png": clientsvctest.PNG(), "document.docx": []byte("the docx file")}))
	})
	rendered, err := clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatDOCX}})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	manifest := rendered.Manifest
	first, second := manifest.Pages[0], manifest.Pages[1]
	if manifest.Kind != "document" || manifest.Thresholds.CharLimit != 1400 || manifest.Thresholds.MinFontPx != 10 || manifest.ServiceVersion != "0.1.0" {
		t.Errorf("the manifest read as %+v", manifest)
	}
	if !first.Cover || first.File == nil || *first.File != "pages/001.png" || first.Error != nil || first.Density != 0.03 {
		t.Errorf("page 1 read as %+v", first)
	}
	if second.File != nil || second.Error == nil || *second.Error != "screenshot timed out" || !second.RawJSON || !second.Has.Table ||
		len(second.Overflows) != 1 || second.Overflows[0].By != 5 || len(second.Overlaps) != 1 || second.Overlaps[0].AText != "标题" {
		t.Errorf("page 2 read as %+v", second)
	}
	if len(manifest.Pages) != 2 || len(rendered.Pages) != 2 || rendered.Pages[0] == nil || rendered.Pages[1] != nil {
		t.Errorf("the screenshots read as %d pages", len(rendered.Pages))
	}
	issues := manifest.Health.Issues
	if manifest.Health.OK || len(issues) != 3 || issues[2].Page != 0 || issues[1].Code != clientsvc.IssueTooDense || issues[1].Severity != clientsvc.SeverityWarning ||
		issues[2].Severity != clientsvc.SeverityInfo || issues[0].Severity != clientsvc.SeverityError {
		t.Errorf("the issues read as %+v", issues)
	}
	if len(manifest.Removed) != 1 || manifest.Removed[0].Count != 1 || manifest.Removed[0].What != "tag:script" || len(manifest.Repaired) != 1 || manifest.TimingsMS["total"] != 300 {
		t.Errorf("what the sanitizer did read as removed %+v repaired %+v, timings %v", manifest.Removed, manifest.Repaired, manifest.TimingsMS)
	}
}

func TestARefusalIsReadAsTheServiceWroteIt(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Fail(http.StatusUnprocessableEntity)
	_, err := clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: json.RawMessage(`"not a deck"`), Kind: clientsvc.KindSlides})
	var failure *clientsvc.Error
	if !errors.As(err, &failure) || !errors.Is(err, clientsvc.ErrUnusable) {
		t.Fatalf("a refusal is %T (%v), want *clientsvc.Error that matches ErrUnusable", err, err)
	}
	if failure.Status != http.StatusUnprocessableEntity || failure.Code != "CONTENT_UNUSABLE" || failure.Message == "" || string(failure.Detail) != `{"reason":"set by the test"}` {
		t.Errorf("the refusal read as %+v", failure)
	}
	if !strings.Contains(err.Error(), `{"reason":"set by the test"}`) {
		t.Errorf("the refusal as told does not carry the service's detail: %v", err)
	}
	if errors.Is(err, clientsvc.ErrBusy) || errors.Is(err, clientsvc.ErrUnavailable) {
		t.Error("content the service cannot use is neither a busy nor an unavailable service")
	}

	// What the contract refuses is refused the same way.
	service.Reset()
	_, err = clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: "spreadsheet"})
	if !errors.As(err, &failure) || failure.Status != http.StatusBadRequest || failure.Code != "INVALID_KIND" || string(failure.Detail) != `{"kind":"spreadsheet"}` {
		t.Errorf("an unknown kind is (%v), want the service's 400 INVALID_KIND", err)
	}
	_, err = clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{"xlsx"}})
	if !errors.As(err, &failure) || failure.Status != http.StatusBadRequest || failure.Code != "INVALID_FORMATS" || !strings.Contains(string(failure.Detail), `"pptx-images"`) {
		t.Errorf("an unknown format is (%v), want the service's 400 INVALID_FORMATS", err)
	}
	// Markup with no page of its own is one page; the service does not
	// refuse it.
	sanitized, err := clientsvc.Default().Sanitize(t.Context(), "<p>a page that is not marked as one</p>")
	if err != nil || sanitized.Pages != 1 {
		t.Errorf("markup with no page section = %+v, %v, want one page", sanitized, err)
	}
	_, err = clientsvc.Default().Sanitize(t.Context(), `<section class="page"><h2>never closed`)
	if !errors.As(err, &failure) || failure.Code != "TRUNCATED" || !errors.Is(err, clientsvc.ErrUnusable) {
		t.Errorf("markup cut off before the end is (%v), want the service's 422 TRUNCATED", err)
	}
}

func TestAServiceThatIsBusyIsWaitedForAndThenSaidSo(t *testing.T) {
	service := clientsvctest.Start(t)
	// A full queue answers 429 with a Retry-After: the call waits and is sent
	// again, at most three times, and then says the service is busy.
	service.Fail(http.StatusTooManyRequests)
	_, err := clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides})
	var failure *clientsvc.Error
	if !errors.As(err, &failure) || !errors.Is(err, clientsvc.ErrBusy) || failure.Code != "QUEUE_FULL" || failure.Status != http.StatusTooManyRequests {
		t.Fatalf("a full queue is (%v), want QUEUE_FULL that matches ErrBusy", err)
	}
	if asked := len(service.RequestsFor("/v1/compose")); asked != 4 {
		t.Errorf("the service was asked %d times, want the first time and three more", asked)
	}
	// The queue is free again by the second asking.
	service.Reset()
	busy := 0
	service.Answer(func(w http.ResponseWriter, _ *http.Request) {
		busy++
		if busy == 1 {
			refuseWith(w, http.StatusTooManyRequests, "QUEUE_FULL", "16 light job(s) are already waiting; retry later", map[string]any{"class": "light", "waiting": 16, "max_queue": 16})
			return
		}
		_, _ = io.WriteString(w, `{"service_version":"0.1.0","page_marker":"--page--","sets":{"template-slides":{"output":"json","endpoint":"/v1/compose","field":"content","placeholders":[],"messages":[{"role":"system","content":"Write a deck."}]}},"design_system":{"themes":[],"layouts":[],"classes":[],"css":{}}}`)
	})
	if _, err := clientsvc.Default().PromptSets(t.Context()); err != nil || busy != 2 {
		t.Fatalf("PromptSets = %v after %d askings, want it answered on the second", err, busy)
	}

	// A job that did not finish is busy too, and is not sent again at once.
	service.Answer(nil)
	service.Fail(http.StatusServiceUnavailable)
	_, err = clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatPDF}})
	if !errors.As(err, &failure) || !errors.Is(err, clientsvc.ErrBusy) || failure.Code != "JOB_TIMEOUT" || len(service.RequestsFor("/v1/render")) != 1 {
		t.Fatalf("a job that timed out is (%v), want JOB_TIMEOUT that matches ErrBusy, asked once", err)
	}
}

// The prompt sets are asked for once and kept. They are asked for again when
// the service that rendered is seen to be of another version, and after a call
// that failed.
func TestThePromptSetsAreAskedForOnceAndKept(t *testing.T) {
	service := clientsvctest.Start(t)
	client := clientsvc.Default()
	ask := func(want int) {
		t.Helper()
		if _, err := client.PromptSets(t.Context()); err != nil {
			t.Fatalf("PromptSets: %v", err)
		}
		if asked := len(service.RequestsFor("/v1/prompt-sets")); asked != want {
			t.Fatalf("the prompt sets were asked for %d times, want %d", asked, want)
		}
	}
	render := func() {
		t.Helper()
		if _, err := client.Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatPDF}}); err != nil {
			t.Fatalf("Render: %v", err)
		}
	}
	ask(1)
	ask(1)
	// A render by the service the sets came from leaves them as they are.
	render()
	ask(1)
	// The service is of another version now: what it hands out may have
	// changed with it.
	service.OfVersion("0.2.0")
	render()
	ask(2)
	// Nothing is kept of a call that failed.
	fresh := clientsvc.New(clientsvc.Options{BaseURL: service.URL(), Token: service.Token()})
	service.Down()
	if _, err := fresh.PromptSets(t.Context()); !errors.Is(err, clientsvc.ErrUnavailable) {
		t.Fatalf("with the service down: %v", err)
	}
	service.Reset()
	if _, err := fresh.PromptSets(t.Context()); err != nil || len(service.RequestsFor("/v1/prompt-sets")) != 4 {
		t.Fatalf("after a call that failed the prompt sets were asked for %d times, want four times: %v", len(service.RequestsFor("/v1/prompt-sets")), err)
	}
}

// refuseWith answers as the service refuses.
func refuseWith(w http.ResponseWriter, status int, code, message string, detail any) {
	w.Header().Set("Retry-After", "0")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "message": message, "detail": detail})
}

func TestWhatIsNotTheDocumentServiceIsUnavailable(t *testing.T) {
	// Nothing configured.
	clientsvc.Reset()
	_, err := clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides})
	if !errors.Is(err, clientsvc.ErrUnavailable) || !strings.Contains(err.Error(), "document_service.url") {
		t.Fatalf("with no service configured Compose = %v, want ErrUnavailable that names document_service.url", err)
	}

	// An address nobody listens on.
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.URL
	server.Close()
	clientsvc.Configure(address, "shared-secret")
	t.Cleanup(clientsvc.Reset)
	_, err = clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatPDF}})
	if !errors.Is(err, clientsvc.ErrUnavailable) {
		t.Fatalf("with nobody listening Render = %v, want ErrUnavailable", err)
	}

	// A service that closes the connection, and one that cannot compose an
	// answer in time.
	service := clientsvctest.Start(t)
	service.Down()
	if _, err := clientsvc.Default().Health(t.Context()); !errors.Is(err, clientsvc.ErrUnavailable) {
		t.Errorf("with the connection closed Health = %v, want ErrUnavailable", err)
	}
	impatient := clientsvc.New(clientsvc.Options{BaseURL: service.URL(), Token: service.Token(), HTTPClient: &http.Client{Timeout: 1}})
	if _, err := impatient.Health(t.Context()); !errors.Is(err, clientsvc.ErrUnavailable) || !strings.Contains(err.Error(), "in time") {
		t.Errorf("a service that does not answer in time = %v, want ErrUnavailable that says so", err)
	}
	service.Reset()

	// The wrong token, a route the service does not have, a body over its
	// limit: none of them is a document service this process can use.
	var failure *clientsvc.Error
	wrong := clientsvc.New(clientsvc.Options{BaseURL: service.URL(), Token: "not-the-secret"})
	_, err = wrong.Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides})
	if !errors.As(err, &failure) || failure.Status != http.StatusUnauthorized || !errors.Is(err, clientsvc.ErrUnavailable) || !strings.Contains(err.Error(), "document_service.token") {
		t.Errorf("a wrong secret is (%v), want the service's 401, unavailable, that names document_service.token", err)
	}
	for status, said := range map[int]string{
		http.StatusNotFound:              "not the document service",
		http.StatusMethodNotAllowed:      "not the document service",
		http.StatusRequestEntityTooLarge: "too large",
	} {
		service.Fail(status)
		_, err = clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides})
		if !errors.As(err, &failure) || failure.Status != status || !strings.Contains(err.Error(), said) {
			t.Errorf("HTTP %d is (%v), want one that says %q", status, err, said)
		}
		if status != http.StatusRequestEntityTooLarge && !errors.Is(err, clientsvc.ErrUnavailable) {
			t.Errorf("HTTP %d does not match ErrUnavailable: %v", status, err)
		}
	}
	service.Reset()
	service.Fail(http.StatusInternalServerError)
	_, err = clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides})
	if !errors.As(err, &failure) || failure.Code != "INTERNAL" || errors.Is(err, clientsvc.ErrUnavailable) || errors.Is(err, clientsvc.ErrBusy) || errors.Is(err, clientsvc.ErrUnusable) {
		t.Errorf("a service that failed is (%v), want INTERNAL that matches none of the three", err)
	}

	// Something that answers, but is not the document service.
	service.Answer(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html>a web page</html>")
	})
	_, err = clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides})
	if !errors.Is(err, clientsvc.ErrUnavailable) {
		t.Errorf("with a web page answering Compose = %v, want ErrUnavailable", err)
	}
	service.Answer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "<html>reverse proxy: 502</html>")
	})
	_, err = clientsvc.Default().Sanitize(t.Context(), "<p>x</p>")
	if !errors.Is(err, clientsvc.ErrUnavailable) {
		t.Errorf("with a proxy error answering Sanitize = %v, want ErrUnavailable", err)
	}
	// An answer to /healthz that is not the service's.
	service.Answer(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `<html>200 OK</html>`)
	})
	if _, err := clientsvc.Default().Health(t.Context()); !errors.Is(err, clientsvc.ErrUnavailable) {
		t.Errorf("with a web page answering /healthz = %v, want ErrUnavailable", err)
	}
}

func TestErrorsNameNeitherTheSecretNorTheAddress(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Fail(http.StatusBadRequest)
	_, refused := clientsvc.Default().Compose(t.Context(), clientsvc.ComposeRequest{Content: content, Kind: clientsvc.KindSlides})
	service.Down()
	_, unreachable := clientsvc.Default().Health(t.Context())
	for _, failure := range []error{refused, unreachable} {
		if failure == nil {
			t.Fatal("expected failures")
		}
		// The secret is never in an error, and neither is the address: an
		// address can carry a credential.
		if strings.Contains(failure.Error(), service.Token()) || strings.Contains(failure.Error(), service.URL()) {
			t.Errorf("an error names the secret or the address: %v", failure)
		}
	}
}

func TestACallTheCallerGaveUpOnSaysSo(t *testing.T) {
	clientsvctest.Start(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := clientsvc.Default().Render(ctx, clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatPDF}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Render on a request the caller gave up on = %v, want one that matches context.Canceled", err)
	}
	if errors.Is(err, clientsvc.ErrUnavailable) {
		t.Error("the caller giving up is not the service being unavailable")
	}
}

func TestARenderIsBounded(t *testing.T) {
	// An answer that says it unpacks to more than the process will ever read
	// is refused before anything is unpacked, however small it came over the
	// wire: zeros compress to almost nothing.
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	entry, err := archive.Create("pages/huge.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(entry, zeroReader{}, int64(clientsvc.MaxUnpackedBytes)+1); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if buffer.Len() > 8<<20 {
		t.Fatalf("the test's zip is %d bytes on the wire, want a small one", buffer.Len())
	}
	service := clientsvctest.Start(t)
	service.Answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(buffer.Bytes())
	})
	if _, err := clientsvc.Default().Render(t.Context(), clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{clientsvc.FormatPDF}}); err == nil || !strings.Contains(err.Error(), "unpacks to more than") {
		t.Fatalf("an answer over the bound = %v, want the refusal that names the bound", err)
	}
}

// zeroReader is an endless run of zeros.
type zeroReader struct{}

func (zeroReader) Read(buffer []byte) (int, error) {
	for i := range buffer {
		buffer[i] = 0
	}
	return len(buffer), nil
}

func boolPointer(value bool) *bool {
	return &value
}

func zipOf(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for name, data := range entries {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = entry.Write(data)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
