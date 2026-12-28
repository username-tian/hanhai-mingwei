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
	"errors"
	"os"
	"strings"
	"testing"
)

// The tolerance layer against the answers a model really gave in the POC's
// runs, kept word for word under testdata, and against each mistake the plan
// lists.

func fixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read the fixture %s: %v", name, err)
	}
	return string(raw)
}

// deckOf is the deck an answer read to. It fails the test when the answer read
// to anything else.
func deckOf(t *testing.T, made read) *Deck {
	t.Helper()
	if made.err != nil {
		t.Fatalf("Prepare: %v", made.err)
	}
	if made.spec.Deck == nil {
		t.Fatalf("the answer read to a %s document, not to a deck", made.spec.Path)
	}
	return made.spec.Deck
}

// read is what Prepare made of one input, both of its values together.
type read struct {
	spec *Spec
	err  error
}

func prepare(in Input) read {
	spec, err := Prepare(in)
	return read{spec: spec, err: err}
}

// refused is the error an answer was refused with. It fails the test when the
// answer was read.
func refused(t *testing.T, made read) error {
	t.Helper()
	if made.err == nil {
		t.Fatalf("the answer was read as %+v", made.spec.Content)
	}
	return made.err
}

// The first real run: a valid deck inside a code fence, as every run had it.
func TestADeckInsideProseAndACodeFenceIsRead(t *testing.T) {
	spec, err := Prepare(Input{Text: "以下是 PPT 内容：\n" + fixture(t, "deck-fenced.txt") + "\n希望有帮助。", Kind: KindSlides})
	deck := deckOf(t, read{spec, err})
	if len(deck.Slides) != 10 {
		t.Fatalf("got %d slides, want the 10 the model wrote", len(deck.Slides))
	}
	if deck.Theme != "navy" || deck.Slides[0].Layout != LayoutCover {
		t.Fatalf("theme %q, first layout %q", deck.Theme, deck.Slides[0].Layout)
	}
	if spec.Path != PathTemplate || spec.Format != FormatPPTX {
		t.Fatalf("path %q, format %q", spec.Path, spec.Format)
	}
	for _, note := range spec.Notes {
		if strings.Contains(note, "repaired") || strings.Contains(note, "丢弃") {
			t.Fatalf("a valid deck was changed: %v", spec.Notes)
		}
	}
	// The words come through as the model wrote them.
	if first := deck.Slides[0]; first.Title != "企业知识库平台三个月试点总结" || first.Lead != "以知识沉淀驱动组织效率提升" || first.Kicker != "试点总结汇报" || first.Meta != "信息化部 · 2025年6月" {
		t.Fatalf("the cover's words changed: %+v", first)
	}
	if second := deck.Slides[1]; second.Title != "试点背景与目标" || second.Kicker != "01 试点概况" || len(second.Bullets) != 4 || second.Bullets[0] != "跨部门知识分散，查找效率低" || second.Callout != "三个月试点，验证知识库对组织效率的实际价值" {
		t.Fatalf("the second slide's words changed: %+v", second)
	}
}

