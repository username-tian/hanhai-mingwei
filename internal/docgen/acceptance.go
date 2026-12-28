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
	"errors"
	"slices"
	"strconv"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// The acceptance of a document against what was asked of it, read off what
// was made: the pages the document service laid out, the pages it printed,
// and the file it wrote.

// countOff is how many pages a document has too many (positive) or too few
// (negative) against the count its request asked for, and how strictly; 0
// where the rule is met, and where the document is not held to a count. A deck
// is counted page for page as the document service laid it out. A document is
// counted as the service printed it, A4 at the density asked for: asked for
// exactly a number of pages, it meets that number page for page, and is
// allowed none.
func (r *run) countOff(document *Result, laid *layout) int {
	made := r.made
	if !r.count || made == nil || made.Pages <= 0 {
		return 0
	}
	if document.Content.Kind == KindDocument {
		pages := document.Checkup.Pages
		if pages == 0 {
			// Nothing was printed that could be counted.
			return 0
		}
		return made.PagesRule.off(made.Pages, pages)
	}
	return made.PagesRule.off(made.Pages, laid.pages)
}

// fits is the number of pages a document is to be printed as exactly, as the
// document service is asked to set its type to; 0 where it is left to print
// as it comes.
func (a *ask) fits() int {
	if a == nil || a.Kind != KindDocument || a.Pages <= 0 || a.PagesRule != pagesExact {
		return 0
	}
	return a.Pages
}

// fitSaid is what a document service says of a document it set its type to,
// in words for the user: nothing where it printed as it came.
func fitSaid(fit *clientsvc.Fit) string {
	if fit == nil || !fit.Fitted || fit.Scale <= 0 {
		return ""
	}
	return "为排成正好 " + strconv.Itoa(fit.Pages) + " 页，正文按 " + strconv.Itoa(int(fit.Scale*100+0.5)) + "% 的大小排版"
}

// varietyWanted says a deck is to vary its layouts: the user did not ask for
// one of nothing but text. A deck that reads as one list after another is
// revised for it, and does not pass while it stays so.
func (a *ask) varietyWanted() bool {
	return a != nil && a.Kind == KindSlides && !a.asked.listsOnly()
}

// monotonySaid is what the user is told of a deck that still reads as one list
// after another as it is delivered: whether anything was done about it.
func monotonySaid(next *run) string {
	switch {
	case next.relayoutured:
		return "版式太单一：系统请模型重排过，成品仍然是同一种版式连着排，没有通过"
	case next.scoped:
		return "版式太单一：这一版只改了指定的内容，没有重排，没有通过"
	}
	return "版式太单一：成品是同一种版式连着排，没有通过"
}

// titledSaid is what the user is told of a deck whose pages still carry one
// title as it is delivered: whether anything was done about it.
func titledSaid(next *run) string {
	switch {
	case next.retitled:
		return "页面标题重复：系统请模型改过，成品里仍有几页是同一个标题，没有通过"
	case next.scoped:
		return "页面标题重复：这一版只改了指定的内容，标题没有改，没有通过"
	}
	return "页面标题重复：有几页是同一个标题，没有通过"
}

// turnedSaid is what the user is told of a document that was asked for A4
// landscape and came out with pages taller than they are wide. page is the box
// of the pages as they were printed.
func turnedSaid(page clientsvc.PageSize) string {
	return "要求 A4 横向，成品打印出来是纵向的（宽 " + strconv.Itoa(page.Width) + " × 高 " + strconv.Itoa(page.Height) + "），没有通过"
}

// orientation is the turn of a document's pages as the document service is
// told of it: landscape where it was asked for, and empty for the portrait
// page, which is what a document has by itself.
func (a *ask) orientation() string {
	if a != nil && a.Landscape {
		return "landscape"
	}
	return ""
}

// turnedBy holds a revision to the turn of its pages that its feedback names:
// turned where the user asks for A4 landscape, and portrait again where the
// user asks for the portrait page. A feedback that says nothing of the turn
// leaves the document the turn the last version was printed with.
func (a *ask) turnedBy(feedback string, previous *Result) {
	if previous.Content == nil || previous.Content.Kind != KindDocument {
		return
	}
	switch {
	case askedLandscape(feedback):
		a.Landscape = true
	case askedTurn(feedback, portraitCue):
		a.Landscape = false
	default:
		a.Landscape = len(previous.Sizes) > 0 && previous.Sizes[0].Width > previous.Sizes[0].Height
	}
}

