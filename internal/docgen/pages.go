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
	"bytes"
	stdhtml "html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// Pages as the document service reads them, and text a caller already has
// written up into them.

// Page is one page in the shape the document service reads: a section carrying
// the class page, and what its opening tag declares. The HTML is untrusted
// until the document service has sanitized it.
type Page struct {
	// Layout names one of the document service's layouts for the page's
	// section. Empty leaves the choice to the service, which reads it off the
	// content.
	Layout string `json:"layout,omitempty"`
	// Theme is the page's own theme, one of the document service's. Empty is
	// the document's.
	Theme string `json:"theme,omitempty"`
	// Title is what the page says of itself. The table of contents, the
	// manifest and the exported file name the page by it; the page's first
	// heading stands in when the model wrote none, here as in the document
	// service. Empty is a page that says nothing of itself and has no heading.
	Title string `json:"title,omitempty"`
	// Cover says the page is a cover: full-bleed, with no running header or
	// footer.
	Cover bool `json:"cover,omitempty"`
	// HTML is the inside of the page.
	HTML string `json:"html"`
}

// pageDocument is pages as the markup the document service's sanitize reads:
// one document whose html element says what the pages are and how they are
// styled, and one section per page with what the page says of itself. The
// service brings the stylesheet.
func pageDocument(kind Kind, theme string, pages []Page) string {
	var out strings.Builder
	out.WriteString("<!doctype html>\n<html lang=\"zh-CN\" data-kind=\"")
	out.WriteString(string(kind))
	if theme != "" {
		out.WriteString("\" data-theme=\"")
		out.WriteString(escapeAttribute(theme))
	}
	out.WriteString("\">\n<body>\n")
	for _, page := range pages {
		class := "page"
		if page.Cover {
			class += " cover"
		}
		out.WriteString("<section class=\"")
		out.WriteString(class)
		// A page's own theme is written even when it is the document's: the
		// service reads each page's look off the page. Every page is sent with
		// a title when it has one, so that no page comes back from the service
		// nameless.
		for _, said := range [][2]string{{"data-layout", page.Layout}, {"data-theme", page.Theme}, {"data-title", pageTitle(page)}} {
			if said[1] != "" {
				out.WriteString("\" " + said[0] + "=\"")
				out.WriteString(escapeAttribute(said[1]))
			}
		}
		out.WriteString("\">\n")
		out.WriteString(page.HTML)
		out.WriteString("\n</section>\n")
	}
	out.WriteString("</body>\n</html>\n")
	return out.String()
}

// pageDocumentTitled is pageDocument under a name of the whole page set's own,
// when it has one beyond a cover of its own: the service then writes that name
// in the running header, and never the title of the first page, which names a
// page and not the document.
func pageDocumentTitled(kind Kind, theme, title string, pages []Page) string {
	document := pageDocument(kind, theme, pages)
	if title == "" {
		return document
	}
	return strings.Replace(document, "\">\n<body>\n", "\" data-title=\""+escapeAttribute(title)+"\">\n<body>\n", 1)
}

// pageDocumentStyled is pageDocumentTitled with the look of the whole document
// as the service reads it off the document element: its density, its type and
// the colours of a brand. A theme is each page's own there, and is not repeated.
func pageDocumentStyled(kind Kind, theme, title string, look *clientsvc.Style, pages []Page) string {
	document := pageDocumentTitled(kind, theme, title, pages)
	if look == nil {
		return document
	}
	var attrs strings.Builder
	if look.Density != "" {
		attrs.WriteString(" data-density=\"" + escapeAttribute(look.Density) + "\"")
	}
	if look.Fonts != "" {
		attrs.WriteString(" data-fonts=\"" + escapeAttribute(look.Fonts) + "\"")
	}
	if look.Brand != nil {
		attrs.WriteString(" data-brand=\"" + escapeAttribute(look.Brand.Primary+","+look.Brand.Accent) + "\"")
	}
	if attrs.Len() == 0 {
		return document
	}
	return strings.Replace(document, "\">\n<body>\n", "\""+attrs.String()+">\n<body>\n", 1)
}

