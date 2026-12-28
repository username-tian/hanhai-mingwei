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
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// What the model is told. The structure of a content, the design system a page
// may use and the constraints of each are the document service's to teach: it
// lays out what it teaches the model to write, and hands its prompt sets out
// on GET /v1/prompt-sets. Nothing of that is kept here. What is worded here is
// only what the service cannot know: a user's request as it fills a set's
// placeholders, what a revision is asked to answer, and what a vision model is
// asked of the pages.

// promptSet is the document service's prompt set a document is written with on
// a path, for a page kind.
func promptSet(sets *clientsvc.PromptSets, path Path, kind Kind) (clientsvc.PromptSet, error) {
	name := clientsvc.PromptTemplateSlides
	switch {
	case path == PathFree && kind == KindDocument:
		name = clientsvc.PromptFreeDocument
	case path == PathFree:
		name = clientsvc.PromptFreeSlides
	case kind == KindDocument:
		name = clientsvc.PromptTemplateDocument
	}
	set, ok := sets.Set(name)
	if !ok {
		return set, fmt.Errorf("the document service's prompt sets hold no %q", name)
	}
	if saidOf(set, "system") == "" || saidOf(set, "user") == "" {
		return set, fmt.Errorf("the document service's prompt set %q has no system message or no user message", name)
	}
	return set, nil
}

// saidOf is what the first message of a role says.
func saidOf(set clientsvc.PromptSet, role string) string {
	for _, message := range set.Messages {
		if message.Role == role {
			return message.Content
		}
	}
	return ""
}

// generationMessages is what a model is told to write a document of a
// request: the two messages of the set, with the request filling the user
// message's placeholders, and the looks the user rejected before. kind is
// what the request resolved to, slides or a text document.
func generationMessages(set clientsvc.PromptSet, request Request, kind Kind, rejected []Rejection) (system, user string) {
	system = saidOf(set, "system")
	if len(rejected) > 0 {
		var out strings.Builder
		out.WriteString(system)
		out.WriteString("\n")
		out.WriteString(rejectedDirection)
		for _, rejection := range rejected {
			out.WriteString("\n- " + rejection.Direction + "：" + rejection.Reason)
		}
		system = out.String()
	}
	return system, fillPrompt(saidOf(set, "user"), askedOf(request, kind))
}

// placeholder is a prompt set's placeholder, in double braces.
var placeholder = regexp.MustCompile(`\{\{\s*([a-z][a-z0-9_]*)\s*\}\}`)

// fillPrompt is a prompt set's message with its placeholders filled from
// words. A placeholder nothing is known for comes out empty: the sentence
// around it still says what it has to say.
func fillPrompt(message string, words map[string]string) string {
	return placeholder.ReplaceAllStringFunc(message, func(slot string) string {
		if said, ok := words[placeholder.FindStringSubmatch(slot)[1]]; ok {
			return said
		}
		return ""
	})
}

// askedOf is a request for a kind of document in the words a prompt set's
// placeholders ask for.
//
// The topic is what the user wrote, word for word, and first: where an
// assistant wrote its own reading of the request, that follows as a
// supplement, and nothing is read out of a request that is not put back in
// front of the model. The reader and the counts are taken only where the
// request says them for the whole document, and are left to the model
// otherwise. The requirements are what stands around the request: the
// material, the look asked for, what the user said not to put in, and, for a
// deck the model writes page by page, that the first page is the cover.
func askedOf(request Request, kind Kind) map[string]string {
	b := briefOf(request)
	ask := b.wording()
	// The count of pages is read as the user's words meant it, Chinese
	// numerals included; where none was named the model is told none.
	pages := "若干"
	if b.pages > 0 {
		pages = strconv.Itoa(b.pages)
	}
	words := map[string]string{
		"topic":    ask,
		"audience": cmp.Or(audienceOf(ask), "未指明的读者"),
		"pages":    pages,
		"words":    cmp.Or(countAsked(ask, wordsCue), "若干"),
		"chapters": cmp.Or(countAsked(ask, chaptersCue), "若干"),
	}
	var requirements []string
	if strings.TrimSpace(request.Material) != "" {
		requirements = append(requirements, "请根据下面的材料做，不要编造材料里没有的数据，材料不够的地方宁可不写。\n【材料开始】\n"+strings.TrimSpace(request.Material)+"\n【材料结束】")
	}
	if style := strings.TrimSpace(request.Style); style != "" {
		requirements = append(requirements, "风格要求："+style+"。")
	}
	if kind == KindSlides {
		if strings.Contains(b.original, "不编造") || len(b.slideTopics()) != 0 {
			requirements = append(requirements, "未提供依据的能力、集成或成效只能作为建议或待验证项，不写成已接入、已上线或实测数据。")
		}
		if constraints := b.slideInstructions(request.Path); constraints != "" {
			requirements = append(requirements, constraints)
		}
		if request.Path == PathFree && len(b.slideTopics()) == 0 && (b.cover == nil || *b.cover) {
			requirements = append(requirements, "第一页用封面。")
		}
	}
	if wanted := b.notWanted; len(wanted) > 0 {
		requirements = append(requirements, "用户明确不要："+strings.Join(wanted, "、")+"，文档里不要出现。")
	}
	words["requirements"] = strings.Join(requirements, "\n")
	return words
}

