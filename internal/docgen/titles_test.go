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
	"slices"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
)

// A deck whose pages carry one title, as the document service read them off
// the pages it measured, is revised for it before it is delivered, told which
// pages and which title; it does not pass while they still do.

// alikeDeck is what the service reports of a deck whose second, third and
// fourth pages carry one title.
func alikeDeck() clientsvc.Health {
	return clientsvc.Health{OK: true, Issues: []clientsvc.Issue{{Page: 0, Code: clientsvc.IssueSameTitle, Severity: clientsvc.SeverityInfo,
		Detail: `3 of 6 titled content pages carry the same title "项目背景": pages 2, 3, 4`, Pages: []int{2, 3, 4}}}}
}

// alikePages is the report of those pages, titled as the service measured them.
func alikePages() []clientsvc.PageHealth {
	pages := clientsvctest.Pages(7)
	for _, at := range []int{1, 2, 3} {
		pages[at].Title = "项目背景"
	}
	return pages
}

func TestPagesTitledAlikeAreReadOffWhatTheServiceMeasured(t *testing.T) {
	issue := alikeDeck().Issues[0]
	// The pages the service names are kept for a deck, and the check still
	// passes: a title is not a page that cannot be read.
	checkup := ReadCheckup(measured(clientsvc.KindSlides, []string{LayoutCover, LayoutBullets, LayoutBullets, LayoutBullets, LayoutChart}, issue))
	if strings.Join(ints(checkup.TitledAlike), ",") != "2,3,4" || !checkup.OK || checkup.Problems() != 0 || len(checkup.Issues) != 0 {
		t.Fatalf("checkup %+v", checkup)
	}
	if said := strings.Join(checkup.Said(), "；"); said != "第 2、3、4 页的标题相同，每一页应写它自己的标题" {
		t.Fatalf("said: %s", said)
	}
	// What the model is told carries the pages, and the legend names them.
	if summary := checkup.Summary(); !strings.Contains(summary, `"titledAlike":[2,3,4]`) || !strings.Contains(healthLegend, "titledAlike=") {
		t.Fatalf("summary: %s; legend: %s", summary, healthLegend)
	}
	if tags := SuggestTags(&checkup, ""); len(tags) != 2 || tags[0] != tagRetitled || tags[1].Label != "换个风格" {
		t.Fatalf("tags %+v", tags)
	}
	// The pages of a document are named after the chapter they fall in, and one
	// chapter runs over several pages: only a deck is titled page by page.
	document := ReadCheckup(measured(clientsvc.KindDocument, []string{LayoutFlow, LayoutFlow, LayoutFlow}, issue))
	if len(document.TitledAlike) != 0 || len(document.Said()) != 0 || !document.OK {
		t.Fatalf("a document: %+v, said %v", document, document.Said())
	}
}

func TestPagesTitledAlikeAreRevisedAndDoNotPassWhileTheyAre(t *testing.T) {
	service := clientsvctest.Start(t)
	// Revised for it, told which pages and which title, and titled page by page
	// after: it passes.
	service.Unhealthy(alikeDeck(), alikePages())
	service.Report(clientsvctest.Pages(7))
	writer := &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want the deck and one revision for its titles", writer.calls())
	}
	if said := writer.said(2, 1); !strings.Contains(said, "这是系统实测，不是用户的意见：第 2、3、4 页的标题相同，都是“项目背景”。每一页的标题要写这一页自己讲的内容，各页的标题彼此不同；正文内容不要动，页数不要变。") ||
		!strings.Contains(said, `"titledAlike":[2,3,4]`) {
		t.Errorf("the revision was not asked for the pages that carry one title: %s", said)
	}
	if result.Rounds != 1 || len(result.Checkup.TitledAlike) != 0 || !result.Checkup.OK || len(result.Notes) != 0 {
		t.Fatalf("rounds %d, checkup %+v, notes %v", result.Rounds, result.Checkup, result.Notes)
	}

	// Still so after the model's revision: it does not pass, what was done is
	// said, and the pages are offered a tag for it.
	service.Reset()
	service.Unhealthy(alikeDeck(), alikePages())
	service.Unhealthy(alikeDeck(), alikePages())
	writer = &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 0 || result.Checkup.OK || len(result.Checkup.TitledAlike) != 3 {
		t.Fatalf("asked %d times, rounds %d, checkup %+v", writer.calls(), result.Rounds, result.Checkup)
	}
	if notes := strings.Join(result.Notes, "\n"); notes != "自检后改了一版，但没有比原来更好，保留了原来的版本\n页面标题重复：系统请模型改过，成品里仍有几页是同一个标题，没有通过" {
		t.Fatalf("notes: %q", notes)
	}
	if said := strings.Join(result.Checkup.Said(), "；"); !strings.Contains(said, "第 2、3、4 页的标题相同，每一页应写它自己的标题") {
		t.Errorf("what is wrong with it, in words: %s", said)
	}
	if labels := tagsOf(result); !slices.Contains(labels, "标题重复") {
		t.Errorf("tags %v", labels)
	}

	// A deck of lists is what was asked for; its titles are still its own.
	service.Reset()
	service.Unhealthy(alikeDeck(), alikePages())
	service.Report(clientsvctest.Pages(7))
	writer = &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: listsOnlyAsked}); err != nil {
		t.Fatalf("Generate a deck of lists: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 1 || !result.Checkup.OK {
		t.Fatalf("asked %d times, rounds %d, checkup %+v", writer.calls(), result.Rounds, result.Checkup)
	}
}

func TestTitleOfAskWithAndWithoutAName(t *testing.T) {
	for ask, want := range map[string]string{
		"":              "",
		"帮我生成一份周报 Word": "",
		"请根据《管理规定》做一份简报": "",
		"做一份《项目计划》的 PDF": "项目计划",
		"标题为“部门工作总结”":    "部门工作总结",
		"请生成“企业方案”的PPT":  "企业方案",
	} {
		if got := titleOfAsk(ask); got != want {
			t.Errorf("titleOfAsk(%q) = %q, want %q", ask, got, want)
		}
	}
}
