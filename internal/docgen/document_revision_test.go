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
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/entity/models"
)

// How a text document (a Word or a PDF file) is revised a block at a time.

// report is a text document as a first version leaves it: four blocks.
func report() *Result {
	return &Result{Content: &Content{Path: PathTemplate, Kind: KindDocument, Format: FormatDOCX, Document: &Document{
		Title: "试点总结", Subtitle: "三个月", Meta: "信息化部",
		Blocks: []Block{
			{Type: "h2", Text: "背景"},
			{Type: "p", Text: "正文，讲试点从哪里开始。"},
			{Type: "quote", Text: "小步快跑。"},
			{Type: "table", Header: []string{"指标", "数值"}, Rows: [][]string{{"耗时", "8分钟"}}, Caption: "试点前后"},
		},
	}}, Checkup: Checkup{OK: true}}
}

// textsOf names each block of a document by its type and what it says.
func textsOf(document *Document) []string {
	texts := make([]string, len(document.Blocks))
	for i, block := range document.Blocks {
		texts[i] = block.Type + ":" + block.Text + block.Caption
	}
	return texts
}

// A user says what to change in a Word document. The model is asked for the
// blocks that change only, reads the original with every block numbered, and
// the document comes back with those blocks replaced, removed or added to and
// everything else as it was.
func TestADocumentIsRevisedBlockByBlock(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	const said = "第二段精简一点，删掉那句引言，表格后面加一段说明"
	writer := &scripted{answers: []string{
		`{"changes":"精简了第二段，删掉了引言，并在表格后面加了一段说明","title":"试点总结（修订版）","edits":[` +
			`{"index":2,"blocks":[{"type":"p","text":"精简后的正文。"}]},` +
			`{"index":3},` +
			`{"index":4,"blocks":[{"type":"table","header":["指标","数值"],"rows":[["耗时","8分钟"]],"caption":"试点前后"},{"type":"p","text":"表格说明。"}]}]}`,
	}}
	g := generator(writer, nil, nil)
	// No time for the system to revise on its own: this is the user's round.
	g.Budget = time.Nanosecond
	first := report()
	second, err := g.Revise(teamContext(t), first, Request{Text: "写一份试点总结"}, said)
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 1 {
		t.Fatalf("the model was asked %d times", writer.calls())
	}
	// The model is told to answer with the blocks that change.
	if system := writer.said(1, 0); !strings.Contains(system, `"edits":[{"index":要改的块的序号,"blocks":[`) || !strings.Contains(system, documentEditRule) || strings.Contains(system, vagueRule) {
		t.Fatalf("the document's revision prompt: %s", system)
	}
	if user := writer.said(1, 1); !strings.HasPrefix(user, `原稿：{"title":"试点总结","subtitle":"三个月","meta":"信息化部","blocks":[{"index":1,"type":"h2","text":"背景"},{"index":2,"type":"p","text":"正文，讲试点从哪里开始。"}`) || !strings.Contains(user, said) {
		t.Fatalf("the model was not shown the document with its blocks numbered and what the user said: %s", user)
	}
	document := second.Content.Document
	want := []string{"h2:背景", "p:精简后的正文。", "table:试点前后", "p:表格说明。"}
	if got := textsOf(document); strings.Join(got, "|") != strings.Join(want, "|") || document.Title != "试点总结（修订版）" || document.Subtitle != "三个月" {
		t.Fatalf("the revised document is %q / %q with blocks %v, want %q with blocks %v", document.Title, document.Subtitle, got, "试点总结（修订版）", want)
	}
	if second.Content.Path != PathTemplate || second.Content.Kind != KindDocument || second.Content.Format != FormatDOCX || second.Content.Count() != 4 {
		t.Fatalf("content: %+v", second.Content)
	}
	if len(second.Changes) != 1 || second.Changes[0].What != "精简了第二段，删掉了引言，并在表格后面加了一段说明" {
		t.Fatalf("changes %+v", second.Changes)
	}
	// The first version is left as it was.
	if got := textsOf(first.Content.Document); len(got) != 4 || got[1] != "p:正文，讲试点从哪里开始。" || got[2] != "quote:小步快跑。" || first.Content.Document.Title != "试点总结" {
		t.Fatalf("the first version was changed: %v", got)
	}
	// What is laid out and rendered is the revised document.
	body := service.RequestsFor("/v1/compose")[0].JSON(t)
	content, _ := body["content"].(map[string]any)
	if blocks, _ := content["blocks"].([]any); body["kind"] != "document" || content["title"] != "试点总结（修订版）" || len(blocks) != 4 {
		t.Fatalf("what was laid out: %v", body)
	}
	if rendered := service.RequestsFor("/v1/render")[0].JSON(t); rendered["formats"].([]any)[0] != "docx" || len(second.File) == 0 {
		t.Fatalf("what was rendered: %v, file of %d bytes", rendered, len(second.File))
	}
}

// A revision that names a block the document does not have is asked again with
// what was wrong, and the answer that reads is what the document is made of.
func TestADocumentRevisionNamingABlockThatIsNotThereIsAskedAgain(t *testing.T) {
	clientsvctest.Start(t)
	writer := &scripted{answers: []string{
		`{"changes":"改了最后一段","edits":[{"index":9,"blocks":[{"type":"p","text":"新的一段。"}]}]}`,
		`{"edits":[{"index":4,"blocks":[{"type":"p","text":"新的一段。"}]}]}`,
	}}
	g := generator(writer, nil, nil)
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), report(), Request{Text: "写一份试点总结"}, "最后一段重写")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if said := writer.lastSaid(2); !strings.Contains(said, "block 9 does not exist: the document has 4 blocks") || writer.calls() != 2 {
		t.Fatalf("the model was asked again with %q (%d calls)", said, writer.calls())
	}
	// What was changed is read off the edits where it was not said.
	if got := textsOf(second.Content.Document); len(got) != 4 || got[3] != "p:新的一段。" || len(second.Changes) != 1 || second.Changes[0].What != "修改了第 4 块" {
		t.Fatalf("blocks %v, changes %+v", got, second.Changes)
	}
}

