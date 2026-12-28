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

// Package clientsvctest runs a document service for a test of the main
// service.
//
// The service is an httptest server that speaks the routes of the document
// service that its client speaks, the way its contract names them (the README
// of services/document-service): /healthz needs no token and every other
// route does; errors are { code, message, detail } with the contract's codes
// and statuses, and a full queue is a 429 with a Retry-After; a render answers
// a zip holding manifest.json first, the files under their contract names and
// a screenshot per page. It lays nothing out and renders nothing: what a test
// needs of the real service's verdict it sets beforehand. Every request is
// kept for the test to read.
//
// The prompt sets are the real service's answer, kept under testdata.
//
// Only tests import this package.
package clientsvctest

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/entity/models"
)

// Request is one request as it reached the service.
type Request struct {
	Method string
	Path   string
	// Auth is the credential the request carried, as it was sent.
	Auth string
	Body []byte
}

// JSON reads the body of the request as JSON.
func (r Request) JSON(t testing.TB) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatalf("the request to %s is not a JSON object: %v (%s)", r.Path, err, r.Body)
	}
	return body
}

// verdict is what one render reports.
type verdict struct {
	kind   string
	health clientsvc.Health
	pages  []clientsvc.PageHealth
}

// Service is the document service a test runs.
type Service struct {
	server *httptest.Server
	token  string

	mu       sync.Mutex
	requests []Request
	kind     string
	health   clientsvc.Health
	pages    []clientsvc.PageHealth
	verdicts []verdict
	down     bool
	refuseTo int
	// version is what the service says it is, on /healthz and in a render's
	// manifest.
	version string
	// refusals are the failures queued for the next requests to a route.
	refusals map[string][]*clientsvc.Error
	// warnings are what the next composes answer with, one answer each.
	warnings [][]string
	// relaid is what the next renders say the service laid out differently
	// without a model, one answer each.
	relaid [][]clientsvc.Relaid
	// printed, when set, is the box of the pages every render says its files
	// were printed at, whatever the document asks for.
	printed *clientsvc.PageSize
	// answer, when set, answers every request in place of the service's own
	// answer.
	answer func(w http.ResponseWriter, r *http.Request)
}

// Start serves the document service for the length of the test and points
// this process's client at it. The client is put back when the test ends.
func Start(t testing.TB) *Service {
	t.Helper()
	service := &Service{token: common.GenerateToken()}
	service.Reset()
	service.server = httptest.NewServer(http.HandlerFunc(service.serve))
	t.Cleanup(service.server.Close)
	t.Cleanup(clientsvc.Reset)
	clientsvc.Configure(service.server.URL, service.token)
	return service
}

// URL is where the service listens.
func (s *Service) URL() string {
	return s.server.URL
}

// Token is the shared secret the service is opened with.
func (s *Service) Token() string {
	return s.token
}

// Reset puts the service back as it started: three healthy slides.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kind, s.health, s.pages = clientsvc.KindSlides, clientsvc.Health{OK: true}, Pages(3)
	s.verdicts, s.down, s.refuseTo, s.refusals, s.version = nil, false, 0, nil, clientsvctestVersion
	s.warnings, s.relaid, s.printed = nil, nil, nil
}

// Relaid makes the next render say the service laid these pages out
// differently without a model, as it does where a deck is asked to vary and
// reads as one list after another. The pages themselves are what the test
// reports them as: a test that wants a deck no longer monotonous after that
// reports layouts that are not all one. One call is one answer.
func (s *Service) Relaid(relaid ...clientsvc.Relaid) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.relaid = append(s.relaid, relaid)
}

// takeRelaid is what one render says it laid out differently.
func (s *Service) takeRelaid() []clientsvc.Relaid {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.relaid) == 0 {
		return nil
	}
	next := s.relaid[0]
	s.relaid = s.relaid[1:]
	return next
}

// PrintsAs makes renders say their files were printed with pages of this box,
// in CSS px, whatever the document asks for, until Reset: a document asked for
// A4 landscape that came out portrait is told so by the pipeline.
func (s *Service) PrintsAs(width, height int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.printed = &clientsvc.PageSize{Width: width, Height: height}
}

