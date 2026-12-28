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
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"hanhai-mingwei/internal/docgen/progress"
)

// The plan of a document the system lays out, settled before a word of it is
// written: for a deck, what each page is to say and how it is laid out; for a
// text document, what each part is to say and how long it is. A document the
// request asked for a number of pages, however strictly, is planned by the
// model that will write it, and the plan is held to that count before anything
// is written against it. What is left of the plan when the document is laid
// out is checked against a count the request asked for, and what does not add
// up is revised. A document the request says enough of, and no count of, is
// planned the same way: there the model settles the count itself, and the plan
// is only kept to what a document of its kind runs to. Where no plan can be
// had, the document is written without one, and that is said of what is
// delivered. A deck the request only named is planned in the same answer as
// its content.

// plannedPage is one page of a deck, or one part of a text document, as it was
// planned.
type plannedPage struct {
	// Title is the page's own title.
	Title string `json:"title"`
	// Layout is one of the document service's layouts as the plan named it,
	// lower case; empty leaves the choice to the content.
	Layout string `json:"layout,omitempty"`
	// Point is what the page is to say, in a sentence; for a part of a text
	// document, how long it is to be as well.
	Point string `json:"point,omitempty"`
}

const (
	// planTokens is what a model may write of a plan.
	planTokens = 2048
	// mostListedInARow is how many content pages in a row may be laid out the
	// same way in a plan. More read as one long list.
	mostListedInARow = 3
	// documentCoverFrom and documentContentsFrom are the counts of pages from
	// which a document asked for exactly a number of pages is given a cover,
	// and a contents page, where the user said nothing of either.
	documentCoverFrom    = 3
	documentContentsFrom = 5
	// documentPageWords is what a page of a document's text holds, in
	// characters, at the density the service lays it out with by default and
	// with room for a heading. What a plan's lengths are figured in.
	documentPageWords = 800
	// fewestPlannedPages and mostPlannedPages are how many pages a deck the
	// request left to its own length may be planned with; fewestPlannedParts
	// and mostPlannedParts how many parts a text document may be.
	fewestPlannedPages, mostPlannedPages = 3, 40
	fewestPlannedParts, mostPlannedParts = 2, 12
	// documentWords is what a text document the request left to its own
	// length is planned at, in characters, in all.
	documentWords = 2000

	// The openings of what a model is told before it plans.
	deckPlannerOpening     = "你是演示文稿策划。"
	documentPlannerOpening = "你是文档策划。"
)

// plannedLayouts are the layouts a content page of a plan may name, in the
// order they are offered in.
var plannedLayouts = []string{LayoutBullets, LayoutTwoColumn, LayoutTable, LayoutChart, LayoutStats, LayoutProcess, LayoutTimeline, LayoutArchitecture, LayoutCompare}

// layoutRules tell a model which layout suits what, wherever it names layouts:
// in a plan of its own or at the head of its content.
var layoutRules = "\n- layout 只能从这些里选，或留空（\"\"）交给系统按内容选择：" + strings.Join(plannedLayouts, "、") +
	"\n- 讲步骤用 process，讲时间安排用 timeline，讲系统或组织怎么分层用 architecture，讲几个方案的差别用 compare，有可比的数字用 chart，讲成果用 stats，并列的几组要点用 two-column，逐条数据用 table；同一版式不要连续超过 3 页，bullets 不要超过内容页的一半。" +
	"\n- 数字只用材料里有的；没有可靠数字的页不要用 chart、stats；table 可以用来逐项比较有依据的文字信息。"

// planKeys are what a page plan has at its top.
var planKeys = map[string]bool{"pages": true, "plan": true, "outline": true, "slides": true}

// writtenOn are what a slide carries once it is written. Slides offered where
// a plan was asked for are a plan only where none of it is on them.
var writtenOn = []string{"bullets", "columns", "stats", "steps", "layers", "table", "chart", "image", "lead", "kicker", "callout", "meta", "rows", "header", "items", "html"}