// A document of which most is rewritten comes back whole, numbered or not, as
// before.
func TestADocumentIsStillRevisedAsAWhole(t *testing.T) {
	clientsvctest.Start(t)
	writer := &scripted{answers: []string{`{"changes":"全部重写","document":{"title":"新稿","blocks":[{"index":1,"type":"p","text":"新的正文。"}]}}`}}
	g := generator(writer, nil, nil)
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), report(), Request{Text: "写一份试点总结"}, "整篇重写成一份简报")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if got := textsOf(second.Content.Document); len(got) != 1 || got[0] != "p:新的正文。" || second.Content.Document.Title != "新稿" {
		t.Fatalf("blocks %v, title %q", got, second.Content.Document.Title)
	}
}

// uneven is a chat model that answers as the test wrote, each answer with the
// tokens it says it used, and keeps what it was asked.
type uneven struct {
	answers []string
	// used is what each answer says it used of what it was allowed.
	used []int
	asks [][]models.Message
}

func (u *uneven) ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	u.asks = append(u.asks, messages)
	if len(u.answers) == 0 {
		return nil, errors.New("the model was asked more often than the test wrote answers")
	}
	said, used := u.answers[0], u.used[0]
	u.answers, u.used = u.answers[1:], u.used[1:]
	return &models.ChatResponse{Answer: &said, Usage: &models.TokenUsage{CompletionTokens: used}}, nil
}

func (u *uneven) Info() *models.ModelInfo { return nil }

// oneModel is a model source with one model that writes and none that reads
// images.
type oneModel struct{ writer ChatModel }

func (m oneModel) Writer(context.Context, string) (ChatModel, error) { return m.writer, nil }
func (m oneModel) Critic(context.Context) (ChatModel, error)         { return nil, nil }

// lastSaid is the text of the last message of the model's n-th call.
func (u *uneven) lastSaid(call int) string {
	said, _ := u.asks[call-1][len(u.asks[call-1])-1].Content.(string)
	return said
}

// A whole document written again is cut off where the document is long. The
// model is then asked for the blocks that change instead of the whole.
func TestACutOffDocumentRevisionIsAskedForItsBlocks(t *testing.T) {
	clientsvctest.Start(t)
	writer := &uneven{
		answers: []string{
			`{"changes":"重写","document":{"title":"试点总结","blocks":[{"type":"p","text":"` + strings.Repeat("正文很长。", 400) + `"}]}}`,
			`{"changes":"改了第二段","edits":[{"index":2,"blocks":[{"type":"p","text":"改短了。"}]}]}`,
		},
		used: []int{contentTokens, 100},
	}
	g := &Generator{Service: clientsvc.Default(), Models: oneModel{writer: writer}}
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), report(), Request{Text: "写一份试点总结"}, "第二段改短")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if said := writer.lastSaid(2); said != retryEditsAsk(PathTemplate) || len(writer.asks) != 2 {
		t.Fatalf("the model was asked again with %q (%d calls)", said, len(writer.asks))
	}
	if got := textsOf(second.Content.Document); len(got) != 4 || got[0] != "h2:背景" || got[1] != "p:改短了。" || got[2] != "quote:小步快跑。" {
		t.Fatalf("blocks %v", got)
	}
}

// An edit is read as the model wrote it: a list of blocks, one block where the
// list was asked for, the block next to its index, or nothing, which removes
// the block. A heading that stands alone in an edit stays: what is under it may
// be a block already in the document.
func TestTheEditsOfADocumentRevisionAreReadAsWritten(t *testing.T) {
	p := func(text string) []Block { return []Block{{Type: "p", Text: text}} }
	for _, tc := range []struct {
		name, answer string
		want         []ChangedBlock
	}{
		{"a list of blocks", `{"changes":"x","edits":[{"index":1,"blocks":[{"type":"h2","text":"背景与目标"},{"type":"p","text":"新的一段。"}]}]}`,
			[]ChangedBlock{{Index: 1, Blocks: []Block{{Type: "h2", Text: "背景与目标"}, {Type: "p", Text: "新的一段。"}}}}},
		{"a heading on its own", `{"changes":"x","edits":[{"index":4,"blocks":[{"type":"h2","text":"下一步"}]}]}`,
			[]ChangedBlock{{Index: 4, Blocks: []Block{{Type: "h2", Text: "下一步"}}}}},
		{"one block where the list was asked for", `{"changes":"x","edits":[{"index":2,"blocks":{"type":"p","text":"改了。"}}]}`,
			[]ChangedBlock{{Index: 2, Blocks: p("改了。")}}},
		{"one block", `{"changes":"x","edits":[{"index":2,"block":{"type":"p","text":"改了。"}}]}`,
			[]ChangedBlock{{Index: 2, Blocks: p("改了。")}}},
		{"the block next to its index", `{"changes":"x","edits":[{"index":3,"type":"ul","items":["一","二"]}]}`,
			[]ChangedBlock{{Index: 3, Blocks: []Block{{Type: "ul", Items: []string{"一", "二"}}}}}},
		{"an empty list removes the block", `{"changes":"x","edits":[{"index":3,"blocks":[]}]}`,
			[]ChangedBlock{{Index: 3, Blocks: []Block{}}}},
		{"nothing removes the block", `{"changes":"x","edits":[{"index":3}]}`,
			[]ChangedBlock{{Index: 3}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := Prepare(Input{Text: tc.answer, Shape: ShapeRevision, Kind: KindDocument, Format: FormatDOCX})
			if err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			if !reflect.DeepEqual(spec.Edited, tc.want) || spec.Content.Document != nil {
				t.Fatalf("edits %+v, content %+v, want %+v", spec.Edited, spec.Content, tc.want)
			}
		})
	}
}

