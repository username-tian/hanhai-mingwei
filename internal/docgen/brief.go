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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The brief of a request: what the user asked of a document, read off the
// user's own words before anything else is read. An assistant that passes a
// request on may write its own summary of what was asked; where the two say
// different things, the user's words are right.

// spokenMark is how a caller that has the user's words in no field of their
// own joins what an assistant made of them to the words themselves: what
// follows it is the user's, and what stands before it is the assistant's
// reading of the same. A caller that hands the words in Request.UserText needs
// no mark.
const spokenMark = "（用户本轮原话。与上面的归纳不一致时，以用户原话为准）"

// restatedMark stands between the user's words and what the assistant made of
// them, where a model is shown both.
const restatedMark = "\n\n（助手对上面要求的归纳，仅作补充；与用户原话不一致时，以用户原话为准）\n"

// pagesRule is how strictly the page count a request names is meant.
type pagesRule string

const (
	// pagesExact is a count to meet, page for page. It is what a request asks
	// for that names a number and says no more.
	pagesExact pagesRule = "exact"
	// pagesAbout allows a tenth either way, and never less than one page.
	pagesAbout pagesRule = "about"
	// pagesLeast is a floor, and pagesMost a ceiling.
	pagesLeast pagesRule = "least"
	pagesMost  pagesRule = "most"
)

// mostPagesWanted is the most pages a request is read as asking for.
const mostPagesWanted = 200

// aboutSlack is how many pages either way a count asked for "左右" may be off
// and still meet it, and never less than one. It is what the document service
// allows the same count.
func aboutSlack(asked int) int {
	return max(1, (asked+5)/10)
}

// off is how many pages a document of has pages has too many (positive) or
// too few (negative) against the count asked for under the rule, cover
// included; 0 where the rule is met. Only "左右" has any room: a count asked
// for on its own is one to meet, page for page.
func (rule pagesRule) off(asked, has int) int {
	switch rule {
	case pagesLeast:
		if has >= asked {
			return 0
		}
	case pagesMost:
		if has <= asked {
			return 0
		}
	case pagesAbout:
		if slack := aboutSlack(asked); has >= asked-slack && has <= asked+slack {
			return 0
		}
	}
	return has - asked
}

// askedSaid is a count of pages as the user is told it was asked for.
func (rule pagesRule) askedSaid(asked int) string {
	pages := strconv.Itoa(asked)
	switch rule {
	case pagesAbout:
		return pages + " 页左右（" + strconv.Itoa(asked-aboutSlack(asked)) + " 到 " + strconv.Itoa(asked+aboutSlack(asked)) + " 页）"
	case pagesLeast:
		return "至少 " + pages + " 页"
	case pagesMost:
		return "不超过 " + pages + " 页"
	}
	return "正好 " + pages + " 页"
}

// brief is what a request asks of a document.
type brief struct {
	// original is the request in the user's own words, and restated what an
	// assistant made of them. A request that came straight from a user is all
	// original.
	original string
	restated string
	// title is the name the request gives the document, when it gives one.
	title string
	// pages is how many pages the document was asked for in all, cover
	// included, and rule how strictly; 0 when no number was named.
	pages int
	rule  pagesRule
	// cover and toc say whether a cover and a table of contents are wanted;
	// nil leaves it to the document service.
	cover *bool
	toc   *bool
	// notWanted is what the request said not to put in the document, in its words.
	notWanted []string
	// plain is a document that is an official paper, a notice, an application
	// or minutes: such a document opens on its own first page.
	plain bool
	// landscape says a document was asked for its pages turned to A4
	// landscape. A document asked for no turn has the portrait page.
	landscape bool
}

// words is a request as the user's own words and as what an assistant made of
// them. The user's words are UserText where the caller handed them apart, and
// what the assistant made of them is then Text; where Text carries the mark
// as well, only what stands before it is the assistant's. A caller that hands
// no UserText may still join the two in Text, the assistant's reading first
// and the user's words after spokenMark; one that hands neither has the
// user's words in Text alone.
func (r Request) words() (original, restated string) {
	original, restated = strings.TrimSpace(r.UserText), strings.TrimSpace(r.Text)
	before, after, marked := strings.Cut(restated, spokenMark)
	switch {
	case original == "":
		if marked {
			original, restated = strings.TrimSpace(after), strings.TrimSpace(before)
		} else {
			original = restated
		}
	case marked:
		restated = strings.TrimSpace(before)
	}
	if restated == original {
		restated = ""
	}
	return original, restated
}

// handedOver says the words of the turn only went ahead with what was agreed
// before it, or answered a question asked about it: they ask for no document
// of their own. What such words do not say is read off what an assistant made
// of the request, which holds what was agreed; where the user asked for the
// document in the words themselves, nothing is read off the assistant's
// reading but the name.
func (b brief) handedOver() bool {
	return b.restated != "" && handedOver(b.original)
}

