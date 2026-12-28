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

// Package clientsvc is the main service's end of the document service. The
// document service lays content out, renders it in a headless browser and
// converts it to PPTX, DOCX and PDF, and hands out the prompts the model is
// given; this package is the client that talks to it.
//
// A Client speaks exactly the routes of the service that making a document
// needs: Compose, Sanitize, Render and PromptSets, and Health asks whether it
// is up. Nothing here is sent that the service's contract does not name, and
// nothing is read from its answers that they do not carry. The contract is
// services/document-service/README.md.
//
// When the service cannot be reached a call fails with an error that matches
// ErrUnavailable. It is never answered with an empty document.
package clientsvc

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The kinds of content the service lays out, and the files it renders.
const (
	KindSlides   = "slides"
	KindDocument = "document"

	FormatPPTX       = "pptx"
	FormatPPTXImages = "pptx-images"
	FormatDOCX       = "docx"
	FormatPDF        = "pdf"
)

// The prompt sets the service hands out, one for each path and page kind. The
// template path answers JSON to /v1/compose; the free path answers HTML to
// /v1/sanitize.
const (
	PromptTemplateSlides   = "template-slides"
	PromptTemplateDocument = "template-document"
	PromptFreeSlides       = "free-slides"
	PromptFreeDocument     = "free-document"
)

// ErrUnavailable is what every call comes to when there is no document
// service to talk to: none was configured, the address does not answer, what
// answers there is not the document service, or it refuses this process's
// token.
var ErrUnavailable = errors.New("the document service is unavailable")

// ErrBusy is a service that is there but could not do the work now: more jobs
// of their class are waiting than it takes, or the job did not finish. Asking
// again later may succeed.
var ErrBusy = errors.New("the document service is busy")

// ErrUnusable is a service that refused the content it was given: text it
// cannot lay out or markup it cannot trust, such as one cut off before the
// end. The model has to answer again.
var ErrUnusable = errors.New("the document service cannot use the content it was given")

// Limits of what is read from the service, so that an address that is not the
// document service cannot make this process read without end. A rendered
// document's answer is a few megabytes; these are far above that.
const (
	maxAnswerBytes = 64 << 20
	maxEntryBytes  = 256 << 20

	// MaxUnpackedBytes is the most a render's answer may unpack to. It is
	// the bound the service's answers are held to, for a test to exercise.
	MaxUnpackedBytes = 512 << 20

	// mostWaits is how many times a call waits for a place in the service's
	// queue and is sent again.
	mostWaits = 3
	// mostWait is the longest wait honored of a Retry-After.
	mostWait = 5 * time.Second
	// saidWait is waited when a full queue names no Retry-After.
	saidWait = 2 * time.Second
)

// Options is what a Client needs: the service's address and its shared
// secret, and how to reach it.
type Options struct {
	// BaseURL is where the document service listens, such as
	// "http://document-service:8790".
	BaseURL string
	// Token is the shared secret (DOCUMENT_SERVICE_TOKEN).
	Token string
	// HTTPClient sends the requests. Nil is a client made for the service: it
	// goes to no proxy, the service being a service of this deployment, and
	// gives up on a request after five minutes.
	HTTPClient *http.Client
}

// Client is the caller's end of the document service.
type Client struct {
	baseURL string
	token   string
	http    *http.Client

	promptsMu sync.Mutex
	// prompts is what PromptSets fetched the first time it was asked, kept
	// until the service says it is of another version. Nothing is kept of a
	// call that failed.
	prompts *PromptSets
}

// New is a client of the document service at the address.
func New(options Options) *Client {
	httpClient := options.HTTPClient
	if httpClient == nil {
		// The defaults of the process, with the proxy taken out: the service
		// belongs to this deployment.
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		httpClient = &http.Client{Transport: transport, Timeout: 5 * time.Minute}
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(options.BaseURL), "/"),
		token:   strings.TrimSpace(options.Token),
		http:    httpClient,
	}
}

// defaultClient is the document service this process is configured to use.
var defaultClient atomic.Pointer[Client]