// What cannot be placed is refused, and the model is asked again: an edit that
// does not say which block it replaces, a revision that names nothing, one
// that leaves the document empty, and one that replaces a block twice.
func TestADocumentRevisionThatCannotBePlacedIsRefused(t *testing.T) {
	for _, answer := range []string{
		`{"changes":"x","edits":[{"blocks":[{"type":"p","text":"改了。"}]}]}`,
		`{"changes":"x","edits":[]}`,
	} {
		if _, err := Prepare(Input{Text: answer, Shape: ShapeRevision, Kind: KindDocument, Format: FormatDOCX}); !errors.Is(err, ErrRedo) {
			t.Fatalf("%s: error = %v, want %v", answer, err, ErrRedo)
		}
	}
	one := &Content{Document: &Document{Title: "一", Blocks: []Block{{Type: "p", Text: "唯一的一段。"}}}}
	for _, edited := range [][]ChangedBlock{{{Index: 1}}, {{Index: 1}, {Index: 1}}} {
		if _, err := Apply(one, &Spec{Edited: edited}); !errors.Is(err, ErrRedo) {
			t.Fatalf("edits %+v: error = %v, want %v", edited, err, ErrRedo)
		}
	}
}

// A document is shown to the model again with every block saying its number;
// other content is shown as it always was.
func TestADocumentIsShownAgainWithItsBlocksNumbered(t *testing.T) {
	numbered := report().Content.Numbered()
	want := `{"title":"试点总结","subtitle":"三个月","meta":"信息化部","blocks":[` +
		`{"index":1,"type":"h2","text":"背景"},` +
		`{"index":2,"type":"p","text":"正文，讲试点从哪里开始。"},` +
		`{"index":3,"type":"quote","text":"小步快跑。"},` +
		`{"index":4,"type":"table","header":["指标","数值"],"rows":[["耗时","8分钟"]],"caption":"试点前后"}]}`
	if numbered != want {
		t.Fatalf("numbered:\n got %s\nwant %s", numbered, want)
	}
	deck := &Content{Pages: []Page{{Layout: "section", Title: "一", HTML: "<h2>一</h2>"}}}
	if deck.Numbered() != deck.Original() || !strings.HasPrefix(deck.Numbered(), `[{"layout"`) {
		t.Fatalf("a page set is not shown as it always was: %s", deck.Numbered())
	}
}

// writtenPage is a page of a Word document as a finished text leaves it: markup
// with nothing said of a theme or a layout.
const writtenPage = "<h1>试点总结</h1>\n<p>正文，讲试点从哪里开始。</p>\n<ul>\n  <li>小步快跑</li>\n  <li>先试点再推广</li>\n</ul>\n<p>第二段。</p>"

// writtenOut is a Word document as a finished text leaves it: writtenPage alone.
func writtenOut() *Result {
	return &Result{
		Content: &Content{Path: PathMarkdown, Kind: KindDocument, Format: FormatDOCX, Pages: []Page{{HTML: writtenPage}}},
		Checkup: Checkup{OK: true},
	}
}

// A Word document the model wrote as a finished text is revised a piece at a
// time. The model is asked for the pieces of the page that change only, reads
// the page as it stands, and the document comes back with those pieces replaced,
// removed or added to and everything else as it was.
func TestADocumentWrittenAsMarkupIsRevisedAPieceAtATime(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	const said = "正文精简一点，列表里只留第一条，第二段删掉"
	// The theme is one the prompt lists; a few pieces replaced do not put the
	// document in it.
	writer := &scripted{answers: []string{`{"theme":"navy","changes":"精简了正文，列表只留了第一条，删掉了第二段","edits":[` +
		`{"page":1,"find":"<p>正文，讲试点从哪里开始。</p>","replace":"<p>精简后的正文。</p>"},` +
		// Quoted with its whitespace laid out differently from the page.
		`{"find":"<li>小步快跑</li>\n<li>先试点再推广</li>","replace":"<li>小步快跑</li>"},` +
		`{"find":"<p>第二段。</p>","replace":""}]}`}}
	g := generator(writer, nil, nil)
	// No time for the system to revise on its own: this is the user's round.
	g.Budget = time.Nanosecond
	first := writtenOut()
	second, err := g.Revise(teamContext(t), first, Request{Text: "写一份试点总结"}, said)
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 1 {
		t.Fatalf("the model was asked %d times", writer.calls())
	}
	if system := writer.said(1, 0); !strings.Contains(system, markupEditRule) || strings.Contains(system, documentEditRule) || strings.Contains(system, vagueRule) {
		t.Fatalf("the document's revision prompt: %s", system)
	}
	if user := writer.said(1, 1); !strings.HasPrefix(user, "原稿：[{\"html\":\"<h1>试点总结</h1>\\n<p>正文，讲试点从哪里开始。</p>\\n<ul>\\n  <li>小步快跑</li>") || !strings.Contains(user, said) {
		t.Fatalf("the model was not shown the page as it stands and what the user said: %s", user)
	}
	pages := second.Content.Pages
	want := "<h1>试点总结</h1>\n<p>精简后的正文。</p>\n<ul>\n  <li>小步快跑</li>\n</ul>\n"
	if len(pages) != 1 || pages[0].HTML != want {
		t.Fatalf("the revised page is %q, want %q", pages[0].HTML, want)
	}
	if second.Content.Path != PathMarkdown || second.Content.Kind != KindDocument || second.Content.Format != FormatDOCX || len(second.Changes) != 1 {
		t.Fatalf("content: %+v, changes %+v", second.Content, second.Changes)
	}
	if second.Content.Theme != "" || second.Content.Pages[0].Theme != "" {
		t.Fatalf("a few pieces replaced changed the look: theme %q, page theme %q", second.Content.Theme, second.Content.Pages[0].Theme)
	}
	// The first version is left as it was.
	if first.Content.Pages[0].HTML != writtenPage {
		t.Fatalf("the first version was changed: %q", first.Content.Pages[0].HTML)
	}
	// What is laid out and rendered is the revised page, as a Word file.
	laid := service.RequestsFor("/v1/sanitize")[0].JSON(t)["html"].(string)
	if !strings.Contains(laid, "<p>精简后的正文。</p>") || !strings.Contains(laid, "<h1>试点总结</h1>") || strings.Contains(laid, "第二段") {
		t.Fatalf("what was laid out: %s", laid)
	}
	if rendered := service.RequestsFor("/v1/render")[0].JSON(t); rendered["formats"].([]any)[0] != "docx" || len(second.File) == 0 {
		t.Fatalf("what was rendered: %v, file of %d bytes", rendered, len(second.File))
	}
}