// said is the words that state the request: the user's own, or, where they
// only went ahead with what was agreed, what was agreed as the assistant
// wrote it.
func (b brief) said() string {
	if b.handedOver() {
		return b.restated
	}
	return b.original
}

// briefOf reads a request. What the user's own words say is what the brief
// holds, page for page: where the user said nothing of a cover, of a table of
// contents, of the count, of what is not to be in the document or of the turn
// of its pages, and the words of the turn only went ahead with what was
// agreed, what the assistant made of the request stands in for each of them.
func briefOf(request Request) brief {
	var b brief
	b.original, b.restated = request.words()
	ask := b.original
	b.title = cmp.Or(titleOfAsk(b.original), titleOfAsk(b.restated))
	b.pages, b.rule = pageCountOf(ask)
	b.cover, b.toc = saidFlag(ask, coverCue, coverWanted), saidFlag(ask, contentsCue, contentsWanted)
	b.notWanted, b.plain = notWantedOf(ask), plainCue.MatchString(ask)
	b.landscape = askedLandscape(ask)
	if b.handedOver() && !namedTurn(ask) {
		// The words of the turn said nothing of the turn of the pages: what was
		// agreed is the assistant's reading to say.
		b.landscape = askedLandscape(b.restated)
	}
	if b.handedOver() {
		if b.pages == 0 {
			b.pages, b.rule = pageCountOf(b.restated)
		}
		b.cover = cmp.Or(b.cover, saidFlag(b.restated, coverCue, coverWanted))
		b.toc = cmp.Or(b.toc, saidFlag(b.restated, contentsCue, contentsWanted))
		if len(b.notWanted) == 0 {
			b.notWanted = notWantedOf(b.restated)
		}
		b.plain = b.plain || plainCue.MatchString(b.restated)
	}
	// What the caller said of a cover and a table of contents is the user's
	// own where it came from the same words, and wins otherwise.
	b.cover, b.toc = cmp.Or(request.Cover, b.cover), cmp.Or(request.TOC, b.toc)
	return b
}

// wording is the request as a model reads it: the user's words as the user
// wrote them, and what an assistant made of them after, as a supplement.
func (b brief) wording() string {
	if b.original == "" || b.restated == "" {
		return b.original + b.restated
	}
	return b.original + restatedMark + b.restated
}

// refuses says the request asked that a layout not be used: what it said not
// to put in the document is what the layout draws.
func (b brief) refuses(layout string) bool {
	for _, not := range b.notWanted {
		if slices.Contains(refusedBy[not], layout) {
			return true
		}
	}
	return false
}