// Configure points the process's client, the one Default returns, at the
// document service listening at url, which it opens with token. It is called
// when the process starts, once it knows both. An empty url leaves the process
// with no document service.
func Configure(url, token string) {
	defaultClient.Store(New(Options{BaseURL: url, Token: token}))
}

// Reset forgets the service the process was pointed at. It is for a test that
// ran a document service of its own and puts the process back afterwards.
func Reset() {
	defaultClient.Store(nil)
}

// Default is the process's client of the document service. It is never nil.
// When no service has been configured its every call fails with an error that
// matches ErrUnavailable.
func Default() *Client {
	if configured := defaultClient.Load(); configured != nil {
		return configured
	}
	return &Client{}
}

// Error is a failed call to the document service: the service refused the
// request, or it could not be reached. Status is the HTTP status the service
// answered with, and is zero when nothing was answered. Code, Message and
// Detail are the service's own; Detail is what it sent, an object or nothing.
//
// An error matches ErrUnavailable when there is no service to talk to, ErrBusy
// when the service could not do the work now, and ErrUnusable when it refused
// the content it was given.
type Error struct {
	Status  int
	Code    string
	Message string
	Detail  json.RawMessage
}

func (e *Error) Error() string {
	if e.Status == 0 {
		return ErrUnavailable.Error() + ": " + e.Message
	}
	var message string
	switch e.Status {
	case http.StatusUnauthorized:
		message = "the document service refused this service's token (HTTP 401): document_service.token must be the service's DOCUMENT_SERVICE_TOKEN"
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		message = fmt.Sprintf("what answers at document_service.url is not the document service (HTTP %d)", e.Status)
	case http.StatusRequestEntityTooLarge:
		message = "the document is too large for the document service (HTTP 413)"
	case http.StatusUnprocessableEntity:
		message = "the document service cannot use the content it was given (HTTP 422)"
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		message = fmt.Sprintf("the document service could not do it now (HTTP %d)", e.Status)
	default:
		message = fmt.Sprintf("the document service refused the request (HTTP %d)", e.Status)
	}
	if e.Code != "" {
		message += ": " + e.Code
	}
	if e.Message != "" {
		message += ": " + e.Message
	}
	if detail := said(e.Detail); detail != "" {
		message += " (" + detail + ")"
	}
	return message
}

// Unwrap makes an error match the one thing that is wrong: no service to talk
// to, a service that is busy, or content the service cannot use.
func (e *Error) Unwrap() error {
	switch e.Status {
	case 0, http.StatusUnauthorized, http.StatusNotFound, http.StatusMethodNotAllowed:
		return ErrUnavailable
	case http.StatusUnprocessableEntity:
		return ErrUnusable
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return ErrBusy
	}
	return nil
}

// The wire forms of the routes. Only what the service's contract names is
// here; every value is typed as the contract types it.

// Style is the look a compose is asked for. Each part left empty is the
// service's own: the navy theme, normal density and sans-serif type.
type Style struct {
	// Theme is navy, dark or fresh. One named here wins over the theme the
	// content names.
	Theme   string `json:"theme,omitempty"`
	Density string `json:"density,omitempty"`
	Fonts   string `json:"fonts,omitempty"`
	// Brand gives the document a primary colour and an accent in place of its
	// theme's own. The rest of the theme stays: its background, its text, its cover.
	Brand *Brand `json:"brand,omitempty"`
}

// Brand is two colours as #RRGGBB: the primary a document is coloured by, and
// the accent that goes with it. The service reads the colour text takes on
// each off the colour itself.
type Brand struct {
	Primary string `json:"primary"`
	Accent  string `json:"accent,omitempty"`
}