// The cues a request gives a count for the whole document with. A count is read
// only after one of them, so that a number of a page ("第 3 页") or a limit on
// a part ("每段不超过 200 字") is not taken for the document's.
var (
	pagesCue    = regexp.MustCompile(`(^|[^第\d前后头尾这那哪])(\d{1,3})\s*(?:页|頁)`)
	wordsCue    = regexp.MustCompile(`(?:写|约|大约|大概|共|篇幅|字数|全篇|全文)[^，。；,;\n每]{0,8}?(\d{1,7})\s*个?\s*字`)
	chaptersCue = regexp.MustCompile(`(?:分|共|组成|写成|设有)[^，。；,;\n]{0,4}?(\d{1,2})\s*个?\s*章`)
)

// countAsked is the count a request states with a cue, in digits.
func countAsked(ask string, cue *regexp.Regexp) string {
	if found := cue.FindStringSubmatch(ask); found != nil {
		return found[len(found)-1]
	}
	return ""
}

// askedPages is how many pages a request asks its document for in all, cover
// included; 0 when it says no number of pages.
func askedPages(ask string) int {
	pages, _ := pageCountOf(ask)
	return pages
}

// titleMarks find the name a request gives the document it asks for: in book
// marks (生成一份《企业AI知识库与智能办公解决方案》10页PPT), or in quotes where
// the request says of them that they are its name, after 标题为 and the like
// or right before the word for the file. A phrase merely quoted is not a name:
// the name runs above every page, and a wrong one is wrong on all of them.
// sourceBefore matches what stands right before a title in book marks when
// that book is a source the document is made from (根据《…》写一份汇报), and
// so does not name the document.
var (
	bookTitle    = regexp.MustCompile(`《([^《》\n]{2,40})》`)
	quotedTitle  = regexp.MustCompile(`(?:标题|题目|主题|名称|名字)\s*(?:为|是|[:：])\s*[“"]([^“”"\n]{2,40})[”"]|(?:名为|叫做|叫作|叫)\s*[“"]([^“”"\n]{2,40})[”"]|[“"]([^“”"\n]{2,40})[”"]\s*的?\s*(?i:ppts?|slides?|幻灯片|演示文稿)`)
	sourceBefore = regexp.MustCompile(`(?:根据|基于|参考|参照|依据|按照|按|结合|阅读|研读|学习|关于|来自|针对|就)\s*$`)
)

// titleOfAsk is the name a request gives its document: what it writes in book
// marks, or in quotes as the document's name. Empty when it names none.
func titleOfAsk(ask string) string {
	for _, found := range bookTitle.FindAllStringSubmatchIndex(ask, -1) {
		if !sourceBefore.MatchString(ask[:found[0]]) {
			return strings.TrimSpace(ask[found[2]:found[3]])
		}
	}
	matches := quotedTitle.FindStringSubmatch(ask)
	if len(matches) == 0 {
		return ""
	}
	for _, name := range matches[1:] {
		if name = strings.TrimSpace(name); name != "" {
			return name
		}
	}
	return ""
}