// The counts of pages a request names. A count is read only as the whole
// document's: the number of a page ("第 3 页", "第二页") and a number with no
// unit of pages are not taken for it. A count in Chinese numerals is read up
// to ninety-nine, and 两 hundred; "数十页", "十几页" and "上百页" name no number.
var (
	pageNumeral = `[零〇一二两三四五六七八九十\d]{1,3}`
	// A count of pages is read only where the words before it name no page of
	// the document: not the third page, not the first three, not this page or
	// the next one, and not "数十页" or "十几页".
	chinesePagesCue = regexp.MustCompile(`(^|[^第\d一二两三四五六七八九十零〇数几上成下前后头尾这那哪本该同每整全中])\s*([零〇一二两三四五六七八九十]{1,3})\s*(?:页|頁)`)
	leastPagesCue   = regexp.MustCompile(`(^|[^不没别])(?:至少|不少于|不低于|最少|起码|不能少于|超过|多于)\s*(` + pageNumeral + `)\s*(?:页|頁)|(` + pageNumeral + `)\s*(?:页|頁)\s*(?:起|以上|及以上|或以上)`)
	mostPagesCue    = regexp.MustCompile(`(?:不超过|不多于|不高于|至多|最多|不要超过|别超过|没超过|控制在|不到|不足|少于)\s*(` + pageNumeral + `)\s*(?:页|頁)|(` + pageNumeral + `)\s*(?:页|頁)\s*(?:以内|之内|以下|为限|封顶)`)
	aboutPagesCue   = regexp.MustCompile(`(?:大约|大概|约|差不多|接近)\s*(` + pageNumeral + `)\s*(?:页|頁)|(` + pageNumeral + `)\s*(?:页|頁)\s*(?:左右|上下|前后)`)
	plainCue        = regexp.MustCompile(`通知|申请|会议纪要|纪要|请示|批复|公告|通报|公函`)
	// A word of refusal with 别 in it counts only where the 别 begins a
	// sentence or follows a pause: 分别, 特别 and 区别 are no refusal.
	negatedWords   = regexp.MustCompile(`不要|不用|无需|不需|不加|不必|去掉|去除|省略|省去|免掉|免了|不做|不制作|不生成|不放|不带|不设|不列|(?:^|[，。；,;\n！!？?])\s*别(?:加|用|放|做|带|要|生成)`)
	coverCue       = regexp.MustCompile(`封面|封皮`)
	contentsCue    = regexp.MustCompile(`目录`)
	coverWanted    = regexp.MustCompile(`(?:要|加|带上|带|需要|有|做|放|生成|插入)[^，。；,;\n]{0,4}(?:封面|封皮)|(?:封面|封皮)[^，。；,;\n]{0,4}(?:也要|都要|留着|保留|加上)`)
	contentsWanted = regexp.MustCompile(`(?:要|加|带上|带|需要|有|做|放|生成|插入)[^，。；,;\n]{0,4}目录|目录[^，。；,;\n]{0,4}(?:也要|都要|留着|保留|加上)`)
	refusalWord    = regexp.MustCompile(`不要|不用|无需|不必|不许|不需要|不想要|去除|去掉|(?:^|[，。；,;\n！!？?])\s*别(?:加|用|放|写|做|出现|带|画|插)`)
	// landscapeCue and portraitCue name the two ways the pages of a document
	// can be turned. A slide is turned neither way: 横版 of a deck is its shape.
	landscapeCue = regexp.MustCompile(`(?i)横向|横版|横排|横放|横着|landscape`)
	portraitCue  = regexp.MustCompile(`(?i)纵向|竖向|竖版|竖排|portrait`)
	// turnRefused is a word of refusal right before the turn of the pages it
	// refuses, with what may stand between the two. "能不能做成横向" asks for
	// the turn; it refuses nothing.
	turnRefused  = regexp.MustCompile(`(?i)(?:不要|不用|无需|不需|不必|没必要|不想|别|不是|而非)(?:要|用|做成|是|排|设|为|得)?\s*$`)
	notWantedCue = regexp.MustCompile(`流程图|架构图|时间线|时间轴|对比表|对比|表格|图表|柱状图|折线图|饼图|图片|配图|插图|照片|大数字|数字卡片|卡片|图标`)
	designedCue  = regexp.MustCompile(`发布会|路演|宣传册|宣传海报|产品海报|商业计划`)
)

// refusedBy are the layouts that draw what a request named in saying not to
// put it in the document.
var refusedBy = map[string][]string{
	"流程图": {LayoutProcess},
	"架构图": {LayoutArchitecture},
	"时间线": {LayoutTimeline}, "时间轴": {LayoutTimeline},
	"对比表": {LayoutCompare, LayoutTable}, "对比": {LayoutCompare},
	"表格": {LayoutTable, LayoutCompare},
	"图表": {LayoutTable, LayoutChart}, "柱状图": {LayoutChart}, "折线图": {LayoutChart}, "饼图": {LayoutChart},
	"图片": {LayoutImageText}, "配图": {LayoutImageText}, "插图": {LayoutImageText}, "照片": {LayoutImageText},
	"大数字": {LayoutStats}, "数字卡片": {LayoutStats}, "卡片": {LayoutStats},
}

// pageCountOf is how many pages a request asks its document for in all, cover
// included, and how strictly. The count read nearest the start of the request
// decides where two are named. A count of pages that is the material's, the
// source file's or a part's is not the document's, and is not read. 0 where
// none is.
func pageCountOf(ask string) (int, pagesRule) {
	ask = withoutSourcePages(ask)
	pages, rule, at := qualifiedPageCount(ask, false)
	for _, cue := range []*regexp.Regexp{pagesCue, chinesePagesCue} {
		if count, pos, ok := countIn(ask, cue.FindStringSubmatchIndex(ask)); ok && pos < at {
			pages, rule, at = count, pagesExact, pos
		}
	}
	return pages, rule
}

// Compare numeral positions so “10页左右” keeps its qualifier, even when
// the exact cue also matched. For a single numeral the longer prefix in
// “不要超过” takes priority over the embedded “超过”.
func qualifiedPageCount(text string, feedback bool) (int, pagesRule, int) {
	pages, rule, at, start := 0, pagesExact, len(text)+1, len(text)+1
	for _, cue := range []struct {
		rule pagesRule
		cue  *regexp.Regexp
	}{{pagesLeast, leastPagesCue}, {pagesMost, mostPagesCue}, {pagesAbout, aboutPagesCue}} {
		found := cue.cue.FindStringSubmatchIndex(text)
		count, pos, ok := countIn(text, found)
		if !ok || pos > at || (pos == at && found[0] >= start) {
			continue
		}
		if feedback && partLimit.MatchString(lastClause(text[:found[0]])) {
			continue
		}
		pages, rule, at, start = count, cue.rule, pos, found[0]
	}
	return pages, rule, at
}