// printedAs is the box renders say their files were printed with; nil where
// the test set none, and the document's own is said.
func (s *Service) printedAs() *clientsvc.PageSize {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.printed
}

// Pages is the report of n healthy pages, each with a screenshot. The first
// is a cover.
func Pages(n int) []clientsvc.PageHealth {
	pages := make([]clientsvc.PageHealth, n)
	for i := range pages {
		file := PageFile(i)
		pages[i] = clientsvc.PageHealth{Index: i + 1, Layout: "bullets", Title: "第 " + strconv.Itoa(i+1) + " 页", File: &file, Width: 1280, Height: 720, Chars: 120, Density: 0.55}
		pages[i].Has.Table = i == 1
	}
	if n > 0 {
		pages[0].Cover, pages[0].Layout, pages[0].Title = true, "cover", "封面"
	}
	return pages
}

// HealthOf is what the service reports of pages, read off what it measured on
// them the way it reads it: an error for each overflow, each overlap, each
// empty page and each raw JSON text shown, and a warning for a page with more
// characters than the kind's limit. It says nothing of a page that is only
// text: a test that wants that remark writes it.
func HealthOf(kind string, pages []clientsvc.PageHealth) clientsvc.Health {
	health := clientsvc.Health{OK: true}
	limit := thresholdsOf(kind).CharLimit
	for _, page := range pages {
		add := func(code string, severity string, detail string) {
			health.Issues = append(health.Issues, clientsvc.Issue{Page: page.Index, Code: code, Detail: detail, Severity: severity})
			health.OK = health.OK && severity != clientsvc.SeverityError
		}
		for range page.Overflows {
			add(clientsvc.IssueOverflow, clientsvc.SeverityError, "text runs past its box and leaves the page")
		}
		for range page.Overlaps {
			add(clientsvc.IssueOverlap, clientsvc.SeverityError, "two text boxes cover each other")
		}
		if page.Chars > limit {
			add(clientsvc.IssueTooDense, clientsvc.SeverityWarning, strconv.Itoa(page.Chars)+" visible characters, more than the limit of "+strconv.Itoa(limit))
		}
		if page.Empty {
			add(clientsvc.IssueEmptyPage, clientsvc.SeverityError, "fewer than 20 visible characters and no image, table, chart or card")
		}
		if page.RawJSON {
			add(clientsvc.IssueRawJSON, clientsvc.SeverityError, "a text slot shows a raw object instead of text")
		}
	}
	return health
}

// PageFile is the path of a page's screenshot in a render answer, as the
// contract writes it. index is 0-based, as a slice of pages is.
func PageFile(index int) string {
	return fmt.Sprintf("pages/%03d.png", index+1)
}

// OfKind makes the renders report a document, or slides again, until Reset.
func (s *Service) OfKind(kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kind = kind
}

// OfVersion makes the service say it is of another version, on /healthz and
// in the manifest of a render, until Reset.
func (s *Service) OfVersion(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = version
}

// versionOf is what the service says it is.
func (s *Service) versionOf() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Unhealthy makes the next render report the verdict on the pages it
// renders. A render after it is healthy again, unless another verdict was
// queued.
func (s *Service) Unhealthy(health clientsvc.Health, pages []clientsvc.PageHealth) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verdicts = append(s.verdicts, verdict{kind: s.kind, health: health, pages: pages})
}

// Report makes the next render report the pages as they were measured, with
// what the service says of them. It is Unhealthy with the health read off the
// pages.
func (s *Service) Report(pages []clientsvc.PageHealth) {
	s.mu.Lock()
	kind := s.kind
	s.mu.Unlock()
	s.Unhealthy(HealthOf(kind, pages), pages)
}

// The openings of what a model is told before it plans, as the pipeline writes
// them. A model of a test tells a plan by them.
const (
	deckPlannerOpening     = "你是演示文稿策划。"
	documentPlannerOpening = "你是文档策划。"
)

// mostPlanned is the most pages a plan a test's model writes may hold.
const mostPlanned = 200

// planCount is the count of pages in the line a plan is asked for with.
var planCount = regexp.MustCompile(`(\d{1,3})\s*页`)

// PlannerOpenings is how the pipeline opens what it tells a model before it
// asks for a plan: of a deck, and of a text document.
func PlannerOpenings() (deck, document string) {
	return deckPlannerOpening, documentPlannerOpening
}

