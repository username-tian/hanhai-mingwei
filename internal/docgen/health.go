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
	"encoding/json"
	"strconv"
	"strings"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// The design health check. It is the document service's own, read off the
// layout it measured on every rendered page; no model is asked.

// plainWorthTag is how many plain pages make "no charts or tables" worth
// saying.
const plainWorthTag = 2

// Checkup is what the health check found in a rendered document: how many
// pages have each problem, which pages, and what the document service itself
// reported.
type Checkup struct {
	// OK says no page has a problem, and the document service found nothing
	// else wrong.
	OK bool `json:"ok"`
	// Dense, Overflow, Overlap, Empty, Plain and RawJSON count the pages with
	// each problem; the lists name those pages, 1-based.
	Dense         int   `json:"dense"`
	DensePages    []int `json:"densePages,omitempty"`
	Overflow      int   `json:"overflow"`
	OverflowPages []int `json:"overflowPages,omitempty"`
	Overlap       int   `json:"overlap"`
	OverlapPages  []int `json:"overlapPages,omitempty"`
	Empty         int   `json:"empty"`
	EmptyPages    []int `json:"emptyPages,omitempty"`
	Plain         int   `json:"plain"`
	PlainPages    []int `json:"plainPages,omitempty"`
	RawJSON       int   `json:"rawJson"`
	RawJSONPages  []int `json:"rawJsonPages,omitempty"`
	// Monotonous says the slides are one list after another: the one thing
	// about the look that is read off the layouts the service measured, not
	// judged. The deck is revised for it before it is delivered, and where the
	// user did not ask for lists and it still reads so, it does not pass.
	Monotonous bool `json:"monotonous,omitempty"`
	// TitledAlike are the content pages that carry one title, 1-based, as the
	// document service read them off the pages it measured: three or more with
	// the same title, and at least half of those that carry one. A deck is
	// revised for it before it is delivered, and does not pass while they are
	// still so.
	TitledAlike []int `json:"titledAlike,omitempty"`
	// Turned says a document was asked for A4 landscape and its pages came
	// out portrait, as they were read back out of the file.
	Turned bool `json:"turned,omitempty"`
	// Issues are what the document service reported and the model or the user
	// should know of, as the service wrote them: every error and warning.
	Issues []clientsvc.Issue `json:"issues,omitempty"`
	// Pages is how many pages the document has.
	Pages int `json:"pages"`
	// PagesAsked is how many pages the request asked for, cover included,
	// where it asked for a number, and PagesRule how strictly: exact, about,
	// least or most. CountOff is how many pages the document then has too
	// many, or too few when negative, outside how strictly it was meant. A
	// document whose CountOff is not 0 does not pass the check.
	PagesAsked int    `json:"pagesAsked,omitempty"`
	PagesRule  string `json:"pagesRule,omitempty"`
	CountOff   int    `json:"countOff,omitempty"`
}

// ReadCheckup is the health check of a rendered document, as the document
// service measured it.
//
// An issue is read by its severity. An error or a warning is kept in Issues,
// as the service wrote it, for the model and the user; an info issue is a
// remark and is only noted where it says a slide is plain, that the slides are
// all laid out the same way, or, for a deck, which pages carry one title. The
// document fails the check on every error, and on a page with more characters
// than the service's limit, which it reports as a warning: the POC found such
// pages unreadable, and the system has them revised.
func ReadCheckup(manifest *clientsvc.Manifest) Checkup {
	checkup := Checkup{Pages: len(manifest.Pages), OK: true}
	for _, issue := range manifest.Health.Issues {
		if issue.Severity == clientsvc.SeverityInfo {
			if issue.Code == clientsvc.IssueTextOnly && manifest.Kind == string(KindSlides) {
				checkup.PlainPages = notePage(checkup.PlainPages, issue.Page)
			}
			if issue.Code == clientsvc.IssueMonotonous {
				checkup.Monotonous = true
			}
			// The pages of a document are named after the chapter they fall in,
			// and one chapter runs over several pages: only a deck is titled
			// page by page.
			if issue.Code == clientsvc.IssueSameTitle && manifest.Kind == string(KindSlides) {
				checkup.TitledAlike = notePages(checkup.TitledAlike, issue.Pages)
			}
			continue
		}
		checkup.Issues = append(checkup.Issues, issue)
		switch issue.Code {
		case clientsvc.IssueOverflow, clientsvc.IssuePageTooTall:
			checkup.OverflowPages = notePage(checkup.OverflowPages, issue.Page)
		case clientsvc.IssueOverlap:
			checkup.OverlapPages = notePage(checkup.OverlapPages, issue.Page)
		case clientsvc.IssueEmptyPage:
			checkup.EmptyPages = notePage(checkup.EmptyPages, issue.Page)
		case clientsvc.IssueRawJSON:
			checkup.RawJSONPages = notePage(checkup.RawJSONPages, issue.Page)
		case clientsvc.IssueTooDense:
			checkup.DensePages = notePage(checkup.DensePages, issue.Page)
		}
		checkup.OK = checkup.OK && issue.Severity != clientsvc.SeverityError
	}
	checkup.Dense, checkup.Overflow, checkup.Overlap = len(checkup.DensePages), len(checkup.OverflowPages), len(checkup.OverlapPages)
	checkup.Empty, checkup.Plain, checkup.RawJSON = len(checkup.EmptyPages), len(checkup.PlainPages), len(checkup.RawJSONPages)
	checkup.OK = checkup.OK && checkup.Problems() == 0
	return checkup
}