// preparePlan reads a model's plan: its pages in order, each with its title,
// the layout it asked for and what the page is to say.
func preparePlan(text string) (*Spec, error) {
	value, _, err := extractJSON(text, func(value any) bool { return namesTop(value, planKeys) })
	if err != nil {
		return nil, err
	}
	object, _ := value.(map[string]any)
	if inner, wrapped := Unwrap(object); wrapped && !hasKey(object, planKeys) {
		object = inner
	}
	items, _ := arrayOf(firstOf(object, "pages", "plan", "outline"))
	if object == nil {
		// The pages as a list, with nothing around them.
		items, _ = value.([]any)
	} else if items == nil {
		// Slides offered as a plan.
		items, _ = arrayOf(object["slides"])
	}
	if !plannedOnly(items) {
		return nil, redo(`plan page by page before anything is written, as {"pages":[{"title":"…","layout":"…","point":"…"}]}, with nothing of the content on it`)
	}
	spec := &Spec{Plan: plannedOf(items)}
	if len(spec.Plan) == 0 {
		return nil, redo(`plan page by page, as {"pages":[{"title":"…","layout":"…","point":"…"}]}`)
	}
	return spec, nil
}

// plannedOnly says a list holds pages of a plan and not pages already
// written: each is a title, or what a plan says of a page, and nothing more.
func plannedOnly(items []any) bool {
	if len(items) == 0 {
		return false
	}
	for _, item := range items {
		typed, isObject := item.(map[string]any)
		if !isObject {
			continue
		}
		if len(typed) == 0 {
			return false
		}
		for key := range typed {
			if slices.Contains(writtenOn, key) {
				return false
			}
		}
	}
	return true
}

// plannedOf reads the pages of a plan: each its title, the layout it asked
// for and what the page is to say. What is neither is left out.
func plannedOf(items []any) []plannedPage {
	var plan []plannedPage
	for _, item := range items {
		page := plannedPage{}
		switch typed := item.(type) {
		case map[string]any:
			page.Title = Text(firstOf(typed, "title", "heading", "name"))
			page.Layout = strings.ToLower(strings.TrimSpace(Text(typed["layout"])))
			page.Point = Text(firstOf(typed, "point", "purpose", "summary", "content", "desc", "text"))
		case string:
			page.Title = Text(typed)
		default:
			continue
		}
		if page.Title != "" || page.Point != "" {
			plan = append(plan, page)
		}
	}
	return plan
}

// planWanted says a document is planned before it is written, by a plan of
// the model's own that is held to what was asked: one the system lays out,
// that was asked for a number of pages, however strictly it was meant, or
// that says enough for its pages or its parts to be settled first. A deck the
// request only named is planned in the same answer as its content, and a deck
// the model designs page by page lays its pages out as it writes them.
func (a *ask) planWanted() bool {
	return a.Path == PathTemplate && (a.Pages > 0 || a.asked.involved(a.Kind, a.Material))
}