// countIn returns the page count and the byte offset of its numeral.
func countIn(ask string, found []int) (int, int, bool) {
	for group := len(found) - 2; group > 0; group -= 2 {
		if from, to := found[group], found[group+1]; from >= 0 && to > from {
			count, ok := pageCountNamed(ask[from:to])
			return count, from, ok
		}
	}
	return 0, 0, false
}

// sourcePages are the counts of pages a request names that are not its
// document's: the material's ("材料共 50 页"), the source file's ("这份 30 页
// 的报告", "根据 50 页的材料", "全文 120 页"), or a part's ("附录 12 页"). Where
// a request names such a count and its own, the document is asked for the
// other: "把这份 50 页的材料做成 5 页的汇报" asks for five pages. Each cue has
// the count as its one group.
var sourcePages = []*regexp.Regexp{
	regexp.MustCompile(`(?:材料|资料|原文|原文档|源文件|源文档|附件|稿子|书稿|论文|合同|标书|白皮书|全文|正文)(?:共|有|是|长达|足有|足|近|约|大概|大约)?\s*(` + pageNumeral + `)\s*(?:页|頁)`),
	regexp.MustCompile(`(?:这|那|该|此)(?:一)?(?:份|篇|本|个|套)?[^，。；,;\n页]{0,6}(` + pageNumeral + `)\s*(?:页|頁)`),
	regexp.MustCompile(`(` + pageNumeral + `)\s*(?:页|頁)\s*(?:多|来)?\s*的\s*(?:附件|原文|论文|文章|书|稿子|合同|标书|白皮书|附录)`),
	regexp.MustCompile(`(?:根据|基于|依据|参考|看了|读了)\s*(?:这|那|该|此)?(?:一)?(?:份|篇|本)?\s*(` + pageNumeral + `)\s*(?:页|頁)`),
	regexp.MustCompile(`(?:附录|附件|摘要|前言|引言|参考文献|第\s*[零〇一二两三四五六七八九十\d]+\s*[章部分节])\s*(?:共|有|是|约|长达)?\s*(` + pageNumeral + `)\s*(?:页|頁)`),
}

// withoutSourcePages is a request with the counts of pages that are not its
// document's taken out of it.
func withoutSourcePages(ask string) string {
	for _, cue := range sourcePages {
		var out strings.Builder
		from := 0
		for _, found := range cue.FindAllStringSubmatchIndex(ask, -1) {
			out.WriteString(ask[from:found[2]])
			out.WriteString("若干")
			from = found[3]
		}
		out.WriteString(ask[from:])
		ask = out.String()
	}
	return ask
}

// What a feedback on a version says of the number of pages the document is to
// have from then on. A request names a count as it likes ("做一份 10 页的
// PPT"); against a version a number of pages is more often a page's own ("第
// 3 页", "有一页是空页"), so a count is read only where the words say it is
// what the whole document is brought to, or by how many pages it changes.
var (
	// broughtTo brings the whole document to a count: "扩到 15 页", "总共 12
	// 页左右".
	broughtTo = regexp.MustCompile(`(?:改成|改为|换作|换成|调整为|调整到|调到|调至|改到|改至|扩到|扩至|扩写成|扩写为|扩成|缩到|缩至|压缩到|压缩为|精简到|精简为|做成|做满|排成|排到|写到|写足|补足|凑足|总共|一共|合计|总数)\s*(?:正好|恰好|大约|大概|约|足|满|是|为|有)?\s*(` + pageNumeral + `)\s*(?:页|頁)\s*(?:左右|上下|以内|之内|以上|起)?`)
	// pagesBrought is the same with the count of pages named for itself:
	// "页数改成 12".
	pagesBrought = regexp.MustCompile(`页数\s*(?:改成|改为|换成|调整为|调整到|调到|调至|改到|设为|定为|是|为|到)\s*(?:正好|恰好|大约|大概|约)?\s*(` + pageNumeral + `)`)
	// partLimit says a count is one on a part of the document: "每章不超过
	// 10 页".
	partLimit = regexp.MustCompile(`每|各(?:页|章|节|部分|段|张)|单[页章节张]|任一|任何[一]?[页章节]`)
	// pageSubject says a count is what becomes of one page of the document,
	// not of the document: "把第 3 页改成两页".
	pageSubject = regexp.MustCompile(`(?:第\s*[零〇一二两三四五六七八九十\d]+\s*[页頁张]|这[一]?[页頁]|那[一]?[页頁]|该[页頁]|此[页頁]|本[页頁]|上[一]?[页頁]|下[一]?[页頁])\s*(?:的)?\s*(?:内容|文字|部分)?\s*$`)
	// mergingPages is pages made one: "两页并成一页", or pages "合并成一页"
	// where the number of them is not said, which is taken for two.
	mergingPages = regexp.MustCompile(`(?:([零〇一二两三四五六七八九十]{1,3})\s*(?:页|頁)\s*)?(?:并|合)\s*(?:并|合)?\s*(?:成|为|作)\s*(?:一|1)\s*(?:页|頁)`)
	// negatedBefore is a word of refusal right before what it refuses.
	negatedBefore = regexp.MustCompile(`(?:不要|不用|无需|不必|不准|不能|不得|别|不)\s*$`)
	// morePages and fewerPages are pages to add or to take away: "加两页",
	// "删掉三页". A count the document is brought to ("扩到 15 页") is read
	// by broughtTo instead: nothing here is followed by 到 or 至.
	morePages  = regexp.MustCompile(`(?:增加|增添|扩充|扩展|扩写|加上|多出|加了|多了|加|增|补|多|添)\s*(` + pageNumeral + `)\s*(?:页|頁)`)
	fewerPages = regexp.MustCompile(`(?:减掉|减去|减少|删掉|删去|删除|去掉|砍掉|压缩|少了|缺了|减|删|砍|缩|少)\s*(` + pageNumeral + `)\s*(?:页|頁)`)
	// keptCount says the number of pages is to stay what it is.
	keptCount = regexp.MustCompile(`页数(?:保持)?(?:不变|照旧|一样|不动)|保持页数|页数照旧`)
)