// The second real run: the free path, where the model wrote each page's HTML.
func TestAFreeDeckOfTheRealRunKeepsItsPages(t *testing.T) {
	spec, err := Prepare(Input{Text: fixture(t, "free-deck.json.txt"), Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if spec.Path != PathFree || spec.Kind != KindSlides {
		t.Fatalf("path %q, kind %q", spec.Path, spec.Kind)
	}
	if len(spec.Pages) < 8 {
		t.Fatalf("got %d pages", len(spec.Pages))
	}
	if !spec.Pages[0].Cover {
		t.Fatalf("the first page is the cover the model marked")
	}
	if spec.Theme != "navy" {
		t.Fatalf("theme %q", spec.Theme)
	}
	// The page keeps the words and the markup the model wrote, line break
	// included, and nothing it wrote that must not render.
	if first := spec.Pages[0].HTML; !strings.Contains(first, "<h1>企业知识库平台<br>三个月试点总结</h1>") || !strings.Contains(first, "<p class='lead'>试点周期：2024年3月 — 5月") || !strings.HasSuffix(first, "<div class='meta'>仅供内部使用 · 请勿外传</div>") {
		t.Fatalf("the cover page changed: %s", first)
	}
	for i, page := range spec.Pages {
		if !strings.Contains(page.HTML, "<h2>") && i > 0 {
			t.Fatalf("page %d lost its title: %s", i+1, page.HTML)
		}
	}
}

// The third real run, first attempt: the slides are closed with the wrong
// bracket before the next slide, and one bracket too many follows the deck.
func TestARevisionWhoseBracketsAreWrongIsRepaired(t *testing.T) {
	spec, err := Prepare(Input{Text: fixture(t, "revise-wrong-closer.txt"), Shape: ShapeRevision, Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	deck := deckOf(t, read{spec, err})
	if len(deck.Slides) < 9 {
		t.Fatalf("got %d slides: a slide was lost with the bracket", len(deck.Slides))
	}
	if deck.Theme != "fresh" {
		t.Fatalf("theme %q", deck.Theme)
	}
	// The POC's changes were one sentence of six clauses, separated by
	// semicolons: one change is read off each.
	if len(spec.Changes) != 6 || spec.Changes[0].What != "将深蓝极简风改为亮色暖调的现代商务风：封面改居中大标题版式" {
		t.Fatalf("changes %+v: the POC's sentence was not read", []Change(spec.Changes))
	}
	if !repaired(spec.Notes) {
		t.Fatalf("the repair is not noted: %v", spec.Notes)
	}
}

// The revision the POC kept as its fixture: a slide object that is never
// closed before the next one.
func TestARevisionWithABraceMissingIsRepaired(t *testing.T) {
	spec, err := Prepare(Input{Text: fixture(t, "revise-missing-brace.txt"), Shape: ShapeRevision, Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	deck := deckOf(t, read{spec, err})
	if len(deck.Slides) != 9 {
		t.Fatalf("got %d slides, want 9", len(deck.Slides))
	}
	if len(spec.Changes) == 0 {
		t.Fatalf("the revision does not say what it changed")
	}
	if !repaired(spec.Notes) {
		t.Fatalf("the repair is not noted: %v", spec.Notes)
	}
}

// What the vision model said of the real deck, kept as it answered.
func TestTheCritiqueOfTheRealRunIsRead(t *testing.T) {
	spec, err := Prepare(Input{Text: fixture(t, "revise-critique.json"), Shape: ShapeCritique})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	critique := spec.Critique
	if critique == nil || critique.Direction == "" || len(critique.Issues) != 6 {
		t.Fatalf("critique %+v", critique)
	}
	for i, issue := range critique.Issues {
		if issue.Page != i+1 || issue.Problem == "" || issue.Fix == "" {
			t.Fatalf("issue %d: %+v", i, issue)
		}
	}
	if !strings.HasPrefix(critique.Direction, "整体改为") || !strings.Contains(critique.Issues[0].Fix, "白底") || !strings.Contains(critique.Issues[1].Problem, "四条bullet文字量过少") {
		t.Fatalf("the critique's words changed: %+v", critique)
	}
}

func repaired(notes []string) bool {
	for _, note := range notes {
		if strings.Contains(note, "repaired") {
			return true
		}
	}
	return false
}

// An answer that was cut off is a failure, even where closing it would read:
// closing it would pass half a document off as a whole one.
func TestACutOffAnswerIsRefusedNotClosedUp(t *testing.T) {
	cases := map[string]string{
		"in a string":  `{"theme":"navy","slides":[{"title":"A","bullets":["x","y`,
		"after a key":  `{"theme":"navy","slides":[{"title":"A","bullets":["x"]},{"title":"B","bullets":[`,
		"in an array":  `{"theme":"navy","slides":[{"title":"A","bullets":["x","y"]},`,
		"after damage": `{"theme":'navy',"slides":[{"title":"A","bullets":["x","y`,
	}
	for name, answer := range cases {
		err := refused(t, prepare(Input{Text: answer, Kind: KindSlides}))
		if !errors.Is(err, ErrTruncated) {
			t.Errorf("%s: got %v, want a cut-off answer", name, err)
		}
	}
	// What the caller saw of the model's budget says the same.
	err := refused(t, prepare(Input{Text: `{"theme":"navy","slides":[{"title":"A","bullets":["x"]}]}`, Kind: KindSlides, Truncated: true}))
	if !errors.Is(err, ErrTruncated) {
		t.Fatalf("an answer the caller knows was cut off: %v", err)
	}
}

// A value that parses inside a broken answer is not the answer.
func TestAnInnerObjectIsNeverTakenForTheAnswer(t *testing.T) {
	cases := map[string]string{
		"prose and braces":           `前言 {"a":{"slides":[]} 文本 {"title":"B","bullets":["x"]} 后记`,
		"a deck in a broken whole":   `{"result": {"theme":"navy","slides":[{"title":"A","bullets":["x"]}]}, "more": ] }`,
		"closed early, more follows": `{"theme":"navy","slides":[{"title":"A","bullets":["x"]}],{"theme":"dark","slides":[]}}`,
		"the schema, not a deck":     `{"theme":"navy|dark|fresh 之一","slides":[]}`,
		"an answer about the answer": `{"status":"ok","message":"已生成"}`,
	}
	for name, answer := range cases {
		err := refused(t, prepare(Input{Text: answer, Kind: KindSlides}))
		if !redoable(err) {
			t.Errorf("%s: got %v, want the model asked again", name, err)
		}
	}
	// A document asked for and a deck answered is as wrong as the other way.
	err := refused(t, prepare(Input{Text: `{"theme":"navy","slides":[{"title":"A","bullets":["x"]}]}`, Kind: KindDocument, Format: FormatDOCX}))
	if !errors.Is(err, ErrRedo) || !strings.Contains(err.Error(), "text document") {
		t.Fatalf("a deck for a document: %v", err)
	}
	err = refused(t, prepare(Input{Text: `{"title":"报告","blocks":[{"type":"p","text":"正文"}]}`, Kind: KindSlides, Format: FormatPPTX}))
	if !errors.Is(err, ErrRedo) || !strings.Contains(err.Error(), "slides") {
		t.Fatalf("a document for a deck: %v", err)
	}
}

// One key around an answer is a wrapper, and is taken off.
func TestAWrapperAroundAWholeAnswerIsTakenOff(t *testing.T) {
	deck := deckOf(t, prepare(Input{Text: `{"result":{"theme":"dark","slides":[{"title":"A","bullets":["x"]}]}}`, Kind: KindSlides}))
	if len(deck.Slides) != 1 || deck.Theme != "dark" {
		t.Fatalf("deck %+v", deck)
	}
}

// Brackets and quotes a model gets wrong where the repair cannot change what
// was meant.
func TestJSONIsRepairedWhereTheMeaningStays(t *testing.T) {
	cases := map[string]struct {
		answer string
		check  func(*testing.T, *Deck)
	}{
		"a line break in a string": {
			"{\"slides\":[{\"title\":\"第一行\n第二行\",\"bullets\":[\"x\"]}]}",
			func(t *testing.T, deck *Deck) {
				if deck.Slides[0].Title != "第一行 第二行" && deck.Slides[0].Title != "第一行\n第二行" {
					t.Fatalf("title %q", deck.Slides[0].Title)
				}
			},
		},
		"quotes inside a string": {
			`{"slides":[{"title":"他说"你好"然后走了","bullets":["x"]}]}`,
			func(t *testing.T, deck *Deck) {
				check(t, deck.Slides[0].Title == `他说"你好"然后走了`, "title %q", deck.Slides[0].Title)
			},
		},
		"single quotes": {
			`{'slides':[{'title':'目标','bullets':['一','二']}]}`,
			func(t *testing.T, deck *Deck) {
				check(t, len(deck.Slides) == 1 && len(deck.Slides[0].Bullets) == 2, "deck %+v", deck)
			},
		},
		"a comma before a closing bracket": {
			`{"slides":[{"title":"目标","bullets":["一"],},]}`,
			func(t *testing.T, deck *Deck) {
				check(t, len(deck.Slides) == 1, "deck %+v", deck)
			},
		},
		"a missing comma between slides": {
			`{"slides":[{"title":"一","bullets":["x"]}{"title":"二","bullets":["y"]}]}`,
			func(t *testing.T, deck *Deck) {
				check(t, len(deck.Slides) == 2, "deck %+v", deck)
			},
		},
		"brackets in strings are kept": {
			`{"slides":[{"title":"a } ] { b","bullets":["x"]}]}`,
			func(t *testing.T, deck *Deck) {
				check(t, deck.Slides[0].Title == "a } ] { b", "title %q", deck.Slides[0].Title)
			},
		},
		"a string cut by a missing quote before the next key": {
			"{\"slides\":[{\"title\":\"目标\n\"bullets\":[\"x\"]}]}",
			func(t *testing.T, deck *Deck) {
				check(t, len(deck.Slides) == 1 && deck.Slides[0].Title == "目标" && len(deck.Slides[0].Bullets) == 1, "deck %+v", deck)
			},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.check(t, deckOf(t, prepare(Input{Text: c.answer, Kind: KindSlides})))
		})
	}
}

func check(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Errorf(format, args...)
	}
}

// A slide with a title and nothing else is dropped rather than rendered as an
// almost empty page.
func TestASlideWithOnlyATitleIsDropped(t *testing.T) {
	deck := deckOf(t, prepare(Input{Text: `{"slides":[{"layout":"bullets","title":"背景"},{"title":"目标","bullets":["一"]},{"title":"结尾","layout":"cover"}]}`, Kind: KindSlides}))
	if len(deck.Slides) != 2 {
		t.Fatalf("got %d slides: %+v", len(deck.Slides), deck.Slides)
	}
	if deck.Slides[0].Title != "目标" || deck.Slides[1].Title != "结尾" {
		t.Fatalf("slides %+v", deck.Slides)
	}
	// A leading page with a title and a subtitle but no body is not dropped: to
	// the document service it reads as a cover. No layout is claimed for it
	// here, because a page that merely reads as a cover does not name the deck
	// (see TestADeckIsNamedAsTheServiceNamesIt).
	deck = deckOf(t, prepare(Input{Text: `{"slides":[{"layout":"bullets","title":"总结","subtitle":"三个月"},{"title":"目标","bullets":["一"]}]}`, Kind: KindSlides}))
	if len(deck.Slides) != 2 || deck.Slides[0].Layout != "" || deck.Slides[0].Title != "总结" || deck.Slides[0].Lead != "三个月" {
		t.Fatalf("the leading page: %+v", deck.Slides)
	}
}

// A title is read wherever the document service reads one, and nothing that
// names a deck is dropped on the way to it: a slide's title under any of the
// three names the service reads, and the deck's own title around the slides.
func TestATitleIsReadUnderEveryNameTheServiceReadsIt(t *testing.T) {
	answer := `{"title":"全公司推广建议","subtitle":"2025 年","meta":"信息化部","slides":[
	 {"title":"背景","kicker":"01 栏目","bullets":["一"]},
	 {"heading":"现状","section":"02 栏目","points":["二"]},
	 {"name":"做法","tag":"03 栏目","bullets":["三"]},
	 {"name":"结尾","subtitle":"谢谢"}
	]}`
	deck := deckOf(t, prepare(Input{Text: answer, Kind: KindSlides}))
	if deck.Title != "全公司推广建议" || deck.Subtitle != "2025 年" || deck.Meta != "信息化部" {
		t.Fatalf("what the deck says of itself: %+v", deck)
	}
	if len(deck.Slides) != 3 || deck.Slides[0].Title != "背景" || deck.Slides[0].Kicker != "01 栏目" ||
		deck.Slides[1].Title != "现状" || deck.Slides[1].Kicker != "02 栏目" || deck.Slides[2].Title != "做法" || deck.Slides[2].Kicker != "03 栏目" {
		t.Fatalf("slides %+v", deck.Slides)
	}
	// What reaches the document service carries every title as the service
	// reads it.
	encoded, err := json.Marshal(deck)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{`"title":"全公司推广建议"`, `"subtitle":"2025 年"`, `"meta":"信息化部"`, `{"kicker":"01 栏目","title":"背景"`, `{"kicker":"02 栏目","title":"现状"`, `{"kicker":"03 栏目","title":"做法"`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("the deck as it is laid out does not carry %s: %s", want, encoded)
		}
	}
	// A cover the model wrote the way a document is written, with a subtitle
	// and no layout, is kept for the service to lay out as a cover: with what
	// it wrote as the title, the subtitle and the meta.
	deck = deckOf(t, prepare(Input{Text: `{"title":"实施路径","slides":[{"name":"做法","subtitle":"三个阶段","meta":"信息化部"},{"heading":"范围","bullets":["一"]}]}`, Kind: KindSlides}))
	if deck.Slides[0].Layout != "" || deck.Slides[0].Title != "做法" || deck.Slides[0].Lead != "三个阶段" || deck.Slides[0].Meta != "信息化部" || deck.Slides[1].Title != "范围" {
		t.Fatalf("the cover: %+v", deck.Slides)
	}
}

// A deck is named as the document service names a document: by the slide that
// is its cover, else by what the deck says of itself, and by nothing else. The
// title of a page of the content is never the name of the deck: the name runs
// above every page, and the heading of the first page is wrong on all the
// others.
func TestADeckIsNamedAsTheServiceNamesIt(t *testing.T) {
	made := prepare(Input{Text: `{"title":"总标题","slides":[
	 {"title":"引子","bullets":["零"]},
	 {"layout":"cover","title":"封面标题","lead":"导语"},
	 {"title":"背景","bullets":["一"]}
	]}`, Kind: KindSlides})
	if title := made.spec.Content.Title(); title != "封面标题" {
		t.Fatalf("a deck with a cover is named %q", title)
	}
	made = prepare(Input{Text: `{"title":"总标题","slides":[{"title":"背景","bullets":["一"]}]}`, Kind: KindSlides})
	if title := made.spec.Content.Title(); title != "总标题" {
		t.Fatalf("a deck with no cover is named %q", title)
	}
	// A deck that says nothing of itself, whose first page is titled "项目背景".
	made = prepare(Input{Text: `{"slides":[{"name":"项目背景","bullets":["一"]}]}`, Kind: KindSlides})
	if title := made.spec.Content.Title(); title != "" {
		t.Fatalf("a deck that says nothing of itself is named %q: a page's heading is not the name of the deck", title)
	}
	// A first page that only reads as a cover does not name it either.
	made = prepare(Input{Text: `{"slides":[{"name":"项目背景","subtitle":"知识和经验散落在各处"},{"title":"现有痛点","bullets":["一"]}]}`, Kind: KindSlides})
	if title := made.spec.Content.Title(); title != "" {
		t.Fatalf("a deck whose first page reads like a cover is named %q", title)
	}
}

// A deck the model named nowhere takes the name its request gave the document,
// and keeps it: it is what the file is called, what the cover says and what a
// revision keeps. A cover the model wrote as a cover, or a name the model gave
// the deck, is left as it is.
func TestADeckNamedNowhereTakesTheNameOfItsRequest(t *testing.T) {
	const ask = "企业AI知识库与智能办公解决方案"
	named := Deck{Slides: []Slide{{Title: "项目背景", Bullets: []string{"一"}}}}
	nameDeck(&named, ask)
	if named.Title != ask {
		t.Fatalf("a deck named nowhere is named %q", named.Title)
	}
	// What reaches the document service carries the name beside the slides.
	encoded, err := json.Marshal(named)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"title":"`+ask+`","slides":[{"title":"项目背景"`) {
		t.Fatalf("the deck as it is laid out does not carry its name: %s", encoded)
	}
	// A first page that only reads as a cover is no name of the deck's.
	inferred := Deck{Slides: []Slide{{Title: "项目背景", Lead: "知识和经验散落在各处"}, {Title: "现有痛点", Bullets: []string{"一"}}}}
	nameDeck(&inferred, ask)
	if inferred.Title != ask || inferred.Slides[0].Title != "项目背景" {
		t.Fatalf("a deck whose first page reads like a cover: %+v", inferred)
	}
	// A cover the model wrote as a cover, or a name the model gave the deck, is left as it is.
	namedByModel := []*Deck{
		{Slides: []Slide{{Layout: LayoutCover, Title: "试点总结", Lead: "导语"}}},
		{Slides: []Slide{{Layout: LayoutCover, Lead: "导语"}}},
		{Title: "试点总结", Slides: []Slide{{Title: "背景"}}},
	}
	for _, deck := range namedByModel {
		before := *deck
		nameDeck(deck, ask)
		if deck.Title != before.Title {
			t.Fatalf("a deck that named itself is renamed %q: %+v", deck.Title, deck)
		}
	}
	unnamed := Deck{Slides: []Slide{{Title: "背景"}}}
	nameDeck(&unnamed, "")
	nameDeck(nil, ask)
	if unnamed.Title != "" {
		t.Fatalf("a request that names nothing named the deck %q", unnamed.Title)
	}
}

// The steps of a process, the layers of an architecture and the icons a model
// named reach the document service as it reads them, and the layouts they are
// drawn with are layouts here too. A slide named one of these layouts without
// anything the service could read as its data is left to the service to lay
// out from what the slide holds.
func TestStepsLayersAndIconsReachTheServiceAsItReadsThem(t *testing.T) {
	answer := `{"title":"方案","slides":[
		{"layout":"process","title":"实施路径","steps":[{"title":"需求调研","desc":"梳理场景","icon":"Search"},{"step":"方案设计","points":["定架构"]},"知识接入"]},
		{"layout":"timeline","title":"推广计划","steps":[{"label":"第 1 个月","title":"试点","desc":"验证"}]},
		{"layout":"architecture","title":"系统架构","layers":[{"name":"应用层","items":["智能问答","**智能搜索**"],"icon":"rocket ship"},{"layer":"数据层","modules":["知识库"]}]},
		{"layout":"compare","title":"方案对比","table":{"header":["对比项","传统方式","本方案"],"rows":[["查找方式","逐个翻找","一句话提问"]]}},
		{"layout":"stats","title":"指标","stats":[{"value":"40分钟","label":"耗时","icon":"clock"}]},
		{"layout":"two-column","title":"部门","columns":[{"heading":"研发","points":["一"],"icon":"users"}]},
		{"title":"未指定版式的步骤","steps":[{"title":"第一步"}]}
	]}`
	made := prepare(Input{Text: answer, Kind: KindSlides})
	deck := deckOf(t, made)
	if len(deck.Slides) != 7 {
		t.Fatalf("got %d slides: %+v", len(deck.Slides), deck.Slides)
	}
	steps := deck.Slides[0].Steps
	if deck.Slides[0].Layout != LayoutProcess || len(steps) != 3 || steps[0].Title != "需求调研" || steps[0].Desc != "梳理场景" || steps[0].Icon != "search" ||
		steps[1].Title != "方案设计" || steps[1].Desc != "定架构" || steps[2].Title != "知识接入" {
		t.Fatalf("steps %+v", steps)
	}
	if timed := deck.Slides[1]; timed.Layout != LayoutTimeline || len(timed.Steps) != 1 || timed.Steps[0].Label != "第 1 个月" || timed.Steps[0].Title != "试点" {
		t.Fatalf("timeline %+v", timed)
	}
	layers := deck.Slides[2].Layers
	// An icon the service cannot draw anything from is not passed on.
	if deck.Slides[2].Layout != LayoutArchitecture || len(layers) != 2 || layers[0].Name != "应用层" || layers[0].Icon != "" ||
		strings.Join(layers[0].Items, ",") != "智能问答,智能搜索" || layers[1].Name != "数据层" || strings.Join(layers[1].Items, ",") != "知识库" {
		t.Fatalf("layers %+v", layers)
	}
	if compared := deck.Slides[3]; compared.Layout != LayoutCompare || compared.Table == nil || len(compared.Table.Header) != 3 || compared.Table.Rows[0][2] != "一句话提问" {
		t.Fatalf("comparison %+v", compared)
	}
	if deck.Slides[4].Layout != LayoutStats || len(deck.Slides[4].Stats) != 1 || deck.Slides[4].Stats[0].Icon != "clock" {
		t.Fatalf("cards %+v", deck.Slides[4])
	}
	if groups := deck.Slides[5]; groups.Layout != LayoutTwoColumn || len(groups.Columns) != 1 || groups.Columns[0].Icon != "users" {
		t.Fatalf("columns %+v", groups)
	}
	// Steps alone are content, and name no layout here: the service chooses it.
	if deck.Slides[6].Layout != "" || len(deck.Slides[6].Steps) != 1 {
		t.Fatalf("a slide of steps %+v", deck.Slides[6])
	}
	// What reaches the document service carries it all as the service reads it.
	encoded, err := json.Marshal(deck)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		`"layout":"process"`, `"steps":[{"title":"需求调研","desc":"梳理场景","icon":"search"},{"title":"方案设计","desc":"定架构"},{"title":"知识接入"}]`,
		`"layout":"timeline"`, `"label":"第 1 个月"`,
		`"layout":"architecture"`, `"layers":[{"name":"应用层","items":["智能问答","智能搜索"]},{"name":"数据层","items":["知识库"]}]`,
		`"layout":"compare"`, `"icon":"clock"`, `"icon":"users"`,
	} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("the deck as it is laid out does not carry %s: %s", want, encoded)
		}
	}

	// A slide named one of these layouts is kept to it where the service can
	// read the data out of what the slide holds, and is let go of it where it
	// cannot.
	named := deckOf(t, prepare(Input{Text: `{"slides":[
		{"layout":"timeline","title":"要点当步骤","bullets":["调研：梳理场景","设计：定架构"]},
		{"layout":"architecture","title":"表格当分层","table":{"header":["层","组成"],"rows":[["应用层","问答"]]}},
		{"layout":"process","title":"只有图片","image":"data:image/png;base64,AA"},
		{"layout":"compare","title":"没有表","bullets":["一"]},
		{"layout":"funnel","title":"不存在的版式","bullets":["一"]}
	]}`, Kind: KindSlides}))
	if len(named.Slides) != 5 {
		t.Fatalf("got %d slides: %+v", len(named.Slides), named.Slides)
	}
	for i, want := range []string{LayoutTimeline, LayoutArchitecture, "", "", ""} {
		if named.Slides[i].Layout != want {
			t.Errorf("slide %d keeps the layout %q, want %q: %+v", i+1, named.Slides[i].Layout, want, named.Slides[i])
		}
	}
	if named.Slides[2].Image == "" {
		t.Fatalf("the image of a slide let go of its layout is dropped: %+v", named.Slides[2])
	}
}

// Figures of different units never share one bar chart: they become cards.
func TestFiguresOfDifferentUnitsGetCardsNotOneChart(t *testing.T) {
	deck := deckOf(t, prepare(Input{Text: `{"slides":[{"title":"核心成果","chart":{"items":[{"label":"查找耗时","value":"40分钟"},{"label":"查找效率","value":"80%"},{"label":"参与人数","value":12}]}}]}`, Kind: KindSlides}))
	slide := deck.Slides[0]
	if slide.Chart != nil || len(slide.Stats) != 3 {
		t.Fatalf("chart %+v, stats %+v", slide.Chart, slide.Stats)
	}
	if slide.Stats[0].Value != "40分钟" || slide.Stats[0].Label != "查找耗时" {
		t.Fatalf("stats %+v", slide.Stats)
	}
	// Figures that compare keep their chart. The rule that keeps the others
	// apart is the document service's to teach: its prompt sets carry it.
	deck = deckOf(t, prepare(Input{Text: `{"slides":[{"title":"月度","chart":{"items":[{"label":"1月","value":120},{"label":"2月","value":145}]}}]}`, Kind: KindSlides}))
	if deck.Slides[0].Chart == nil || len(deck.Slides[0].Chart.Items) != 2 || deck.Slides[0].Chart.Items[1].Value != 145 {
		t.Fatalf("chart %+v", deck.Slides[0].Chart)
	}
}

// The document service's prompt asks for a quotation and for a table's
// caption; both reach it as the model wrote them, and so does a fourth-level
// heading.
func TestADocumentKeepsItsQuotationAndItsTablesCaption(t *testing.T) {
	spec, err := Prepare(Input{Text: `{"title":"总结","blocks":[{"type":"h2","text":"一"},{"type":"quote","text":"引以为鉴。"},{"type":"h4","text":"细目"},{"type":"table","header":["指标"],"rows":[["耗时"]],"caption":"试点前后"},{"type":"blockquote","text":"另一句"},{"type":"p","text":"正文"}]}`, Kind: KindDocument})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	blocks := spec.Document.Blocks
	if len(blocks) != 6 || blocks[1].Type != "quote" || blocks[1].Text != "引以为鉴。" || blocks[2].Type != "h4" || blocks[3].Caption != "试点前后" || blocks[4].Type != "quote" || blocks[4].Text != "另一句" || blocks[5].Type != "p" {
		t.Fatalf("blocks %+v", blocks)
	}
	encoded, _ := json.Marshal(blocks[3])
	if string(encoded) != `{"type":"table","header":["指标"],"rows":[["耗时"]],"caption":"试点前后"}` {
		t.Fatalf("the table as it is laid out: %s", encoded)
	}
	// A fourth-level heading with nothing under it is dropped like the others.
	spec, err = Prepare(Input{Text: `{"title":"总结","blocks":[{"type":"p","text":"正文"},{"type":"h4","text":"空的四级标题"}]}`, Kind: KindDocument})
	if err != nil || len(spec.Document.Blocks) != 1 {
		t.Fatalf("blocks %+v, %v", spec.Document.Blocks, err)
	}
}

// The data of one layout put under another reads as content, never as JSON.
func TestDataOfAnotherLayoutReadsAsContent(t *testing.T) {
	answer := `{"slides":[
	 {"layout":"bullets","title":"目标","bullets":{"heading":"协同","points":["**跨部门**","找对人"]}},
	 {"layout":"bullets","title":"指标","stats":[{"value":"8分钟","label":"耗时","note":"试点前"}]},
	 {"layout":"table","title":"情况","columns":[{"heading":"现状","points":["分散"]}],"rows":[{"部门":"研发","耗时":"40分钟"},{"部门":"产品","耗时":"20分钟"}]},
	 {"title":"成果","table":{"header":["指标"],"rows":[["查找耗时","8分钟"],["试点前","40分钟"]]}}
	]}`
	spec, err := Prepare(Input{Text: answer, Kind: KindSlides})
	deck := deckOf(t, read{spec, err})
	if len(deck.Slides) != 4 {
		t.Fatalf("got %d slides: %+v", len(deck.Slides), deck.Slides)
	}
	if got := deck.Slides[0].Bullets; len(got) != 2 || got[0] != "跨部门" || got[1] != "找对人" {
		t.Fatalf("a column's points as bullets: %v", got)
	}
	if got := deck.Slides[1].Bullets; len(got) != 1 || got[0] != "耗时：8分钟" {
		t.Fatalf("cards as bullets: %v", got)
	}
	if table := deck.Slides[3].Table; table == nil || len(table.Header) != 2 || table.Rows[1][0] != "试点前" || table.Rows[1][1] != "40分钟" {
		t.Fatalf("a short header is padded: %+v", table)
	}
	for i, slide := range deck.Slides {
		if slide.Table != nil && slide.Layout == LayoutTable && len(slide.Table.Rows) != 0 && i == 2 {
			t.Fatalf("slide 3 kept a table layout without a table: %+v", slide)
		}
		for _, bullet := range slide.Bullets {
			if strings.ContainsAny(bullet, "{}\"") {
				t.Fatalf("slide %d shows JSON: %q", i+1, bullet)
			}
		}
	}
}

// Model-written HTML is untrusted: what must never render is taken out.
func TestWhatMustNeverRenderIsTakenOutOfFreeHTML(t *testing.T) {
	answer := `{"theme":"dark","slides":[{"cls":"cover","html":"<h1>标题</h1><script>alert(1)</script><img src=\"https://example.com/a.png\" onerror=\"alert(2)\"><p onclick=\"x()\">导语</p><style>.a{color:red}</style>"},{"html":"<h2>第二页</h2><img src='data:image/png;base64,iVBORw0KGgo='>"}]}`
	spec, err := Prepare(Input{Text: answer, Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	page := spec.Pages[0].HTML
	for _, forbidden := range []string{"script", "alert", "onerror", "onclick", "example.com", "<style", "color:red"} {
		if strings.Contains(page, forbidden) {
			t.Fatalf("the page still carries %q: %s", forbidden, page)
		}
	}
	if !strings.Contains(page, "<h1>标题</h1>") || !strings.Contains(page, "导语") {
		t.Fatalf("the page's own words were lost: %s", page)
	}
	if !strings.Contains(spec.Pages[1].HTML, "data:image/png;base64,iVBORw0KGgo=") {
		t.Fatalf("an embedded image was dropped: %s", spec.Pages[1].HTML)
	}
}

// A model that wrote the pages as HTML with no JSON around them is read too.
func TestFreePagesAnsweredAsMarkupAreRead(t *testing.T) {
	answer := "<section class=\"page cover\"><h1>标题</h1></section>\n<section class=\"page\" data-layout=\"table\"><h2>对比</h2><table><tr><td>1</td></tr></table></section>"
	spec, err := Prepare(Input{Text: answer, Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if spec.Path != PathFree || len(spec.Pages) != 2 || !spec.Pages[0].Cover || spec.Pages[1].Layout != "table" {
		t.Fatalf("path %q, pages %+v", spec.Path, spec.Pages)
	}
	// A broken JSON answer is never read as markup instead.
	err = refused(t, prepare(Input{Text: `{"theme":"navy","slides":[{"title":"A","bullets":["x"]},{"title":"B","bullets":["y"`, Kind: KindSlides}))
	if !errors.Is(err, ErrTruncated) {
		t.Fatalf("a damaged JSON answer read as markup: %v", err)
	}
}

// A free path answer is read as the pages the model wrote: a page section per
// page, with what each says of itself; where there is no section, one page per
// part the page marker separates.
func TestAFreePathAnswerIsReadAsThePagesTheModelWrote(t *testing.T) {
	made := prepare(Input{Text: "好的，如下：\n" + fixture(t, "free-sections.txt"), Shape: ShapePages, Kind: KindSlides, Format: FormatPPTX, PageMarker: "--page--"})
	if made.err != nil {
		t.Fatalf("Prepare: %v", made.err)
	}
	spec := made.spec
	if spec.Path != PathFree || spec.Kind != KindSlides || spec.Theme != "navy" || len(spec.Pages) != 10 || len(spec.Notes) != 0 {
		t.Fatalf("path %q, kind %q, theme %q, %d pages, notes %v", spec.Path, spec.Kind, spec.Theme, len(spec.Pages), spec.Notes)
	}
	first, chart := spec.Pages[0], spec.Pages[4]
	if !first.Cover || first.Layout != LayoutCover || first.Theme != "navy" || first.Title != "企业知识库平台三个月试点总结" || strings.Contains(first.HTML, "<section") || strings.Contains(first.HTML, "好的，如下") {
		t.Fatalf("the cover: %+v", first)
	}
	if chart.Layout != LayoutChart || chart.Title != "月度活跃与文档增长" || !strings.Contains(chart.HTML, "<i style=\"height:28%\"></i>") || strings.Contains(chart.HTML, "data-layout") {
		t.Fatalf("the chart page: %+v", chart)
	}
	// What each page says of itself is written back as it was read.
	markup := pageDocument(KindSlides, spec.Theme, spec.Pages)
	if !strings.Contains(markup, `<section class="page cover" data-layout="cover" data-theme="navy" data-title="企业知识库平台三个月试点总结">`) || !strings.Contains(markup, `data-title="从试点到习惯">`) || strings.Count(markup, "<section") != 10 {
		t.Fatalf("written back: %s", markup)
	}
	if again := pagesOfHTML(markup); len(again) != 10 || again[4].Title != chart.Title || again[0].Cover != true {
		t.Fatalf("what was written does not read back the same: %+v", again[:1])
	}

	// The pages the page marker separates, with no section around them. A
	// blank part is not a page.
	bare := "<html><body>\n<h1>封面</h1>\n\n--page--\n \n<h2>第二页</h2>\n  --page--  \n<section data-layout=\"bullets\"><h2>第三页 &amp; 标题</h2></section></body></html>"
	made = prepare(Input{Text: bare, Shape: ShapePages, Kind: KindDocument, Format: FormatDOCX, PageMarker: "--page--"})
	if made.err != nil || len(made.spec.Pages) != 3 || made.spec.Pages[0].HTML != "<h1>封面</h1>" || made.spec.Pages[2].HTML != `<section data-layout="bullets"><h2>第三页 &amp; 标题</h2></section>` || made.spec.Pages[2].Title != "" {
		t.Fatalf("pages %+v, %v", made.spec.Pages, made.err)
	}
	// A page that opens on an element saying it is a cover is one, and the
	// document's own theme is the theme of pages that say none.
	made = prepare(Input{Text: "<html data-theme=\"DARK\"><body>\n<div class=\"cover\"><h1>封面</h1></div>\n--page--\n<p>正文</p>\n</body></html>", Shape: ShapePages, Kind: KindSlides, PageMarker: "--page--"})
	if made.err != nil || len(made.spec.Pages) != 2 || !made.spec.Pages[0].Cover || made.spec.Theme != "dark" || made.spec.Pages[0].Theme != "" {
		t.Fatalf("pages %+v, theme %q, %v", made.spec.Pages, made.spec.Theme, made.err)
	}

	// Without the marker nothing separates: the markup is one page, marker
	// and all. Pages that are all blank are no pages.
	made = prepare(Input{Text: "<h2>一</h2>--page--<h2>二</h2>", Shape: ShapePages, Kind: KindSlides})
	if made.err != nil || len(made.spec.Pages) != 1 || !strings.Contains(made.spec.Pages[0].HTML, "--page--") {
		t.Fatalf("no marker: %+v, %v", made.spec.Pages, made.err)
	}
	if made := prepare(Input{Text: "--page--\n\n--page--\n  ", Shape: ShapePages, Kind: KindSlides, PageMarker: "--page--"}); !errors.Is(made.err, ErrRedo) {
		t.Fatalf("blank pages: %+v, %v", made.spec, made.err)
	}

	// An answer cut off before its last page closes is refused as truncated,
	// never read without that page.
	whole := strings.TrimSpace(fixture(t, "free-sections.txt"))
	if made := prepare(Input{Text: whole[:len(whole)-len("</section>")], Shape: ShapePages, Kind: KindSlides, PageMarker: "--page--"}); !errors.Is(made.err, ErrTruncated) {
		t.Fatalf("a cut-off answer: %+v, %v", made.spec, made.err)
	}
	// Markup that set out to be JSON and broke is not read as pages.
	if made := prepare(Input{Text: `{"theme":"navy","slides":[{"html":"<h2>一</h2>"},{"html":"<h2>二</h2"`, Shape: ShapePages, Kind: KindSlides, PageMarker: "--page--"}); !errors.Is(made.err, ErrTruncated) {
		t.Fatalf("a damaged JSON answer read as pages: %v", made.err)
	}
}

// A revision that cannot tell which way to go asks, with two choices.
func TestARevisionMayAskOneEitherOrQuestion(t *testing.T) {
	spec, err := Prepare(Input{Text: `{"question":{"a":"改成深色科技风","b":"保持浅色、只精简文字","why":"用户只说不好看"}}`, Shape: ShapeRevision, Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if spec.Question == nil || spec.Question.A == "" || spec.Question.B == "" || spec.Count() != 0 {
		t.Fatalf("question %+v", spec.Question)
	}
	// A revision with nothing to show must say what it changed.
	err = refused(t, prepare(Input{Text: `{"deck":{"slides":[{"title":"A","bullets":["x"]}]}}`, Shape: ShapeRevision, Kind: KindSlides}))
	if !errors.Is(err, ErrRedo) || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a revision without a change note: %v", err)
	}
	// Changes come as a list of what and why too.
	spec, err = Prepare(Input{Text: `{"changes":[{"what":"换了风格","why":"用户说太素"},{"what":"加了卡片"}],"deck":{"theme":"fresh","slides":[{"title":"A","bullets":["x"]}]}}`, Shape: ShapeRevision, Kind: KindSlides})
	if err != nil || len(spec.Changes) != 2 || spec.Changes[0].Why != "用户说太素" {
		t.Fatalf("changes %+v, %v", spec.Changes, err)
	}
}

// A partial revision replaces only the pages it names, and the rest stays.
func TestAPartialRevisionReplacesOnlyItsPages(t *testing.T) {
	previous := &Content{Path: PathTemplate, Kind: KindSlides, Format: FormatPPTX, Theme: "navy", Deck: NewDeck(map[string]any{"slides": []any{
		map[string]any{"title": "一", "bullets": []any{"a"}},
		map[string]any{"title": "二", "bullets": []any{"b"}},
		map[string]any{"title": "三", "bullets": []any{"c"}},
	}}, nil)}
	spec, err := Prepare(Input{Text: `{"theme":"dark","changes":"第二页改成卡片","pages":[{"page":2,"slide":{"title":"二","stats":[{"value":"8分钟","label":"耗时"}]}}]}`, Shape: ShapeRevision, Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if len(spec.Changed) != 1 || spec.Changed[0].Page != 2 || spec.Changed[0].Slide == nil {
		t.Fatalf("changed %+v", spec.Changed)
	}
	content, err := Apply(previous, spec)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(content.Deck.Slides) != 3 || content.Deck.Slides[0].Title != "一" || content.Deck.Slides[2].Title != "三" {
		t.Fatalf("pages that were not named changed: %+v", content.Deck.Slides)
	}
	if content.Deck.Slides[1].Stats == nil || content.Theme != "dark" {
		t.Fatalf("the named page was not replaced: %+v", content.Deck.Slides[1])
	}
	// A page that does not exist is refused, and so is a title with no body.
	for name, answer := range map[string]string{
		"no such page": `{"changes":"x","pages":[{"page":9,"slide":{"title":"九","bullets":["z"]}}]}`,
		"page zero":    `{"changes":"x","pages":[{"page":0,"slide":{"title":"零","bullets":["z"]}}]}`,
		"title only":   `{"changes":"x","pages":[{"page":1,"slide":{"title":"只有标题"}}]}`,
		"not slides":   `{"changes":"x","pages":[{"page":1,"html":"<h2>页</h2>"}]}`,
		"no number":    `{"changes":"x","pages":[{"slide":{"title":"页","bullets":["z"]}}]}`,
	} {
		spec, err := Prepare(Input{Text: answer, Shape: ShapeRevision, Kind: KindSlides})
		if err == nil {
			err = func() error { _, err := Apply(previous, spec); return err }()
		}
		if !errors.Is(err, ErrRedo) {
			t.Errorf("%s: got %v, want the model asked again", name, err)
		}
	}
	// A whole new version under the free path, as the model wrote it.
	spec, err = Prepare(Input{Text: `{"theme":"fresh","changes":"重排","slides":[{"cls":"","html":"<h2>页</h2><ul class=\"bullets\"><li>一</li></ul>"}]}`, Shape: ShapeRevision, Kind: KindSlides})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	content, err = Apply(&Content{Path: PathFree, Kind: KindSlides, Format: FormatPPTX, Pages: []Page{{HTML: "<h2>旧</h2>"}}}, spec)
	if err != nil || content.Path != PathFree || len(content.Pages) != 1 || content.Theme != "fresh" || content.Format != FormatPPTX {
		t.Fatalf("content %+v, %v", content, err)
	}
}

// A revision that writes the whole deck again keeps the name of the deck. The
// model is asked for {theme, changes, deck} and writes the slides alone: what
// the deck was named, it keeps, on the cover and in the running header of every
// page. The heading of its first page is never taken for the name: with a deck
// whose first page is titled "项目背景", that put "项目背景" above every page.
func TestARevisedDeckKeepsItsName(t *testing.T) {
	previous := &Content{Path: PathTemplate, Kind: KindSlides, Format: FormatPPTX, Theme: "navy", Deck: &Deck{
		Title: "企业AI知识库与智能办公解决方案", Subtitle: "2026 年", Meta: "信息化部",
		Slides: []Slide{{Title: "项目背景", Bullets: []string{"一"}}, {Title: "现有痛点", Bullets: []string{"二"}}},
	}}
	revised := func(answer string) *Content {
		t.Helper()
		spec, err := Prepare(Input{Text: answer, Shape: ShapeRevision, Kind: KindSlides})
		if err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		content, err := Apply(previous, spec)
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		return content
	}
	kept := revised(`{"theme":"fresh","changes":"精简了文字","deck":{"slides":[{"title":"项目背景","bullets":["一改"]},{"title":"现有痛点","bullets":["二改"]}]}}`)
	if kept.Deck.Title != "企业AI知识库与智能办公解决方案" || kept.Deck.Subtitle != "2026 年" || kept.Deck.Meta != "信息化部" || kept.Theme != "fresh" {
		t.Fatalf("the name of the deck was lost: %+v", kept.Deck)
	}
	if title := kept.Title(); title != "企业AI知识库与智能办公解决方案" || len(kept.Deck.Slides) != 2 || kept.Deck.Slides[0].Bullets[0] != "一改" {
		t.Fatalf("the revised deck is named %q: %+v", title, kept.Deck)
	}
	// The name may stand next to the deck, where the revision is asked for it.
	beside := revised(`{"title":"试点总结","changes":"改了名","deck":{"slides":[{"title":"项目背景","bullets":["一"]}]}}`)
	if beside.Deck.Title != "试点总结" {
		t.Fatalf("a name written beside the deck: %+v", beside.Deck)
	}
	// A name the revision gives the deck itself replaces the old one.
	renamed := revised(`{"changes":"改了名","deck":{"title":"新的名字","slides":[{"title":"项目背景","bullets":["一"]}]}}`)
	if renamed.Deck.Title != "新的名字" {
		t.Fatalf("a name the revision wrote: %+v", renamed.Deck)
	}
}

// Template fields are read as text, an object or a list in a field included.
func TestTemplateFieldsAreReadAsText(t *testing.T) {
	spec, err := Prepare(Input{Text: "好的，字段如下：\n```json\n{'name': '张三','date': '2026年3月','items': ['一','二'],'amount': 1200}\n```", Shape: ShapeFields})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if spec.Format != FormatTemplate || len(spec.Fields) != 4 || spec.Fields["name"] != "张三" || spec.Fields["amount"] != "1200" || spec.Fields["items"] != "一 二" {
		t.Fatalf("fields %v", spec.Fields)
	}
}