// accepted is what a document still has wrong against what was asked of it
// when it is delivered. Where a number of pages was asked for and the document
// has another, outside how strictly it was meant, the document does not pass
// the check, and says so: it is not delivered as if nothing were wrong. So is
// a deck a model wrote that still reads as one list after another, where the
// user did not ask for lists, and one whose pages carry one title. So is a
// document asked for A4 landscape whose pages came out portrait: what was
// printed is read off the file, not taken from what was asked. A deck no
// model wrote is a caller's own: how it reads is remarked on, and offered a
// tag, and is not failed for.
func accepted(document *Result, next *run, laid *layout) {
	// What the service did to print a document as exactly its count is said
	// of what is delivered, once.
	if laid != nil && laid.fit != "" && !slices.Contains(document.Notes, laid.fit) {
		document.Notes = append(document.Notes, laid.fit)
	}
	if next.writer != nil && document.Content != nil && document.Content.Kind == KindSlides {
		if document.Checkup.Monotonous && next.made.varietyWanted() {
			document.Checkup.OK = false
			document.Notes = append(document.Notes, monotonySaid(next))
		}
		if len(document.Checkup.TitledAlike) > 0 {
			document.Checkup.OK = false
			document.Notes = append(document.Notes, titledSaid(next))
		}
	}
	// What was printed is read off the file. Where nothing of its box was read,
	// nothing is claimed of the turn either way.
	if made := next.made; made != nil && made.Landscape && laid != nil && laid.page.Width > 0 && laid.page.Height > 0 && laid.page.Width <= laid.page.Height {
		document.Checkup.OK = false
		document.Checkup.Turned = true
		document.Notes = append(document.Notes, turnedSaid(laid.page))
	}
	made := next.made
	if !next.count || made == nil || made.Pages <= 0 {
		return
	}
	off := next.countOff(document, laid)
	document.Checkup.PagesAsked, document.Checkup.PagesRule, document.Checkup.CountOff = made.Pages, string(made.PagesRule), off
	if off == 0 {
		return
	}
	document.Checkup.OK = false
	said := countSaid(off, made.Pages, made.PagesRule)
	if document.Content.Kind == KindDocument {
		// Its pages are cut by printing, not written one by one.
		said += "（A4 排版后）"
	}
	document.Notes = append(document.Notes, said)
}

// countSaid is a page count that is not what was asked for, in words for the
// user: what was asked, and what the document has.
func countSaid(off, asked int, rule pagesRule) string {
	return "页数不符合要求：要求" + rule.askedSaid(asked) + "，成品是 " + strconv.Itoa(asked+off) + " 页"
}

// countFeedback is what a model is told where the number of pages of a
// document is not the one asked for. The pages are not shown to a model that
// reads them for it: what is to change is how many there are. Where the
// document was planned, the plan is put to the model again, to be completed
// or merged towards.
func countFeedback(off int, a *ask) string {
	has, by, short := strconv.Itoa(a.Pages+off), strconv.Itoa(off), strconv.Itoa(-off)
	opening := "这是系统自检，不是用户的意见：用户要求" + a.PagesRule.askedSaid(a.Pages) + "，"
	var said string
	switch {
	case off > 0 && a.Kind == KindSlides:
		said = opening + "现在有 " + has + " 页，多出 " + by +
			" 页。请把内容相近的页合并成一页，每页的内容以一页放得下为准；不要丢内容，也不要把一页的内容写到两页。"
	case off > 0:
		said = opening + "A4 排版后有 " + has + " 页，多出 " + by +
			" 页。请精简内容，让篇幅符合要求的页数（标准疏密下 A4 一页正文约 " + strconv.Itoa(documentPageWords) +
			" 字）；不要删掉要点和数据。"
	case a.Kind == KindSlides:
		said = opening + "现在只有 " + has + " 页，少了 " + short +
			" 页。请按提纲补充实质内容，让总页数符合上面的要求；不要把一页拆成两页来凑，也不要加空白页。"
	default:
		said = opening + "A4 排版后只有 " + has + " 页，少了 " + short +
			" 页。请按提纲补充实质内容，让篇幅符合要求的页数（标准疏密下 A4 一页正文约 " + strconv.Itoa(documentPageWords) +
			" 字）；不要重复已有的内容。"
	}
	if a.Kind == KindSlides {
		said += "封面和目录都算在总页数里。"
		return said + a.planPut("\n原有的逐页计划如下，请照它补齐或合并：")
	}
	return said + a.planPut("\n原有的提纲如下，请照它增补或精简：")
}

// DeliveryError rejects hard failures after the repair rounds. Aesthetic
// suggestions and approximate page targets remain visible in the notes.
func (c Checkup) DeliveryError() error {
	for _, issue := range c.Issues {
		if issue.Severity != clientsvc.SeverityError {
			continue
		}
		switch issue.Code {
		case clientsvc.IssueFileInvalid, clientsvc.IssuePDFPageCount, clientsvc.IssueUnplacedContent:
			return errors.New(issueSaid[issue.Code])
		}
	}
	if c.PagesAsked > 0 && c.CountOff != 0 && pagesRule(c.PagesRule) != pagesAbout {
		return errors.New(countSaid(c.CountOff, c.PagesAsked, pagesRule(c.PagesRule)))
	}
	return nil
}

// applyFilePages prefers the checked file over the earlier composition plan.
// Word is repaginated by the reader and keeps the measured preview count.
func applyFilePages(check *Checkup, laid *layout, files []clientsvc.FileEntry, format string) {
	for _, file := range files {
		if file.Format == format && file.Pages > 0 {
			check.Pages = file.Pages
			laid.pages = file.Pages
			return
		}
	}
}