// A page written again whole is cut off where the page is long. The model is
// then asked for the piece that changes instead of the page.
func TestACutOffPageRevisionIsAskedForThePiece(t *testing.T) {
	clientsvctest.Start(t)
	writer := &uneven{
		answers: []string{
			`{"changes":"重写","pages":[{"page":1,"html":"<section class=\"page\">` + strings.Repeat("<p>正文很长。</p>", 400) + `</section>"}]}`,
			`{"changes":"改了正文","edits":[{"page":1,"find":"<p>正文，讲试点从哪里开始。</p>","replace":"<p>改短了。</p>"}]}`,
		},
		used: []int{freeTokens, 100},
	}
	g := &Generator{Service: clientsvc.Default(), Models: oneModel{writer: writer}}
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), writtenOut(), Request{Text: "写一份试点总结"}, "正文改短")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if said := writer.lastSaid(2); said != retryEditsAsk(PathFree) || len(writer.asks) != 2 {
		t.Fatalf("the model was asked again with %q (%d calls)", said, len(writer.asks))
	}
	if pages := second.Content.Pages; len(pages) != 1 || pages[0].HTML != "<h1>试点总结</h1>\n<p>改短了。</p>\n<ul>\n  <li>小步快跑</li>\n  <li>先试点再推广</li>\n</ul>\n<p>第二段。</p>" {
		t.Fatalf("the revised page: %q", pages[0].HTML)
	}
}

// A piece is found in a page as it was quoted, and where the page lays its
// whitespace out differently, as the same markup. Where only one of them has
// whitespace, it is another piece.
func TestAPieceOfMarkupIsFoundAsQuoted(t *testing.T) {
	const page = "<ul>\n  <li>小步快跑</li>\n  <li>先试点再推广</li>\n</ul>"
	for _, tc := range []struct {
		name, find, there string
		found             bool
	}{
		{"as quoted", "<li>小步快跑</li>", "<li>小步快跑</li>", true},
		{"with its whitespace laid out differently", "<li>小步快跑</li>\n<li>先试点再推广</li>", "<li>小步快跑</li>\n  <li>先试点再推广</li>", true},
		{"with whitespace around it", "  <li>小步快跑</li>\n  ", "<li>小步快跑</li>", true},
		{"where only the page has whitespace", "<li>小步快跑</li><li>", "", false},
		{"where only the quote has whitespace", "<li>小步 快跑</li>", "", false},
		{"nothing", "   ", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end, found := markupIndex(page, tc.find)
			if found != tc.found || found && page[start:end] != tc.there {
				t.Fatalf("%q: found %v, there %q; want %v and %q", tc.find, found, page[start:end], tc.found, tc.there)
			}
		})
	}
}

// A piece that is not where the revision says it is is refused, and the model is
// asked again: one on no page, one on two pages where none is named, one on a
// page that does not exist, and one in a deck, whose pages are not markup. Where
// it is said to be, it is replaced there and nowhere else.
func TestAPieceThatIsNotThereIsRefused(t *testing.T) {
	pages := &Content{Pages: []Page{{HTML: "<p>一段话。</p>"}, {HTML: "<p>另一段。</p><p>一段话。</p>"}}}
	for _, replaced := range [][]PageReplacement{
		{{Find: "<p>没有的话。</p>"}},
		{{Find: "<p>一段话。</p>"}},
		{{Page: 3, Find: "<p>一段话。</p>"}},
		{{Page: 2, Find: "<p>一段话。</p>"}, {Page: 2, Find: "<p>一段话。</p>"}},
	} {
		if _, err := Apply(pages, &Spec{Replaced: replaced}); !errors.Is(err, ErrRedo) {
			t.Fatalf("%+v: error = %v, want %v", replaced, err, ErrRedo)
		}
	}
	deck := &Content{Deck: &Deck{Slides: []Slide{{Title: "一"}}}}
	if _, err := Apply(deck, &Spec{Replaced: []PageReplacement{{Page: 1, Find: "一", Replace: "二"}}}); !errors.Is(err, ErrRedo) {
		t.Fatalf("a deck's page was replaced as markup: %v", err)
	}
	revised, err := Apply(pages, &Spec{Replaced: []PageReplacement{{Page: 2, Find: "<p>一段话。</p>", Replace: "<p>改了。</p>"}}})
	if err != nil || len(revised.Pages) != 2 || revised.Pages[0].HTML != "<p>一段话。</p>" || revised.Pages[1].HTML != "<p>另一段。</p><p>改了。</p>" {
		t.Fatalf("revised %+v, err %v", revised.Pages, err)
	}
	// The version the revision was made of is left as it was.
	if pages.Pages[1].HTML != "<p>另一段。</p><p>一段话。</p>" {
		t.Fatalf("the previous version was changed: %q", pages.Pages[1].HTML)
	}
}

// An edit that quotes the text it replaces is read under the names a model may
// give it; one that also says what stands in a block's place is read as a block
// of a text document, whatever else it says of the text; and one that says
// neither is refused.
func TestAPieceOfAPageIsReadAsTheModelWroteIt(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		want         PageReplacement
	}{
		{"find and replace", `{"changes":"改了","edits":[{"page":1,"find":"<p>一段话。</p>","replace":"<p>改了。</p>"}]}`,
			PageReplacement{Page: 1, Find: "<p>一段话。</p>", Replace: "<p>改了。</p>"}},
		{"old and new", `{"changes":"改了","edits":[{"old":"<p>一段话。</p>","new":"<p>改了。</p>"}]}`,
			PageReplacement{Find: "<p>一段话。</p>", Replace: "<p>改了。</p>"}},
		{"removed, which says no replacement", `{"changes":"删了","edits":[{"page":1,"find":"<p>一段话。</p>"}]}`,
			PageReplacement{Page: 1, Find: "<p>一段话。</p>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := Prepare(Input{Text: tc.answer, Shape: ShapeRevision, Kind: KindDocument, Format: FormatDOCX})
			if err != nil || len(spec.Replaced) != 1 || spec.Replaced[0] != tc.want || spec.Content.Pages != nil {
				t.Fatalf("replaced %+v, err %v", spec.Replaced, err)
			}
		})
	}
	// A block of a text document that also quotes its text stays a block.
	spec, err := Prepare(Input{Text: `{"changes":"改了","edits":[{"index":2,"old":"原文","blocks":[{"type":"p","text":"改了。"}]}]}`, Shape: ShapeRevision, Kind: KindDocument, Format: FormatDOCX})
	if err != nil || len(spec.Edited) != 1 || spec.Edited[0].Index != 2 || len(spec.Replaced) != 0 {
		t.Fatalf("edited %+v, replaced %+v, err %v", spec.Edited, spec.Replaced, err)
	}
	for _, answer := range []string{
		`{"changes":"改了","edits":[{"replace":"<p>改了。</p>"}]}`,
		`{"changes":"改了","edits":[{"page":-1,"find":"<p>一段话。</p>"}]}`,
	} {
		if _, err := Prepare(Input{Text: answer, Shape: ShapeRevision, Kind: KindDocument, Format: FormatDOCX}); !errors.Is(err, ErrRedo) {
			t.Fatalf("%s: error = %v, want %v", answer, err, ErrRedo)
		}
	}
}

