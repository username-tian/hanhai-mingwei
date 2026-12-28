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

package docgen

import (
	"cmp"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The tolerance layer. Every answer, and every text a caller already has,
// passes through Prepare before anything is laid out, rendered or written.

// Shape is what an answer was asked to be.
type Shape string

// The shapes an answer can be read as.
const (
	// ShapeAuto reads the shape off the answer.
	ShapeAuto Shape = ""
	// ShapeRevision is a new version of a document: the whole of it, some of
	// its pages, or a question to the user.
	ShapeRevision Shape = "revision"
	// ShapePieceRevision is the second round of a long page set's revision: the
	// pieces the model read, replaced by their numbers.
	ShapePieceRevision Shape = "piece-revision"
	// ShapeLocate names the pieces of a long document that are to change.
	ShapeLocate Shape = "locate"
	// ShapePlan is a deck planned page by page, before a word of it is written.
	ShapePlan Shape = "plan"
	// ShapePages is a free path answer: the pages the model wrote in markup.
	ShapePages Shape = "pages"
	// ShapeCritique is what a vision model said of a rendered document.
	ShapeCritique Shape = "critique"
	// ShapeFields are the values to fill a template with.
	ShapeFields Shape = "fields"
	// ShapeText is text a caller already had, not a model's answer.
	ShapeText Shape = "text"
	// ShapeProse is an answer that is itself the text of a text format's file.
	ShapeProse Shape = "prose"
	// ShapeSheet is a spreadsheet a model was asked for: its tables as JSON.
	ShapeSheet Shape = "sheet"
)

// Input is one answer, or one text a caller already had, on its way to a
// document.
type Input struct {
	// Text is the answer, or the text.
	Text string
	// Shape is what Text is. Empty reads it off Text.
	Shape Shape
	// Truncated says the answer was cut off before it was complete, as the
	// caller could tell from the model's token budget.
	Truncated bool
	// Format and Kind are what was asked for. A Kind is what the model was
	// asked to write; an answer of the other kind is refused. Empty leaves
	// both to the request and to the content.
	Format Format
	Kind   Kind
	// Request is what the user asked for, in the user's words. A format is read
	// from it only where nothing else could have been meant.
	Request       string
	DefaultDesign *Design
	// PageMarker is the line that separates two pages in a page set answer
	// where the model wrote no page section, as the document service names it.
	// Empty separates nothing.
	PageMarker string
}

// Content is a document's content: what a model or a caller delivered, coerced
// into the shape the document service lays out or renders.
type Content struct {
	Path Path `json:"path"`
	Kind Kind `json:"kind"`
	// Format is the file the content is delivered as.
	Format Format `json:"format"`
	// Theme is the style a model named; empty is the document service's own.
	Theme string `json:"theme,omitempty"`
	// Deck and Document are the template path's content.
	Deck     *Deck     `json:"deck,omitempty"`
	Document *Document `json:"document,omitempty"`
	// Workbook is a spreadsheet's content, written to its file as it is.
	Workbook *Workbook `json:"workbook,omitempty"`
	// Pages are a page set's pages: the free path's, or pages written up from
	// Markdown or HTML a caller already had.
	Pages []Page `json:"pages,omitempty"`
	// Text is a text format's content, written to its file as it is.
	Text string `json:"text,omitempty"`
	// Fields are the values a template is filled with.
	Fields map[string]string `json:"fields,omitempty"`
	// Design is the look the document was asked for, beyond what a model chose
	// of it. It goes with the content, so that the next version of the document
	// is made in it too.
	Design *Design `json:"design,omitempty"`
}

// Title is the document's own title, as the document service names a document:
// a deck's, by the slide that is its cover, else by what the deck says of
// itself; a document's, as it says it; a page set's, as its cover says it.
// Empty when nothing names the document. The title of a page of the content is
// never taken for it: it would run above every other page, and name the file
// after the first thing written in it rather than after the document.
func (c *Content) Title() string {
	switch {
	case c.Deck != nil:
		for _, slide := range c.Deck.Slides {
			if slide.Layout == LayoutCover && slide.Title != "" {
				return slide.Title
			}
		}
		return c.Deck.Title
	case c.Document != nil:
		return c.Document.Title
	case c.Workbook != nil:
		return c.Workbook.Title
	default:
		return titleOfPages(c.Pages)
	}
}

// Untitled are the pages that carry no title, 1-based, as the document service
// would leave them nameless: a slide with neither a title nor a kicker, and a
// page section that says nothing of itself and has no heading. A page's first
// heading stands in for a title, here as in the document service; a document
// is not paged by a model, and names its pages by their headings.
func (c *Content) Untitled() []int {
	var pages []int
	switch {
	case c.Deck != nil:
		for i, slide := range c.Deck.Slides {
			if slide.Title == "" && slide.Kicker == "" {
				pages = append(pages, i+1)
			}
		}
	case c.Document == nil:
		for i, page := range c.Pages {
			if pageTitle(page) == "" {
				pages = append(pages, i+1)
			}
		}
	}
	return pages
}

// ChangedPage is one page a partial revision replaces. Page is 1-based. Slide
// is the page's new content on the template path; Section is the page the
// model wrote in its place on the free path.
type ChangedPage struct {
	Page    int    `json:"page"`
	Slide   *Slide `json:"slide,omitempty"`
	Section *Page  `json:"section,omitempty"`
}

// ChangedBlock is one block a partial revision of a text document replaces.
// Index is the block's number as the model read it in the original, 1-based.
// Blocks is what stands in its place, and empty removes it.
type ChangedBlock struct {
	Index  int     `json:"index"`
	Blocks []Block `json:"blocks,omitempty"`
}

// PageReplacement is one piece of a page's markup a partial revision replaces:
// what stands in the page, and what stands in its place, which is nothing where
// it is removed. Page is 1-based, and 0 leaves it to the text: it must stand on
// one page only.
type PageReplacement struct {
	Page    int    `json:"page"`
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

// ChangedPiece is one piece of a page set's markup a partial revision replaces
// by its number, as the model read it there. Index is 1-based over every page.
// HTML is what stands in its place, and empty removes it.
type ChangedPiece struct {
	Index int    `json:"index"`
	HTML  string `json:"html"`
}

// Spec is what Prepare makes of an Input: the content, and what a revision or
// a critique said besides it.
type Spec struct {
	Content
	// Changes say what a revision changed, and why.
	Changes []Change
	// Question is the one either-or question a revision asks instead of guessing.
	Question *EitherOr
	// Critique is what a vision model said of a rendered document.
	Critique *Critique
	// Changed holds the pages a partial revision replaces.
	Changed []ChangedPage
	// Edited holds the blocks a partial revision of a text document replaces.
	Edited []ChangedBlock
	// Replaced holds the pieces of a page's markup a partial revision replaces.
	Replaced []PageReplacement
	// Pieces holds the pieces of a page set's markup a partial revision replaces
	// by their numbers.
	Pieces []ChangedPiece
	// Named are the pieces of a long document its revision is to change, as the
	// model named them from the outline.
	Named []int
	// Plan is a document as the model planned it, in the order of its pages:
	// a deck page by page, a text document part by part, and a deck's plan
	// where the model wrote it at the head of its own content.
	Plan []plannedPage
	// Heading is what a partial revision of a text document changes of the
	// document's title, subtitle and meta. What it leaves empty stays.
	Heading *Document
	// Notes say what was repaired or dropped on the way.
	Notes []string
}

// ErrEmpty is an answer or a text with nothing in it to make a document of.
var ErrEmpty = errors.New("nothing to make a document of")

// Prepare reads an answer, or a text a caller already had, into a Spec.
//
// A model's answer is unreliable input and is read as such: JSON is taken out
// of the prose and the code fence around it and repaired where the repair
// cannot change what was meant; format names are folded to formats; content
// put in the wrong place is turned into content that reads. What cannot be
// read is refused with an error that matches ErrRedo or ErrTruncated, and the
// model is asked again: a document is never made of half an answer without
// saying so.
func Prepare(in Input) (*Spec, error) {
	format, err := askedFormat(in)
	if err != nil {
		return nil, err
	}
	if in.Shape == ShapeText {
		if format == FormatTemplate {
			return nil, errors.New("a template is filled from a model's fields, not from text")
		}
		return prepareText(in.Text, format, in.Kind)
	}
	if in.Truncated {
		return nil, trunc("the answer was cut off before it was complete")
	}
	switch in.Shape {
	case ShapeRevision, ShapePieceRevision:
		return prepareRevision(in.Text, format, in.Kind)
	case ShapeLocate:
		return prepareLocate(in.Text)
	case ShapePlan:
		return preparePlan(in.Text)
	case ShapePages:
		return preparePages(in.Text, format, in.Kind, in.PageMarker)
	case ShapeCritique:
		return prepareCritique(in.Text)
	case ShapeFields:
		return prepareFields(in.Text)
	case ShapeProse:
		return prepareProse(in.Text, format)
	case ShapeSheet:
		return prepareSheet(in.Text, sheetMarkupNote)
	}
	if format.IsSheet() {
		return prepareSheet(in.Text, sheetMarkupNote)
	}
	return prepareAnswer(in.Text, format, in.Kind)
}

// prepareProse reads an answer that is the text of a text format's file. It is
// kept as the model wrote it, without its reasoning and without a code fence
// around the whole of it; HTML has what must never render taken out.
func prepareProse(text string, format Format) (*Spec, error) {
	body := proseBody(text, format)
	if strings.TrimSpace(body) == "" {
		return nil, redo("the answer is empty")
	}
	if format == autoFormat {
		format = FormatMarkdown
	}
	if format == FormatHTML {
		body = sanitizeHTML(body)
	}
	return &Spec{Content: Content{Path: PathText, Format: format, Text: body}}, nil
}

// fenceOpening is the first line of an answer that wraps the whole of it in a
// code fence, named for the format it was asked for. Plain text has no fence
// of its own, so any fence around it is the model's.
var fenceOpening = map[Format]*regexp.Regexp{
	FormatMarkdown: regexp.MustCompile("(?i)^```(?:markdown|md)\\s*$"),
	FormatHTML:     regexp.MustCompile("(?i)^```html\\s*$"),
}

// proseBody is an answer without its reasoning, and without the code fence a
// model wraps a whole document in. A fence inside the document is content: it
// is left alone, and the outer fence is taken off only when the fences inside
// pair up.
func proseBody(text string, format Format) string {
	if index := strings.LastIndex(strings.ToLower(text), "</think>"); index >= 0 {
		text = text[index+len("</think>"):]
	}
	text = strings.TrimSpace(text)
	lines := strings.Split(text, "\n")
	if len(lines) > 2 && strings.TrimSpace(lines[len(lines)-1]) == "```" && fenceOpenedByModel(lines[0], format) {
		if inner := strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n")); strings.Count(inner, "```")%2 == 0 {
			return inner
		}
	}
	return text
}

// fenceOpenedByModel says a first line is the fence a model opened around its
// whole answer.
func fenceOpenedByModel(first string, format Format) bool {
	if format == FormatTXT {
		return strings.HasPrefix(first, "```")
	}
	opening := fenceOpening[format]
	return opening != nil && opening.MatchString(first)
}

// askedFormat is the format asked for: the one given, else one named in the
// request where nothing else could have been meant.
func askedFormat(in Input) (Format, error) {
	if in.Format != "" {
		return NormalizeFormat(string(in.Format))
	}
	return FormatFromRequest(in.Request)
}

// prepareText reads text a caller already had. A text format is written as it
// is, except that Markdown saved as an HTML file is written up as the page it
// is; a rendered format is written up from the Markdown or the HTML it is.
func prepareText(text string, format Format, kind Kind) (*Spec, error) {
	if strings.TrimSpace(text) == "" {
		return nil, ErrEmpty
	}
	if format == autoFormat && looksLikeHTML(text) {
		format = FormatHTML
	}
	if format == FormatHTML && !looksLikeHTML(text) {
		text = htmlDocument(text)
	}
	if format.IsText() {
		return &Spec{Content: Content{Path: PathText, Kind: kind, Format: format, Text: text}}, nil
	}
	if format.IsSheet() {
		// A spreadsheet is read from the tables of the text: a workbook or a
		// table as JSON, else the pipe tables of the markup.
		return prepareSheetText(text)
	}
	content := Content{Kind: kind, Format: format}
	// A deck was asked for, or the text separates slides itself.
	asSlides := format.IsDeck() || kind == KindSlides || format == autoFormat && markdownKind(text) == KindSlides
	switch {
	case looksLikeHTML(text):
		content.Path, content.Pages = PathFree, pagesOfHTML(sanitizeHTML(text))
	case asSlides:
		content.Path, content.Pages = PathMarkdown, markdownPages(text, KindSlides)
	default:
		content.Path, content.Pages = PathMarkdown, markdownPages(text, KindDocument)
	}
	if len(content.Pages) == 0 {
		return nil, ErrEmpty
	}
	if content.Kind == "" {
		content.Kind = KindDocument
		if asSlides || len(content.Pages) > 1 {
			content.Kind = KindSlides
		}
	}
	if content.Format == autoFormat {
		content.Format = defaultFormat(content.Kind)
	}
	return &Spec{Content: content}, nil
}

// defaultFormat is the file a kind of document is delivered as when none was
// asked for.
func defaultFormat(kind Kind) Format {
	if kind == KindSlides {
		return FormatPPTX
	}
	return FormatDOCX
}

var (
	// documentMark is what makes a text a document rather than a few words:
	// a heading, a list, a table, or some length.
	documentMark = regexp.MustCompile(`(?m)^\s*#{1,6}\s+\S|^\s*[-*+]\s+\S|^\s*\|.*\|\s*$`)
	// jsonMark is an answer that set out to be JSON: a brace or a bracket with
	// a quoted key right after it, wherever it is. Such an answer is never
	// read as a document: it would put the JSON on the page. Markup and prose
	// do not write a quote after a brace.
	jsonMark = regexp.MustCompile(`[{\[]\s*"`)
)

// looksLikeDocument says a text has the makings of a document.
func looksLikeDocument(text string) bool {
	return documentMark.MatchString(text) || utf8.RuneCountInString(text) >= 200
}

// answerKeys are the keys an answer has at its top.
var answerKeys = map[string]bool{
	"slides": true, "pages": true, "deck": true, "blocks": true, "sections": true,
	"html": true, "title": true, "changes": true, "question": true,
}

// isAnswer says a JSON value is a whole answer and not something else that
// parses: a list, an object naming what it holds, or one key wrapped around
// either.
func isAnswer(value any) bool {
	switch typed := value.(type) {
	case []any:
		return true
	case map[string]any:
		if namesAnswer(typed) {
			return true
		}
		inner, wrapped := Unwrap(typed)
		return wrapped && namesAnswer(inner)
	}
	return false
}

func namesAnswer(object map[string]any) bool {
	for key := range object {
		if answerKeys[key] {
			return true
		}
	}
	return false
}

// Unwrap takes the one key off an object that only wraps another object: a
// model's {"result": {...}} around its answer. The second return says there
// was such a key.
func Unwrap(object map[string]any) (map[string]any, bool) {
	if len(object) != 1 {
		return nil, false
	}
	for _, value := range object {
		if inner, ok := value.(map[string]any); ok && len(inner) > 0 {
			return inner, true
		}
	}
	return nil, false
}

// prepareAnswer reads a model's answer to a request for a document.
func prepareAnswer(text string, format Format, kind Kind) (*Spec, error) {
	value, notes, err := extractJSON(text, isAnswer)
	if err == nil {
		return specFromAnswer(value, notes, format, kind, keyOrder(text))
	}
	if !errors.Is(err, ErrRedo) {
		return nil, err
	}
	// No JSON that reads. What was answered may still be a page set or a
	// document in markup, which is laid out the same way.
	body := answerBody(text)
	if jsonMark.MatchString(body) {
		return nil, err
	}
	spec, markupErr := specFromMarkup(body, format, kind)
	if markupErr != nil {
		return nil, markupErr
	}
	spec.Notes = append(spec.Notes, "模型没有按 JSON 输出，已按它写的页面排版")
	return spec, nil
}

// preparePages reads a free path answer: the pages the model wrote in markup.
// The answer is markup wherever in it the pages are, with the model's prose
// around them left out; JSON that reads as a page set is taken too, the way
// models wrap one even when asked for plain markup. An answer cut off before
// its last page closes is refused.
func preparePages(text string, format Format, kind Kind, marker string) (*Spec, error) {
	value, notes, err := extractJSON(text, isAnswer)
	if err == nil {
		return specFromAnswer(value, notes, format, kind, keyOrder(text))
	}
	if !errors.Is(err, ErrRedo) {
		return nil, err
	}
	body := answerBody(text)
	if jsonMark.MatchString(body) {
		return nil, err
	}
	pages, err := markupPages(sanitizeHTML(body), marker)
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return nil, redo(reasonNothingUsable)
	}
	content := Content{Path: PathFree, Format: format, Kind: kind, Pages: pages, Theme: cmp.Or(documentTheme(body), themeOf(pages))}
	return finishContent(&content, nil)
}

// specFromAnswer makes a Spec of a JSON value an answer parsed to. order is
// the keys of the answer in the order they were written, which are the
// columns of a table written as records.
func specFromAnswer(value any, notes []string, format Format, kind Kind, order []string) (*Spec, error) {
	content := Content{Format: format, Kind: kind}
	object, isObject := value.(map[string]any)
	if isObject {
		if inner, wrapped := Unwrap(object); wrapped && !namesAnswer(object) {
			object = inner
		}
	}
	// A deck the model planned in the same answer carries its plan at its head.
	var plan []plannedPage
	if object != nil && object["plan"] != nil {
		items, _ := arrayOf(object["plan"])
		plan = plannedOf(items)
	}
	if format.IsSheet() {
		// A spreadsheet: its sheets, or one table on its own.
		content.Path = PathSheet
		source := any(object)
		if !isObject {
			source = value
		}
		content.Workbook = NewWorkbook(source, order, &notes)
		if len(content.Workbook.Sheets) == 0 {
			return nil, redo(reasonNothingUsable)
		}
		return &Spec{Content: content, Notes: notes}, nil
	}
	if items, ok := listNamed(value, object, "slides", "pages"); ok {
		// The answer with its wrapper off; a list is its own answer.
		source := any(object)
		if !isObject {
			source = value
		}
		if freeShape(items) {
			content.Path = PathFree
			free := NewFreeDeck(source, &notes)
			content.Theme, content.Pages = free.Theme, free.Pages
		} else {
			content.Path = PathTemplate
			content.Deck = NewDeck(source, &notes)
			content.Theme = content.Deck.Theme
		}
		spec, err := finishContent(&content, notes)
		if err == nil {
			spec.Plan = plan
		}
		return spec, err
	}
	if isObject {
		if firstOf(object, "blocks", "sections") != nil || object["title"] != nil && object["html"] == nil {
			content.Path = PathTemplate
			content.Document = NewDocument(object, &notes)
			return finishContent(&content, notes)
		}
		if html, isHTML := object["html"].(string); isHTML {
			// A document's body, or a deck's pages, as the model wrote them.
			content.Path = PathFree
			content.Pages = pagesOfHTML(sanitizeHTML(html))
			content.Theme = cmp.Or(ThemeID(firstOf(object, "theme", "style")), themeOf(content.Pages))
			if title := Text(object["title"]); title != "" && !strings.Contains(html, "<h1") {
				html = "<h1>" + escapeHTML(title) + "</h1>" + html
			}
			content.Pages = pagesOfHTML(sanitizeHTML(html))
			if content.Kind == "" {
				content.Kind = KindDocument
			}
			return finishContent(&content, notes)
		}
	}
	return nil, redo(reasonNothingUsable)
}

// listNamed is the list an answer holds under one of the names, or the answer
// itself when it is a list.
func listNamed(value any, object map[string]any, names ...string) ([]any, bool) {
	if items, ok := value.([]any); ok {
		return items, true
	}
	if object == nil {
		return nil, false
	}
	return arrayOf(firstOf(object, names...))
}

// freeShape says a list holds pages of HTML rather than slides of content.
func freeShape(items []any) bool {
	for _, item := range items {
		switch typed := item.(type) {
		case string:
			return true
		case map[string]any:
			_, has := typed["html"]
			return has
		}
	}
	return false
}

// finishContent refuses a content of the wrong kind, or with nothing in it,
// and completes what was left to it.
func finishContent(content *Content, notes []string) (*Spec, error) {
	switch {
	case content.Deck != nil:
		if len(content.Deck.Slides) == 0 {
			return nil, redo("the answer has no slides")
		}
		if content.Kind == "" {
			content.Kind = KindSlides
		}
		if content.Kind != KindSlides {
			return nil, redo("the answer is a deck of slides, but a text document was asked for")
		}
	case content.Document != nil:
		if len(content.Document.Blocks) == 0 {
			return nil, redo("the answer has no blocks")
		}
		if content.Kind == "" {
			content.Kind = KindDocument
		}
		if content.Kind != KindDocument {
			return nil, redo("the answer is a text document, but slides were asked for")
		}
	case len(content.Pages) == 0:
		return nil, redo("the answer has no pages")
	case content.Kind == "":
		content.Kind = KindSlides
	}
	if content.Format == autoFormat {
		content.Format = defaultFormat(content.Kind)
	}
	return &Spec{Content: *content, Notes: notes}, nil
}

// specFromMarkup reads an answer that is markup, as pages.
func specFromMarkup(body string, format Format, kind Kind) (*Spec, error) {
	content := Content{Format: format, Kind: kind}
	switch {
	case looksLikeHTML(body):
		content.Path = PathFree
		content.Pages = pagesOfHTML(sanitizeHTML(body))
		content.Theme = cmp.Or(documentTheme(body), themeOf(content.Pages))
		if content.Kind == "" {
			content.Kind = KindDocument
			if len(content.Pages) > 1 {
				content.Kind = KindSlides
			}
		}
	case kind != KindDocument && len(slideSplits(body)) > 0:
		content.Path = PathMarkdown
		content.Pages = markdownPages(body, KindSlides)
	case kind != KindSlides && looksLikeDocument(body):
		content.Path = PathMarkdown
		content.Pages = markdownPages(body, KindDocument)
	default:
		return nil, redo(reasonNothingUsable)
	}
	return finishContent(&content, nil)
}

// escapeHTML is text between tags.
func escapeHTML(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

// embeddedImage is an image that is in the page, as it is written in markup.
var embeddedImage = regexp.MustCompile(`data:image/[;,\w+/=\-]+`)

// withoutImages is markup with its embedded images taken out. The model cannot
// read them back, and they are most of the text.
func withoutImages(markup string) string {
	if !strings.Contains(markup, "data:image/") {
		return markup
	}
	return embeddedImage.ReplaceAllString(markup, "data:image/…")
}

// prepareFields reads the values a model filled a template with.
func prepareFields(text string) (*Spec, error) {
	value, _, err := extractJSON(text, func(value any) bool {
		object, ok := value.(map[string]any)
		return ok && len(object) > 0
	})
	if err != nil {
		return nil, err
	}
	object, _ := value.(map[string]any)
	// A template's fields are one object. One wrapped in another is read by
	// its inside.
	if inner, wrapped := Unwrap(object); wrapped {
		object = inner
	}
	fields := make(map[string]string, len(object))
	for key, value := range object {
		fields[key] = Text(value)
	}
	return &Spec{Content: Content{Path: PathText, Format: FormatTemplate, Fields: fields}}, nil
}

// Count is how many pages, or blocks, the content has.
func (c *Content) Count() int {
	switch {
	case c.Deck != nil:
		return len(c.Deck.Slides)
	case c.Document != nil:
		return len(c.Document.Blocks)
	case c.Workbook != nil:
		return len(c.Workbook.Sheets)
	}
	return len(c.Pages)
}

// Original is the content as it is shown to the model again: JSON, without
// the images, which the model cannot read back, and with its markup written as
// markup, which a revision quotes back where it replaces a piece of a page.
func (c *Content) Original() string {
	var shown any
	switch {
	case c.Deck != nil:
		deck := *c.Deck
		deck.Slides = append([]Slide(nil), c.Deck.Slides...)
		for i := range deck.Slides {
			if deck.Slides[i].Image != "" {
				deck.Slides[i].Image = "<image>"
			}
		}
		shown = &deck
	case c.Document != nil:
		shown = c.Document
	case c.Workbook != nil:
		// Each cell as it was written, which is far less to read back.
		if original := c.Workbook.Original(); original != "" {
			shown = json.RawMessage(original)
		} else {
			shown = c.Workbook
		}
	default:
		pages := make([]Page, len(c.Pages))
		for i, page := range c.Pages {
			pages[i] = page
			pages[i].HTML = withoutImages(page.HTML)
		}
		shown = pages
	}
	return markupJSON(shown)
}

// markupJSON is a value as JSON with <, > and & written as themselves: markup
// in it reads as markup.
func markupJSON(shown any) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(shown); err != nil {
		return ""
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// Numbered is the content as it is shown to the model in a revision: Original,
// with every block of a text document saying the number a partial revision
// names it by.
func (c *Content) Numbered() string {
	if c.Document == nil {
		return c.Original()
	}
	blocks := make([]numberedBlock, len(c.Document.Blocks))
	for i, block := range c.Document.Blocks {
		blocks[i] = numberedBlock{Index: i + 1, Block: block}
	}
	encoded, err := json.Marshal(numberedDocument{
		c.Document.Title, c.Document.Subtitle, c.Document.Meta, blocks,
	})
	if err != nil {
		return ""
	}
	return string(encoded)
}

// longDocumentRunes is where a text document or a page set is long enough to be
// revised in two rounds, so that its whole text is never sent: the model first
// reads an outline and names the pieces to change, then reads only those.
const longDocumentRunes = 3000

// The outline of a long document quotes this much of each block at most, and
// this much at least: it stays far shorter than the text.
const (
	leastOutlineRunes = 12
	mostOutlineRunes  = 60
)

// Outline is a long document as the first round of its revision reads it: a
// text document by its blocks, and a page set by the pieces of its markup, each
// by its number with the first words of it, so that the model names the pieces
// to change without the whole text being sent. It is empty for other content.
func (c *Content) Outline() string {
	switch {
	case c.Document != nil:
		document := c.Document
		excerpt := excerptRunes(len(document.Blocks))
		blocks := make([]outlineBlock, len(document.Blocks))
		for i, block := range document.Blocks {
			blocks[i] = outlineBlock{Index: i + 1, Type: block.Type, Text: firstRunes(blockOutline(block), excerpt)}
		}
		return markupJSON(outlineDocument{Title: document.Title, Subtitle: document.Subtitle, Meta: document.Meta, Blocks: blocks})
	case c.Deck == nil && len(c.Pages) > 0:
		return markupJSON(outlineDocument{Title: c.Title(), Blocks: c.outlinePieces()})
	}
	return ""
}

// outlinePieces are the pieces of a page set's markup as its outline lists them.
func (c *Content) outlinePieces() []outlineBlock {
	pieces := pagePieces(c.Pages)
	excerpt := excerptRunes(len(pieces))
	blocks := make([]outlineBlock, 0, len(pieces))
	for i, at := range pieces {
		blocks = append(blocks, outlineBlock{Index: i + 1, Page: at.page, Type: at.kind, Text: firstRunes(pieceText(c.Pages[at.page-1].HTML[at.start:at.end]), excerpt)})
	}
	return blocks
}

// NumberedPieces is Numbered with the pieces named only: what the second round
// of a long revision reads.
func (c *Content) NumberedPieces(named []int) string {
	shown := make(map[int]bool, len(named))
	for _, piece := range named {
		shown[piece] = true
	}
	switch {
	case c.Document != nil:
		document := c.Document
		var blocks []numberedBlock
		for i, block := range document.Blocks {
			if shown[i+1] {
				blocks = append(blocks, numberedBlock{Index: i + 1, Block: block})
			}
		}
		return markupJSON(numberedDocument{Title: document.Title, Subtitle: document.Subtitle, Meta: document.Meta, Blocks: blocks})
	case c.Deck == nil && len(c.Pages) > 0:
		pieces := pagePieces(c.Pages)
		read := make([]numberedPiece, 0, len(pieces))
		for i, at := range pieces {
			if shown[i+1] {
				read = append(read, numberedPiece{Index: i + 1, Page: at.page, HTML: withoutImages(c.Pages[at.page-1].HTML[at.start:at.end])})
			}
		}
		return markupJSON(read)
	}
	return c.Numbered()
}

// blockOutline is what a block says, as the outline quotes it.
func blockOutline(block Block) string {
	switch {
	case len(block.Items) > 0:
		return strings.Join(block.Items, " ")
	case len(block.Header) > 0:
		return block.Caption + " " + strings.Join(block.Header, " ")
	case block.Text != "":
		return block.Text
	default:
		return block.Caption
	}
}

// firstRunes is the start of a text, at most most runes of it, with an
// ellipsis where more was left out.
func firstRunes(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most]) + "…"
	}
	return text
}

