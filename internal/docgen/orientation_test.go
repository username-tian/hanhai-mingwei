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
	"time"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
)

// A document asked for A4 landscape in the user's own words is laid out with
// its pages turned, and what was printed is read back out of the file: a
// document that came out portrait is not passed off as landscape.

func TestTheTurnOfThePagesIsReadOffTheUsersOwnWords(t *testing.T) {
	for ask, landscape := range map[string]bool{
		"做一份 A4 横向的 PDF 报告":     true,
		"写一份横版的 Word 总结":        true,
		"排版用横向，写一份实施方案":      true,
		"能不能做成横向的总结":          true,
		"整理成一份 landscape 的 PDF": true,
		"写一份总结报告":              false,
		"不要横向，纵向就行，写一份总结":     false,
		"不用横向排版，写一份总结":         false,
		"没必要横向，写一份总结":          false,
		"横版竖版都可以，写一份总结":       false,
		"文档要不要横向？":              false,
	} {
		if got := briefOf(Request{Text: ask}).landscape; got != landscape {
			t.Errorf("%q: landscape %v", ask, got)
		}
	}
	// A turn that only goes ahead with what was agreed is told of the turn by
	// what was agreed; what the user says of it in their own words is theirs.
	if agreed := briefOf(Request{UserText: "好的，开始生成吧", Text: "写一份横向的 PDF 总结"}); !agreed.landscape {
		t.Fatalf("a turn that only went ahead was not told of the turn that was agreed: %+v", agreed)
	}
	if said := briefOf(Request{UserText: "不要横向，就这样开始", Text: "写一份横向的 PDF 总结"}); said.landscape {
		t.Fatalf("what the user said of the turn in their own words was not kept: %+v", said)
	}
	// Only a document has pages to turn: a deck is laid out as it is.
	for ask, landscape := range map[string]bool{"写一份横版的 Word 总结": true, "做一份横版的汇报PPT": false} {
		made, err := plan(Request{Text: ask})
		if err != nil || made.Landscape != landscape {
			t.Errorf("%q: landscape %v, %v", ask, made.Landscape, err)
		}
	}
}