// paragraphFiller fills a paragraph of a long document.
const paragraphFiller = "这一段讲试点推进的过程、各方的反馈和下一步的安排，内容完整但不需要在提纲里全部列出。"

// longReport is a text document too long for its whole text to be sent in a
// revision: a heading and ten long paragraphs. The third paragraph is block 4
// and the seventh is block 8.
func longReport() *Result {
	blocks := []Block{{Type: "h1", Text: "试点总结"}}
	for _, name := range []string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"} {
		blocks = append(blocks, Block{Type: "p", Text: "第" + name + "段。" + strings.Repeat(paragraphFiller, 8)})
	}
	return &Result{
		Content: &Content{Path: PathTemplate, Kind: KindDocument, Format: FormatDOCX, Document: &Document{Title: "试点总结", Blocks: blocks}},
		Checkup: Checkup{OK: true},
	}
}

// paragraphsOf names each paragraph of a long report by what it starts with.
func paragraphsOf(document *Document) []string {
	texts := make([]string, 0, len(document.Blocks))
	for _, block := range document.Blocks[1:] {
		texts = append(texts, firstRunes(block.Text, 4))
	}
	return texts
}

// A long Word document is revised without its whole text being sent. The model
// first reads an outline and names the blocks to change, then reads those
// blocks only and rewrites them; everything else stays as it was.
func TestALongDocumentIsRevisedWithoutItsWholeTextBeingSent(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{answers: []string{
		`{"pieces":[4,8]}`,
		`{"changes":"精简了第三段和第七段","edits":[{"index":4,"blocks":[{"type":"p","text":"第三段精简后的正文。"}]},{"index":8,"blocks":[{"type":"p","text":"第七段精简后的正文。"}]}]}`,
	}}
	g := generator(writer, nil, nil)
	// No time for the system to revise on its own: this is the user's round.
	g.Budget = time.Nanosecond
	first := longReport()
	second, err := g.Revise(teamContext(t), first, Request{Text: "写一份试点总结"}, "第三段和第七段精简一下")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want twice: which blocks, then those blocks", writer.calls())
	}
	// The first round reads an outline: every block by its number with the
	// first words of it, and not the paragraphs whole.
	if !strings.Contains(writer.said(1, 0), locateRule) {
		t.Fatalf("the first round's prompt: %s", writer.said(1, 0))
	}
	outline := writer.said(1, 1)
	if !strings.Contains(outline, `{"index":4,"type":"p","text":"第三段。`) || !strings.Contains(outline, "第三段和第七段精简一下") || strings.Contains(outline, strings.Repeat(paragraphFiller, 3)) {
		t.Fatalf("the first round was not shown an outline with what the user said: %s", outline)
	}
	// The second round reads the blocks named, whole and under their numbers,
	// is told to keep to them, and is asked for them only.
	shown := writer.said(2, 1)
	if !strings.Contains(shown, `"index":4,"type":"p","text":"第三段。`+strings.Repeat(paragraphFiller, 8)) || !strings.Contains(shown, `"index":8,"type":"p","text":"第七段。`) || strings.Contains(shown, "第五段。") || !strings.HasSuffix(shown, piecesClosing) {
		t.Fatalf("the second round was not shown the blocks named and no other: %s", shown)
	}
	if !strings.Contains(writer.said(2, 0), shownRule) || !strings.Contains(writer.said(2, 0), documentEditRule) {
		t.Fatalf("the second round's prompt: %s", writer.said(2, 0))
	}
	// Each paragraph is named by its first four characters, with an ellipsis
	// where the paragraph, as the model rewrote it, goes on.
	want := []string{"第一段。…", "第二段。…", "第三段精…", "第四段。…", "第五段。…", "第六段。…", "第七段精…", "第八段。…", "第九段。…", "第十段。…"}
	if got := paragraphsOf(second.Content.Document); strings.Join(got, "|") != strings.Join(want, "|") || len(second.Changes) != 1 || second.Changes[0].What != "精简了第三段和第七段" {
		t.Fatalf("the revised paragraphs are %v, changes %+v; want %v", got, second.Changes, want)
	}
	// The first version is left as it was.
	if got := paragraphsOf(first.Content.Document); got[2] != "第三段。…" || got[6] != "第七段。…" {
		t.Fatalf("the first version was changed: %v", got)
	}
	// What is laid out and rendered is the revised document, as a Word file.
	body := service.RequestsFor("/v1/compose")[0].JSON(t)
	if content, _ := body["content"].(map[string]any); body["kind"] != "document" || len(content["blocks"].([]any)) != 11 {
		t.Fatalf("what was laid out: %v", body)
	}
}