// PlanAsked says a call asks the model to plan a document before it is
// written. The pipeline asks for a plan wherever the request asks for a
// number of pages or says what the document is about. A model of a test that
// is not about the plan answers such a call with PlannedAsAsked, from nothing
// the test wrote, and keeps no note of it; one of a test that is about the
// plan answers it as the test wrote.
func PlanAsked(messages []models.Message) bool {
	if len(messages) == 0 {
		return false
	}
	system, _ := messages[0].Content.(string)
	return strings.HasPrefix(system, deckPlannerOpening) || strings.HasPrefix(system, documentPlannerOpening)
}

// PlannedAsAsked is the plan a model gives that plans as it was asked: as
// many pages as the count the ask closes with, ten where it names none, a
// cover first where the ask does not say the user wants none, and, for a
// text document, three parts.
func PlannedAsAsked(messages []models.Message) string {
	system, _ := messages[0].Content.(string)
	if strings.HasPrefix(system, documentPlannerOpening) {
		pages := make([]string, 0, 3)
		for i := 1; i <= 3; i++ {
			pages = append(pages, `{"title":"第 `+strconv.Itoa(i)+` 部分","point":"这一部分讲什么，约 800 字"}`)
		}
		return `{"pages":[` + strings.Join(pages, ",") + `]}`
	}
	count := 10
	if asked, _ := messages[len(messages)-1].Content.(string); asked != "" {
		lines := strings.Split(asked, "\n")
		if found := planCount.FindStringSubmatch(lines[len(lines)-1]); found != nil {
			if named, err := strconv.Atoi(found[1]); err == nil && named >= 1 && named <= mostPlanned {
				count = named
			}
		}
	}
	pages := make([]string, 0, count)
	for i := 1; i <= count; i++ {
		title, layout := "第 "+strconv.Itoa(i)+" 页", "bullets"
		if i == 1 && !strings.Contains(system, "用户不要封面") {
			title, layout = "封面", "cover"
		}
		pages = append(pages, `{"title":"`+title+`","layout":"`+layout+`","point":"这一页讲什么"}`)
	}
	return `{"pages":[` + strings.Join(pages, ",") + `]}`
}

// Refusal is one of the service's errors, with the status the contract gives
// its code.
func Refusal(code, message string, detail any) *clientsvc.Error {
	return refused(code, message, detail)
}

// Refuse makes the next request to the route answer the failure, and nothing
// after it.
func (s *Service) Refuse(route string, failure *clientsvc.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refusals == nil {
		s.refusals = map[string][]*clientsvc.Error{}
	}
	s.refusals[route] = append(s.refusals[route], failure)
}

// takeRefusal is the failure queued for a request to the route, if any.
func (s *Service) takeRefusal(route string) *clientsvc.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	queued := s.refusals[route]
	if len(queued) == 0 {
		return nil
	}
	s.refusals[route] = queued[1:]
	return queued[0]
}

// Warn makes the next compose answer with what the document service says of a
// content, as its warnings; one call is one answer.
func (s *Service) Warn(warnings ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warnings = append(s.warnings, warnings)
}

// takeWarnings is what a compose is to answer with, as its warnings.
func (s *Service) takeWarnings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.warnings) == 0 {
		return []string{}
	}
	warnings := s.warnings[0]
	s.warnings = s.warnings[1:]
	return warnings
}

// Fail makes the service answer the next requests with the HTTP status and
// the error the contract gives it, until Fail is called with a status of
// zero.
func (s *Service) Fail(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuseTo = status
}

// Down makes the service close the connection on every request, until Reset.
func (s *Service) Down() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = true
}

// Answer makes the service hand every request to answer, in place of its own.
func (s *Service) Answer(answer func(w http.ResponseWriter, r *http.Request)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = answer
}

// Requests lists what the service was asked for, in order.
func (s *Service) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// RequestsFor lists the requests that asked for the path.
func (s *Service) RequestsFor(path string) []Request {
	var found []Request
	for _, request := range s.Requests() {
		if request.Path == path {
			found = append(found, request)
		}
	}
	return found
}