// pagesSaid is what a feedback says of the number of pages a document is to
// have from then on: the count and how strictly it is meant, and whether
// anything was said. current is how many pages the document has now. A
// feedback that says the count is to stay as it was says no new one: said is
// then false and kept true, and what the request asked is what it is held to.
// The number of a page ("第 3 页", "前 3 页") and a limit on a part ("每章
// 不超过 10 页") are not a count of the document's.
func pagesSaid(feedback string, current int) (pages int, rule pagesRule, said, kept bool) {
	kept = keptCount.MatchString(feedback)
	if at := mergingPages.FindStringSubmatchIndex(feedback); at != nil && !negatedBefore.MatchString(feedback[:at[0]]) {
		// A change by so many pages can only be made of a document whose
		// pages are known.
		if current <= 0 {
			return 0, pagesExact, false, kept
		}
		merged := 2
		if at[2] >= 0 {
			merged, _ = pageCountNamed(feedback[at[2]:at[3]])
		}
		return max(1, current-merged+1), pagesExact, true, kept
	}
	rest := strings.ReplaceAll(feedback, "\n", " ")
	// Read absolute limits before looking for relative changes: 少 in
	// 至少15页 and 多 in 至多15页 are parts of a limit, not a delta.
	if pages, rule, named := feedbackCount(rest); named {
		return pages, rule, true, kept
	}
	by := 0
	if current > 0 {
		for _, change := range []struct {
			cue  *regexp.Regexp
			sign int
		}{{morePages, 1}, {fewerPages, -1}} {
			if found := change.cue.FindStringSubmatch(rest); found != nil {
				if count, named := pageCountNamed(found[1]); named {
					by = change.sign * count
				}
			}
		}
	}
	if by == 0 {
		return 0, pagesExact, false, kept
	}
	return max(1, current+by), pagesExact, true, kept
}

// feedbackCount is the count of pages a feedback says the whole document is to
// have, and how strictly, where it says so: by how strictly a count is meant
// ("至少 15 页"), or by the words that bring the document to it ("扩到 15
// 页"). A number of pages said in passing is not read.
func feedbackCount(feedback string) (int, pagesRule, bool) {
	pages, rule, at := qualifiedPageCount(feedback, true)
	for _, cue := range []*regexp.Regexp{broughtTo, pagesBrought} {
		found := cue.FindStringSubmatchIndex(feedback)
		count, pos, ok := countIn(feedback, found)
		if !ok || pos >= at {
			continue
		}
		if pageSubject.MatchString(strings.TrimLeft(lastClause(feedback[:found[0]]), "请麻烦帮我将把 \t")) {
			continue
		}
		pages, rule, at = count, pagesExact, pos
	}
	return pages, rule, pages > 0
}

// lastClause is what stands after the last pause in a text.
func lastClause(text string) string {
	if pause := strings.LastIndexAny(text, "，。；,;\n"); pause >= 0 {
		_, size := utf8.DecodeRuneInString(text[pause:])
		return text[pause+size:]
	}
	return text
}

// pageCountNamed is a page count as a request wrote it, in digits or in
// Chinese numerals. The second return is false for what is no count: not a
// number, or not between one and mostPagesWanted.
func pageCountNamed(named string) (int, bool) {
	if count, err := strconv.Atoi(named); err == nil {
		return count, count >= 1 && count <= mostPagesWanted
	}
	if count, known := map[string]int{"一百": 100, "两百": 200, "二百": 200}[named]; known {
		return count, true
	}
	count := ordinal(named)
	return count, count >= 1 && count <= mostPagesWanted
}