// planPages has the model plan a document before it writes a word of it, and
// holds the plan to the count the request asked for before it is taken, or,
// where it asked for none, to what a document of its kind runs to. What comes
// back says whether a plan was had: where none was, the caller writes the
// document without one, and says so.
func (g *Generator) planPages(ctx context.Context, writer ChatModel, made *ask, request Request) bool {
	// The plan is its own step, told before the model is asked for it, and
	// never inside answer: a plan asked for again is still planning.
	progress.Tell(ctx, progress.Planning)
	planner := *made
	planner.Tokens = planTokens
	system, user := planMessages(request, made)
	plan, err := g.answer(ctx, writer, &planner, system, user, ShapePlan, func(spec *Spec) error {
		if made.Kind != KindSlides {
			// The parts of a text document are not its pages: each is at
			// least half of one. Left to its own length, a document is kept
			// to what a document runs to in parts.
			switch {
			case made.Pages > 0 && len(spec.Plan) > 2*made.Pages:
				return redo(fmt.Sprintf("the plan has %d parts and the document was asked for %s: a part of it is at least half a page", len(spec.Plan), made.PagesRule.askedSaid(made.Pages)))
			case made.Pages == 0 && (len(spec.Plan) < fewestPlannedParts || len(spec.Plan) > mostPlannedParts):
				return redo(fmt.Sprintf("the outline has %d parts: a document is planned in %d to %d parts", len(spec.Plan), fewestPlannedParts, mostPlannedParts))
			}
			return nil
		}
		// Where the request named no count, the model settles it: a deck is
		// kept to what a deck runs to in pages.
		switch {
		case made.Pages > 0 && made.PagesRule.off(made.Pages, len(spec.Plan)) != 0:
			return redo(fmt.Sprintf("the plan has %d pages and the document was asked for %s", len(spec.Plan), made.PagesRule.askedSaid(made.Pages)))
		case made.Pages == 0 && (len(spec.Plan) < fewestPlannedPages || len(spec.Plan) > mostPlannedPages):
			return redo(fmt.Sprintf("the plan has %d pages: a deck is planned in %d to %d pages", len(spec.Plan), fewestPlannedPages, mostPlannedPages))
		}
		for i, topic := range made.asked.slideTopics() {
			if i >= len(spec.Plan) || spec.Plan[i].Layout == LayoutCover || !strings.Contains(spec.Plan[i].Title, topic) {
				return redo(fmt.Sprintf("第 %d 页应讲“%s”，页标题包含这个主题，不另加封面。", i+1, topic))
			}
		}
		if !made.noCover() && spec.Plan[0].Layout != LayoutCover {
			return redo("the first page of the plan must be the cover, with layout cover")
		}
		return nil
	})
	if err != nil {
		return false
	}
	made.Plan = plan.Plan
	made.Hints = made.plannedHints()
	return true
}

// keepPlan takes the plan a model wrote at the head of its content, where no
// plan was made before the content: it says how each page is to be laid out.
func (a *ask) keepPlan(spec *Spec) {
	if len(a.Plan) == 0 && len(spec.Plan) > 0 {
		a.Plan = spec.Plan
		a.Hints = a.plannedHints()
	}
}

// noCover says the request asked that the document have no cover.
func (a *ask) noCover() bool { return a.Cover != nil && !*a.Cover }

// plannedHints is the layout each page of a plan is laid out in: one the
// document service lays out from content, that the request did not say not to
// use, and never more than a few content pages of one layout in a row. A
// page the model cannot supply a picture for is left to its content, and so
// is a contents page, which the service makes itself or not at all. So is a
// page planned as a list: a list is what a page of points is laid out as
// anyway, and a hint for it would only lay a page that was written with more
// on it as nothing but its points.
func (a *ask) plannedHints() []string {
	return a.layouts(true)
}

// A list can guide the writer, but should not override structured content
// already present when composing a slide.
func (a *ask) layouts(forRenderer bool) []string {
	hints := make([]string, len(a.Plan))
	previous, inARow := "", 0
	for i, page := range a.Plan {
		layout := page.Layout
		if layout == LayoutImageText || !isLayout(layout) || a.asked.refuses(layout) {
			layout = ""
		}
		if i > 0 && layout != "" && layout == previous {
			inARow++
		} else {
			previous, inARow = layout, 1
		}
		if (layout != "" && layout != LayoutCover && inARow > mostListedInARow) || (forRenderer && layout == LayoutBullets) {
			layout = ""
		}
		hints[i] = layout
	}
	return hints
}

// pagesTold is how many pages a model is asked to plan, in the words of the
// rule the count was asked under.
func (a *ask) pagesTold() string {
	if a.Pages == 0 {
		// The request named no count: the model settles it by the content.
		return "按内容定（用户没有指定页数，一般 6 到 15 页；内容多就多排，不要为凑页数拆页）"
	}
	pages := strconv.Itoa(a.Pages)
	switch a.PagesRule {
	case pagesAbout:
		return "以 " + pages + " 项为准，" + strconv.Itoa(a.Pages-aboutSlack(a.Pages)) + " 到 " + strconv.Itoa(a.Pages+aboutSlack(a.Pages)) + " 项都可以"
	case pagesLeast:
		return "不少于 " + pages + " 项，内容多就多写几项"
	case pagesMost:
		return "不超过 " + pages + " 项，内容够就写满，不要为凑页数加内容项"
	}
	return "正好 " + pages + " 项"
}

