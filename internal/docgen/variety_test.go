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

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
)

// A deck that reads as one list after another is laid out differently by the
// document service, from what each page's own points look like and without a
// model, before any model is asked about the look.

// listsOnlyAsked is a deck asked for as nothing but text: lists are then what
// it is to be.
const listsOnlyAsked = "做一份关于知识库试点的汇报PPT，纯文字要点就行"

// wordDocument is a text document a model writes of a few blocks.
const wordDocument = `{"title":"试点总结报告","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文"}]}`

// lastRequest is the last request the document service of a test was sent on a
// route.
func lastRequest(t *testing.T, service *clientsvctest.Service, route string) clientsvctest.Request {
	t.Helper()
	requests := service.RequestsFor(route)
	if len(requests) == 0 {
		t.Fatalf("the document service was asked nothing on %s", route)
	}
	return requests[len(requests)-1]
}

// relaidDeck is the report of a deck the service laid out differently without
// a model, and what it says it did: the second and the fourth page are two
// columns now.
func relaidDeck() (pages []clientsvc.PageHealth, relaid []clientsvc.Relaid) {
	pages = clientsvctest.Pages(7)
	pages[1].Layout, pages[3].Layout = LayoutTwoColumn, LayoutTwoColumn
	return pages, []clientsvc.Relaid{
		{Page: 2, From: LayoutBullets, To: LayoutTwoColumn, Why: "第 2 页由要点列表改为双栏卡片：几条并列的要点"},
		{Page: 4, From: LayoutBullets, To: LayoutTwoColumn, Why: "第 4 页由要点列表改为双栏卡片：三步做法"},
	}
}

// relaidNote is what the user is told of that deck.
const relaidNote = "版式太单一：系统没有调用模型，按各页要点自己的样子重排了版式，内容和页数没有变：第 2 页由要点列表改为双栏卡片：几条并列的要点；第 4 页由要点列表改为双栏卡片：三步做法"

// A deck a model wrote is asked of the service to vary where the user did not
// ask for lists. What the service lays out differently is said of the document,
// and no model is asked for it. Where the deck still reads as one list after
// another, the model is asked as before, and it does not pass if it still does.
func TestADeckIsRelaidByTheSystemWithoutAModel(t *testing.T) {
	service := clientsvctest.Start(t)
	pages, relaid := relaidDeck()
	service.Unhealthy(clientsvc.Health{OK: true}, pages)
	service.Relaid(relaid...)
	writer := &scripted{answers: []string{writtenDeck(7)}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// Asked for the deck once: what made it vary is the service's own doing,
	// which is said of the document, and it passes.
	if writer.calls() != 1 || result.Rounds != 0 || result.Checkup.Monotonous || !result.Checkup.OK {
		t.Fatalf("asked %d times, rounds %d, checkup %+v", writer.calls(), result.Rounds, result.Checkup)
	}
	if notes := strings.Join(result.Notes, "\n"); notes != relaidNote {
		t.Fatalf("notes: %q", notes)
	}
	if rendered := lastRequest(t, service, "/v1/render").JSON(t); rendered["vary"] != true {
		t.Fatalf("the render was asked: %v", rendered["vary"])
	}

	// A deck asked for as nothing but text is what was asked for: the service
	// is not asked to lay it out differently, and nothing is said of its look.
	service.Reset()
	service.Relaid(relaid...)
	writer = &scripted{answers: []string{writtenDeck(7)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: listsOnlyAsked}); err != nil {
		t.Fatalf("Generate a deck of lists: %v", err)
	}
	if rendered := lastRequest(t, service, "/v1/render").JSON(t); rendered["vary"] != nil || len(result.Notes) != 0 {
		t.Fatalf("asked %v of the render, notes %v", rendered["vary"], result.Notes)
	}

	// Text a caller already has is nobody's to lay out differently, and a
	// document's pages are cut by printing, not laid out one by one.
	service.Reset()
	writer = &scripted{}
	if _, err = generator(writer, nil, nil).Write(teamContext(t), Input{Text: "## 第一节\n\n正文一\n\n---\n\n## 第二节\n\n正文二"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if rendered := lastRequest(t, service, "/v1/render").JSON(t); rendered["vary"] != nil {
		t.Fatalf("a render of text a caller had was asked: %v", rendered["vary"])
	}
	service.Reset()
	service.OfKind(clientsvc.KindDocument)
	writer = &scripted{answers: []string{wordDocument}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份 Word 总结，大约 3000 字"}); err != nil {
		t.Fatalf("Generate a document: %v", err)
	}
	if rendered := lastRequest(t, service, "/v1/render").JSON(t); rendered["vary"] != nil || writer.calls() != 1 {
		t.Fatalf("asked %d times, a render of a document was asked: %v", writer.calls(), rendered["vary"])
	}

	// What the service could not lay out differently is still one list after
	// another: the model is asked for it, as before. What the model lays out
	// better replaces the version before, and the notes of that version go
	// with it.
	service.Reset()
	service.Unhealthy(oneListAfterAnother(), clientsvctest.Pages(7))
	service.Report(pages)
	service.Relaid(relaid...)
	writer = &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 1 || result.Checkup.Monotonous || !result.Checkup.OK || len(result.Notes) != 0 {
		t.Fatalf("asked %d times, rounds %d, checkup %+v, notes %v", writer.calls(), result.Rounds, result.Checkup, result.Notes)
	}

	// Still one list after another after the model's own re-layout: it does not
	// pass, and both what the service did and what is still wrong are said.
	service.Reset()
	service.Unhealthy(oneListAfterAnother(), clientsvctest.Pages(7))
	service.Unhealthy(oneListAfterAnother(), clientsvctest.Pages(7))
	service.Relaid(relaid...)
	writer = &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 0 || !result.Checkup.Monotonous || result.Checkup.OK {
		t.Fatalf("asked %d times, rounds %d, checkup %+v", writer.calls(), result.Rounds, result.Checkup)
	}
	if notes := strings.Join(result.Notes, "\n"); notes != relaidNote+"\n自检后改了一版，但没有比原来更好，保留了原来的版本\n版式太单一：系统请模型重排过，成品仍然是同一种版式连着排，没有通过" {
		t.Fatalf("notes: %q", notes)
	}
}