// ComposeRequest is the body of POST /v1/compose: content to lay out, and what
// to make of it. Content is the content object itself, in the shape the kind
// takes, or the string a model answered.
type ComposeRequest struct {
	Content json.RawMessage `json:"content"`
	Kind    string          `json:"kind,omitempty"`
	Style   *Style          `json:"style,omitempty"`
	// Cover and TOC, set, say whether a cover and a contents page are made;
	// unset leaves it to the service. HeaderFooter, set false, leaves out the
	// running header and footer.
	Cover        *bool `json:"cover,omitempty"`
	TOC          *bool `json:"toc,omitempty"`
	HeaderFooter *bool `json:"header_footer,omitempty"`
	// Pages is how many pages the whole document was asked to have, cover
	// included; zero when no number was asked for. The service then adds no
	// contents page of its own, and says so in its warnings when the pages it
	// laid out do not add up to that many.
	Pages int `json:"pages,omitempty"`
	// PagesRule is how strictly Pages is meant: exact, about, least or most.
	// Empty is exact. The service lays the deck out towards the count under
	// the rule, tighter where it came out too long, and warns where the pages
	// it laid out do not meet it; the caller holds the deck to it afterwards.
	PagesRule string `json:"pages_rule,omitempty"`
	// LayoutHints is the layout of each slide by its position, one of the
	// service's layouts; an empty item leaves the choice to the content.
	LayoutHints []string `json:"layout_hints,omitempty"`
	// Orientation turns the pages of a document to A4 landscape: "landscape".
	// Empty, and for slides, the pages are as they are. The service writes the
	// turn on the document it lays out, so a render of it needs nothing said.
	Orientation string `json:"orientation,omitempty"`
}

// PagePlan is one page the service laid out. Index is 1-based, the same number
// as everywhere in the service.
type PagePlan struct {
	Index  int    `json:"index"`
	Layout string `json:"layout"`
	Title  string `json:"title"`
}

// Decision is why the service gave a page its layout, in Chinese.
type Decision struct {
	Page   int    `json:"page"`
	Layout string `json:"layout"`
	Why    string `json:"why"`
}

// Recovered is what a model said of its own answer, passed through by the
// service: the theme it named, when it named one that exists, and what a
// revision says it changed.
type Recovered struct {
	Theme   string `json:"theme"`
	Changes string `json:"changes"`
}

// ComposeResult is the answer of a compose: the page document as HTML, ready
// for a render, and what the service decided and warned about it.
type ComposeResult struct {
	HTML      string     `json:"html"`
	Pages     []PagePlan `json:"pages"`
	Decisions []Decision `json:"decisions"`
	// Warnings are in Chinese: for the user and for the model.
	Warnings  []string  `json:"warnings"`
	Recovered Recovered `json:"recovered"`
}

// Removal is one thing the sanitizer removed from model-written markup, or
// repaired in it. Page is 1-based; 0 is the whole document.
type Removal struct {
	Page int    `json:"page"`
	What string `json:"what"`
	// Count is how many times it happened on that page.
	Count int `json:"count"`
}

// SanitizeResult is the answer of POST /v1/sanitize: the page document with
// what the service had to remove or repair taken out of it.
type SanitizeResult struct {
	HTML     string    `json:"html"`
	Pages    int       `json:"pages"`
	Removed  []Removal `json:"removed"`
	Repaired []Removal `json:"repaired"`
}

// RenderRequest is the body of POST /v1/render: a page document as HTML and
// the files to make of it, each of FormatPPTX, FormatPPTXImages, FormatDOCX
// and FormatPDF. DPI and Screenshot are sent only when set; unset, the
// screenshots are made at 96 dpi.
type RenderRequest struct {
	HTML string `json:"html"`
	// Formats names at least one of FormatPPTX, FormatPPTXImages, FormatDOCX
	// and FormatPDF.
	Formats    []string `json:"formats,omitempty"`
	DPI        *int     `json:"dpi,omitempty"`
	Screenshot *bool    `json:"screenshot,omitempty"`
	// FitPages is the number of pages a document is to be printed as exactly;
	// zero leaves it to print as it comes. Within its own limits the service
	// sets the size of the document's type to make that count, and says in
	// the manifest's Fit what it did. It is for a document, not for slides.
	FitPages int `json:"fit_pages,omitempty"`
	// Vary has a deck of slides laid out differently where it reads as one list
	// after another, without a model: the pages that are nothing but a list
	// take another layout their own points support, and no word changes. The
	// manifest's Relaid says which pages. It is for a deck a model wrote and
	// the user did not ask for as nothing but text.
	Vary bool `json:"vary,omitempty"`
}