// settles says whether a text document has a cover and a contents page. An
// official paper, a notice, an application or minutes opens on its own first
// page: neither is made before it where the request did not ask for either. A
// document asked for exactly a number of pages is planned against that count,
// cover and contents page included: where the user said nothing of either,
// both are made from documentCoverFrom pages on, and a contents page only from
// documentContentsFrom, so that the pages left to the text are known
// beforehand. Any other document is the document service's to decide.
func (a *ask) settles(document bool) {
	if !document {
		return
	}
	cover, contents := a.asked.cover, a.asked.toc
	switch {
	case a.asked.plain:
		cover, contents = cmp.Or(cover, boolOf(false)), cmp.Or(contents, boolOf(false))
	case a.Pages > 0 && a.PagesRule == pagesExact:
		cover, contents = cmp.Or(cover, boolOf(a.Pages >= documentCoverFrom)), cmp.Or(contents, boolOf(a.Pages >= documentContentsFrom))
	}
	a.Cover, a.TOC = cover, contents
}

// textPages is how many pages of a document are left to its text, of the
// count it was asked for: what its cover and its contents page take is not
// the text's, and a part the service has not decided on is counted as made.
func (a *ask) textPages() int {
	made := 0
	for _, part := range []*bool{a.Cover, a.TOC} {
		if part == nil || *part {
			made++
		}
	}
	return max(1, a.Pages-made)
}

// lengthSaid is what a text document was asked of its length, as a model is
// told it: the count and how strictly, what a page holds, what the service
// makes besides the text, and how long the text is to be.
func (a *ask) lengthSaid() string {
	room := "A4，标准疏密下每页正文约 " + strconv.Itoa(documentPageWords) + " 字"
	if a.Pages == 0 {
		// The request named no count of pages: the document is planned at
		// what it asked for in characters, or at what a document runs to.
		total := wordsIn(a.asked.said())
		if total == 0 {
			total = documentWords
		}
		return "篇幅要求：用户没有指定页数，全文约 " + strconv.Itoa(total) + " 字（" + room + "）。各部分的字数加起来要等于总字数。"
	}
	pages := a.PagesRule.askedSaid(a.Pages)
	if a.PagesRule == pagesExact {
		cover, contents := a.Cover == nil || *a.Cover, a.TOC == nil || *a.TOC
		switch {
		case cover && contents:
			room += "；系统会生成封面和目录，各占一页，都算在这 " + strconv.Itoa(a.Pages) + " 页里"
		case cover:
			room += "；系统会生成封面，占一页，算在这 " + strconv.Itoa(a.Pages) + " 页里"
		case contents:
			room += "；系统会生成目录，占一页，算在这 " + strconv.Itoa(a.Pages) + " 页里"
		default:
			room += "；不生成封面和目录"
		}
	} else {
		room += "；有标题时系统会生成封面，章节不少于 3 个时生成目录，都算在总页数里"
	}
	text := a.textPages()
	return "篇幅要求：" + pages + "（" + room + "）。正文按约 " + strconv.Itoa(text) + " 页的篇幅规划，合计约 " + strconv.Itoa(text*documentPageWords) + " 字。"
}

