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
	"strings"
	"testing"
)

// Pages go to the document service in the one shape it reads: a document that
// says what its pages are, and a section per page, each named by what it says
// of itself or by its first heading.
func TestPagesGoToTheServiceInItsShape(t *testing.T) {
	markup := pageDocument(KindSlides, "dark", []Page{
		{Cover: true, HTML: "<h1>季“度”总结</h1>"},
		{Layout: LayoutTable, HTML: "<h2>对比</h2><table><tr><td>1</td></tr></table>"},
	})
	for _, want := range []string{
		`<html lang="zh-CN" data-kind="slides" data-theme="dark">`,
		`<section class="page cover" data-title="季“度”总结">`,
		`<section class="page" data-layout="table" data-title="对比">`,
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("the markup does not say %q: %s", want, markup)
		}
	}
	if strings.Count(markup, "<section") != 2 || !strings.Contains(markup, "季“度”总结") {
		t.Errorf("pages were merged or changed: %s", markup)
	}
	// An attribute is escaped, and no theme is named when the model named none.
	escaped := pageDocument(KindDocument, "", []Page{{HTML: "<p>正文</p>"}})
	if !strings.Contains(escaped, `data-kind="document">`) || strings.Contains(escaped, "data-theme") {
		t.Errorf("a document with no theme named: %s", escaped)
	}
	titled := pageDocument(KindSlides, "navy", []Page{{Layout: `bullets" onclick="x`, HTML: "<p>正文</p>"}})
	if strings.Contains(titled, `onclick="x"`) || !strings.Contains(titled, `data-layout="bullets&quot; onclick=&quot;x"`) {
		t.Errorf("an attribute is not escaped: %s", titled)
	}
	// What a page says of itself goes with it, escaped too, and is read back
	// as it was written.
	said := pageDocument(KindSlides, "navy", []Page{
		{Cover: true, Theme: "navy", Title: `季度"总结"`, HTML: "<h1>总结</h1>"},
		{Layout: LayoutChart, Theme: "dark", Title: "趋势 & 对比", HTML: "<h2>趋势</h2>"},
	})
	for _, want := range []string{
		`<section class="page cover" data-theme="navy" data-title="季度&quot;总结&quot;">`,
		`<section class="page" data-layout="chart" data-theme="dark" data-title="趋势 &amp; 对比">`,
	} {
		if !strings.Contains(said, want) {
			t.Errorf("the markup does not say %q: %s", want, said)
		}
	}
	back := pagesOfHTML(said)
	if len(back) != 2 || !back[0].Cover || back[0].Title != `季度"总结"` || back[0].Theme != "navy" || back[1].Title != "趋势 & 对比" || back[1].Theme != "dark" || back[1].Layout != LayoutChart {
		t.Errorf("what was written does not read back: %+v", back)
	}
	// A page section that says it is a cover by its layout is one.
	if pages := pagesOfHTML(`<section class="page" data-layout="cover"><h1>封面</h1></section>`); len(pages) != 1 || !pages[0].Cover {
		t.Errorf("a cover by its layout: %+v", pages)
	}
}

// A page set goes to the document service under the name of the whole set's
// own when it has one, on its html element: the service writes that name in the
// running header of every page, and never the title of the first page, which
// names a page. A set that names itself nowhere goes as it is.
func TestAPageSetIsSentUnderTheNameOfTheWholeSet(t *testing.T) {
	pages := []Page{{Title: "项目背景", HTML: "<h2>项目背景</h2><p>一</p>"}, {Title: "现有痛点", HTML: "<h2>现有痛点</h2>"}}
	titled := pageDocumentTitled(KindSlides, "navy", `企业AI"知识库"与智能办公解决方案`, pages)
	if !strings.Contains(titled, `<html lang="zh-CN" data-kind="slides" data-theme="navy" data-title="企业AI&quot;知识库&quot;与智能办公解决方案">`) {
		t.Errorf("the markup does not carry the name of the set: %s", titled)
	}
	if strings.Count(titled, "data-title=") != 3 || !strings.Contains(titled, `<section class="page" data-title="项目背景">`) {
		t.Errorf("the pages changed: %s", titled)
	}
	if plain := pageDocumentTitled(KindDocument, "", "总结", pages); !strings.Contains(plain, `<html lang="zh-CN" data-kind="document" data-title="总结">`) {
		t.Errorf("a document with no theme named: %s", plain)
	}
	if unnamed := pageDocumentTitled(KindSlides, "navy", "", pages); unnamed != pageDocument(KindSlides, "navy", pages) {
		t.Errorf("a set that names itself nowhere is not sent as it is: %s", unnamed)
	}
}

// The look a page set is named by is the one most of its pages are written in.
func TestAPageSetIsNamedByTheThemeMostOfItsPagesAreIn(t *testing.T) {
	if theme := themeOf([]Page{{Theme: "navy"}, {Theme: "dark"}, {Theme: "dark"}, {}, {Theme: "fresh"}}); theme != "dark" {
		t.Errorf("theme %q", theme)
	}
	if theme := themeOf([]Page{{Theme: "navy"}, {Theme: "dark"}}); theme != "navy" {
		t.Errorf("of two equally many, the first: %q", theme)
	}
	if theme := themeOf(nil); theme != "" {
		t.Errorf("no pages, no theme: %q", theme)
	}
}