// The routes, and the method each is asked with.
var routeMethods = map[string]string{
	"/healthz":               http.MethodGet,
	"/stats":                 http.MethodGet,
	"/v1/prompt-sets":        http.MethodGet,
	"/v1/compose":            http.MethodPost,
	"/v1/sanitize":           http.MethodPost,
	"/v1/render":             http.MethodPost,
	"/v1/docx-from-messages": http.MethodPost,
}

// serve speaks the contract.
func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	path := strings.TrimRight(r.URL.Path, "/")
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: path, Auth: r.Header.Get("Authorization"), Body: body})
	down, refuseTo, answer := s.down, s.refuseTo, s.answer
	s.mu.Unlock()

	if answer != nil {
		answer(w, r)
		return
	}
	if down {
		// A connection that is closed before anything is answered.
		panic(http.ErrAbortHandler)
	}
	method, known := routeMethods[path]
	if !known {
		refuse(w, r, failed(http.StatusNotFound, r))
		return
	}
	if r.Method != method {
		refuse(w, r, failed(http.StatusMethodNotAllowed, r))
		return
	}
	if path != "/healthz" {
		// Every route but /healthz needs the token.
		if strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer")) != s.token {
			refuse(w, r, failed(http.StatusUnauthorized, r))
			return
		}
		if refuseTo != 0 {
			refuse(w, r, failed(refuseTo, r))
			return
		}
		if failure := s.takeRefusal(path); failure != nil {
			refuse(w, r, failure)
			return
		}
	}
	switch path {
	case "/healthz":
		s.json(w, map[string]any{"ok": true, "version": s.versionOf(), "uptime_seconds": 1})
	case "/v1/prompt-sets":
		s.promptSetsOf(w)
	case "/v1/compose":
		s.compose(w, body)
	case "/v1/sanitize":
		s.sanitize(w, body)
	case "/v1/render":
		s.render(w, body, s.nextVerdict())
	default:
		refuse(w, r, failed(http.StatusNotFound, r))
	}
}

// clientsvctestVersion is what the service says of itself.
const clientsvctestVersion = "0.1.0"

// nextVerdict is what one render reports: the verdict queued for it, or the
// healthy pages.
func (s *Service) nextVerdict() verdict {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.verdicts) == 0 {
		return verdict{kind: s.kind, health: s.health, pages: s.pages}
	}
	next := s.verdicts[0]
	s.verdicts = s.verdicts[1:]
	return next
}

// promptSets is the real service's answer to GET /v1/prompt-sets.
//
//go:embed testdata/prompt-sets.json
var promptSets []byte

// promptSetsOf hands out the real service's answer.
func (s *Service) promptSetsOf(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(promptSets)
}

// content is the content of a compose as the contract reads it.
type content struct {
	Theme   string            `json:"theme"`
	Changes string            `json:"changes"`
	Slides  []json.RawMessage `json:"slides"`
	Blocks  []json.RawMessage `json:"blocks"`
	Deck    *content          `json:"deck"`
}