// audienceCue finds who a request says the document is for: after 面向, or
// after 给 before a word that shows them the document. The words found are
// cut where a name ends and a verb begins.
var (
	audienceCue = regexp.MustCompile(`(?:面向|受众是|受众为|受众[:：]|读者是|写给)\s*([^，。；,;\n]{1,24})`)
	shownCue    = regexp.MustCompile(`给\s*([^，。；,;\n给]{1,16}?)\s*(?:看|阅读|过目|审阅|汇报|讲|介绍|展示|演示)`)
	verbEdge    = regexp.MustCompile(`^(.+?)(?:的(?:汇报|报告|总结|文档|材料|讲义|教程|介绍|说明|演示)|做|写|制作|来看|来写|来读|阅读|$)`)
)

// audienceOf is who a request says the document is for, when it says.
func audienceOf(ask string) string {
	named := ""
	for _, cue := range []*regexp.Regexp{audienceCue, shownCue} {
		if found := cue.FindStringSubmatch(ask); found != nil {
			named = strings.TrimSpace(found[1])
			break
		}
	}
	// The name runs on until a verb that follows it, where the request does
	// not put a comma between the two.
	if edge := verbEdge.FindStringSubmatch(named); edge != nil && strings.TrimSpace(edge[1]) != "" {
		named = strings.TrimSpace(edge[1])
	}
	return named
}

// critiqueAsk is the last line of what a vision model is asked of a rendered
// document. Only the first pages are shown: it is a read of the look, not of
// every page.
const critiqueAsk = "\n请逐页指出具体的设计问题（文字量、留白、层次、配色、图文比例），并说明整体应该往哪个方向改。" +
	`只输出 JSON：{"direction":"一句话","issues":[{"slide":页码,"problem":"问题","fix":"改法"}]}`

