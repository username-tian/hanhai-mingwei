package docgen

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
)

// A change of the look of a document leaves what it says alone, and asks no
// model: the last version's content is laid out again in the look asked for.

func TestOnlyAFeedbackAboutTheLookAloneIsARestyle(t *testing.T) {
	deck := &Content{Path: PathTemplate, Kind: KindSlides, Theme: "navy"}
	for feedback, restyle := range map[string]bool{
		"第二段预算100万元改为120万元，其余内容保持不变": false,
		"把第二段预算100万元改为120万元，配色换成绿色":  false,
		"只修改第二段措辞，其他内容不变":            false,
		"配色换成绿色，其余内容保持不变":            true,
		"只把第二段预算改为120万元，其他内容不变":      false,
		// The content is said to be kept, whatever else is said.
		"不好看，内容不要动": true,
		"只改外观":      true,
		// A colour, a theme, a density or a type is named, and nothing of the content.
		"换成深色的":          true,
		"主色用绿色":          true,
		"字体换成宋体":         true,
		"排版紧凑一点":         true,
		"内容保持不变，换个浅色的主题": true,
		// Only that it is not good, or only that the style is to change: what
		// is wrong with the look is for a model that sees the pages to say.
		"不好看":       false,
		"不好看，换一种风格": false,
		"太素了，换个配色":  false,
		// Something of what the document says is in question too.
		"第三页文字太多，精简一下":            false,
		"把第二段预算100万元改为120万元，其他不变": false,
		"配色换成绿色，第三页数据再核对一下":       false,
	} {
		if _, _, got := restyleOf(feedback, deck); got != restyle {
			t.Errorf("%q: restyle %v, want %v", feedback, got, restyle)
		}
	}
	// Where only that it looks different is asked for, the theme becomes another one.
	if look, changed, _ := restyleOf("不好看，内容不要动", deck); look.Theme != "dark" || look.Brand != nil || !strings.Contains(changed, "深色科技（dark）") {
		t.Errorf("only that it looks different: %+v, %q", look, changed)
	}
	if look, changed, _ := restyleOf("内容不要动，配色换成绿色，排版紧凑一点", deck); look.Brand == nil || look.Brand.Primary != "#0F766E" || look.Density != "compact" || look.Theme != "" ||
		!strings.Contains(changed, "主色改为绿色") || !strings.Contains(changed, "排版改为紧凑") {
		t.Errorf("a colour and a density: %+v, %q", look, changed)
	}
	// A lighter look than the light one it has is the first theme again.
	if look, _, _ := restyleOf("只改样式，换成浅色的", &Content{Theme: "fresh"}); look.Theme != "navy" {
		t.Errorf("a lighter look than fresh: %+v", look)
	}
}

func TestAChangeOfTheLookAloneAsksNoModelAndKeepsWhatTheDocumentSays(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{}
	first := &Result{Content: &Content{Path: PathTemplate, Kind: KindSlides, Format: FormatPPTX, Theme: "navy",
		Deck: NewDeck(map[string]any{"slides": []any{map[string]any{"title": "一", "bullets": []any{"a"}}}}, nil)}, Checkup: Checkup{OK: true}}
	second, err := generator(writer, nil, nil).Revise(teamContext(t), first, Request{Text: "做一份汇报 PPT"}, "内容不要动，配色换成绿色，排版紧凑一点")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	// The new deck keeps the content without aliasing mutable metadata.
	if writer.calls() != 0 || second.Content.Deck == first.Content.Deck || !reflect.DeepEqual(second.Content.Deck, first.Content.Deck) || second.Question != nil {
		t.Fatalf("expected a separate, unchanged deck with no model calls, got %d calls and question %+v", writer.calls(), second.Question)
	}
	if len(second.Changes) != 1 || !strings.Contains(second.Changes[0].What, "主色改为绿色") || !strings.Contains(second.Changes[0].What, "排版改为紧凑") {
		t.Fatalf("what was said to have changed: %+v", second.Changes)
	}
	if !second.Checkup.OK || string(second.File) != "the pptx file" {
		t.Fatalf("the new version was not rendered: %+v, %q", second.Checkup, second.File)
	}
	// The document service was asked for the look alone: the theme is the deck's own.
	sent := service.RequestsFor("/v1/compose")
	if len(sent) != 1 {
		t.Fatalf("compose was asked %d times", len(sent))
	}
	style, _ := sent[0].JSON(t)["style"].(map[string]any)
	brand, _ := style["brand"].(map[string]any)
	if style["density"] != "compact" || style["theme"] != nil || brand["primary"] != "#0F766E" || brand["accent"] != "#F59E0B" {
		t.Fatalf("the document was not laid out in the look asked for: %v", style)
	}
}