func (s *Service) compose(w http.ResponseWriter, body []byte) {
	var request struct {
		Content     json.RawMessage `json:"content"`
		Kind        string          `json:"kind"`
		Style       json.RawMessage `json:"style"`
		Orientation string          `json:"orientation"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		refuse(w, nil, refused("INVALID_BODY", "request body must be a JSON object", nil))
		return
	}
	kind := request.Kind
	if kind == "" {
		kind = clientsvc.KindSlides
	}
	if kind != clientsvc.KindSlides && kind != clientsvc.KindDocument {
		refuse(w, nil, refused("INVALID_KIND", `kind must be "slides" or "document"`, map[string]any{"kind": request.Kind}))
		return
	}
	if len(request.Style) > 0 && !bytes.HasPrefix(bytes.TrimSpace(request.Style), []byte("{")) {
		refuse(w, nil, refused("INVALID_STYLE", "style must be an object", nil))
		return
	}
	what, failure := readContent(request.Content)
	if failure != nil {
		refuse(w, nil, failure)
		return
	}
	pages, noun := what.Slides, "slides"
	if kind == clientsvc.KindDocument {
		pages, noun = what.Blocks, "blocks"
	}
	if len(pages) == 0 {
		refuse(w, nil, refused("EMPTY_DOCUMENT", "content has no "+noun, nil))
		return
	}
	// One section per page, and the plan of them. A document asked for A4
	// landscape says so on itself, as the service writes the turn on the
	// document it lays out.
	turned := ""
	if kind == clientsvc.KindDocument && request.Orientation == "landscape" {
		turned = ` data-orientation="landscape"`
	}
	var out strings.Builder
	fmt.Fprintf(&out, "<!doctype html>\n<html lang=\"zh-CN\" data-kind=\"%s\"%s>\n<body>\n", kind, turned)
	plans, decisions := make([]clientsvc.PagePlan, 0, len(pages)), make([]clientsvc.Decision, 0, len(pages))
	for i, page := range pages {
		var fields struct {
			Layout string `json:"layout"`
			Title  string `json:"title"`
			Text   string `json:"text"`
		}
		_ = json.Unmarshal(page, &fields)
		layout, title := fields.Layout, fields.Title
		if layout == "" {
			layout = "bullets"
			if kind == clientsvc.KindDocument {
				layout, title = "flow", fields.Text
			}
		}
		class := "page"
		if layout == "cover" {
			class = "page cover"
		}
		fmt.Fprintf(&out, "<section class=\"%s\" data-page=\"%d\" data-layout=\"%s\" data-title=\"%s\"><div class=\"page-body\">%s</div></section>\n",
			class, i+1, layout, escape(title), escape(title))
		plans = append(plans, clientsvc.PagePlan{Index: i + 1, Layout: layout, Title: title})
		decisions = append(decisions, clientsvc.Decision{Page: i + 1, Layout: layout, Why: "按内容形状选版式"})
	}
	out.WriteString("</body>\n</html>\n")
	s.json(w, clientsvc.ComposeResult{
		HTML: out.String(), Pages: plans, Decisions: decisions, Warnings: s.takeWarnings(),
		Recovered: clientsvc.Recovered{Theme: what.Theme, Changes: what.Changes},
	})
}

// readContent reads what a compose was given: the content object, or the
// string a model answered, with the JSON taken out of its fence and its
// prose. What cannot be read is the contract's refusal.
func readContent(raw json.RawMessage) (*content, *clientsvc.Error) {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" || text == `""` {
		return nil, refused("EMPTY_CONTENT", "content is empty", nil)
	}
	if !strings.HasPrefix(text, "{") && !strings.HasPrefix(text, "[") {
		var answered string
		if json.Unmarshal(raw, &answered) != nil {
			return nil, refused("INVALID_CONTENT", "content must be an object or a JSON string", nil)
		}
		start, end := strings.Index(answered, "{"), strings.LastIndex(answered, "}")
		if start < 0 || end < start {
			return nil, unusable()
		}
		raw = json.RawMessage(answered[start : end+1])
	}
	var what content
	if json.Unmarshal(raw, &what) != nil {
		return nil, unusable()
	}
	if what.Deck != nil {
		what.Theme, what.Slides = what.Deck.Theme, what.Deck.Slides
	}
	if len(what.Slides) == 0 && len(what.Blocks) == 0 {
		return nil, refused("CONTENT_SHAPE", "content has no slides, pages or blocks array", map[string]any{"keys": []string{}})
	}
	return &what, nil
}

// unusable is the contract's refusal of a string that holds no content.
func unusable() *clientsvc.Error {
	return refused("CONTENT_UNUSABLE", "content is text but holds no complete JSON object with slides, pages or blocks",
		map[string]any{"reason": "no JSON value with the required structure found in the model answer"})
}

func (s *Service) sanitize(w http.ResponseWriter, body []byte) {
	var request struct {
		HTML *string `json:"html"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		refuse(w, nil, refused("INVALID_BODY", "request body must be a JSON object", nil))
		return
	}
	if request.HTML == nil {
		refuse(w, nil, refused("INVALID_HTML", "html must be a string", nil))
		return
	}
	html := *request.HTML
	if strings.TrimSpace(html) == "" {
		refuse(w, nil, refused("EMPTY", "html is empty", nil))
		return
	}
	// Pages are the sections that say they are pages, or the parts between
	// page markers; a blank part is dropped.
	pages, removed := strings.Count(html, "<section"), []clientsvc.Removal{}
	if pages == 0 {
		for _, part := range strings.Split(html, "--page--") {
			if strings.TrimSpace(part) == "" {
				removed = append(removed, clientsvc.Removal{What: "blank-page", Count: 1})
				continue
			}
			pages++
		}
	}
	if pages == 0 {
		refuse(w, nil, refused("EMPTY", "the markup contains no pages", nil))
		return
	}
	// Output that stops before its last page is closed is refused, for the
	// model to be asked again.
	if strings.Count(html, "<section") > strings.Count(html, "</section") {
		refuse(w, nil, refused("TRUNCATED", "the markup ends before it is complete; ask the model to output the whole document again",
			map[string]any{"page": pages, "reason": "the last page is never closed"}))
		return
	}
	s.json(w, clientsvc.SanitizeResult{HTML: html, Pages: pages, Removed: removed, Repaired: []clientsvc.Removal{}})
}