// notePage is a list of pages with a page in it, once however many issues
// were reported on it.
func notePage(pages []int, page int) []int {
	for _, noted := range pages {
		if noted == page {
			return pages
		}
	}
	return append(pages, page)
}

// notePages is a list of pages with every page of another in it, each once.
func notePages(pages, more []int) []int {
	for _, page := range more {
		pages = notePage(pages, page)
	}
	return pages
}

// Problems is how many problems the model can set right the check found, a
// page with two counting twice.
func (c *Checkup) Problems() int {
	return c.Dense + c.Overflow + c.Overlap + c.Empty + c.RawJSON
}

// Summary is the check as it is told to the model: the counts, the pages they
// are on, and what the document service reported on each page.
func (c *Checkup) Summary() string {
	encoded, _ := json.Marshal(c)
	return string(encoded)
}

// issueSaid is an issue the counts do not name, in words for a user. The
// service writes its detail for the model that is to revise the document.
var issueSaid = map[string]string{
	clientsvc.IssuePageFailed:       "文档服务没能读取这一页",
	clientsvc.IssueCaptureFailed:    "文档服务没能截下这一页的图",
	clientsvc.IssueUnplacedContent:  "分页没有完成，后面的内容没有排进去",
	clientsvc.IssuePDFPageCount:     "PDF 的页数和排好的页数不一致",
	clientsvc.IssueTinyText:         "有文字太小",
	clientsvc.IssueNetworkBlocked:   "页面想访问网络，已被拦下",
	clientsvc.IssueSanitizerRemoved: "文档服务清理了页面里不允许的内容",
	clientsvc.IssueFileInvalid:      "生成的文件不完整，可能打不开",
	clientsvc.IssuePageCount:        "调整字号也排不成要求的页数",
	clientsvc.IssuePDFPageSize:      "PDF 打印出来的页面是横向或纵向，和排好的页面不一致",
}

// Said is the check in words, for the user: one line per problem. Page 0 is
// the whole document.
func (c *Checkup) Said() []string {
	var said []string
	say := func(count int, pages []int, what string) {
		if count == 0 {
			return
		}
		said = append(said, "第 "+joinPages(pages)+" 页"+what)
	}
	say(c.Dense, c.DensePages, "文字过密")
	say(c.Overflow, c.OverflowPages, "内容溢出")
	say(c.Overlap, c.OverlapPages, "文字互相重叠")
	say(c.Empty, c.EmptyPages, "是空页")
	say(c.RawJSON, c.RawJSONPages, "出现了原始 JSON 文本")
	if c.Plain > plainWorthTag {
		said = append(said, "有 "+strconv.Itoa(c.Plain)+" 页只有文字，没有任何图表或卡片")
	}
	if c.Monotonous {
		said = append(said, "版式太单一：内容页大多是同一种版式，看起来像一页页文字")
	}
	if len(c.TitledAlike) > 0 {
		said = append(said, "第 "+joinPages(c.TitledAlike)+" 页的标题相同，每一页应写它自己的标题")
	}
	if c.Turned {
		said = append(said, "要求 A4 横向，成品是纵向的")
	}
	if c.CountOff != 0 && c.PagesAsked > 0 {
		said = append(said, countSaid(c.CountOff, c.PagesAsked, pagesRule(c.PagesRule)))
	}
	for _, issue := range c.Issues {
		// What the counts name is said with them.
		if counted[issue.Code] {
			continue
		}
		what, named := issueSaid[issue.Code]
		if !named {
			// One the counts do not name and no words were written for: what
			// the service said of it.
			what = issue.Detail
		}
		if what == "" {
			continue
		}
		if issue.Page == 0 {
			said = append(said, "整个文档："+what)
			continue
		}
		said = append(said, "第 "+strconv.Itoa(issue.Page)+" 页："+what)
	}
	return said
}