// The second round may change the blocks it was shown and no others. One it
// was not shown is refused, and the model is asked again.
func TestALongRevisionChangesOnlyTheBlocksItWasShown(t *testing.T) {
	clientsvctest.Start(t)
	writer := &scripted{answers: []string{
		`{"pieces":[4]}`,
		`{"changes":"改了别处","edits":[{"index":6,"blocks":[{"type":"p","text":"没有读过的块。"}]}]}`,
		`{"changes":"精简了第三段","edits":[{"index":4,"blocks":[{"type":"p","text":"第三段精简后的正文。"}]}]}`,
	}}
	g := generator(writer, nil, nil)
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), longReport(), Request{Text: "写一份试点总结"}, "第三段精简一下")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	// The third call is the second round asked again: it carries the refusal.
	if said := writer.lastSaid(3); writer.calls() != 3 || !strings.Contains(said, "piece 6 was not shown to be changed") {
		t.Fatalf("the model was asked again with %q (%d calls)", said, writer.calls())
	}
	if got := paragraphsOf(second.Content.Document); got[2] != "第三段精…" || got[5] != "第六段。…" {
		t.Fatalf("the revised paragraphs are %v", got)
	}
}

// Said only that the document is not good, a long one is revised as it always
// was: the look of the whole is what changes, the document goes to the model
// whole, and what the model writes again whole is what the user gets.
func TestALongDocumentIsStillRevisedAsAWholeWhenItsLookIsWhatChanges(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{answers: []string{`{"changes":"换了结构","document":{"title":"新稿","blocks":[{"type":"h1","text":"新稿"},{"type":"p","text":"重新写过的正文。"}]}}`}}
	g := generator(writer, nil, nil)
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), longReport(), Request{Text: "写一份试点总结"}, "不好看")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 1 {
		t.Fatalf("the model was asked %d times, want once", writer.calls())
	}
	if system, user := writer.said(1, 0), writer.said(1, 1); strings.Contains(system, locateRule) || strings.Contains(system, shownRule) ||
		!strings.HasPrefix(user, `原稿：{"title":"试点总结","blocks":[{"index":1,"type":"h1","text":"试点总结"}`) || !strings.Contains(user, strings.Repeat(paragraphFiller, 8)) {
		t.Fatalf("a long document whose look changes was not sent whole:\n%s\n%s", system, user)
	}
	if document := second.Content.Document; document == nil || document.Title != "新稿" || len(document.Blocks) != 2 {
		t.Fatalf("the revised document: %+v", document)
	}
	if body := service.RequestsFor("/v1/compose")[0].JSON(t); body["kind"] != "document" {
		t.Fatalf("what was laid out: %v", body)
	}
}

// What names no block of the document is asked again, and a question is passed
// on to the user as it is.
func TestALocateIsReadAsTheModelWroteIt(t *testing.T) {
	clientsvctest.Start(t)
	writer := &scripted{answers: []string{
		`{"pieces":[]}`,
		`{"pieces":[999]}`,
		`好的，要改的条目是：[{"index":2},4]`,
		`{"changes":"精简了第一段和第三段","edits":[{"index":2,"blocks":[{"type":"p","text":"第一段精简后的正文。"}]},{"index":4,"blocks":[{"type":"p","text":"第三段精简后的正文。"}]}]}`,
	}}
	g := generator(writer, nil, nil)
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), longReport(), Request{Text: "写一份试点总结"}, "开头几段精简一下")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	// Calls two and three are the first round asked again, each carrying why
	// the answer before it could not be used.
	if said := writer.lastSaid(2); writer.calls() != 4 || !strings.Contains(said, "name at least one piece") {
		t.Fatalf("the model was asked again with %q (%d calls)", said, writer.calls())
	}
	if said := writer.lastSaid(3); !strings.Contains(said, "piece 999 does not exist: the document has 11 pieces") {
		t.Fatalf("the model was asked again with %q", said)
	}
	if got := paragraphsOf(second.Content.Document); got[0] != "第一段精…" || got[2] != "第三段精…" || got[1] != "第二段。…" {
		t.Fatalf("the revised paragraphs are %v", got)
	}

	asked := &scripted{answers: []string{`{"question":{"a":"只精简第三段","b":"整篇都精简","why":"范围没有说清"}}`}}
	g = generator(asked, nil, nil)
	g.Budget = time.Nanosecond
	questioned, err := g.Revise(teamContext(t), longReport(), Request{Text: "写一份试点总结"}, "精简一下")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if questioned.Question == nil || questioned.Question.A != "只精简第三段" || asked.calls() != 1 || len(questioned.Content.Document.Blocks) != 11 {
		t.Fatalf("the question = %+v (%d calls), content %+v", questioned.Question, asked.calls(), questioned.Content.Document.Blocks[:1])
	}
}

// A long document is outlined by its pieces, each by its number with the first
// words of it, and the pieces named are shown whole under their numbers: a
// text document by its blocks, a page set by the pieces of its markup, which
// say the page they stand on. A deck is not outlined.
func TestALongDocumentIsOutlinedByItsPieces(t *testing.T) {
	content := report().Content
	wantOutline := `{"title":"试点总结","subtitle":"三个月","meta":"信息化部","blocks":[` +
		`{"index":1,"type":"h2","text":"背景"},` +
		`{"index":2,"type":"p","text":"正文，讲试点从哪里开始。"},` +
		`{"index":3,"type":"quote","text":"小步快跑。"},` +
		`{"index":4,"type":"table","text":"试点前后 指标 数值"}]}`
	if outline := content.Outline(); outline != wantOutline {
		t.Fatalf("outline:\n got %s\nwant %s", outline, wantOutline)
	}
	wantPieces := `{"title":"试点总结","subtitle":"三个月","meta":"信息化部","blocks":[` +
		`{"index":2,"type":"p","text":"正文，讲试点从哪里开始。"},` +
		`{"index":4,"type":"table","header":["指标","数值"],"rows":[["耗时","8分钟"]],"caption":"试点前后"}]}`
	if pieces := content.NumberedPieces([]int{2, 4}); pieces != wantPieces {
		t.Fatalf("the blocks named:\n got %s\nwant %s", pieces, wantPieces)
	}
	// A long paragraph is quoted by its start only.
	long := &Content{Document: &Document{Title: "长文", Blocks: make([]Block, 100)}}
	for i := range long.Document.Blocks {
		long.Document.Blocks[i] = Block{Type: "p", Text: strings.Repeat("长", 200)}
	}
	if outline := long.Outline(); strings.Contains(outline, strings.Repeat("长", 31)) || !strings.Contains(outline, strings.Repeat("长", 30)+"…") {
		t.Fatalf("a long document's outline quotes more than the start of its blocks: %s", strings.ReplaceAll(outline, strings.Repeat("长", 10), "[十长]"))
	}
	pages := writtenOut().Content
	wantOutline = `{"title":"","blocks":[` +
		`{"index":1,"page":1,"type":"h1","text":"试点总结"},` +
		`{"index":2,"page":1,"type":"p","text":"正文，讲试点从哪里开始。"},` +
		`{"index":3,"page":1,"type":"li","text":"小步快跑"},` +
		`{"index":4,"page":1,"type":"li","text":"先试点再推广"},` +
		`{"index":5,"page":1,"type":"p","text":"第二段。"}]}`
	if outline := pages.Outline(); outline != wantOutline {
		t.Fatalf("a page set's outline:\n got %s\nwant %s", outline, wantOutline)
	}
	wantShown := `[{"index":3,"page":1,"html":"<li>小步快跑</li>"},{"index":4,"page":1,"html":"<li>先试点再推广</li>"}]`
	if shown := pages.NumberedPieces([]int{3, 4}); shown != wantShown {
		t.Fatalf("the pieces named:\n got %s\nwant %s", shown, wantShown)
	}
	deck := &Content{Deck: &Deck{Slides: []Slide{{Title: "一"}}}}
	if deck.Outline() != "" || deck.NumberedPieces([]int{1}) != deck.Numbered() {
		t.Fatalf("a deck is outlined: %q", deck.Outline())
	}
}