// The words the revision and the self-check are asked in.
const (
	changesRule  = `修改时必须在 "changes" 里说明你改了什么、为什么（一两句话，或者 [{"what":"改了什么","why":"为什么"}]）。`
	questionRule = `拿不准用户要哪个方向时不要猜，只输出 {"question":{"a":"方向一","b":"方向二","why":"为什么拿不准"}}，问一个二选一的问题。`
	vagueRule    = `用户没有说清哪里不好：请判断最可能的原因，只改版式和风格，内容和数据保持不变，改出一版新的，并换一个与之前不同的 theme。`
	preciseRule  = `按用户说的改；用户没有要求换风格时 theme 保持不变。`
	// documentEditRule tells the model how a text document is revised a block
	// at a time: the original it reads numbers every block, and an edit names
	// the one it replaces.
	documentEditRule = `原稿里每个块都标了序号（index）。"edits" 只放要改的块，没有提到的块保持原样：改写时 "index" 用原序号，"blocks" 写替换后的块；要删除就写 "blocks":[]；要在某一块后面加内容，就把这一块原文和新增的块一起写进 "blocks"。要改文档的标题或副标题，在输出里加上 "title" 或 "subtitle"。只有整篇大部分内容都要重写时，才不输出 "edits"，改为输出 {"changes":"...","document":{...整份文档，按上面的结构...}}。`
	// markupEditRule tells the model how a document it wrote as markup is
	// revised a piece at a time: by quoting the piece of the page that changes,
	// not by writing the page again.
	markupEditRule = `只改一两处时不必重写整页，也不要输出 "pages"，改输出 {"changes":"...","edits":[{"page":页码,"find":"原稿里要改的那一段，原样照抄","replace":"改后的 HTML，写法与原稿相同"}]}，系统只替换这一段，其余内容保持不变；要删除就把 "replace" 写成空字符串；要新增内容，就把原文和新增的内容一起写进 "replace"。`
	// locateRule is the first round of a long document's revision: the model
	// reads an outline and names the pieces to change, so that the whole text
	// is never sent.
	locateRule = `这份文档较长，分两步修改。原稿提纲里每个条目带序号（index），只列了每条开头的几个字。请根据用户的修改意见判断要改哪些条目，只输出 {"pieces":[要改的条目序号,...]}；要在某一条后面新增内容，也写出它所在的那一条；要参考别的条目才能改时，把那一条也列上。`
	// shownRule tells the model, in the second round, that it reads the pieces
	// it named only, and may change nothing else.
	shownRule = `这次原稿只列出要修改的条目，序号是它们在整份文档里的序号；只能改这些条目，其余内容保持不变。不要输出整份文档。`
	// pieceEditRule tells the model, in the second round of a long page set's
	// revision, how one of the pieces it reads is replaced: by its number, not
	// by quoting it and not by writing the page again.
	pieceEditRule     = `按条目修改："edits" 里每一项写 {"index":条目序号,"html":"这一条改后的 HTML，写法与原稿相同"}；要删除这一条就把 "html" 写成空字符串；要在这一条后面新增内容，就把这一条原文和新增的内容一起写进 "html"。不要用 "find" 照抄原文，也不要重写整页。`
	rejectedDirection = "这位用户之前否决过的方向，不要再走："
	selfCheckFeedback = "这是系统自检，不是用户的意见：上面体检列出的页面不好看，请在不丢内容的前提下把它们改好。"
	// selfCheckOfContent is the self-check's words where what is in question
	// is the content, not the look of the pages.
	selfCheckOfContent = "这是系统自检，不是用户的意见：上面指出了这份内容的问题，请在不丢内容的前提下把它们改好。"
	selfCheckSaid      = "这是系统自检：请对照用户的要求，找出版面上不好的地方。"
	// saidNothing is what stands in for a user who said only that the
	// document is not good.
	saidNothing = "用户看完后只说了一句：“不好看，换一种风格。”没有说明具体哪里不好。"
	// healthLegend tells the model what the figures of a health check name,
	// and where the document service's own words are.
	healthLegend = "（dense=文字过密的页数，overflow=内容溢出的页数，overlap=文字互相重叠的页数，empty=空页数，plain=只有文字、没有任何图表或卡片的页数，rawJson=页面上出现原始 JSON 文本的页数，monotonous=版式太单一，内容页大多是同一种版式，titledAlike=标题相同的页码，这些页写的是同一个标题，每一页要写它自己的标题，pagesAsked=用户要求多少页，pagesRule=要求的严格程度（exact 正好、about 左右、least 至少、most 不超过），countOff=成品的页数比要求多几页，负数是少了几页；issues 是文档服务逐页量出的问题，page 为 0 表示整个文档，detail 是它对那一页的说明）"
	// revisionOpening marks where a revision's instructions begin, after what
	// the document is written with. A free path set asks for plain markup;
	// a revision is the one answer that is JSON.
	revisionOpening = "\n\n以上是对首次生成的要求。这次是修改一份已有的文档，输出上只有一处不同：只输出下面这一个 JSON 对象，不要输出代码块标记，也不要输出别的。\n"
	// pageSectionSaid is how a revision on the free path writes a page: the
	// page section the model learned to write, as one string.
	pageSectionSaid = `一个完整的 <section class="page" …>…</section>`
)