// On the free path every page says its own theme. A new theme is written on
// each of them, and nothing else of the page changes.
func TestAFreeDeckIsRestyledPageByPageWithoutARewrite(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{}
	first := &Result{Content: &Content{Path: PathFree, Kind: KindSlides, Format: FormatPPTX, Theme: "navy",
		Pages: []Page{{Title: "一", Theme: "navy", HTML: "<h2>一</h2>"}, {Title: "二", Theme: "navy", HTML: "<h2>二</h2>"}}}, Checkup: Checkup{OK: true}}
	second, err := generator(writer, nil, nil).Revise(teamContext(t), first, Request{Text: "做一份汇报 PPT"}, "太暗了，换成浅色的，字体用衬线")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 0 || second.Content.Theme != "fresh" || len(second.Content.Pages) != 2 || second.Content.Pages[0].Theme != "fresh" || second.Content.Pages[0].HTML != "<h2>一</h2>" {
		t.Fatalf("the model was asked %d times; theme %q, pages %+v", writer.calls(), second.Content.Theme, second.Content.Pages)
	}
	// The first version is the first version still.
	if first.Content.Theme != "navy" || first.Content.Pages[0].Theme != "navy" {
		t.Fatalf("the first version was changed: %q, %+v", first.Content.Theme, first.Content.Pages)
	}
	sanitized := service.RequestsFor("/v1/sanitize")
	if len(sanitized) != 1 {
		t.Fatalf("sanitize was asked %d times", len(sanitized))
	}
	markup, _ := sanitized[0].JSON(t)["html"].(string)
	for _, want := range []string{`data-kind="slides" data-theme="fresh"`, `data-fonts="serif">`, `<section class="page" data-theme="fresh" data-title="一">`, `<section class="page" data-theme="fresh" data-title="二">`} {
		if !strings.Contains(markup, want) {
			t.Errorf("what was sent to be sanitized lacks %q: %s", want, markup)
		}
	}
}

// Saying that everything else stays as it is bounds an edit to a Word
// document; it is not doubt about the edit, which would be a question.
func TestSayingTheRestStaysAsItIsIsNotDoubtAboutTheEdit(t *testing.T) {
	first := report()
	first.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}, {Type: "p", Text: "预算100万元"}}
	for _, feedback := range []string{
		"把第二段预算100万元改为120万元，其他不要动",
		"只将第二段预算100万元改为120万元，其他地方都不要改",
		"第二段预算100万元改为120万元，其余内容保持不变",
		"不要动其他，把第二段预算100万元改为120万元",
		"第二段预算100万元改为120万元，其他内容和数字都保持不变",
	} {
		block, changed, err := scopedWordEdit(first.Content, feedback)
		if err != nil || block != 2 || changed == nil || changed.content.Document.Blocks[1].Text != "预算120万元" || changed.content.Document.Blocks[0].Text != "备用金100万元" {
			t.Errorf("%q: the edit was not made on its own: block %d, %v, %v", feedback, block, changed, err)
		}
	}
	// A bounded edit that is not a number is the model's to make, on the paragraph named.
	if block, changed, err := scopedWordEdit(first.Content, "第二段改短一点，其他不要动"); err != nil || block != 2 || changed != nil {
		t.Errorf("a bounded edit that is not a number: block %d, %v, %v", block, changed, err)
	}
	// Doubt about the edit itself, or a change asked not to be made, is a
	// question, and the draft stays as it is.
	for _, feedback := range []string{"要不要把第二段预算100万元改为120万元", "不要把第二段预算100万元改为120万元"} {
		if _, changed, err := scopedWordEdit(first.Content, feedback); err == nil || changed != nil {
			t.Errorf("%q: the edit was made: %v, %v", feedback, changed, err)
		}
	}
}

func TestThemeAndFontInstructionsRespectRefusals(t *testing.T) {
	for words, want := range map[string]string{
		"采用商务蓝主题": "navy", "主题为暗黑": "dark", "风格清新": "fresh",
		"主题不要用深色，改为清新风格": "fresh", "不要暗黑主题": "",
		"不要用深色，换成浅色": "fresh", "不要浅色，改成深色": "dark", "不要换成深色": "",
	} {
		if got := themeOfWords(words); got != want {
			t.Errorf("%q: got %q, want %q", words, got, want)
		}
	}
	if got := fontsOfWords("正文请用无衬线字体"); got != "sans" {
		t.Errorf("sans misread as serif: %q", got)
	}
	look, changed, only := restyleOf("不要深色，换成清新风格，使用无衬线", &Content{Theme: "navy"})
	if !only || look.Theme != "fresh" || look.Fonts != "sans" || strings.Contains(changed, "改为衬线") {
		t.Fatalf("unexpected restyle: %+v %q", look, changed)
	}
}

func TestStyleOnlyRevisionKeepsVerifiedSourcesWithoutOpeningAModel(t *testing.T) {
	service := clientsvctest.Start(t)
	g := generator(nil, nil, nil)
	g.Models = nil
	original := &Result{Content: &Content{
		Path: PathTemplate, Kind: KindDocument, Format: FormatDOCX,
		Document: &Document{Title: "制度摘要", Blocks: []Block{{Type: "p", Text: "保留正文"}}},
	}}
	request := Request{Text: "生成 Word 摘要", VerifiedSourceNames: []string{"测试制度.pdf"}}
	revised, err := g.Revise(teamContext(t), original, request, "内容不要动，改成清新风格")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(lastRequest(t, service, "/v1/compose").JSON(t)["content"])
	if err != nil || strings.Count(string(payload), "测试制度.pdf") != 1 || !strings.Contains(string(payload), "保留正文") {
		t.Fatalf("source or text changed: %s, %v", payload, err)
	}
	if len(original.Content.Document.Blocks) != 1 || len(revised.Content.Document.Blocks) != 1 {
		t.Fatal("render-only references became part of the editable text")
	}
}