// paragraphNames name the ten paragraphs of a long text.
var paragraphNames = []string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"}

// writtenParagraphs is the page of a long text as a finished document leaves
// it: a heading and ten long paragraphs, the third of them piece 4 and the
// seventh piece 8. rewritten is what stands in a piece's place, by its number;
// a piece left out stays as it was.
func writtenParagraphs(rewritten map[int]string) string {
	lines := []string{"<h1>试点总结</h1>"}
	for i, name := range paragraphNames {
		line := "<p>第" + name + "段。" + strings.Repeat(paragraphFiller, 8) + "</p>"
		if again := rewritten[i+2]; again != "" {
			line = again
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// longWrittenOut is a Word document a long finished text leaves it: one page,
// too long for its markup to be sent in a revision.
func longWrittenOut() *Result {
	return &Result{
		Content: &Content{Path: PathMarkdown, Kind: KindDocument, Format: FormatDOCX, Pages: []Page{{HTML: writtenParagraphs(nil)}}},
		Checkup: Checkup{OK: true},
	}
}

// A page's markup is read in pieces: every element and run of text at its top
// level, and right inside an element read through, each of those. The
// whitespace between them and the element's own tags stand in no piece, so
// that what replaces a piece leaves them as they are.
func TestAPagesMarkupIsReadInPieces(t *testing.T) {
	for _, tc := range []struct{ name, markup, want string }{
		{"a page as a finished text leaves it", writtenPage, `<h1>试点总结</h1>|<p>正文，讲试点从哪里开始。</p>|<li>小步快跑</li>|<li>先试点再推广</li>|<p>第二段。</p>`},
		{"text and single elements at the top level", `a <b>c</b> <img src="data:image/x" />d<br/>`, `a|<b>c</b>|<img src="data:image/x" />|d|<br/>`},
		{"read through a section, a block and a list", "<section class=\"page\">\n<div class=\"card\"><h2>一</h2><ul><li>甲</li><li>乙<ul><li>乙一</li></ul></li></ul></div>\n</section>", `<h2>一</h2>|<li>甲</li>|<li>乙<ul><li>乙一</li></ul></li>`},
		{"an element left open inside the one that closes", "<div><p>a</div><p>b</p>", `<p>a|<p>b</p>`},
		{"a comment and a bracket inside an attribute", "<!-- note > here -->\n<p title=\"a>b\">c</p>", `<p title="a>b">c</p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const other = "<p>另一页。</p>"
			pieces := pagePieces([]Page{{HTML: tc.markup}, {HTML: other}})
			var got []string
			for _, at := range pieces[:len(pieces)-1] {
				got = append(got, tc.markup[at.start:at.end])
			}
			last := pieces[len(pieces)-1]
			if strings.Join(got, "|") != tc.want || last.page != 2 || last.kind != "p" || last.start != 0 || last.end != len(other) {
				t.Fatalf("the pieces are %q, the last %+v; want %q and the other page's paragraph last", got, last, tc.want)
			}
		})
	}
}

// An edit that replaces a piece of a page's markup by its number is read as
// such, and the piece is replaced and the others left as they were: by what
// the edit wrote, or by nothing where it says nothing.
func TestAPieceOfMarkupIsReplacedByItsNumber(t *testing.T) {
	want := []ChangedPiece{{Index: 3, HTML: "<li>改了。</li>"}, {Index: 5}}
	spec, err := Prepare(Input{Text: `{"changes":"改了","edits":[{"index":3,"html":"<li>改了。</li>"},{"index":5,"html":""}]}`, Shape: ShapeRevision, Kind: KindDocument, Format: FormatDOCX})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if !reflect.DeepEqual(spec.Pieces, want) || len(spec.Edited) != 0 || len(spec.Replaced) != 0 {
		t.Fatalf("the pieces %+v, edited %+v, replaced %+v; want %+v", spec.Pieces, spec.Edited, spec.Replaced, want)
	}
	revised, err := Apply(writtenOut().Content, &Spec{Pieces: want})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(revised.Pages) != 1 || revised.Pages[0].HTML != "<h1>试点总结</h1>\n<p>正文，讲试点从哪里开始。</p>\n<ul>\n  <li>改了。</li>\n  <li>先试点再推广</li>\n</ul>\n" {
		t.Fatalf("the revised page: %+v", revised.Pages)
	}
	// What is not said is refused: a piece that is not there, one that two
	// edits name, and one of a text document's, which has no markup.
	for _, pieces := range [][]ChangedPiece{
		{{Index: 9, HTML: "改了。"}},
		{{Index: 3, HTML: "甲"}, {Index: 3, HTML: "乙"}},
	} {
		if _, err := Apply(writtenOut().Content, &Spec{Pieces: pieces}); !errors.Is(err, ErrRedo) {
			t.Fatalf("%+v: error = %v, want %v", pieces, err, ErrRedo)
		}
	}
	if _, err := Apply(report().Content, &Spec{Pieces: want}); !errors.Is(err, ErrRedo) {
		t.Fatalf("a text document's block was replaced as a piece of markup: %v", err)
	}
}

// A Word document a long finished text leaves it is revised without its whole
// markup being sent, as a text document is by its blocks: the model first
// reads an outline of the page's pieces and names the ones to change, then
// reads those only and rewrites them by their numbers.
func TestALongWrittenTextIsRevisedWithoutItsWholeMarkupBeingSent(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{answers: []string{
		`{"pieces":[4,8]}`,
		`{"changes":"精简了第三段和第七段","edits":[{"index":4,"html":"<p>第三段精简后的正文。</p>"},{"index":8,"html":"<p>第七段精简后的正文。</p>"}]}`,
	}}
	g := generator(writer, nil, nil)
	// No time for the system to revise on its own: this is the user's round.
	g.Budget = time.Nanosecond
	first := longWrittenOut()
	second, err := g.Revise(teamContext(t), first, Request{Text: "写一份试点总结"}, "第三段和第七段精简一下")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want twice: which pieces, then those pieces", writer.calls())
	}
	// The first round reads an outline of the pieces and not the page whole.
	outline := writer.said(1, 1)
	if !strings.Contains(writer.said(1, 0), locateRule) || !strings.HasPrefix(outline, `原稿提纲：{"title":"","blocks":[{"index":1,"page":1,"type":"h1","text":"试点总结"},{"index":2,"page":1,"type":"p","text":"第一段。`) || !strings.Contains(outline, "第三段和第七段精简一下") || strings.Contains(outline, strings.Repeat(paragraphFiller, 3)) {
		t.Fatalf("the first round was not shown an outline with what the user said: %s", outline)
	}
	// The second round reads the pieces named, as their markup, and is told to
	// change them by their numbers, not by quoting them.
	shown := writer.said(2, 1)
	if !strings.Contains(shown, `原稿：[{"index":4,"page":1,"html":"<p>第三段。`+strings.Repeat(paragraphFiller, 8)) || !strings.Contains(shown, `{"index":8,"page":1,"html":"<p>第七段。`) || strings.Contains(shown, "第五段。") || !strings.HasSuffix(shown, piecesClosing) {
		t.Fatalf("the second round was not shown the pieces named and no other: %s", shown)
	}
	if system := writer.said(2, 0); !strings.Contains(system, shownRule) || !strings.Contains(system, pieceEditRule) || strings.Contains(system, markupEditRule) {
		t.Fatalf("the second round's prompt: %s", system)
	}
	want := writtenParagraphs(map[int]string{4: "<p>第三段精简后的正文。</p>", 8: "<p>第七段精简后的正文。</p>"})
	pages := second.Content.Pages
	if len(pages) != 1 || pages[0].HTML != want {
		t.Fatalf("the revised pages are %+v, want %q", pages, want)
	}
	if len(second.Changes) != 1 || second.Changes[0].What != "精简了第三段和第七段" || second.Content.Theme != "" || pages[0].Theme != "" {
		t.Fatalf("changes %+v, theme %q / %q", second.Changes, second.Content.Theme, pages[0].Theme)
	}
	// The first version is left as it was.
	if first.Content.Pages[0].HTML != writtenParagraphs(nil) {
		t.Fatalf("the first version was changed: %q", first.Content.Pages[0].HTML)
	}
	// What is laid out and rendered is the revised page, as a Word file.
	laid := service.RequestsFor("/v1/sanitize")[0].JSON(t)["html"].(string)
	if !strings.Contains(laid, "<p>第三段精简后的正文。</p>") || !strings.Contains(laid, "第七段精简后的正文") || strings.Contains(laid, "第三段。") {
		t.Fatalf("what was laid out: %s", laid)
	}
	if rendered := service.RequestsFor("/v1/render")[0].JSON(t); rendered["formats"].([]any)[0] != "docx" || len(second.File) == 0 {
		t.Fatalf("what was rendered: %v, file of %d bytes", rendered, len(second.File))
	}
}

// The second round over a long page set may change the pieces it was shown and
// no others: one it was not shown, a page written again whole, and text it
// quoted are each refused, and the model is asked again.
func TestALongWrittenTextKeepsToThePiecesItWasShown(t *testing.T) {
	for _, tc := range []struct{ name, answer, refused string }{
		{"a piece it was not shown", `{"changes":"改了别处","edits":[{"index":6,"html":"<p>没有读过的那一段。</p>"}]}`, "piece 6 was not shown to be changed"},
		{"a page written again whole", `{"changes":"重写整页","pages":[{"page":1,"html":"<section class=\"page\"><h1>试点总结</h1></section>"}]}`, "not a page"},
		{"text quoted from the page", `{"changes":"照抄原文","edits":[{"page":1,"find":"<p>第三段。","replace":"<p>改了。</p>"}]}`, "by quoting its text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clientsvctest.Start(t)
			writer := &scripted{answers: []string{
				`{"pieces":[4]}`,
				tc.answer,
				`{"changes":"精简了第三段","edits":[{"index":4,"html":"<p>第三段精简后的正文。</p>"}]}`,
			}}
			g := generator(writer, nil, nil)
			g.Budget = time.Nanosecond
			second, err := g.Revise(teamContext(t), longWrittenOut(), Request{Text: "写一份试点总结"}, "第三段精简一下")
			if err != nil {
				t.Fatalf("Revise: %v", err)
			}
			if said := writer.lastSaid(3); writer.calls() != 3 || !strings.Contains(said, tc.refused) {
				t.Fatalf("the model was asked again with %q (%d calls), want it told %q", said, writer.calls(), tc.refused)
			}
			if pages := second.Content.Pages; len(pages) != 1 || pages[0].HTML != writtenParagraphs(map[int]string{4: "<p>第三段精简后的正文。</p>"}) {
				t.Fatalf("the revised pages are %+v", pages)
			}
		})
	}
}