// revisionSystem is what a model is told before it revises a document: the
// prompt set the document is written with, and the one JSON object a revision
// answers with. vague says the user did not say what is wrong.
func revisionSystem(set clientsvc.PromptSet, path Path, kind Kind, vague bool) string {
	if path == PathSheet {
		return sheetRevisionSystem(vague)
	}
	section := strconv.Quote(pageSectionSaid)
	out := saidOf(set, "system") + revisionOpening + changesRule
	switch {
	case kind == KindDocument && path == PathFree:
		out += `只输出 JSON：{"theme":"navy|dark|fresh 之一","changes":"...","pages":[` + section + `,...每章一个...]}`
		out += "\n" + `只改少数几章时不必输出整份："pages" 里只放改动的章，每一章写成 {"page":章的序号,"html":` + section + `}，系统只替换这几页，其余页保持不变。`
		if !vague {
			// What the user said names pieces to change; said only that it is
			// not good, the look is what changes.
			out += "\n" + markupEditRule
		}
	case kind == KindDocument:
		out += `只输出 JSON：{"changes":"...","edits":[{"index":要改的块的序号,"blocks":[...替换后的块，按上面的结构...]}]}`
		out += "\n" + documentEditRule
	case path == PathFree:
		out += `只输出 JSON：{"theme":"navy|dark|fresh 之一","changes":"...","slides":[` + section + `,...每页一个...]}`
		out += "\n" + partialRule(`"slides"`, `"html":`+section+`替换该页`)
	default:
		out += `只输出 JSON：{"theme":"...","changes":"...","deck":{...按上面的结构...}}`
		out += "\n" + partialRule(`"deck"`, `"slide":{...该页的新内容，按上面的结构...}`)
	}
	if kind == KindSlides {
		out += "\n" + questionRule
	}
	if vague {
		if path == PathFree {
			return out + "\n" + vagueRule + `每页开头的 data-theme 都要改成新的 theme。`
		}
		return out + "\n" + vagueRule
	}
	return out + "\n" + preciseRule
}

// retryAsk follows an answer that could not be used. Reason is why.
func retryAsk(reason string) string {
	return "上面的输出不能使用（" + reason + "）。请严格按要求的结构重新输出，只输出一个完整、合法的 JSON，不要省略任何括号。"
}

// retryMarkupAsk follows an answer of the free path that could not be used:
// there the answer is markup, not JSON.
func retryMarkupAsk(reason string) string {
	return "上面的输出不能使用（" + reason + "）。请按要求重新输出：纯文本，不要代码块标记，不要 JSON，每一页都要完整闭合。"
}

// retryEditsAsk follows a revision of a text document that was cut off: the
// whole document is too long to write again, so only what changed is asked for:
// its blocks on the template path, and the pieces of its pages on the free path.
func retryEditsAsk(path Path) string {
	if path == PathFree {
		return "上面的输出没有写完就被截断了：整页太长，不要再重写整页。请只输出要替换的那一段：{\"changes\":\"...\",\"edits\":[{\"page\":页码,\"find\":\"原稿里要改的那一段，原样照抄\",\"replace\":\"改后的 HTML，写法与原稿相同\"}]}，其余内容保持不变。"
	}
	return "上面的输出没有写完就被截断了：整份文档太长，不要再输出整份。请只输出要改的块：{\"changes\":\"...\",\"edits\":[{\"index\":块序号,\"blocks\":[...替换后的块...]}]}，没有提到的块保持原样。"
}

// retryPiecesAsk follows the second round of a long page set's revision that
// was cut off: only the pieces read are asked for, each by its number.
const retryPiecesAsk = "上面的输出没有写完就被截断了：不要再输出整页。请只输出要改的条目：{\"changes\":\"...\",\"edits\":[{\"index\":条目序号,\"html\":\"这一条改后的 HTML，写法与原稿相同\"}]}，没有提到的条目保持原样。"

// partialRule tells the model it may hand in only the pages that change. whole
// is the key of the whole document in its answer, and page is what one entry
// of the list of changed pages holds.
func partialRule(whole, page string) string {
	return `只改少数几页时不必输出整份：不输出 ` + whole + `，改输出 "pages":[{"page":页码,` + page + `}]，系统只替换这几页，其余页保持不变。`
}

// proseAsk is a request as it is handed to a model that writes the text of a
// text format's file: what was asked, and the material and the look that stand
// around it.
func proseAsk(request Request) string {
	ask := briefOf(request).wording()
	if around := askedOf(request, "")["requirements"]; around != "" {
		return ask + "\n" + around
	}
	return ask
}

// proseSystem is the path where a text format's file is what the model wrote.
func proseSystem(format Format) string {
	what := "Markdown 正文"
	switch format {
	case FormatHTML:
		what = "网页正文（HTML）"
	case FormatTXT:
		what = "纯文本正文"
	}
	return "你是撰写助手。直接写出" + what + "，不要任何解释说明，不要把正文放在代码块里。"
}

// The words a spreadsheet is asked in. Its file is made here and not by the
// document service, so what a model is told of it is worded here too.