// pageDocumentTurned is a page document with its pages turned to A4 landscape.
// The turn is said on the document itself, where the document service reads
// it; a document without the place to say it is given none, and is then
// printed as it is, which the delivery holds it to.
func pageDocumentTurned(document string) string {
	if strings.Contains(document, "data-orientation=") {
		return document
	}
	return strings.Replace(document, "\">\n<body>\n", "\" data-orientation=\"landscape\">\n<body>\n", 1)
}

// escapeAttribute is text as the value of an attribute written in double
// quotes.
func escapeAttribute(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(text)
}

var (
	// markdownImage is an image in Markdown: ![what it shows](where).
	markdownImage = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)[^)]*\)`)
	// ruleLine is a line that separates two slides in a deck written as
	// Markdown.
	ruleLine = regexp.MustCompile(`^(?:-{3,}|\*{3,}|_{3,})$`)
	// headingLine is a top-level heading: where a slide begins in Markdown
	// that does not separate its slides.
	headingLine = regexp.MustCompile(`(?m)^#{1,2}[ \t]+\S`)
	// firstHeading is the text of the first top-level heading of a Markdown.
	firstHeading = regexp.MustCompile(`(?m)^#{1,2}[ \t]+(.+?)[ \t]*$`)
	// pageSection is a section of a page set, with what its opening tag says.
	pageSection = regexp.MustCompile(`(?is)<section\b([^>]*)>(.*?)</section\s*>`)
	// classAttribute, layoutAttribute, themeAttribute and titleAttribute read
	// what an opening tag declares.
	classAttribute  = regexp.MustCompile(`(?i)\bclass\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	layoutAttribute = regexp.MustCompile(`(?i)\bdata-layout\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	themeAttribute  = regexp.MustCompile(`(?i)\bdata-theme\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	titleAttribute  = regexp.MustCompile(`(?i)\bdata-title\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	// bodyAttribute is the body element's opening tag, with what it declares.
	bodyAttribute = regexp.MustCompile(`(?is)<body\b([^>]*)>`)
	// openingElement is the first element of a page's markup, and htmlAttribute
	// the html element's opening tag, with what it declares.
	openingElement = regexp.MustCompile(`(?is)^\s*<(section|div)\b([^>]*)>`)
	htmlAttribute  = regexp.MustCompile(`(?is)<html\b([^>]*)>`)
	// pageHeadings are a first-level, a second-level and a third-level heading
	// of a page of HTML, lineBreakTag a line break, and anyTag a tag.
	pageHeadings = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<h1\b[^>]*>(.*?)</h1\s*>`),
		regexp.MustCompile(`(?is)<h2\b[^>]*>(.*?)</h2\s*>`),
		regexp.MustCompile(`(?is)<h3\b[^>]*>(.*?)</h3\s*>`),
	}
	lineBreakTag = regexp.MustCompile(`(?i)<br\b[^>]*>`)
	anyTag       = regexp.MustCompile(`(?s)<[^>]*>`)
)

// blockTags are what a page of HTML starts with.
var blockTags = []string{"<h1", "<h2", "<h3", "<h4", "<p", "<p ", "<div", "<table", "<ul", "<ol", "<section", "<article", "<main", "<body", "<html", "<!doctype", "<head", "<tr", "<li", "<blockquote", "<pre"}

// strayTags are tags that turn up inside prose without making the prose HTML.
var strayTags = regexp.MustCompile(`(?i)</?(?:br|b|strong|i|em|u|s|sub|sup|span|font|small|mark|a|code)\b[^>]*>`)

// pageEdge is what may stand before the first tag of a page: space, or a byte
// order mark.
func pageEdge(r rune) bool {
	return r == 0xfeff || r == ' ' || r == '\t' || r == '\r' || r == '\n'
}

// looksLikeHTML says a text is a page of HTML rather than prose with a tag or
// two in it. It is HTML when it starts with a block tag; stray tags further in
// do not count.
func looksLikeHTML(text string) bool {
	lower := strings.ToLower(strings.TrimLeftFunc(text, pageEdge))
	for _, tag := range blockTags {
		if strings.HasPrefix(lower, tag) {
			return true
		}
	}
	return false
}

// slideSplits is where Markdown separates its slides: the start of each line
// of dashes, asterisks or underscores that stands under a blank line. One
// right under a line of text underlines it, which makes the line a heading.
func slideSplits(markdown string) []int {
	var at []int
	offset, blank := 0, true
	for _, line := range strings.Split(markdown, "\n") {
		trimmed := strings.TrimSpace(line)
		if blank && ruleLine.MatchString(trimmed) {
			at = append(at, offset)
		}
		blank = trimmed == ""
		offset += len(line) + 1
	}
	return at
}

// markdownKind says whether Markdown is a deck or a document: a deck is
// slides separated by horizontal rules, and two rules at least make a deck.
func markdownKind(markdown string) Kind {
	if len(slideSplits(markdown)) >= 2 {
		return KindSlides
	}
	return KindDocument
}

// markdownPages writes Markdown up as pages: a slide per part between
// horizontal rules for a deck, or one flowing page for a document. Raw HTML in
// the Markdown is not passed through, and an image is kept only when it is
// embedded: nothing is fetched to render a page.
func markdownPages(markdown string, kind Kind) []Page {
	markdown = markdownImage.ReplaceAllStringFunc(markdown, func(image string) string {
		parts := markdownImage.FindStringSubmatch(image)
		if strings.HasPrefix(strings.ToLower(parts[2]), "data:image/") {
			return image
		}
		// The words the image was described with stay in its place.
		return parts[1]
	})
	markdown = prose(markdown)
	if kind == KindSlides {
		if splits := slideSplits(markdown); len(splits) > 0 {
			return pagesOfParts(cutRuleLines(markdown, splits))
		}
		// Nothing separates the slides: a top-level heading begins one.
		return pagesOfParts(splitAtHeadings(markdown))
	}
	if page := renderMarkdown(markdown); page != "" {
		return []Page{{HTML: page}}
	}
	return nil
}

// pagesOfParts is Markdown parts as the pages they render to. A part that
// renders to nothing is not a page.
func pagesOfParts(parts []string) []Page {
	var pages []Page
	for _, part := range parts {
		if page := renderMarkdown(part); page != "" {
			pages = append(pages, Page{HTML: page})
		}
	}
	return pages
}

// cutRuleLines is a text cut after each line that begins at an offset in at.
// The line itself is left out: it only separated.
func cutRuleLines(text string, at []int) []string {
	parts := make([]string, 0, len(at)+1)
	from := 0
	for _, offset := range at {
		parts = append(parts, text[from:offset])
		from = len(text)
		if next := strings.IndexByte(text[offset:], '\n'); next >= 0 {
			from = offset + next + 1
		}
	}
	return append(parts, text[from:])
}

// splitAtHeadings is Markdown cut where a top-level heading begins.
func splitAtHeadings(markdown string) []string {
	headings := headingLine.FindAllStringIndex(markdown, -1)
	parts := make([]string, 0, len(headings)+1)
	if len(headings) == 0 || headings[0][0] > 0 {
		end := len(markdown)
		if len(headings) > 0 {
			end = headings[0][0]
		}
		parts = append(parts, markdown[:end])
	}
	for i, heading := range headings {
		end := len(markdown)
		if i+1 < len(headings) {
			end = headings[i+1][0]
		}
		parts = append(parts, markdown[heading[0]:end])
	}
	return parts
}

// renderMarkdown is Markdown as an HTML fragment. Raw HTML in it is left out.
func renderMarkdown(markdown string) string {
	var rendered bytes.Buffer
	if err := markdownConverter.Convert([]byte(markdown), &rendered); err != nil {
		return ""
	}
	return strings.TrimSpace(rendered.String())
}

// htmlDocument is a text of Markdown as the HTML file it is saved as: one
// plain page holding the text, titled after its first heading. Raw HTML in the
// text is left out, as everywhere.
func htmlDocument(markdown string) string {
	// The XHTML renderer may put a document header of its own before what it
	// rendered; a file has the one written here.
	body := renderMarkdown(markdown)
	if strings.HasPrefix(body, "<?xml") {
		if _, after, found := strings.Cut(body, "<!DOCTYPE"); found {
			if end := strings.Index(after, ">"); end >= 0 {
				body = strings.TrimSpace(after[end+1:])
			}
		}
	}
	title := "文档"
	if heading := firstHeading.FindStringSubmatch(markdown); heading != nil {
		title = heading[1]
	}
	return "<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n<title>" + escapeHTML(title) +
		"</title>\n</head>\n<body>\n" + body + "\n</body>\n</html>\n"
}

// markdownConverter renders Markdown with raw HTML left out: what was written
// as markup shows as nothing, and what was written as text shows as text.
var markdownConverter = goldmark.New(
	goldmark.WithExtensions(extension.Table, extension.Strikethrough),
	goldmark.WithRendererOptions(html.WithXHTML()),
)

// pagesOfHTML splits a page set written as HTML into its pages. A section that
// says it is a page is one page; a document with no such section is one page,
// the inside of its body.
func pagesOfHTML(markup string) []Page {
	if pages := pageSections(markup); len(pages) > 0 {
		return pages
	}
	return wholePage(markup)
}

// markupPages is what a model wrote as markup, as the pages it wrote: one page
// for each section that says it is a page, and where there is no such section,
// one page for each part the page marker separates. A marker that is empty
// separates nothing. Markup whose last page is left open was cut off before
// the end: it is refused, and never delivered without that page.
func markupPages(markup, marker string) ([]Page, error) {
	if pages := pageSections(markup); len(pages) > 0 {
		if strings.Count(strings.ToLower(markup), "<section") > len(pages) {
			return nil, trunc("the last page is never closed")
		}
		return pages, nil
	}
	if marker != "" {
		if pages, marked := pagesOfMarker(markup, marker); marked {
			return pages, nil
		}
	}
	return wholePage(markup), nil
}

// pageSections is every section that says it is a page, with what it says of
// itself. A section with nothing in it is not a page.
func pageSections(markup string) []Page {
	var pages []Page
	for _, section := range pageSection.FindAllStringSubmatch(markup, -1) {
		classes := strings.Fields(strings.ToLower(attributeValue(classAttribute, section[1])))
		if !namesPage(classes) {
			continue
		}
		if strings.TrimSpace(section[2]) == "" {
			continue
		}
		layout := strings.ToLower(attributeValue(layoutAttribute, section[1]))
		pages = append(pages, Page{
			Layout: layout,
			Theme:  strings.ToLower(attributeValue(themeAttribute, section[1])),
			Title:  stdhtml.UnescapeString(attributeValue(titleAttribute, section[1])),
			Cover:  hasClass(classes, LayoutCover) || layout == LayoutCover,
			HTML:   strings.TrimSpace(section[2]),
		})
	}
	return pages
}

// pagesOfMarker is markup with no page section as the pages the page marker
// separates. The second return says there was a marker: without one the markup
// is one page.
func pagesOfMarker(markup, marker string) ([]Page, bool) {
	body, _ := bodyOf(markup)
	lines := regexp.MustCompile(`(?m)^[ \t]*`+regexp.QuoteMeta(marker)+`[ \t]*\r?$`).FindAllStringIndex(body, -1)
	if len(lines) == 0 {
		return nil, false
	}
	var pages []Page
	from := 0
	for _, line := range lines {
		pages = append(pages, markedPages(body[from:line[0]])...)
		from = line[1]
	}
	return append(pages, markedPages(body[from:])...), true
}

// themeOf is the theme most of a page set's pages are written in: the look the
// set is named by when a page says its own.
func themeOf(pages []Page) string {
	counted := map[string]int{}
	var most string
	for _, page := range pages {
		if page.Theme == "" {
			continue
		}
		counted[page.Theme]++
		if most == "" || counted[page.Theme] > counted[most] {
			most = page.Theme
		}
	}
	return most
}

// titleOfPages is what a page set is named by: its cover, by what the cover
// says of itself or by its first heading. A page set with no cover is named by
// nothing of its own: its pages name chapters or slides, not the document.
func titleOfPages(pages []Page) string {
	for _, page := range pages {
		if page.Cover {
			return pageTitle(page)
		}
	}
	return ""
}

// pageTitle is what a page is named by, as the document service names a page:
// what its section says of itself, else its first heading, a first-level one
// before any other.
func pageTitle(page Page) string {
	if page.Title != "" {
		return page.Title
	}
	for _, heading := range pageHeadings {
		found := heading.FindStringSubmatch(page.HTML)
		if found == nil {
			continue
		}
		// A line break in a heading reads as a space, and any other tag as
		// nothing.
		text := lineBreakTag.ReplaceAllString(found[1], " ")
		if text = strings.Join(strings.Fields(stdhtml.UnescapeString(anyTag.ReplaceAllString(text, ""))), " "); text != "" {
			return text
		}
	}
	return ""
}

// markedPages is one part of a page marker's markup as the page it is, when it
// holds anything.
func markedPages(part string) []Page {
	part = strings.TrimSpace(part)
	if part == "" {
		return nil
	}
	return []Page{{HTML: part, Cover: opensCover(part)}}
}

// opensCover says a page's markup opens on an element that says it is a cover.
func opensCover(markup string) bool {
	opening := openingElement.FindStringSubmatch(markup)
	if opening == nil {
		return false
	}
	classes := strings.Fields(strings.ToLower(attributeValue(classAttribute, opening[2])))
	return hasClass(classes, LayoutCover) || strings.EqualFold(attributeValue(layoutAttribute, opening[2]), LayoutCover)
}

// wholePage is markup with no page section: one page, the inside of its body.
// Its head is not page content.
func wholePage(markup string) []Page {
	body, cover := bodyOf(markup)
	if strings.TrimSpace(body) == "" {
		return nil
	}
	return []Page{{Cover: cover, HTML: strings.TrimSpace(body)}}
}

// documentTheme is the theme the document's own element names, when it names
// one.
func documentTheme(markup string) string {
	opening := htmlAttribute.FindStringSubmatch(markup)
	if opening == nil {
		return ""
	}
	return strings.ToLower(attributeValue(themeAttribute, opening[1]))
}

// bodyOf is the inside of the body element, and whether the body says it is a
// cover. Markup with no body is all of it, after its head.
func bodyOf(markup string) (string, bool) {
	lower := strings.ToLower(markup)
	if opening := bodyAttribute.FindStringSubmatchIndex(markup); opening != nil {
		declared := strings.ToLower(attributeValue(classAttribute, markup[opening[2]:opening[3]]))
		body := markup[opening[1]:]
		if end := strings.LastIndex(strings.ToLower(body), "</body"); end >= 0 {
			body = body[:end]
		}
		return body, hasClass(strings.Fields(declared), LayoutCover)
	}
	if end := strings.LastIndex(lower, "</head>"); end >= 0 {
		return markup[end+len("</head>"):], false
	}
	return markup, false
}

// piece is one piece of a page set's markup: an element, or a run of text, that
// stands at the top level of a page, or right inside an element whose own
// children are the page's pieces. page is that page, 1-based, and start and end
// are where the piece stands in its HTML.
type piece struct {
	page, start, end int
	// kind is the element's name, or "" for bare text.
	kind string
}

// openElement is an element a page's markup has open. through says the pieces
// are read through it.
type openElement struct {
	name    string
	through bool
}

var (
	// pieceTags are the elements a page's pieces are read through: what stands
	// directly inside them is a piece of its own, and the element itself is
	// left as it is when one of them is replaced.
	pieceTags = map[string]bool{
		"div": true, "section": true, "article": true, "main": true, "ul": true, "ol": true, "dl": true,
		"blockquote": true, "header": true, "footer": true, "nav": true, "aside": true, "figure": true,
		"details": true, "center": true, "body": true, "html": true, "tbody": true, "thead": true, "tfoot": true,
	}
	// voidTags are the elements that are closed by their own tag.
	voidTags = map[string]bool{
		"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true,
		"link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true,
	}
)

// pagePieces are the pieces of a page set's markup, page after page. Whitespace
// between pieces, comments, and the tags of an element the pieces are read
// through stand in no piece, so that what replaces a piece leaves them as they
// are. An element left open makes a piece of everything to the end of its page.
func pagePieces(pages []Page) []piece {
	var pieces []piece
	for p, page := range pages {
		markup := page.HTML
		// open are the elements open, innermost last, and held how many of them
		// are a piece or stand inside one: pieces are read where none is held.
		var open []openElement
		held := 0
		// start is where the piece being read begins, root where its own element
		// stands among the open ones, and kind what it is. start is -1 where no
		// piece is being read.
		start, root, kind := -1, 0, ""
		for i := 0; i < len(markup); {
			if markup[i] != '<' {
				run := strings.IndexByte(markup[i:], '<')
				if run < 0 {
					run = len(markup) - i
				}
				// Text at the top level is a piece, up to the space after it.
				if held == 0 {
					if end := i + len(strings.TrimRight(markup[i:i+run], " \t\r\n")); end > i {
						pieces = append(pieces, piece{page: p + 1, start: i, end: end})
					}
				}
				i += run
				continue
			}
			if strings.HasPrefix(markup[i:], "<!--") {
				if after := strings.Index(markup[i+4:], "-->"); after >= 0 {
					i += len("<!--") + after + len("-->")
					continue
				}
			}
			end, selfClosing := tagEnd(markup, i)
			name, closing := tagName(markup, i)
			if name == "" {
				// A doctype or a processing instruction.
				i = end
				continue
			}
			if closing {
				// The nearest open element of that name is closed, and with it
				// everything open inside.
				k := len(open) - 1
				for k >= 0 && open[k].name != name {
					k--
				}
				if k < 0 {
					i = end
					continue
				}
				if start >= 0 && k <= root {
					// The piece's own element is closed by this tag, or is left
					// open inside the element the tag closes.
					at := end
					if k < root {
						at = i
					}
					pieces = append(pieces, piece{page: p + 1, start: start, end: at, kind: kind})
					start = -1
				}
				for _, element := range open[k:] {
					if !element.through {
						held--
					}
				}
				open = open[:k]
				i = end
				continue
			}
			switch {
			case voidTags[name] || selfClosing:
				if held == 0 {
					pieces = append(pieces, piece{page: p + 1, start: i, end: end, kind: name})
				}
			case held == 0 && pieceTags[name]:
				open = append(open, openElement{name: name, through: true})
			default:
				if held == 0 {
					start, root, kind = i, len(open), name
				}
				open = append(open, openElement{name: name})
				held++
			}
			i = end
		}
		if start >= 0 {
			pieces = append(pieces, piece{page: p + 1, start: start, end: len(markup), kind: kind})
		}
	}
	return pieces
}

// tagName is the name of the tag that starts at markup[i], in lower case, and
// whether it is an end tag. The name is empty for a comment, a doctype or a
// processing instruction.
func tagName(markup string, i int) (name string, closing bool) {
	j := i + 1
	if j < len(markup) && markup[j] == '/' {
		closing, j = true, j+1
	}
	from := j
	for j < len(markup) && tagByte(markup[j]) {
		j++
	}
	return strings.ToLower(markup[from:j]), closing
}

// tagByte says a byte can be part of a tag's name.
func tagByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == ':' || c >= 0x80
}

// tagEnd is where the tag that starts at markup[i] ends, just after its '>', and
// whether the tag closes itself. A tag that never ends runs to the end.
func tagEnd(markup string, i int) (end int, selfClosing bool) {
	var quote, last byte
	for j := i + 1; j < len(markup); j++ {
		c := markup[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return j + 1, last == '/'
		}
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			last = c
		}
	}
	return len(markup), false
}

// pieceText is what a piece of a page's markup says, as its outline quotes it.
func pieceText(markup string) string {
	return strings.Join(strings.Fields(stdhtml.UnescapeString(anyTag.ReplaceAllString(markup, ""))), " ")
}

// attributeValue is what an attribute's opening tag declares, whichever quotes
// it was written in.
func attributeValue(attribute *regexp.Regexp, tag string) string {
	found := attribute.FindStringSubmatch(tag)
	if found == nil {
		return ""
	}
	for _, value := range found[1:] {
		if value != "" {
			return value
		}
	}
	return ""
}

// namesPage says a section's classes make it a page. "slide" is read too: it
// is what a model that learned the old page set writes.
func namesPage(classes []string) bool {
	return hasClass(classes, "page") || hasClass(classes, "slide") || hasClass(classes, LayoutCover)
}

func hasClass(classes []string, name string) bool {
	for _, class := range classes {
		if class == name {
			return true
		}
	}
	return false
}

// prose is text with the stray tags a model leaves in it taken out, so that
// they read as the text around them and not as markup. A line break tag stays
// a line break.
func prose(text string) string {
	return strayTags.ReplaceAllStringFunc(text, func(tag string) string {
		if strings.HasPrefix(strings.ToLower(tag), "<br") {
			return "  \n"
		}
		return ""
	})
}