// excerptRunes is how much of each block the outline of a document of count
// blocks quotes: it is never more than the average block is long where the
// document is long.
func excerptRunes(count int) int {
	if count <= 0 {
		return mostOutlineRunes
	}
	return min(mostOutlineRunes, max(leastOutlineRunes, longDocumentRunes/count))
}

// outlineDocument is a text document as an outline: every block by its number
// and its first words.
type outlineDocument struct {
	Title    string         `json:"title"`
	Subtitle string         `json:"subtitle,omitempty"`
	Meta     string         `json:"meta,omitempty"`
	Blocks   []outlineBlock `json:"blocks"`
}

// outlineBlock is one piece of an outline. Page is the page of a page set's
// markup it stands on, 1-based, and 0 for the block of a text document.
type outlineBlock struct {
	Index int    `json:"index"`
	Page  int    `json:"page,omitempty"`
	Type  string `json:"type"`
	Text  string `json:"text"`
}

// numberedDocument is a text document as a revision reads it: every block says
// the number a partial revision names it by.
type numberedDocument struct {
	Title    string          `json:"title"`
	Subtitle string          `json:"subtitle,omitempty"`
	Meta     string          `json:"meta,omitempty"`
	Blocks   []numberedBlock `json:"blocks"`
}

// numberedBlock is one block with the number it is read under.
type numberedBlock struct {
	Index int `json:"index"`
	Block
}

// numberedPiece is one piece of a page set's markup with the number it is read
// under, and the page it stands on.
type numberedPiece struct {
	Index int    `json:"index"`
	Page  int    `json:"page,omitempty"`
	HTML  string `json:"html"`
}