func TestADocumentAskedForLandscapeIsPrintedLandscape(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{answers: []string{wordDocument}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份横版的 Word 总结，大约 3000 字"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// The service is told of the turn, the document says it on itself, and the
	// pages of the file, read back out of it, are wider than they are tall.
	if composed := lastRequest(t, service, "/v1/compose").JSON(t); composed["orientation"] != "landscape" {
		t.Fatalf("the layout was asked: %v", composed["orientation"])
	}
	if rendered := lastRequest(t, service, "/v1/render").JSON(t); !strings.Contains(rendered["html"].(string), `data-kind="document" data-orientation="landscape">`) {
		t.Fatalf("the document laid out does not say it is turned: %s", rendered["html"])
	}
	if result.Checkup.Turned || !result.Checkup.OK || len(result.Notes) != 0 {
		t.Fatalf("checkup %+v, notes %v", result.Checkup, result.Notes)
	}

	// Not asked for: the portrait page, which is what a document has by itself.
	service.Reset()
	service.OfKind(clientsvc.KindDocument)
	writer = &scripted{answers: []string{wordDocument}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份 Word 总结，大约 3000 字"}); err != nil {
		t.Fatalf("Generate a portrait document: %v", err)
	}
	if composed := lastRequest(t, service, "/v1/compose").JSON(t); composed["orientation"] != nil || result.Checkup.Turned {
		t.Fatalf("the layout was asked %v, checkup %+v", composed["orientation"], result.Checkup)
	}

	// Asked for landscape and printed portrait: it does not pass, and what was
	// printed is said, read off the file and not off what was asked.
	service.Reset()
	service.OfKind(clientsvc.KindDocument)
	service.PrintsAs(794, 1123)
	writer = &scripted{answers: []string{wordDocument}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份横版的 Word 总结，大约 3000 字"}); err != nil {
		t.Fatalf("Generate a document printed portrait: %v", err)
	}
	if !result.Checkup.Turned || result.Checkup.OK {
		t.Fatalf("checkup %+v", result.Checkup)
	}
	if notes := strings.Join(result.Notes, "\n"); notes != "要求 A4 横向，成品打印出来是纵向的（宽 794 × 高 1123），没有通过" {
		t.Fatalf("notes: %q", notes)
	}
	if said := strings.Join(result.Checkup.Said(), "；"); said != "要求 A4 横向，成品是纵向的" {
		t.Fatalf("said: %s", said)
	}

	// A deck is not turned: how a slide lies is not A4's to say.
	service.Reset()
	writer = &scripted{answers: []string{writtenDeck(4)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "做一份横版的汇报PPT"}); err != nil {
		t.Fatalf("Generate a deck: %v", err)
	}
	if composed := lastRequest(t, service, "/v1/compose").JSON(t); composed["orientation"] != nil || result.Checkup.Turned {
		t.Fatalf("the layout of a deck was asked %v, checkup %+v", composed["orientation"], result.Checkup)
	}

	// A document the model wrote page by page is sanitized, not composed: it
	// says the turn on itself, where the service reads it.
	service.Reset()
	service.OfKind(clientsvc.KindDocument)
	free := &Content{Path: PathFree, Kind: KindDocument, Pages: []Page{{Title: "一", HTML: "<h2>一</h2>"}}}
	laid, err := generator(&scripted{}, nil, nil).layOut(teamContext(t), free, &ask{Format: FormatPDF, Kind: KindDocument, Landscape: true})
	if err != nil {
		t.Fatalf("lay out a document written page by page: %v", err)
	}
	if !strings.Contains(laid.html, `data-orientation="landscape">`+"\n<body>\n") {
		t.Fatalf("the page document does not say it is turned: %s", laid.html)
	}
	if asked := lastRequest(t, service, "/v1/sanitize").JSON(t)["html"].(string); !strings.Contains(asked, `data-orientation="landscape"`) {
		t.Fatalf("the service was not given the turn: %s", asked)
	}
	// Said once, however often it is laid out.
	if pageDocumentTurned(laid.html) != laid.html {
		t.Fatalf("the turn was written twice: %s", pageDocumentTurned(laid.html))
	}

	// What the user says of the turn against a version is the document's from
	// that version on. Said nothing of it, the document keeps the turn the last
	// version was printed with.
	first := report()
	made := &ask{}
	made.turnedBy("版式改成横向的", first)
	if !made.Landscape {
		t.Fatalf("a revision that asks for landscape: %+v", made)
	}
	made.turnedBy("改回纵向", first)
	if made.Landscape {
		t.Fatalf("a revision that asks for portrait: %+v", made)
	}
	made.turnedBy("第三段再短一点", &Result{Content: first.Content, Sizes: []PageSize{{Width: 1123, Height: 794}}})
	if !made.Landscape {
		t.Fatalf("a revision that says nothing of the turn, of a document printed landscape: %+v", made)
	}
	made.turnedBy("第三段再短一点", first)
	if made.Landscape {
		t.Fatalf("a revision that says nothing of the turn, of a document printed portrait: %+v", made)
	}

	// So a revision that asks for the turn lays the document out turned, and
	// one that says nothing of it keeps the turn of the version before.
	const turned = `{"changes":"版式改成横向，正文没有动","title":"试点总结","edits":[{"index":2,"blocks":[{"type":"p","text":"正文，讲试点从哪里开始。"}]}]}`
	service.Reset()
	service.OfKind(clientsvc.KindDocument)
	g := generator(&scripted{answers: []string{turned}}, nil, nil)
	// No time for the system to revise on its own: this is the user's round.
	g.Budget = time.Nanosecond
	if _, err = g.Revise(teamContext(t), report(), Request{Text: "写一份试点总结"}, "版式改成横向的"); err != nil {
		t.Fatalf("Revise for the turn: %v", err)
	}
	if composed := lastRequest(t, service, "/v1/compose").JSON(t); composed["orientation"] != "landscape" {
		t.Fatalf("a revision that asked for landscape was laid out %v", composed["orientation"])
	}
	const shortened = `{"changes":"精简了第二段，删掉了引言","title":"试点总结","edits":[{"index":2,"blocks":[{"type":"p","text":"精简后的正文。"}]},{"index":3}]}`
	printed := &Result{Content: report().Content, Sizes: []PageSize{{Width: 1123, Height: 794}}, Checkup: Checkup{OK: true}}
	g = generator(&scripted{answers: []string{shortened}}, nil, nil)
	g.Budget = time.Nanosecond
	if _, err = g.Revise(teamContext(t), printed, Request{Text: "写一份试点总结"}, "第二段精简一点，删掉那句引言"); err != nil {
		t.Fatalf("Revise a document printed landscape: %v", err)
	}
	if composed := lastRequest(t, service, "/v1/compose").JSON(t); composed["orientation"] != "landscape" {
		t.Fatalf("a revision of a document printed landscape was laid out %v", composed["orientation"])
	}
}