// Text a caller already had is written up: a deck is slides between rules, a
// document is one flowing page, raw HTML is left out, and nothing is fetched.
func TestMarkdownIsWrittenUpAsPages(t *testing.T) {
	deck := "# 第一页\n\n- 要点一\n- 要点二\n\n---\n\n## 第二页\n\n| 列 | 值 |\n| --- | --- |\n| a | 1 |\n\n---\n\n第三页 <script>alert(1)</script> ![示意图](https://example.com/a.png) ![内嵌](data:image/png;base64,iVBORw0KGgo=)"
	if kind := markdownKind(deck); kind != KindSlides {
		t.Fatalf("kind %q", kind)
	}
	pages := markdownPages(deck, KindSlides)
	if len(pages) != 3 {
		t.Fatalf("got %d pages: %+v", len(pages), pages)
	}
	for i, want := range [][]string{{"<h1>第一页</h1>", "<li>要点一</li>"}, {"<h2>第二页</h2>", "<table>", "<td>a</td>"}, {"第三页", "示意图", "data:image/png;base64,iVBORw0KGgo="}} {
		for _, part := range want {
			if !strings.Contains(pages[i].HTML, part) {
				t.Errorf("page %d lacks %q: %s", i+1, part, pages[i].HTML)
			}
		}
		if strings.Contains(pages[i].HTML, "<script") || strings.Contains(pages[i].HTML, "<hr") || strings.Contains(pages[i].HTML, "example.com") {
			t.Errorf("page %d keeps what should be out: %s", i+1, pages[i].HTML)
		}
	}
	// A line of dashes under a line of text underlines it; it does not split.
	note := "标题一\n---\n\n正文一段，很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长。\n\n标题二\n---\n\n正文二。"
	if kind := markdownKind(note); kind != KindDocument {
		t.Fatalf("an underlined heading made a deck of a note: %q", kind)
	}
	pages = markdownPages(note, KindDocument)
	if len(pages) != 1 || !strings.Contains(pages[0].HTML, "<h2>标题一</h2>") || !strings.Contains(pages[0].HTML, "<h2>标题二</h2>") {
		t.Fatalf("pages %+v", pages)
	}
	// A deck asked of Markdown that separates nothing: a slide per heading.
	pages = markdownPages("开场白一句话。\n\n## 第一节\n\n正文一\n\n### 小节\n\n正文\n\n## 第二节\n\n正文二", KindSlides)
	if len(pages) != 3 || !strings.Contains(pages[0].HTML, "开场白") || !strings.Contains(pages[1].HTML, "<h2>第一节</h2>") || strings.Contains(pages[2].HTML, "第一节") {
		t.Fatalf("got %d pages: %+v", len(pages), pages)
	}
}

// Stray tags in prose are text: they do not make the text HTML, and what they
// wrap stays.
func TestStrayTagsInProseAreText(t *testing.T) {
	text := "## 结论\n\n这是<b>重点</b>，还有 <br> 一行。<span>结束</span>"
	if looksLikeHTML(text) {
		t.Fatalf("prose with tags in it was taken for HTML")
	}
	spec, err := Prepare(Input{Text: text, Shape: ShapeText})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if spec.Path != PathMarkdown || spec.Format != FormatDOCX || spec.Kind != KindDocument {
		t.Fatalf("path %q, format %q, kind %q", spec.Path, spec.Format, spec.Kind)
	}
	if html := spec.Pages[0].HTML; !strings.Contains(html, "重点") || !strings.Contains(html, "一行。") || !strings.Contains(html, "结束") || strings.Contains(html, "<b>") || strings.Contains(html, "<span>") {
		t.Fatalf("the words the tags wrapped were lost, or the tags stayed: %s", html)
	}
	for _, whole := range []string{"<!doctype html><html><body><h1>页</h1></body></html>", "<div class=\"page\"><h2>页</h2></div>", "<p>段落</p>"} {
		if !looksLikeHTML(whole) {
			t.Errorf("%q is HTML and was taken for prose", whole)
		}
	}
}

// A caller's HTML is a page, or the sections it says are pages.
func TestCallersHTMLIsReadIntoPages(t *testing.T) {
	whole := "<!doctype html><html><head><title>题目</title><style>p{color:red}</style></head><body class=\"cover\"><h1>封面</h1><script>x()</script></body></html>"
	pages := pagesOfHTML(sanitizeHTML(whole))
	if len(pages) != 1 || !pages[0].Cover || !strings.HasPrefix(pages[0].HTML, "<h1>封面</h1>") || strings.Contains(pages[0].HTML, "script") || strings.Contains(pages[0].HTML, "color:red") {
		t.Fatalf("pages %+v", pages)
	}
	pages = pagesOfHTML("<section class=\"page\"><h2>一</h2></section><section class='page slide' data-layout='stats'><b>1</b></section>")
	if len(pages) != 2 || pages[1].Layout != "stats" {
		t.Fatalf("pages %+v", pages)
	}
	// A section that is not a page is content.
	if pages = pagesOfHTML("<section><h2>一</h2></section>"); len(pages) != 1 || !strings.Contains(pages[0].HTML, "<section>") {
		t.Fatalf("pages %+v", pages)
	}
	if pages = pagesOfHTML("  "); pages != nil {
		t.Fatalf("blank markup made a page: %+v", pages)
	}
	// Written out as an HTML file, it is the caller's text as it is.
	spec, err := Prepare(Input{Text: whole, Shape: ShapeText, Format: FormatHTML})
	if err != nil || spec.Path != PathText || spec.Text != whole {
		t.Fatalf("an HTML file was changed: %+v %v", spec, err)
	}
}