// planMessages is what a model is told to plan a document: the shape of a
// plan and what makes one worth writing, the count it is held to, and the
// request as the user wrote it.
func planMessages(request Request, made *ask) (system, user string) {
	var out strings.Builder
	if made.Kind == KindSlides {
		out.WriteString(deckPlannerOpening + "这一步只做逐页计划，不写正文：根据用户的要求，把演示文稿规划成要求的页数。只输出一个 JSON 对象，不要代码块标记，不要解释说明：")
		out.WriteString(`{"pages":[{"title":"这一页的标题","layout":"版式","point":"这一页讲什么、用什么内容讲，一句话"}]}`)
		if made.noCover() {
			out.WriteString("\n- pages " + made.pagesTold() + "，都是内容页：用户不要封面，不写封面项。")
		} else {
			out.WriteString("\n- pages " + made.pagesTold() + "：第 1 项是封面（layout 写 \"cover\"，title 写演示文稿的名称），其余是内容页；封面也算在总页数里。")
		}
		out.WriteString(layoutRules)
		out.WriteString("\n- 每一页只讲一件事，point 写明这一页的要点；每一页的 title 是这一页自己的标题，不要几页重复同一个标题。")
	} else {
		out.WriteString(documentPlannerOpening + "这一步只做提纲，不写正文：根据用户的要求，规划这份文档分几部分、每部分讲什么、大约写多少字。只输出一个 JSON 对象，不要代码块标记，不要解释说明：")
		out.WriteString(`{"pages":[{"title":"这一部分的标题","point":"这一部分讲什么、大约多少字"}]}`)
		out.WriteString("\n- 每一部分只讲一个主题，标题是这一部分自己的；各部分的字数加起来要等于总字数。")
		out.WriteString("\n- 数字只用材料里有的；没有可靠数字的部分不要安排表格和图表。")
		if made.Pages == 0 {
			out.WriteString("\n- 分几部分由你按内容定，一般 " + strconv.Itoa(fewestPlannedParts) + " 到 8 部分，每部分写一个主题；不要为凑数拆分。")
		}
	}
	if wanted := made.asked.notWanted; len(wanted) > 0 {
		out.WriteString("\n- 用户明确不要：" + strings.Join(wanted, "、") + "，计划里不要出现。")
	}
	user = made.asked.wording()
	if around := askedOf(request, made.Kind)["requirements"]; around != "" {
		user += "\n" + around
	}
	if made.Title != "" {
		if made.Kind == KindSlides {
			user += "\n演示文稿的名称是《" + made.Title + "》。"
		} else {
			user += "\n文档的名称是《" + made.Title + "》。"
		}
	}
	if made.Kind == KindSlides {
		if made.Pages == 0 {
			return out.String(), user + "\n请给出逐页计划。"
		}
		return out.String(), user + "\n请给出" + made.PagesRule.askedSaid(made.Pages) + "的逐页计划。"
	}
	return out.String(), user + "\n" + made.lengthSaid() + "\n请给出这份文档的提纲。"
}

// planSaid is what a model is told of a document's pages before it writes
// them. Where the request named a count, it is the count, and the plan where
// one was made; where it named none and a plan was made, it is the plan and
// the count the plan settled. Where a deck has no plan, it is the plan the
// model is to write at the head of its answer. A deck the model designs page
// by page is told nothing, and so is a text document the request only named.
func (a *ask) planSaid() string {
	if a.Path != PathTemplate {
		return ""
	}
	var out strings.Builder
	if !a.planWanted() || (a.Kind == KindSlides && a.Pages == 0 && len(a.Plan) == 0) {
		// A deck with no plan of its own, whether the request only named it or
		// no plan could be had, plans itself at the head of its answer.
		if a.Kind != KindSlides {
			// A text document the request only named follows the prompt set's structure.
			return ""
		}
		out.WriteString(`先在 JSON 的最前面写 "plan"（逐页计划，只写每一页的标题、版式和要点，不写正文），再照计划写 slides：{"theme":"…","plan":[{"title":"这一页的标题","layout":"版式","point":"这一页讲什么，一句话"}],"slides":[…]}`)
		out.WriteString("\n- 每一页只讲一件事；每一页的 title 是这一页自己的标题，不要几页重复同一个标题。")
		if a.noCover() {
			out.WriteString("\n- 不写封面，第一页直接讲内容。")
		} else {
			out.WriteString("\n- 第一页是封面（layout 写 \"cover\"）。")
		}
		out.WriteString(layoutRules)
		return out.String()
	}
	if a.Kind == KindSlides {
		if a.Pages == 0 {
			// The request named no count: the count is what the plan settled.
			out.WriteString("页数：用户没有指定，按下面的逐页计划写，共 " + strconv.Itoa(len(a.Plan)) + " 页；内容够就多写一页，不要为凑页数拆页。")
		} else if a.noCover() {
			out.WriteString("页数要求：" + a.PagesRule.askedSaid(a.Pages) + "；slides 里" + a.pagesTold() + "内容页，用户不要封面，不写封面项。")
		} else {
			out.WriteString("页数要求：" + a.PagesRule.askedSaid(a.Pages) + "，封面和目录都算在总页数里；slides 里" + a.pagesTold() + "，第 1 项是封面（layout 写 \"cover\"）。")
		}
	} else {
		out.WriteString(a.lengthSaid())
	}
	if len(a.Plan) == 0 {
		if a.Kind == KindSlides {
			out.WriteString("\n先逐页想好每一页讲什么再写：每一页只讲一件事，内容以一页放得下为准，不要把一页的内容写到两页，也不要把一页拆成两页凑数。")
		} else {
			out.WriteString("\n先想好分几部分、每部分大约多少字再写：每一部分只讲一个主题，各部分的字数加起来要等于总字数。")
		}
		return out.String()
	}
	if a.Kind == KindSlides {
		return out.String() + a.planPut("\n请严格按下面的逐页计划写，每一页的标题、版式和要点照计划：")
	}
	return out.String() + a.planPut("\n请按下面的提纲写，每一部分的标题和篇幅照提纲：")
}