// saidFlag says whether a request wants a part of a document, a cover or a
// table of contents: false where a word of refusal stands by the part within
// its clause, true where a word of having stands by it, and nil where the
// request does not say.
func saidFlag(ask string, part, wanted *regexp.Regexp) *bool {
	if at := part.FindStringIndex(ask); at != nil && negatedWords.MatchString(around(ask, at[0], at[1], 6, 8)) {
		return boolOf(false)
	}
	if wanted.MatchString(ask) {
		return boolOf(true)
	}
	return nil
}

// askedTurn says a request asks for the pages of a document turned the way cue
// names, with no word of refusal right before it.
func askedTurn(ask string, cue *regexp.Regexp) bool {
	for _, at := range cue.FindAllStringIndex(ask, -1) {
		if !turnRefused.MatchString(beforeWord(ask, at[0], 12)) {
			return true
		}
	}
	return false
}

// beforeWord is what stands in its clause before a word of a request, at most
// most runes of it. at is where the word begins.
func beforeWord(ask string, at, most int) string {
	from := 0
	if pause := strings.LastIndexAny(ask[:at], "，。；,;\n"); pause >= 0 {
		_, size := utf8.DecodeRuneInString(ask[pause:])
		from = pause + size
	}
	return latestRunes(ask[from:at], most)
}

// namedTurn says a request says which way the pages of a document are turned,
// whichever way that is.
func namedTurn(ask string) bool {
	return landscapeCue.MatchString(ask) || portraitCue.MatchString(ask)
}

// askedLandscape says a request asks for the pages of a document turned to A4
// landscape: it names the turn, does not refuse it, and does not name the
// portrait page as well. "不要横向" and "横版竖版都可以" are the portrait
// page, which is what a document has by itself.
func askedLandscape(ask string) bool {
	return askedTurn(ask, landscapeCue) && !askedTurn(ask, portraitCue)
}

// notWantedOf is what a request says not to put in the document, in the words
// it used: what stands in the clause after a word of refusal.
func notWantedOf(ask string) []string {
	var not []string
	for _, at := range refusalWord.FindAllStringIndex(ask, -1) {
		clause := ask[at[1]:]
		if edge := strings.IndexAny(clause, "，。；,;\n"); edge >= 0 {
			clause = clause[:edge]
		}
		for _, named := range notWantedCue.FindAllString(firstRunes(clause, 14), -1) {
			if !slices.Contains(not, named) {
				not = append(not, named)
			}
		}
	}
	return not
}

// around is what stands by a word of a request: up to before runes in front
// of it and after runes behind it, and never past the clause it is in. at and
// end are where the word begins and ends.
func around(ask string, at, end, before, after int) string {
	from, to := 0, len(ask)
	if pause := strings.LastIndexAny(ask[:at], "，。；,;\n"); pause >= 0 {
		_, size := utf8.DecodeRuneInString(ask[pause:])
		from = pause + size
	}
	if pause := strings.IndexAny(ask[end:], "，。；,;\n"); pause >= 0 {
		to = end + pause
	}
	return latestRunes(ask[from:at], before) + firstRunes(ask[end:to], after)
}

// latestRunes is the end of a text, at most most runes of it.
func latestRunes(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[len(runes)-most:])
	}
	return text
}

// boolOf is a bool as the document service is told of a cover or a table of contents.
func boolOf(wanted bool) *bool { return &wanted }