// counted are the issue codes the counts name in words.
var counted = map[string]bool{
	clientsvc.IssueOverflow: true, clientsvc.IssuePageTooTall: true, clientsvc.IssueOverlap: true,
	clientsvc.IssueEmptyPage: true, clientsvc.IssueRawJSON: true, clientsvc.IssueTooDense: true,
}

// joinPages is page numbers as they are written in Chinese: 2、5、7.
func joinPages(pages []int) string {
	numbers := make([]string, len(pages))
	for i, page := range pages {
		numbers[i] = strconv.Itoa(page)
	}
	return strings.Join(numbers, "、")
}

// Tag is a quick reply offered with a document: what it says on a button, and
// what is told to the model when it is picked.
type Tag struct {
	Label    string `json:"label"`
	Feedback string `json:"feedback"`
}

// The tags a document is offered with. A tag is a problem the check found, or
// a direction, put in the words a user would click.
var (
	tagLessText     = Tag{Label: "文字太多", Feedback: "文字太多：请精简每页的文字，一页只讲一件事。"}
	tagLooser       = Tag{Label: "排版太挤", Feedback: "排版太挤：有内容溢出和文字重叠，请减少每页内容、留出空间。"}
	tagGarbled      = Tag{Label: "有乱码", Feedback: "页面上出现了原始 JSON 之类的乱码，请去掉，只留正常内容。"}
	tagNoEmptyPage  = Tag{Label: "有空页", Feedback: "有空页：请删掉空页，或者补上内容。"}
	tagMoreVisuals  = Tag{Label: "缺图缺表", Feedback: "缺图缺表：全是文字，请把合适的内容做成表格、图表、大数字卡片、流程图或架构图。"}
	// tagVaried answers a deck that is one list after another: the look is
	// poor while every page passes the check, which is what a user sees as
	// "it looks bad though nothing is wrong with it".
	tagVaried       = Tag{Label: "版式太单一", Feedback: "版式太单一：请保持内容和页数不变，把合适的内容换成流程图、时间线、架构图或对比表，不要一页接一页都是要点列表。"}
	// tagRetitled answers a deck whose pages carry one title: the same heading
	// on page after page reads as one page repeated.
	tagRetitled     = Tag{Label: "标题重复", Feedback: "页面标题重复：有几页是同一个标题，请给每一页写上它自己的标题，内容不要动。"}
	tagOtherStyle   = Tag{Label: "换个风格", Feedback: "不好看，换一种风格。"}
	// tagPageCount answers a document that came out with another number of
	// pages than was asked for.
	tagPageCount = Tag{Label: "调整页数", Feedback: "页数不符合要求：请按要求调整页数，内容不要丢。"}
	tagExpertAdvice = Tag{Label: "按专家意见改", Feedback: "按设计评审的意见改："}
	// mostTags is how many tags are offered at once.
	mostTags = 4
)

// SuggestTags are the quick replies a document is offered with: what the
// health check found wrong with it, and a direction to go instead. direction
// is what a vision model said, when it said one.
func SuggestTags(checkup *Checkup, direction string) []Tag {
	var tags []Tag
	add := func(tag Tag) {
		for _, have := range tags {
			if have.Label == tag.Label {
				return
			}
		}
		tags = append(tags, tag)
	}
	if checkup != nil {
		if checkup.Dense > 0 {
			add(tagLessText)
		}
		if checkup.Overflow > 0 || checkup.Overlap > 0 {
			add(tagLooser)
		}
		if checkup.RawJSON > 0 {
			add(tagGarbled)
		}
		if checkup.Empty > 0 {
			add(tagNoEmptyPage)
		}
		if checkup.CountOff != 0 {
			add(tagPageCount)
		}
		if checkup.Plain > plainWorthTag {
			add(tagMoreVisuals)
		}
		if checkup.Monotonous {
			add(tagVaried)
		}
		if len(checkup.TitledAlike) > 0 {
			add(tagRetitled)
		}
	}
	if direction != "" {
		add(Tag{Label: tagExpertAdvice.Label, Feedback: tagExpertAdvice.Feedback + direction})
	}
	add(tagOtherStyle)
	if len(tags) > mostTags {
		tags = tags[:mostTags]
	}
	return tags
}