// Fit is a document as it was printed towards a count it was asked to fit:
// Pages is that count, and Scale the size its type was set to, 1 being the
// size it was laid out with. Fitted is false where the count could not be
// made, and the document printed as it came.
type Fit struct {
	Pages  int     `json:"pages"`
	Scale  float64 `json:"scale"`
	Fitted bool    `json:"fitted"`
}

// PageSize is a page box in CSS px: 1280 by 720 for slides, 794 by 1123 for a
// document, and 1123 by 794 where the document's pages are turned to A4
// landscape.
type PageSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Overflow is text that runs past its box, is cut off, or leaves the page.
type Overflow struct {
	Selector string  `json:"selector"`
	Text     string  `json:"text"`
	By       float64 `json:"by"`
	Kind     string  `json:"kind"`
}

// Overlap is two text boxes covering each other.
type Overlap struct {
	A     string  `json:"a"`
	B     string  `json:"b"`
	AText string  `json:"aText"`
	BText string  `json:"bText"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Kind  string  `json:"kind"`
}

// PageHealth is what the service measured on one rendered page. Index is
// 1-based.
type PageHealth struct {
	Index  int    `json:"index"`
	Layout string `json:"layout"`
	Title  string `json:"title"`
	Cover  bool   `json:"cover"`
	// File is the page's screenshot in the render answer, "pages/001.png"; it
	// is null when no screenshot was made.
	File *string `json:"file"`
	// Width and Height are the page box as it was measured, in CSS px: whole
	// for a slide, and a hair under for a document page.
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	// Chars is the page's visible characters outside the running header and
	// footer.
	Chars int `json:"chars"`
	// Density is Chars divided by the density limit of the page kind: 1 is at
	// the limit.
	Density float64 `json:"density"`
	// Overflows and Overlaps are what the service found on the page.
	Overflows []Overflow `json:"overflows"`
	Overlaps  []Overlap  `json:"overlaps"`
	Has       struct {
		Image bool `json:"image"`
		Table bool `json:"table"`
		Chart bool `json:"chart"`
		Cards bool `json:"cards"`
	} `json:"has"`
	// Empty is fewer visible characters than the limit and nothing visual.
	Empty bool `json:"empty"`
	// RawJSON says a text slot on the page shows a raw object.
	RawJSON bool `json:"raw_json"`
	// Error is set when the page could not be measured or captured. The page
	// is still exported.
	Error *string `json:"error"`
}

// Health is the service's verdict on a rendered document: OK when no issue of
// it is an error.
type Health struct {
	OK     bool    `json:"ok"`
	Issues []Issue `json:"issues"`
}

// Issue is one thing the service found in a rendered document. Page is
// 1-based; 0 is the whole document.
type Issue struct {
	Page     int    `json:"page"`
	Code     string `json:"code"`
	Detail   string `json:"detail"`
	Severity string `json:"severity"`
	// Pages are the pages a remark on the whole deck is read off, 1-based,
	// where the service names them with it: the pages that share a title.
	Pages []int `json:"pages,omitempty"`
}

// The severities of an issue, as the service writes them. An error is what is
// wrong with the document; a warning is what is not as it should be; an info
// is a remark for the caller, never a reason to revise.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// The issue codes the service reports.
const (
	IssueOverflow          = "OVERFLOW"
	IssueOverlap           = "OVERLAP"
	IssueTooDense          = "TOO_DENSE"
	IssueEmptyPage         = "EMPTY_PAGE"
	IssueRawJSON           = "RAW_JSON"
	IssueTinyText          = "TINY_TEXT"
	IssueTextOnly          = "TEXT_ONLY"
	IssuePageFailed        = "PAGE_FAILED"
	IssueCaptureFailed     = "CAPTURE_FAILED"
	IssuePageTooTall       = "PAGE_TOO_TALL"
	IssueUnplacedContent   = "UNPLACED_CONTENT"
	IssueNetworkBlocked    = "NETWORK_BLOCKED"
	IssueSanitizerRemoved  = "SANITIZER_REMOVED"
	IssueSanitizerRepaired = "SANITIZER_REPAIRED"
	IssuePaginated         = "PAGINATED"
	IssuePDFPageCount      = "PDF_PAGE_COUNT"
	IssueMonotonous        = "MONOTONOUS"
	IssueFileInvalid       = "FILE_INVALID"
	IssuePageFit           = "PAGE_FIT"
	IssuePageCount         = "PAGE_COUNT"
	IssuePDFPageSize       = "PDF_PAGE_SIZE"
	IssueSameTitle         = "SAME_TITLE"
)

// Relaid is a page the service laid out differently without a model, because
// the deck read as one list after another. Its words are the same. Why is in
// Chinese, for the user and the model.
type Relaid struct {
	Page int    `json:"page"`
	From string `json:"from"`
	To   string `json:"to"`
	Why  string `json:"why"`
}

// Printed is the PDF or the Word file as the service read it back once it was
// built: the box of its pages as printed, in CSS px. The PDF names how many
// pages it has; Word paginates by its own measure and names none.
type Printed struct {
	Format string  `json:"format"`
	Pages  int     `json:"pages,omitempty"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// FileEntry is one file the service made. Format is png, pptx, pptx-images,
// docx or pdf.
type FileEntry struct {
	// Pages is verified against the exported bytes. Older services and Word omit it.
	Pages  int    `json:"pages,omitempty"`
	Format string `json:"format"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
}

// Thresholds are the limits the service measured a document against.
type Thresholds struct {
	// CharLimit is how many visible characters make a page too dense.
	CharLimit int `json:"char_limit"`
	// MinFontPx is the smallest text that is not too small.
	MinFontPx int `json:"min_font_px"`
	// EmptyPageChars is how few visible characters, with nothing visual, make
	// a page empty.
	EmptyPageChars int `json:"empty_page_chars"`
}

// Manifest is manifest.json of a rendered document.
type Manifest struct {
	Kind string `json:"kind"`
	// PageSize is the page box as the service measured it on the first page.
	PageSize PageSize     `json:"page_size"`
	Pages    []PageHealth `json:"pages"`
	Health   Health       `json:"health"`
	Files    []FileEntry  `json:"files"`
	// Relaid are the pages the service laid out differently without a model,
	// where it was asked to and the deck read as one list after another.
	Relaid []Relaid `json:"relaid,omitempty"`
	// Printed are the PDF and the Word file as the service read them back: the
	// pages as printed, not as asked for.
	Printed []Printed `json:"printed,omitempty"`
	// Removed and Repaired are from the sanitizer; Blocked is the requests
	// the browser refused, which are none after sanitising.
	Removed    []Removal  `json:"removed"`
	Repaired   []Removal  `json:"repaired"`
	Blocked    []string   `json:"blocked"`
	Thresholds Thresholds `json:"thresholds"`
	// Fit is what the service did to print a document as exactly the count it
	// was asked to fit; nil where it was asked for none.
	Fit *Fit `json:"fit,omitempty"`
	// TimingsMS are the phases of the render, in milliseconds.
	TimingsMS map[string]int64 `json:"timings_ms"`
	// ServiceVersion is the version of the service that rendered.
	ServiceVersion string `json:"service_version"`
}

// RenderResult is a rendered document: what the service measured on it, the
// files it made, by format, and the screenshot of each page, in page order. A
// page the service took no screenshot of has no image.
type RenderResult struct {
	Manifest Manifest
	Files    map[string][]byte
	Pages    [][]byte
}

// PromptMessage is one message of a prompt set.
type PromptMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// PromptSet is the messages a model is given before its answer goes to one
// route: a system message and a user message, with placeholders in double
// braces for the caller to fill.
type PromptSet struct {
	// Output is json, one object, or html, plain text with a page section per
	// page.
	Output string `json:"output"`
	// Endpoint is the route the answer goes to, and Field the request field
	// it goes into.
	Endpoint     string          `json:"endpoint"`
	Field        string          `json:"field"`
	Placeholders []string        `json:"placeholders"`
	Messages     []PromptMessage `json:"messages"`
}

// DesignSystem is what the free path may use.
type DesignSystem struct {
	Themes  []string          `json:"themes"`
	Layouts []string          `json:"layouts"`
	Classes []string          `json:"classes"`
	CSS     map[string]string `json:"css"`
}

// PromptSets is GET /v1/prompt-sets: the sets by name, and what the free path
// may use.
type PromptSets struct {
	ServiceVersion string               `json:"service_version"`
	PageMarker     string               `json:"page_marker"`
	Sets           map[string]PromptSet `json:"sets"`
	DesignSystem   DesignSystem         `json:"design_system"`
}

// Set is the prompt set of a name.
func (p *PromptSets) Set(name string) (PromptSet, bool) {
	set, ok := p.Sets[name]
	return set, ok
}

// Status is what the service says of itself when asked whether it is up.
type Status struct {
	OK            bool   `json:"ok"`
	Version       string `json:"version"`
	UptimeSeconds int    `json:"uptime_seconds"`
}

// Compose has the service lay content out. Content a model answered, as a
// string, is read by the service the way it reads one.
func (c *Client) Compose(ctx context.Context, request ComposeRequest) (*ComposeResult, error) {
	var answer ComposeResult
	if err := c.exchange(ctx, http.MethodPost, "/v1/compose", request, &answer); err != nil {
		return nil, err
	}
	if strings.TrimSpace(answer.HTML) == "" {
		return nil, &Error{Message: "compose answered no HTML"}
	}
	return &answer, nil
}

// Sanitize has the service take what is not allowed out of model-written
// markup, repair it, and make the page document of it.
func (c *Client) Sanitize(ctx context.Context, html string) (*SanitizeResult, error) {
	var answer SanitizeResult
	if err := c.exchange(ctx, http.MethodPost, "/v1/sanitize", struct {
		HTML string `json:"html"`
	}{html}, &answer); err != nil {
		return nil, err
	}
	if strings.TrimSpace(answer.HTML) == "" {
		return nil, &Error{Message: "sanitize answered no HTML"}
	}
	return &answer, nil
}

// Render has the service render a page document and make the files. Every
// format asked for has to come back with a file in it.
func (c *Client) Render(ctx context.Context, request RenderRequest) (*RenderResult, error) {
	body, err := c.postBytes(ctx, http.MethodPost, "/v1/render", request)
	if err != nil {
		return nil, err
	}
	result, err := parseRender(body, request.Formats)
	if err != nil {
		return nil, err
	}
	c.promptsOfVersion(result.Manifest.ServiceVersion)
	return result, nil
}

// promptsOfVersion forgets the prompt sets when the service that just rendered
// is of another version than the one they came from: the next document asks
// for them again, and is not written to what the service no longer lays out.
func (c *Client) promptsOfVersion(version string) {
	c.promptsMu.Lock()
	defer c.promptsMu.Unlock()
	if c.prompts != nil && version != "" && c.prompts.ServiceVersion != "" && version != c.prompts.ServiceVersion {
		c.prompts = nil
	}
}

// PromptSets is what the model is told, for each path and page kind. It is
// asked of the service once and kept until the service is seen to be of
// another version: a process asks once, where Default is the process's
// client. A call that fails keeps nothing, so that the next document asks
// again.
func (c *Client) PromptSets(ctx context.Context) (*PromptSets, error) {
	c.promptsMu.Lock()
	defer c.promptsMu.Unlock()
	if c.prompts != nil {
		return c.prompts, nil
	}
	answer, err := c.fetchPromptSets(ctx)
	if err != nil {
		return nil, err
	}
	c.prompts = answer
	return answer, nil
}

// fetchPromptSets is GET /v1/prompt-sets, read as the contract writes it.
func (c *Client) fetchPromptSets(ctx context.Context) (*PromptSets, error) {
	var answer PromptSets
	if err := c.exchange(ctx, http.MethodGet, "/v1/prompt-sets", nil, &answer); err != nil {
		return nil, err
	}
	if len(answer.Sets) == 0 {
		return nil, &Error{Message: "the prompt sets hold no set"}
	}
	for name, set := range answer.Sets {
		if len(set.Messages) == 0 {
			return nil, &Error{Message: "the prompt set " + name + " holds no message"}
		}
	}
	return &answer, nil
}

// Health asks the service whether it is up. It is GET /healthz, the one route
// that needs no token.
func (c *Client) Health(ctx context.Context) (Status, error) {
	var status Status
	response, err := c.send(ctx, http.MethodGet, "/healthz", nil, false)
	if err != nil {
		return status, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return status, &Error{Status: response.StatusCode, Message: "healthz answered " + response.Status}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4096))
	if err != nil {
		return status, reachFailure(ctx, err)
	}
	if err := json.Unmarshal(body, &status); err != nil || !status.OK {
		return status, &Error{Message: "what answered /healthz is not the document service"}
	}
	return status, nil
}

// exchange sends a document to a route and reads the service's answer into
// out. A nil document is a request without a body.
func (c *Client) exchange(ctx context.Context, method, route string, document, out any) error {
	body, err := c.postBytes(ctx, method, route, document)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &Error{Message: "its answer cannot be read: " + err.Error()}
	}
	return nil
}

// postBytes sends a document to a route and returns the service's answer. A
// queue that is full is waited for, as long as the service says, and the
// request is sent again, at most mostWaits times.
func (c *Client) postBytes(ctx context.Context, method, route string, document any) ([]byte, error) {
	var encoded []byte
	if document != nil {
		var err error
		if encoded, err = json.Marshal(document); err != nil {
			return nil, &Error{Code: "CANNOT_ENCODE", Message: "the request cannot be put on the wire: " + err.Error()}
		}
	}
	for waits := 0; ; waits++ {
		response, err := c.send(ctx, method, route, encoded, true)
		if err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusTooManyRequests && waits < mostWaits {
			after := retryAfter(response.Header.Get("Retry-After"))
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			response.Body.Close()
			if err := pause(ctx, after); err != nil {
				return nil, reachFailure(ctx, err)
			}
			continue
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes))
		response.Body.Close()
		if err != nil {
			if ctx.Err() != nil {
				return nil, reachFailure(ctx, ctx.Err())
			}
			return nil, &Error{Message: "its answer could not be read: " + err.Error()}
		}
		if response.StatusCode != http.StatusOK {
			return nil, failure(response.StatusCode, response.Header, body)
		}
		return body, nil
	}
}

// send makes a request to a route, carrying the shared secret when the route
// needs one. It fails before anything is sent when there is no service to
// send to.
func (c *Client) send(ctx context.Context, method, route string, body []byte, auth bool) (*http.Response, error) {
	if c == nil || c.baseURL == "" {
		return nil, &Error{Message: "this process was not told where the document service listens (document_service.url)"}
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+route, reader)
	if err != nil {
		return nil, &Error{Message: err.Error()}
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if auth {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, reachFailure(ctx, err)
	}
	return response, nil
}

// retryAfter is how long a full queue asks to be waited, as Retry-After says
// it in seconds. A header that is not a number of seconds is the service's
// own two, and none longer than mostWait is honored.
func retryAfter(header string) time.Duration {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(header), 64)
	if err != nil || seconds < 0 {
		return saidWait
	}
	return min(time.Duration(seconds*float64(time.Second)), mostWait)
}

// pause waits for as long as the caller's context lasts.
func pause(ctx context.Context, after time.Duration) error {
	timer := time.NewTimer(after)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// failure is the error of an answer that is not the one a request asked for.
// The service's own error is read as what it is; anything else is a service
// that could not answer.
func failure(status int, header http.Header, body []byte) error {
	var failure struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &failure) == nil && (failure.Code != "" || failure.Message != "") {
		return &Error{Status: status, Code: failure.Code, Message: failure.Message, Detail: failure.Detail}
	}
	return &Error{Status: 0, Message: fmt.Sprintf("it answered %d with something that is not its error document: %s", status, excerpt(body))}
}

// said is the service's detail as it is told: compact, and no longer than a
// line. Nothing is nothing.
func said(detail json.RawMessage) string {
	text := bytes.TrimSpace(detail)
	if len(text) == 0 || bytes.Equal(text, []byte("null")) {
		return ""
	}
	var compact bytes.Buffer
	if json.Compact(&compact, text) != nil {
		compact.Reset()
		compact.Write(text)
	}
	runes := []rune(compact.String())
	if len(runes) > 300 {
		return string(runes[:300]) + "…"
	}
	return string(runes)
}

// reachFailure is a request that did not reach the service, or one the caller
// gave up waiting for. The caller's own cancellation is what it gets back, so
// it can tell stopping from failing.
func reachFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("the call to the document service was cancelled: %w", ctx.Err())
	}
	// The transport's own message repeats the address; the address can carry
	// a credential, so only the kind of failure is kept.
	return &Error{Message: requestFailure(err)}
}

// requestFailure says what kind of failure a transport error is, without the
// address: a transport error repeats the address it dialed, and an address
// can carry a credential.
func requestFailure(err error) string {
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return "it did not answer in time"
	}
	var name *net.DNSError
	if errors.As(err, &name) {
		return "its address does not resolve"
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "it closed the connection"
	}
	var operation *net.OpError
	if errors.As(err, &operation) {
		return "the connection to it failed (" + operation.Op + ")"
	}
	return "the request to it failed"
}

// excerpt is the start of a body that is not JSON, for an error message.
func excerpt(body []byte) string {
	text := strings.TrimSpace(string(body))
	if index := strings.Index(text, "{"); index >= 0 {
		text = text[:index]
	}
	runes := []rune(text)
	if len(runes) > 120 {
		runes = runes[:120]
	}
	if len(runes) == 0 {
		return "an empty body"
	}
	return strconv.Quote(string(runes))
}

// parseRender reads the answer of a render: a zip holding manifest.json, the
// files the manifest lists and the screenshot of each page. Every format asked
// for has to be there with a file in it.
func parseRender(body []byte, formats []string) (*RenderResult, error) {
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, &Error{Message: "the render answer is not a zip archive: " + err.Error()}
	}
	entries := make(map[string]*zip.File, len(archive.File))
	var unpacked uint64
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		unpacked += entry.UncompressedSize64
		name := strings.TrimPrefix(entry.Name, "./")
		if entries[name] == nil {
			entries[name] = entry
		}
	}
	if unpacked > MaxUnpackedBytes {
		return nil, &Error{Message: fmt.Sprintf("the render answer unpacks to more than %d bytes", uint64(MaxUnpackedBytes))}
	}
	read := func(name string) ([]byte, error) {
		entry := entries[strings.TrimPrefix(name, "./")]
		if entry == nil || entry.UncompressedSize64 > maxEntryBytes {
			return nil, nil
		}
		opened, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer opened.Close()
		return io.ReadAll(io.LimitReader(opened, maxEntryBytes))
	}
	raw, err := read("manifest.json")
	if err != nil || len(raw) == 0 {
		return nil, &Error{Message: "the render answer holds no manifest.json"}
	}
	var result RenderResult
	if err := json.Unmarshal(raw, &result.Manifest); err != nil {
		return nil, &Error{Message: "the render manifest cannot be read: " + err.Error()}
	}
	result.Files = make(map[string][]byte, len(result.Manifest.Files))
	for _, file := range result.Manifest.Files {
		data, err := read(file.Path)
		if err != nil {
			return nil, &Error{Message: "the file " + file.Path + " of the render answer cannot be read: " + err.Error()}
		}
		if len(data) > 0 {
			if _, seen := result.Files[file.Format]; !seen {
				result.Files[file.Format] = data
			}
		}
	}
	// The screenshots are in page order. A page without one, because none was
	// asked for or its capture failed, has no image; the manifest says which
	// on the page and in its issues.
	result.Pages = make([][]byte, len(result.Manifest.Pages))
	for i, page := range result.Manifest.Pages {
		if page.File == nil {
			continue
		}
		data, err := read(*page.File)
		if err != nil {
			return nil, &Error{Message: "the screenshot of page " + strconv.Itoa(page.Index) + " cannot be read: " + err.Error()}
		}
		result.Pages[i] = data
	}
	for _, format := range formats {
		if len(result.Files[format]) == 0 {
			return nil, &Error{Code: "MISSING_FILE", Message: "the render answer holds no " + format + " file"}
		}
	}
	return &result, nil
}
