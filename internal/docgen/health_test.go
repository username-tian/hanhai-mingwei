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
	"strconv"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// The health check is the document service's: every figure comes from what it
// measured on the rendered pages, and each of its issues is read by its
// severity.

// measured is a rendered document's report as the service writes it.
func measured(kind string, layouts []string, issues ...clientsvc.Issue) *clientsvc.Manifest {
	pages := make([]clientsvc.PageHealth, len(layouts))
	for i, layout := range layouts {
		pages[i] = clientsvc.PageHealth{Index: i + 1, Layout: layout, Cover: layout == LayoutCover}
	}
	return &clientsvc.Manifest{Kind: kind, Pages: pages, Health: clientsvc.Health{Issues: issues}}
}

func TestTheHealthCheckReadsWhatTheServiceMeasured(t *testing.T) {
	// A deck of six pages with each kind of wrong on it.
	manifest := measured(clientsvc.KindSlides, []string{LayoutCover, LayoutBullets, LayoutChart, LayoutTable, LayoutBullets, LayoutBullets},
		clientsvc.Issue{Page: 2, Code: clientsvc.IssueOverflow, Detail: "text runs past its box", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 2, Code: clientsvc.IssueOverflow, Detail: "text leaves the page", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 2, Code: clientsvc.IssueTooDense, Detail: "600 visible characters", Severity: clientsvc.SeverityWarning},
		clientsvc.Issue{Page: 3, Code: clientsvc.IssueOverlap, Detail: "two text boxes cover each other", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 4, Code: clientsvc.IssueEmptyPage, Detail: "fewer than 20 visible characters", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 5, Code: clientsvc.IssueRawJSON, Detail: "a text slot shows a raw object", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 5, Code: clientsvc.IssueTinyText, Detail: "text as small as 11px", Severity: clientsvc.SeverityWarning},
		clientsvc.Issue{Page: 5, Code: clientsvc.IssueTextOnly, Detail: "text only", Severity: clientsvc.SeverityInfo},
		clientsvc.Issue{Page: 6, Code: clientsvc.IssueTextOnly, Detail: "text only", Severity: clientsvc.SeverityInfo},
		clientsvc.Issue{Page: 0, Code: clientsvc.IssueSanitizerRepaired, Detail: "2 repair(s)", Severity: clientsvc.SeverityInfo},
		clientsvc.Issue{Page: 0, Code: clientsvc.IssueNetworkBlocked, Detail: "1 request was refused", Severity: clientsvc.SeverityWarning},
	)
	checkup := ReadCheckup(manifest)
	// A page is counted once however many issues were reported on it.
	if checkup.Pages != 6 || checkup.OK || checkup.Problems() != 5 {
		t.Fatalf("checkup %+v", checkup)
	}
	if strings.Join(ints(checkup.OverflowPages), ",") != "2" || strings.Join(ints(checkup.OverlapPages), ",") != "3" || strings.Join(ints(checkup.EmptyPages), ",") != "4" ||
		strings.Join(ints(checkup.RawJSONPages), ",") != "5" || strings.Join(ints(checkup.DensePages), ",") != "2" {
		t.Fatalf("pages with each problem: %+v", checkup)
	}
	// A slide with nothing but text is plain; info remarks are otherwise not
	// kept, and every error and warning is.
	if checkup.Plain != 2 || strings.Join(ints(checkup.PlainPages), ",") != "5,6" || len(checkup.Issues) != 8 {
		t.Fatalf("plain %d %v, issues %+v", checkup.Plain, checkup.PlainPages, checkup.Issues)
	}
	// What is wrong, in words, and what is offered to click.
	if said := strings.Join(checkup.Said(), "；"); said != "第 2 页文字过密；第 2 页内容溢出；第 3 页文字互相重叠；第 4 页是空页；第 5 页出现了原始 JSON 文本；第 5 页：有文字太小；整个文档：页面想访问网络，已被拦下" {
		t.Fatalf("said: %s", said)
	}
	tags := SuggestTags(&checkup, "")
	if len(tags) != 4 || tags[0].Label != "文字太多" || tags[1].Label != "排版太挤" || tags[2].Label != "有乱码" || tags[3].Label != "有空页" {
		t.Fatalf("tags %+v", tags)
	}

	// A text document is meant to be text: its pages are never plain.
	checkup = ReadCheckup(measured(clientsvc.KindDocument, []string{LayoutFlow, LayoutFlow},
		clientsvc.Issue{Page: 1, Code: clientsvc.IssueTextOnly, Detail: "text only", Severity: clientsvc.SeverityInfo}))
	if !checkup.OK || checkup.Plain != 0 || len(checkup.Issues) != 0 {
		t.Fatalf("a document: %+v", checkup)
	}
}