// What a turn says of the document it asks for, beyond naming one and asking
// for it.
var (
	// consentHead is what stands at the head of a turn that only goes ahead
	// with what was agreed.
	consentHead = regexp.MustCompile(`^(?i:(?:[\s，,。！!～~的]|那就|这样|就这样|好的|好啦|好嘞|嗯嗯|是的|对的|没问题|可以了|okay|那|好|嗯|是|对|可以|行|ok|请|麻烦|开始|直接|现在|立刻|马上|继续|确认|同意)+)`)
	// goAhead is a turn that only asks that the making begin: "开始生成吧",
	// "给我做一份", "就做这个吧".
	goAhead = regexp.MustCompile(`^(?:(?:请|开始|直接|就|现在|立刻|马上|继续|给我|帮我)*(?:生成|做|写|制作|来|去|执行|弄|搞|开始)(?:了)?(?:一)?(?:份|个)?(?i:pptx?|word|pdf|excel|文档|文件|它|这个|那个|这份)?(?:吧|啊|呀|哈|喽|了)?)+$`)
	// askedFor is a turn that sets about asking for a document: a making verb
	// with what it measures out or the document itself behind it ("做一份…",
	// "做一场…的演示文稿", "整理成…"), or a "give me" ("给我PPT").
	askedFor = regexp.MustCompile(`(?i)(?:做|写|生成|制作|整理|输出|导出|画|设计|起草|拟|编辑|合成|搞|弄|要|来)[^，。；,;\n]{0,12}?(?:份|个|张|套|篇|本|场|件|款|部|册|pptx?|word|pdf|excel|文档|文件|报告|方案|总结|计划|通知|申请|纪要|简历|幻灯片|演示文稿|汇报|介绍|说明)|给我|帮我|帮忙|(?:整理|压缩|提炼|浓缩|转换|转|改|写|做|生成|总结|归纳|输出)(?:成|为|到|出)|\b(?:make|create|write|generate|build|prepare|draft|produce)\b`)
	// clauseCue separates what a request says by its pauses.
	clauseCue = regexp.MustCompile(`[,，。；;\n]`)
	// facetCue is a part of a request that says how the document is to be, and
	// not what it is about: a look, whom it is for, what is to stand out, what
	// is not to be in it, and what it is to be brought to.
	facetCue = regexp.MustCompile(`^\s*(?:请|帮我|麻烦|就|也|都|再|然后|同时|另外|好的|可以)*(?:不要|不用|不需要|别|加上|带上|风格|配色|颜色|色彩|字体|排版|版式|面向|给|用于|重点|突出|强调|大约|大概|左右|至少|不超过|不少于|换成|换为|改用|采用|按|照)`)
	// naming are the words by which a request only names a document and asks
	// for it: a format chosen against another, the asking and what it measures
	// out.
	naming = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:不要|不用|不需要|别|而非|不是|换成|改成|转成|导出成|保存为|输出为)[^，。；,;\n]{0,10}?(?:word|pdf|pptx?|excel|xlsx?|文档|表格|幻灯片)`),
		regexp.MustCompile(`(?:(?:请|帮我|帮忙|麻烦|能不能|能否|可以|开始|直接|现在|马上|就|怎么|怎样|如何)?(?:给我|帮我|帮忙)|(?:做|制作|生成|写|整理|输出|导出|设计|画|搞|弄|来|要))(?:了)*(?:一)?(?:份|个|张|套|篇|下)?(?:出|成|为)?(?:关于|有关)?`),
	}
	// deckNamed and documentNamed name a deck, and a text document, by what it
	// is, and by the parts either has.
	deckNamed     = regexp.MustCompile(`(?i)pptx?|powerpoint|keynote|幻灯片|演示文稿|汇报|报告|总结|介绍|说明|展示|宣讲|培训|答辩|路演|提案|策划|复盘|材料|文件|封面|封皮|目录|页眉|页脚`)
	documentNamed = regexp.MustCompile(`(?i)word|docx|pdf|报告|总结|方案|计划|规划|文档|文件|说明|手册|指南|教程|分析|研究|论文|文章|文案|(?:发言|演讲|讲)稿|公告|通知|申请|请示|纪要|公函|预算|决算|报表|清单|名单|台账|制度|规范|标准|流程|协议|合同|标书|简历|周报|日报|月报|年报|通报|简报|新闻稿|邮件|倡议书|建议书|策划书|白皮书|教材|教案|课件|心得|体会|作文|故事|小说|剧本|口号|标语|摘要|提要|大纲|提纲|话术|攻略|稿|封面|封皮|目录|页眉|页脚`)
	// anyNamed names a document of either kind.
	anyNamed = regexp.MustCompile(deckNamed.String() + "|" + documentNamed.String())
	// consentWords are a consent and what a polite ask stands on.
	consentWords = regexp.MustCompile(`(?i)好的|好嘞|好啦|嗯嗯|是的|对的|没问题|可以了|okay|不用了|不需要|不用|不要|谢谢|多谢|拜托|麻烦了?|能不能|能否|可以|开始|直接|现在|马上|继续|请|帮我|帮忙|给我|好|嗯|是|对|行|ok|吧|啊|呀|呢|啦|吗|哦|哈|喽|嘛|呗`)
	// onlyNoise is what holds the words of a request apart.
	onlyNoise = regexp.MustCompile(`[\s"'“”‘’《》「」『』()（）\[\]【】,，.。；;：:！!？?、~～\-—…*#>|的了把将给个份张套篇一]+`)
	// leastSubjectRunes is how much has to be left of a request for it to say
	// what the document is about.
	leastSubjectRunes = 2

	// emphasisCue says what is to stand out in a text document, and sectionCue
	// names parts a request may ask for one; whom it is for is audienceOf's.
	emphasisCue = regexp.MustCompile(`重点|突出|强调|着重|侧重|体现|凸显|主打`)
	sectionCue  = regexp.MustCompile(`背景|目标|现状|问题|难点|痛点|方案|措施|步骤|计划|安排|总结|成效|成果|收益|建议|风险|预算|团队|分工|时间表|路线图|里程碑|竞品|竞争|市场|架构|实施|落地|推广|下一步|保障|机制|制度|范围|原则|依据|方法|结论`)
	// leastSections is how many parts a request names before a document is
	// one asked for in parts.
	leastSections = 3
	// documentPlanWords is how many characters a request asks a text document
	// at, in all, from which the document is planned.
	documentPlanWords = 1000
	// listsOnlyCue says a document is to be nothing but text.
	listsOnlyCue = regexp.MustCompile(`纯文字|纯文本|全文字|只用文字|只用文本|只要文字|文字为主|全是文字|全是要点|只要要点|不要(?:任何)?(?:图表|图形|图示|可视化|配图|插图)`)
)