// planPut is the plan as a model is shown it, behind lead: each page in
// order, by its title, the layout it is laid out in and what it is to say.
// Empty where no plan was made.
func (a *ask) planPut(lead string) string {
	if len(a.Plan) == 0 {
		return ""
	}
	page := "部分"
	var out strings.Builder
	if a.Kind == KindSlides {
		page = "页"
	}
	out.WriteString(lead)
	layouts := a.layouts(false)
	for i, planned := range a.Plan {
		parts := make([]string, 0, 3)
		if planned.Title != "" {
			parts = append(parts, planned.Title)
		}
		if layouts[i] != "" {
			parts = append(parts, layouts[i])
		}
		if planned.Point != "" {
			parts = append(parts, planned.Point)
		}
		out.WriteString("\n第 " + strconv.Itoa(i+1) + " " + page + "｜" + strings.Join(parts, "｜"))
	}
	return out.String()
}

// unplannedSaid is what the user is told of a document that was to be planned
// and was not: the plan was not had, and the document was written without it.
func (a *ask) unplannedSaid() string {
	if a.Kind == KindSlides {
		if a.Pages == 0 {
			return "逐页计划没有做成：模型没有给出可用的逐页计划，这一版是直接写的，没有按计划生成"
		}
		return "逐页计划没有做成：模型没有给出符合页数要求的计划，这一版是按页数要求直接写的，没有按计划生成"
	}
	if a.Pages == 0 {
		return "提纲没有做成：模型没有给出可用的提纲，这一版是直接写的，没有按提纲生成"
	}
	return "提纲没有做成：模型没有给出可用的提纲，这一版是按篇幅要求直接写的，没有按提纲生成"
}

// hints is the layout planned for each of a deck's slides, by its position;
// nil where nothing was planned, or where the slides are not as many as the
// plan's pages, which is said of the count and not of each page. A page of
// content is never made the cover by its hint: what the model wrote on it
// would be thrown away.
func (a *ask) hints(deck *Deck) []string {
	if len(a.Hints) == 0 || deck == nil || len(deck.Slides) != len(a.Hints) {
		return nil
	}
	hints := slices.Clone(a.Hints)
	for i, hint := range hints {
		if deck.Slides[i].Layout == LayoutArchitecture && len(deck.Slides[i].Layers) >= 2 {
			hints[i] = LayoutArchitecture
		}
		if hint == LayoutCover && deck.Slides[i].Layout != LayoutCover && slideHasBody(deck.Slides[i]) {
			hints[i] = ""
		}
	}
	return hints
}