// A wrong that is the document service's own, a page it could not read or a
// PDF of the wrong page count, fails the document and is told; it is not
// counted among what the model can set right.
func TestAWrongThatIsTheServicesOwnIsToldAndNotTheModels(t *testing.T) {
	checkup := ReadCheckup(measured(clientsvc.KindSlides, []string{LayoutCover, LayoutBullets},
		clientsvc.Issue{Page: 2, Code: clientsvc.IssuePageFailed, Detail: "net::ERR_TIMED_OUT", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 2, Code: clientsvc.IssuePageTooTall, Detail: "a single block is taller than a page", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 0, Code: clientsvc.IssueUnplacedContent, Detail: "pagination gave up", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 0, Code: clientsvc.IssuePDFPageCount, Detail: "the printed PDF has 3 pages for 2 laid-out pages", Severity: clientsvc.SeverityError},
		clientsvc.Issue{Page: 0, Code: clientsvc.IssuePaginated, Detail: "the service split the document", Severity: clientsvc.SeverityInfo},
		// Something the service says that was never heard of is not dropped.
		clientsvc.Issue{Page: 0, Code: "SOMETHING_NEW", Detail: "a new remark", Severity: clientsvc.SeverityWarning},
	))
	if checkup.OK || checkup.Problems() != 1 || checkup.Overflow != 1 || len(checkup.Issues) != 5 {
		t.Fatalf("checkup %+v", checkup)
	}
	said := strings.Join(checkup.Said(), "；")
	if said != "第 2 页内容溢出；第 2 页：文档服务没能读取这一页；整个文档：分页没有完成，后面的内容没有排进去；整个文档：PDF 的页数和排好的页数不一致；整个文档：a new remark" {
		t.Fatalf("said: %s", said)
	}
	// What the model is told carries it all, page 0 and all.
	if summary := checkup.Summary(); !strings.Contains(summary, `"page":0,"code":"UNPLACED_CONTENT"`) || !strings.Contains(summary, `"overflowPages":[2]`) {
		t.Fatalf("summary: %s", summary)
	}
}

// A deck that is one list after another looks poor while every page passes the
// check. The document service says so as a remark: the check does not fail the
// document for it, it is told to the user in words, and a tag is offered that
// asks for the content to be drawn as diagrams instead.
func TestADeckOfOneLayoutAfterAnotherIsToldApartFromACleanOne(t *testing.T) {
	checkup := ReadCheckup(measured(clientsvc.KindSlides, []string{LayoutCover, LayoutBullets, LayoutBullets, LayoutBullets, LayoutBullets},
		clientsvc.Issue{Page: 0, Code: clientsvc.IssueMonotonous, Detail: "4 content pages in a row are laid out the same way (bullets)", Severity: clientsvc.SeverityInfo}))
	if !checkup.OK || !checkup.Monotonous || checkup.Problems() != 0 || len(checkup.Issues) != 0 {
		t.Fatalf("checkup %+v", checkup)
	}
	if said := strings.Join(checkup.Said(), "；"); said != "版式太单一：内容页大多是同一种版式，看起来像一页页文字" {
		t.Fatalf("said: %s", said)
	}
	tags := SuggestTags(&checkup, "")
	if len(tags) != 2 || tags[0] != tagVaried || tags[1].Label != "换个风格" {
		t.Fatalf("tags %+v", tags)
	}
	// What the model is told carries the remark, and the legend names it.
	if summary := checkup.Summary(); !strings.Contains(summary, `"monotonous":true`) || !strings.Contains(healthLegend, "monotonous=") {
		t.Fatalf("summary: %s; legend: %s", summary, healthLegend)
	}
	// A deck that varies its layouts, or one too short to be monotonous, has nothing said of it.
	for _, layouts := range [][]string{{LayoutCover, LayoutProcess, LayoutBullets, LayoutArchitecture, LayoutCompare}, {LayoutBullets, LayoutBullets}} {
		varied := ReadCheckup(measured(clientsvc.KindSlides, layouts))
		if varied.Monotonous || len(varied.Said()) != 0 || !varied.OK {
			t.Fatalf("layouts %v: %+v, said %v", layouts, varied, varied.Said())
		}
	}
}

func ints(pages []int) []string {
	said := make([]string, len(pages))
	for i, page := range pages {
		said[i] = strconv.Itoa(page)
	}
	return said
}

func TestDeliveryBlocksHardFailuresOnly(t *testing.T) {
	for _, code := range []string{clientsvc.IssueFileInvalid, clientsvc.IssueUnplacedContent, clientsvc.IssuePDFPageCount} {
		c := Checkup{Issues: []clientsvc.Issue{{Code: code, Severity: clientsvc.SeverityError}}}
		if c.DeliveryError() == nil {
			t.Errorf("undeliverable file accepted: %s", code)
		}
		c.Issues[0].Severity = "warning"
		if err := c.DeliveryError(); err != nil {
			t.Errorf("warning blocked delivery: %v", err)
		}
	}
	for _, rule := range []string{"exact", "most", "least", "about"} {
		c := Checkup{PagesAsked: 10, PagesRule: rule, CountOff: 2}
		if rule == "least" {
			c.CountOff = -2
		}
		if (c.DeliveryError() == nil) != (rule == "about") {
			t.Errorf("unexpected page policy for %s", rule)
		}
	}
}

func TestFileCountOverridesEarlierLayoutOnlyForRequestedFormat(t *testing.T) {
	laid := &layout{pages: 10}
	c := Checkup{Pages: 10}
	files := []clientsvc.FileEntry{{Format: "pdf", Pages: 8}, {Format: "pptx", Pages: 11}}
	applyFilePages(&c, laid, files, "docx")
	if c.Pages != 10 || laid.pages != 10 {
		t.Fatal("Word was assigned the count of another file")
	}
	applyFilePages(&c, laid, files, "pptx")
	if c.Pages != 11 || laid.pages != 11 {
		t.Fatal("verified count did not reach the repair and acceptance checks")
	}
}