// handedOver says the words of a turn only go ahead with what was agreed
// before it, or answer a question asked about it, and ask for no document of
// their own: "好的，开始生成吧", "10页", "要封面和目录". A turn that asks for the
// document itself, or tells a format against another, does not. Neither is
// one that says what the document is about. One that only names a document
// ("给我PPT") is read as the first kind: what it does not say is the
// reading's to say.
func handedOver(words string) bool {
	rest := consentHead.ReplaceAllString(strings.TrimSpace(words), "")
	return rest == "" || goAhead.MatchString(rest) || !askedFor.MatchString(rest) || !saysWhat(rest, anyNamed)
}

// saysWhat says a request says what a document is about, beyond naming it and
// asking for it: a part of it is left that is neither the naming, nor how the
// document is to be. named is what names the kind of document.
func saysWhat(ask string, named *regexp.Regexp) bool {
	for _, clause := range clauseCue.Split(ask, -1) {
		if facetCue.MatchString(clause) {
			continue
		}
		said := clause
		for _, take := range naming {
			said = take.ReplaceAllString(said, "")
		}
		said = strings.ToLower(named.ReplaceAllString(said, ""))
		said = consentWords.ReplaceAllString(said, "")
		said = onlyNoise.ReplaceAllString(said, "")
		if said == "怎么" || said == "如何" {
			continue
		}
		if utf8.RuneCountInString(said) >= leastSubjectRunes {
			return true
		}
	}
	return false
}

// about says the request says what the document is about: in the user's own
// words, or, where the words of the turn only went ahead with what was agreed,
// in what was agreed as the assistant wrote it.
func (b brief) about(named *regexp.Regexp) bool {
	if handedOver(b.original) {
		return saysWhat(b.restated, named)
	}
	return saysWhat(b.original, named) || saysWhat(b.restated, named)
}

// involved says a request asks for a document that is planned before it is
// written. A deck is planned wherever the request says what it is about, or
// hands material over to be made into one: a deck is pages, and which page
// says what is settled by a plan. A text document is planned where enough is
// asked of it, two or more of: what it is about, whom it is for, what is to
// stand out in it, its length, the parts it is to have, and material to be
// made into it. A notice, an application or minutes is written as it stands
// unless it is asked for at length or in so many parts. What is named and
// nothing more is written directly.
func (b brief) involved(kind Kind, material bool) bool {
	if kind == KindSlides {
		return material || b.about(deckNamed)
	}
	said := b.said()
	long := b.pages > 0 || wordsIn(said) >= documentPlanWords || sectionsIn(said) >= leastSections
	if b.plain {
		return long
	}
	facets := 0
	for _, asked := range []bool{material, long, audienceOf(said) != "", emphasisCue.MatchString(said), b.about(documentNamed)} {
		if asked {
			facets++
		}
	}
	return facets >= 2
}

// listsOnly says the request asked for a document of nothing but text: lists
// are then what it is to be, and not a poor look.
func (b brief) listsOnly() bool {
	return listsOnlyCue.MatchString(b.original) || listsOnlyCue.MatchString(b.restated)
}

// wordsIn is how many characters a request asks a document at, where it says.
func wordsIn(ask string) int {
	count, _ := strconv.Atoi(countAsked(ask, wordsCue))
	return count
}

// sectionsIn is how many different parts a request names for a document.
func sectionsIn(ask string) int {
	named := map[string]bool{}
	for _, section := range sectionCue.FindAllString(ask, -1) {
		named[section] = true
	}
	return len(named)
}

// strategyPath is the path a document is made on where the caller named none.
// The system lays every document out from what the model wrote, which keeps
// its page count and varies its layouts. For the few whose whole point is how
// they look, and that name no number of pages, the model designs the slides
// itself.
func strategyPath(kind Kind, ask string) Path {
	if pages, _ := pageCountOf(ask); kind == KindSlides && pages == 0 && designedCue.MatchString(ask) {
		return PathFree
	}
	return PathTemplate
}