// sheetShape is the JSON a spreadsheet is asked in.
const sheetShape = `{"title":"工作簿的标题","sheets":[{"name":"工作表名称","header":["列名1","列名2"],"rows":[["文字",12.5],["文字",-3]]}]}`

// sheetSystem is what a model is told before it writes a spreadsheet.
func sheetSystem() string {
	return "你是表格整理助手。按用户的要求把资料整理成 Excel 工作簿。只输出一个 JSON 对象，不要代码块标记，不要解释说明。结构：" + sheetShape + "\n" +
		"- 每张表写出全部行，不要用省略号或“等等”略去。\n" +
		"- 数字写成 JSON 数字，不带千分位、货币符号和单位；单位写进列名，例如“金额（元）”。\n" +
		"- 编号、日期、电话号码写成文字，例如 2026-01-31。\n" +
		"- 不要写公式：以 = 开头的内容会原样作为文字写进单元格，不会被计算。\n" +
		"- 只用资料里有的数据；资料里没有的格子留空字符串，不要编造。\n" +
		"- 工作表名称不超过 31 个字，其中不要有 : \\ / ? * [ ]。"
}

// sheetRevisionSystem is what a model is told before it revises a
// spreadsheet: the whole workbook again, with what it changed. vague says the
// user did not say what is wrong.
func sheetRevisionSystem(vague bool) string {
	out := sheetSystem() + "\n" + changesRule + "\n" +
		`这次是修改一份已有的工作簿：输出修改后的全部工作表，只输出 {"changes":[...],"sheets":[...全部工作表，按上面的结构...]}` + "\n" +
		questionRule
	if vague {
		return out + "\n" + "用户没有说清哪里不好：请判断最可能的原因，改出一版新的，不要编造资料里没有的数据。"
	}
	return out + "\n" + "按用户说的改；用户没有提到的工作表、行和列保持原样。"
}

// sheetReviseAsk is what a model is shown of the spreadsheet it is to revise:
// the workbook, and what the user said.
func sheetReviseAsk(original, feedback string) string {
	return "原稿：" + original + "\n\n" + feedback + "\n请按用户说的改出一版新的。"
}

// What a revision is asked to end with. A long document's second round is
// asked for the pieces it read only.
const (
	reviseClosing = "请判断最可能的原因，改出一版新的。"
	piecesClosing = "请只改上面列出的条目，按序号输出；没有列出的内容保持不变。"
)

// reviseAsk is what a model is shown of the document it is to revise: the
// content, what the health check found, what else there is to go by, each on a
// line of its own, and what the user said.
func reviseAsk(original, health, remarks, feedback, closing string) string {
	var out strings.Builder
	out.WriteString("原稿：" + original + "\n\n系统体检结果：" + health + healthLegend)
	for _, remark := range strings.Split(remarks, "\n") {
		if remark != "" {
			out.WriteString("\n" + remark)
		}
	}
	out.WriteString("\n\n" + feedback + "\n" + closing)
	return out.String()
}

// untitledSaid is what a model is told of the pages of its content that carry
// no title, which pages they are and what to write on each, in the words of
// the path's output shape.
func untitledSaid(content *Content, pages []int) string {
	if len(pages) == 0 {
		return ""
	}
	if content.Deck != nil {
		return "第 " + joinPages(pages) + " 页没有标题，请补上：每一页都要写 title（页标题）。"
	}
	return "第 " + joinPages(pages) + " 页没有标题，请补上：每一页都要写 data-title（页标题），或者页内的第一个标题。"
}

// untitledNote is what the user is told of the pages that still carry no
// title when the document is delivered.
func untitledNote(pages []int) string {
	if len(pages) == 0 {
		return ""
	}
	return "第 " + joinPages(pages) + " 页没有标题，目录和导出的文件里没有它们的名字"
}

// critiquePrompt is what the vision model is asked of a rendered document:
// the pages follow as images. Said is what there is to hold the pages against,
// in the user's or the system's words.
func critiquePrompt(request, said string) string {
	return "这是为用户做的“" + request + "”的页面截图，按顺序排列。" + said + critiqueAsk
}