func (s *Service) render(w http.ResponseWriter, body []byte, next verdict) {
	var request struct {
		HTML       string   `json:"html"`
		Formats    []string `json:"formats"`
		Screenshot *bool    `json:"screenshot"`
		Vary       bool     `json:"vary"`
	}
	if err := json.Unmarshal(body, &request); err != nil || strings.TrimSpace(request.HTML) == "" {
		refuse(w, nil, refused("INVALID_HTML", "html must be a non-empty string", nil))
		return
	}
	for _, format := range request.Formats {
		if _, known := fileNames[format]; !known {
			refuse(w, nil, refused("INVALID_FORMATS", "unknown format "+strconv.Quote(format), map[string]any{"allowed": formatOrder}))
			return
		}
	}
	if len(request.Formats) == 0 {
		refuse(w, nil, refused("INVALID_FORMATS", "at least one format is required", map[string]any{"allowed": formatOrder}))
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="render.zip"`)
	// A document that says on itself that its pages are turned is measured
	// turned; what the test set with PrintsAs is said over that.
	turned := next.kind == clientsvc.KindDocument && turnedDocument.MatchString(request.HTML)
	box := sizeOf(next.kind)
	if turned {
		box = clientsvc.PageSize{Width: box.Height, Height: box.Width}
	}
	pages := append([]clientsvc.PageHealth(nil), next.pages...)
	if printedAs := s.printedAs(); printedAs != nil {
		box = *printedAs
		for i := range pages {
			pages[i].Width, pages[i].Height = float64(printedAs.Width), float64(printedAs.Height)
		}
	} else {
		for i := range pages {
			if turned && pages[i].Width < pages[i].Height {
				pages[i].Width, pages[i].Height = pages[i].Height, pages[i].Width
			}
		}
	}
	printed := []clientsvc.Printed{}
	for _, format := range request.Formats {
		if format == clientsvc.FormatPDF || format == clientsvc.FormatDOCX {
			pagesPrinted := 0
			if format == clientsvc.FormatPDF {
				pagesPrinted = len(pages)
			}
			printed = append(printed, clientsvc.Printed{Format: format, Pages: pagesPrinted, Width: float64(box.Width), Height: float64(box.Height)})
		}
	}
	// What the service laid out differently is said only where it was asked to
	// lay the deck out differently, as the service does nothing of it otherwise.
	var relaid []clientsvc.Relaid
	if request.Vary {
		relaid = s.takeRelaid()
	}
	_, _ = w.Write(cannedZip(rendering{version: s.versionOf(), kind: next.kind, health: next.health, pages: pages, formats: request.Formats,
		screenshot: request.Screenshot == nil || *request.Screenshot, box: box, relaid: relaid, printed: printed}))
}

// turnedDocument is a page document that asks for its pages turned to A4
// landscape, said on itself.
var turnedDocument = regexp.MustCompile(`data-orientation="landscape"`)

// refused is the contract's error for a code, with the status the contract
// gives it.
func refused(code, message string, detail any) *clientsvc.Error {
	return &clientsvc.Error{Status: statusOf(code), Code: code, Message: message, Detail: detailOf(detail)}
}

// statusOf is the status the contract gives a code.
func statusOf(code string) int {
	switch code {
	case "INVALID_BODY", "INVALID_HTML", "INVALID_FORMATS", "INVALID_KIND", "INVALID_STYLE", "INVALID_CONTENT":
		return http.StatusBadRequest
	case "UNAUTHORIZED":
		return http.StatusUnauthorized
	case "NOT_FOUND":
		return http.StatusNotFound
	case "METHOD_NOT_ALLOWED":
		return http.StatusMethodNotAllowed
	case "PAYLOAD_TOO_LARGE":
		return http.StatusRequestEntityTooLarge
	case "EMPTY", "EMPTY_CONTENT", "CONTENT_SHAPE", "CONTENT_UNUSABLE", "EMPTY_DOCUMENT", "TRUNCATED",
		"NESTED_PAGES", "PAGE_COUNT_MISMATCH", "TOO_MANY_PAGES", "TOO_MANY_MESSAGES":
		return http.StatusUnprocessableEntity
	case "QUEUE_FULL":
		return http.StatusTooManyRequests
	case "JOB_TIMEOUT", "SHUTTING_DOWN":
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

func detailOf(detail any) json.RawMessage {
	if detail == nil {
		return json.RawMessage("null")
	}
	encoded, _ := json.Marshal(detail)
	return encoded
}

// refuse answers a request with the service's error document, and the headers
// the contract sends with its status.
func refuse(w http.ResponseWriter, r *http.Request, failure *clientsvc.Error) {
	if failure == nil {
		failure = failed(http.StatusInternalServerError, r)
	}
	body, _ := json.Marshal(map[string]any{"code": failure.Code, "message": failure.Message, "detail": failure.Detail})
	switch failure.Status {
	case http.StatusUnauthorized:
		w.Header().Set("WWW-Authenticate", `Bearer realm="document-service"`)
	case http.StatusTooManyRequests:
		// The service asks to be waited for two seconds. A test's queue is
		// free again at once.
		w.Header().Set("Retry-After", "0")
	case http.StatusMethodNotAllowed:
		if r != nil {
			w.Header().Set("Allow", routeMethods[strings.TrimRight(r.URL.Path, "/")])
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(failure.Status)
	_, _ = w.Write(body)
}

// failed is what the service says of a status, for a request it answers with
// it.
func failed(status int, r *http.Request) *clientsvc.Error {
	method, path := "", "/"
	if r != nil {
		method, path = r.Method, strings.TrimRight(r.URL.Path, "/")
	}
	switch status {
	case http.StatusBadRequest:
		return refused("INVALID_BODY", "request body must be a JSON object", nil)
	case http.StatusUnauthorized:
		return refused("UNAUTHORIZED", "a valid bearer token is required", nil)
	case http.StatusNotFound:
		return refused("NOT_FOUND", "no route for "+path, nil)
	case http.StatusMethodNotAllowed:
		return refused("METHOD_NOT_ALLOWED", method+" is not allowed for "+path, nil)
	case http.StatusRequestEntityTooLarge:
		return refused("PAYLOAD_TOO_LARGE", "the request body is larger than 67108864 bytes", map[string]any{"limit_bytes": 67108864})
	case http.StatusUnprocessableEntity:
		return refused("CONTENT_UNUSABLE", "content is text but holds no complete JSON object with slides, pages or blocks",
			map[string]any{"reason": "set by the test"})
	case http.StatusTooManyRequests:
		return &clientsvc.Error{Status: status, Code: "QUEUE_FULL", Message: "16 browser job(s) are already waiting; retry later",
			Detail: detailOf(map[string]any{"class": "browser", "waiting": 16, "max_queue": 16})}
	case http.StatusServiceUnavailable:
		return refused("JOB_TIMEOUT", "the job did not finish within 120000 ms", nil)
	}
	return refused("INTERNAL", "internal error", nil)
}

func (s *Service) json(w http.ResponseWriter, document any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(document)
}

// FileBytes is the placeholder the service puts in the zip for a format. It
// is not a file of that format; it is something a test can tell apart.
func FileBytes(format string) []byte {
	return []byte("the " + format + " file")
}

// formatOrder are the formats a render takes, and fileNames where the
// contract puts each in the answer.
var (
	formatOrder = []string{clientsvc.FormatPPTX, clientsvc.FormatPPTXImages, clientsvc.FormatDOCX, clientsvc.FormatPDF}
	fileNames   = map[string]string{
		clientsvc.FormatPPTX:       "document.pptx",
		clientsvc.FormatPPTXImages: "document-images.pptx",
		clientsvc.FormatDOCX:       "document.docx",
		clientsvc.FormatPDF:        "document.pdf",
	}
)

// CannedZip is a render answer: manifest.json first, a file per format and a
// screenshot per page that has one, when screenshots are made. The pages are
// not changed.
func CannedZip(kind string, health clientsvc.Health, pages []clientsvc.PageHealth, formats []string, screenshot bool) []byte {
	return cannedZip(rendering{version: clientsvctestVersion, kind: kind, health: health, pages: pages, formats: formats, screenshot: screenshot})
}

// rendering is what one render of the service of a test says.
type rendering struct {
	version    string
	kind       string
	health     clientsvc.Health
	pages      []clientsvc.PageHealth
	formats    []string
	screenshot bool
	// box is the page box the pages were measured in; the kind's own where it
	// is not said.
	box clientsvc.PageSize
	// relaid is what the service says it laid out differently without a model.
	relaid []clientsvc.Relaid
	// printed is what the service says its files were printed as.
	printed []clientsvc.Printed
}

// cannedZip is CannedZip as one render says it.
func cannedZip(a rendering) []byte {
	kind, health, formats, screenshot := a.kind, a.health, a.formats, a.screenshot
	if kind == "" {
		kind = clientsvc.KindSlides
	}
	box := a.box
	if box.Width == 0 || box.Height == 0 {
		box = sizeOf(kind)
	}
	reported := append([]clientsvc.PageHealth(nil), a.pages...)
	files := make([]clientsvc.FileEntry, 0, len(formats)+len(reported))
	type entry struct {
		name string
		data []byte
	}
	var entries []entry
	picture := PNG()
	for i := range reported {
		if !screenshot || reported[i].File == nil {
			reported[i].File = nil
			continue
		}
		entries = append(entries, entry{*reported[i].File, picture})
		files = append(files, clientsvc.FileEntry{Format: "png", Path: *reported[i].File, Bytes: int64(len(picture))})
	}
	for _, format := range formats {
		data := FileBytes(format)
		entries = append(entries, entry{fileNames[format], data})
		files = append(files, clientsvc.FileEntry{Format: format, Path: fileNames[format], Bytes: int64(len(data))})
	}
	manifest, _ := json.Marshal(clientsvc.Manifest{
		Kind: kind, PageSize: box, Pages: reported, Health: health, Files: files,
		Relaid: a.relaid, Printed: a.printed,
		Removed: []clientsvc.Removal{}, Repaired: []clientsvc.Removal{}, Blocked: []string{},
		Thresholds: thresholdsOf(kind), TimingsMS: map[string]int64{"sanitize": 1, "load": 2, "total": 3},
		ServiceVersion: a.version,
	})
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	write := func(name string, data []byte) {
		entry, _ := archive.Create(name)
		_, _ = entry.Write(data)
	}
	// The manifest is the first entry of the archive.
	write("manifest.json", manifest)
	for _, entry := range entries {
		write(entry.name, entry.data)
	}
	_ = archive.Close()
	return buffer.Bytes()
}

// sizeOf is the page box of a kind, in CSS px.
func sizeOf(kind string) clientsvc.PageSize {
	if kind == clientsvc.KindDocument {
		return clientsvc.PageSize{Width: 794, Height: 1123}
	}
	return clientsvc.PageSize{Width: 1280, Height: 720}
}

// thresholdsOf are the limits a kind is measured against.
func thresholdsOf(kind string) clientsvc.Thresholds {
	if kind == clientsvc.KindDocument {
		return clientsvc.Thresholds{CharLimit: 1400, MinFontPx: 10, EmptyPageChars: 20}
	}
	return clientsvc.Thresholds{CharLimit: 220, MinFontPx: 14, EmptyPageChars: 20}
}

// PNG is a one-pixel image, for a page's screenshot.
func PNG() []byte {
	picture := image.NewRGBA(image.Rect(0, 0, 1, 1))
	picture.Set(0, 0, color.White)
	var buffer bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	_ = encoder.Encode(&buffer, picture)
	return buffer.Bytes()
}

func escape(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(text)
}
