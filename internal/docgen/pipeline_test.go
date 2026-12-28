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
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
)

// The pipeline against a document service that keeps its contract and a
// model that answers as the test wrote.

// scripted is a chat model that answers as the test wrote, one answer per
// call, and keeps what it was asked. Asked to plan a document, it plans as
// it was asked to, as a model that plans well does, unless the test wrote
// what it answers; such an ask of its own is not kept among the asks.
type scripted struct {
	info    *models.ModelInfo
	answers []string
	// plans are what the model answers when asked to plan, one per ask.
	plans []string
	// tokens is what each answer reports having used.
	tokens int
	// asks is what the model was asked, one entry per call, and configs what
	// each call allowed.
	asks    [][]models.Message
	configs []*models.ChatConfig
}

// planAsked says a call asks the model to plan a document, as the test
// service's own helper tells it: by the pipeline's openings. The models of
// the store, the entry and the handler tell it the same way.
func planAsked(messages []models.Message) bool { return clientsvctest.PlanAsked(messages) }

// plannedAsAsked is the plan a model gives that plans as it was asked: as
// many pages as the count the ask closes with, a cover first where the ask
// does not say the user wants none, and for a text document three parts.
func plannedAsAsked(messages []models.Message) string { return clientsvctest.PlannedAsAsked(messages) }

func (s *scripted) ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	if planAsked(messages) {
		if len(s.plans) == 0 {
			said := plannedAsAsked(messages)
			return &models.ChatResponse{Answer: &said, Usage: &models.TokenUsage{CompletionTokens: s.tokens}}, nil
		}
		s.asks = append(s.asks, messages)
		s.configs = append(s.configs, config)
		said := s.plans[0]
		s.plans = s.plans[1:]
		return &models.ChatResponse{Answer: &said, Usage: &models.TokenUsage{CompletionTokens: s.tokens}}, nil
	}
	s.asks = append(s.asks, messages)
	s.configs = append(s.configs, config)
	if len(s.answers) == 0 {
		return nil, errors.New("the model was asked more often than the test wrote answers")
	}
	said := s.answers[0]
	s.answers = s.answers[1:]
	return &models.ChatResponse{Answer: &said, Usage: &models.TokenUsage{CompletionTokens: s.tokens}}, nil
}

func (s *scripted) Info() *models.ModelInfo { return s.info }

// calls is how many times the model was asked.
func (s *scripted) calls() int { return len(s.asks) }

// said is the text of the message at index of the model's n-th call, 1-based.
func (s *scripted) said(call, index int) string {
	said, _ := s.asks[call-1][index].Content.(string)
	return said
}

// lastSaid is the text of the last message of the model's n-th call.
func (s *scripted) lastSaid(call int) string {
	return s.said(call, len(s.asks[call-1])-1)
}

// content is the content of the message at index of the model's n-th call.
func (s *scripted) content(call, index int) []any {
	parts, _ := s.asks[call-1][index].Content.([]any)
	return parts
}

// fakeModels is a model source whose models are scripted. A nil critic is a
// caller with no model that reads images.
type fakeModels struct {
	writer *scripted
	critic *scripted
}

func (m *fakeModels) Writer(context.Context, string) (ChatModel, error) { return m.writer, nil }
func (m *fakeModels) Critic(context.Context) (ChatModel, error) {
	// A nil model is no model: it must not be handed out as one.
	if m.critic == nil {
		return nil, nil
	}
	return m.critic, nil
}

// fakeMemory keeps rejections in the test.
type fakeMemory struct {
	memoryID string
	rejected []Rejection
}

func (m *fakeMemory) Rejected(context.Context, string) (string, []Rejection, error) {
	return m.memoryID, m.rejected, nil
}
func (m *fakeMemory) Reject(_ context.Context, _ string, rejection Rejection) error {
	m.rejected = append(m.rejected, rejection)
	return nil
}

// teamContext is the context of a caller of a team.
func teamContext(t *testing.T) context.Context {
	t.Helper()
	return permission.WithIdentity(t.Context(), "user-1", "tenant-1")
}

func generator(writer, critic *scripted, memory Memory) *Generator {
	return &Generator{Service: clientsvc.Default(), Models: &fakeModels{writer: writer, critic: critic}, Memory: memory}
}

// served is what the document service of the test says in a prompt set.
func served(t *testing.T, path Path, kind Kind) clientsvc.PromptSet {
	t.Helper()
	sets, err := clientsvc.Default().PromptSets(t.Context())
	if err != nil {
		t.Fatalf("PromptSets: %v", err)
	}
	set, err := promptSet(sets, path, kind)
	if err != nil {
		t.Fatalf("promptSet: %v", err)
	}
	return set
}

const whatWasAsked = "做一份企业知识库三个月试点的汇报PPT，给管理层看，10页左右"

// noCountAsked is a request with no number of pages in it and nothing else to
// plan by: a test that is not about a plan asks so, and what the model wrote,
// of any length, is what was asked for.
const noCountAsked = "做一份汇报PPT"

// aboutAsked is a deck asked for by what it is about, with no number of
// pages: it is planned before it is written, and the model settles its count.
const aboutAsked = "做一份企业知识库三个月试点的汇报PPT，给管理层看"

// tooDense is three pages of which the second has more characters than a
// slide may hold and runs past the page.
func tooDense() []clientsvc.PageHealth {
	pages := clientsvctest.Pages(3)
	pages[1].Chars, pages[1].Density = 600, 2.73
	pages[1].Overflows = []clientsvc.Overflow{{Selector: "ul.bullets li:nth-child(4)", Text: "目标是验证", By: 18.5, Kind: "leaves the page"}}
	return pages
}

func tagsOf(result *Result) []string {
	var labels []string
	for _, tag := range result.Tags {
		labels = append(labels, tag.Label)
	}
	return labels
}

// The template path: the model is told what the document service's prompt set
// says, its content is laid out by the service and rendered, and the file
// comes back with its pages.
func TestADeckIsLaidOutByTheServiceAndDelivered(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{tokens: 900, answers: []string{"以下是 PPT 内容：\n```json\n" + fixture(t, "deck-fenced.txt") + "\n```"}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Style: "商务"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// The model was asked once, with the service's prompt set and the user's
	// words in its placeholders.
	if writer.calls() != 1 {
		t.Fatalf("the model was asked %d times", len(writer.asks))
	}
	if system := writer.said(1, 0); system != saidOf(served(t, PathTemplate, KindSlides), "system") {
		t.Fatalf("the system prompt is not the document service's prompt set: %s", system)
	}
	// The deck was asked for ten pages or so, which is a count too: it is
	// planned page by page first, and the model is told the count and the plan.
	want := "请做一份关于“" + whatWasAsked + "”的汇报 PPT，面向管理层，共 10 页。风格要求：商务。" +
		"\n页数要求：10 页左右（9 到 11 页），封面和目录都算在总页数里；slides 里以 10 项为准，9 到 11 项都可以，第 1 项是封面（layout 写 \"cover\"）。" +
		"\n请严格按下面的逐页计划写，每一页的标题、版式和要点照计划：" +
		"\n第 1 页｜封面｜cover｜这一页讲什么\n第 2 页｜第 2 页｜bullets｜这一页讲什么\n第 3 页｜第 3 页｜bullets｜这一页讲什么" +
		"\n第 4 页｜第 4 页｜bullets｜这一页讲什么\n第 5 页｜第 5 页｜这一页讲什么"
	if user := writer.said(1, 1); !strings.HasPrefix(user, want) {
		t.Fatalf("the user prompt:\n got %q\nwant its start %q", user, want)
	}
	config := writer.configs[0]
	if config.Thinking == nil || *config.Thinking || config.MaxTokens == nil || *config.MaxTokens != contentTokens || config.Vision != nil {
		t.Fatalf("the call's config: %+v", config)
	}
	// The service laid the content out and rendered one file of the format.
	// The plan's lists are no hint: a list is what a page of points is laid
	// out as anyway, and the pages that carry a chart or figures keep them.
	composed := service.RequestsFor("/v1/compose")
	if len(composed) != 1 {
		t.Fatalf("compose was asked %d times", len(composed))
	}
	body := composed[0].JSON(t)
	content, _ := body["content"].(map[string]any)
	slides, _ := content["slides"].([]any)
	if body["kind"] != "slides" || body["style"] != nil || len(slides) != 10 || content["theme"] != "navy" || body["pages_rule"] != "about" {
		t.Fatalf("what was laid out: kind %v, style %v, %d slides, theme %v, rule %v", body["kind"], body["style"], len(slides), content["theme"], body["pages_rule"])
	}
	if hints, _ := body["layout_hints"].([]any); len(hints) != 10 || hints[0] != "cover" || hints[1] != "" || hints[9] != "" {
		t.Errorf("the pages were not laid out as planned: %v", hints)
	}
	rendered := service.RequestsFor("/v1/render")
	if len(rendered) != 1 {
		t.Fatalf("render was asked %d times", len(rendered))
	}
	renderedBody := rendered[0].JSON(t)
	if formats, _ := renderedBody["formats"].([]any); len(formats) != 1 || formats[0] != "pptx" || renderedBody["screenshot"] != true {
		t.Fatalf("what was rendered: %v", renderedBody)
	}
	if len(service.RequestsFor("/v1/sanitize")) != 0 {
		t.Fatalf("the template path was sanitized: the service lays it out")
	}
	// What is delivered.
	if result.Content.Path != PathTemplate || result.Content.Format != FormatPPTX || result.Content.Count() != 10 {
		t.Fatalf("content: %+v", result.Content)
	}
	if string(result.File) != "the pptx file" || len(result.Pages) != 3 || !result.Checkup.OK || result.Checkup.Pages != 3 {
		t.Fatalf("file %q, %d pages, checkup %+v", result.File, len(result.Pages), result.Checkup)
	}
	if len(result.Sizes) != 3 || result.Sizes[0] != (PageSize{Width: 1280, Height: 720}) {
		t.Fatalf("page sizes %+v", result.Sizes)
	}
	if labels := tagsOf(result); len(labels) != 1 || labels[0] != "换个风格" {
		t.Fatalf("tags %v", labels)
	}
	if result.Rounds != 0 || result.Question != nil {
		t.Fatalf("rounds %d, question %+v", result.Rounds, result.Question)
	}
}

// A look asked for in the words of one of the document service's themes is
// that theme; any other words are the model's to read, and never a theme the
// service would hold the content to.
func TestAStyleIsGivenToTheServiceOnlyWhenItNamesATheme(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt")}}
	g := generator(writer, nil, nil)
	if _, err := g.Generate(teamContext(t), Request{Text: whatWasAsked, Style: " Dark "}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if style, _ := service.RequestsFor("/v1/compose")[0].JSON(t)["style"].(map[string]any); style["theme"] != "dark" {
		t.Fatalf("a theme was not passed on: %v", style)
	}
	// A theme asked for goes to the model too, as the words the user wrote.
	if user := writer.said(1, 1); !strings.Contains(user, "风格要求：Dark。") {
		t.Fatalf("the user prompt: %q", user)
	}
	if _, err := g.Generate(teamContext(t), Request{Text: whatWasAsked, Style: "沉稳一点"}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if style, has := service.RequestsFor("/v1/compose")[1].JSON(t)["style"]; has {
		t.Fatalf("the words of a request were made a theme: %v", style)
	}
}

// A deck of page pictures is the document service's fourth format.
func TestADeckOfPagePicturesIsRenderedInThatFormat(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Format: "pptx-images"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if formats, _ := service.RequestsFor("/v1/render")[0].JSON(t)["formats"].([]any); len(formats) != 1 || formats[0] != "pptx-images" {
		t.Fatalf("what was rendered: %v", formats)
	}
	if result.Content.Kind != KindSlides || result.Content.Format != FormatPPTXImages || string(result.File) != "the pptx-images file" {
		t.Fatalf("kind %q, format %q, file %q", result.Content.Kind, result.Content.Format, result.File)
	}
}

// The free path as the document service's prompt set asks it: the model
// writes each page as a page section, the pages come apart with what each
// says of itself, and the service sanitizes them and nobody else lays them
// out.
func TestAFreeDeckIsReadFromTheSectionsTheModelWrote(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{answers: []string{fixture(t, "free-sections.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Path: PathFree})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if system := writer.said(1, 0); system != saidOf(served(t, PathFree, KindSlides), "system") {
		t.Fatalf("the free path's system prompt is not the document service's prompt set: %s", system)
	}
	if user := writer.said(1, 1); !strings.HasSuffix(user, "第一页用封面。") {
		t.Fatalf("the free path's user prompt: %q", user)
	}
	if config := writer.configs[0]; config.MaxTokens == nil || *config.MaxTokens != freeTokens {
		t.Fatalf("the free path's token budget: %+v", config)
	}
	// The answer is what was asked for, so nothing is said of its shape.
	if notes := strings.Join(result.Notes, "\n"); strings.Contains(notes, "JSON") {
		t.Fatalf("a markup answer was reported as a mistake: %v", result.Notes)
	}
	if len(service.RequestsFor("/v1/compose")) != 0 {
		t.Fatalf("the free path was laid out by compose")
	}
	sanitized := service.RequestsFor("/v1/sanitize")
	if len(sanitized) != 1 {
		t.Fatalf("sanitize was asked %d times", len(sanitized))
	}
	markup, _ := sanitized[0].JSON(t)["html"].(string)
	for _, want := range []string{
		`<html lang="zh-CN" data-kind="slides" data-theme="navy" data-title="企业知识库平台三个月试点总结">`,
		`<section class="page cover" data-layout="cover" data-theme="navy" data-title="企业知识库平台三个月试点总结">`,
		`<section class="page" data-layout="chart" data-theme="navy" data-title="月度活跃与文档增长">`,
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("what was sent to be sanitized lacks %q: %s", want, markup)
		}
	}
	if strings.Count(markup, "<section class=\"page") != 10 {
		t.Fatalf("pages were merged or lost: %d sections", strings.Count(markup, "<section class=\"page"))
	}
	pages := result.Content.Pages
	if result.Content.Path != PathFree || result.Content.Kind != KindSlides || result.Content.Format != FormatPPTX || len(pages) != 10 || result.Content.Theme != "navy" {
		t.Fatalf("content: path %q, kind %q, format %q, %d pages, theme %q", result.Content.Path, result.Content.Kind, result.Content.Format, len(pages), result.Content.Theme)
	}
	if !pages[0].Cover || pages[0].Layout != LayoutCover || pages[1].Layout != LayoutBullets || pages[2].Layout != LayoutTwoColumn || pages[3].Layout != LayoutStats || pages[4].Layout != LayoutChart || pages[9].Title != "从试点到习惯" || pages[4].Theme != "navy" {
		t.Fatalf("what the pages say of themselves was not read: %+v", pages[:5])
	}
	// The page's own markup is the model's, as it wrote it.
	if !strings.HasPrefix(pages[1].HTML, "<div class=\"kicker\">01 试点背景</div><h2>为什么要做知识库试点</h2>") || !strings.Contains(pages[1].HTML, "<ul class=\"bullets\">") {
		t.Fatalf("the page changed: %s", pages[1].HTML)
	}
}

// sectionTitles are what each page section of a markup says of itself, in
// order.
func sectionTitles(markup string) []string {
	var titles []string
	for _, section := range pageSection.FindAllStringSubmatch(markup, -1) {
		titles = append(titles, attributeValue(titleAttribute, section[1]))
	}
	return titles
}

// slideTitles are what each slide of a composed content says of itself, in
// order.
func slideTitles(t *testing.T, body map[string]any) (content map[string]any, titles []string) {
	t.Helper()
	content, _ = body["content"].(map[string]any)
	slides, _ := content["slides"].([]any)
	for _, slide := range slides {
		object, _ := slide.(map[string]any)
		title, _ := object["title"].(string)
		titles = append(titles, title)
	}
	return content, titles
}

// What a model really gave the POC names each of its pages: the ten slides of
// the deck, and the ten sections of the pages it wrote itself.
var (
	deckTitles = []string{"企业知识库平台三个月试点总结", "试点背景与目标", "试点核心成果一览", "月度文档增长趋势", "分部门使用情况对比",
		"试点成效与典型案例", "发现的问题与不足", "改进计划", "推广建议与资源需求", "总结"}
	pageTitles = []string{"企业知识库平台三个月试点总结", "为什么要做知识库试点", "实施路径与范围", "三个月试点关键成果", "月度活跃与文档增长",
		"试点中的价值验证", "试点暴露的三个问题", "什么在起作用", "全公司推广建议", "从试点到习惯"}
)

// Every page the document service is given carries a title, since its table of
// contents, its manifest and the exported file name pages by it: on the
// template path each slide's title under any of the names the service reads,
// on the free path each section's own title, or its first heading where the
// model wrote none. A table of contents is never asked for on a document's
// behalf: the service makes one when the pages have something to list, and
// only what was asked for is passed on.
func TestEveryPageSentToTheServiceIsTitled(t *testing.T) {
	service := clientsvctest.Start(t)
	// The template path: the deck a model really gave the POC, then one whose
	// titles are under other names and around the slides.
	renamed := `{"title":"全公司推广建议","slides":[{"name":"背景","points":["一"]},{"heading":"做法","points":["二"]}]}`
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt"), renamed, fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt")}}
	g := generator(writer, nil, nil)
	yes, no := true, false
	for i, toc := range []*bool{nil, nil, &yes, &no} {
		if _, err := g.Generate(teamContext(t), Request{Text: noCountAsked, TOC: toc}); err != nil {
			t.Fatalf("Generate %d: %v", i+1, err)
		}
	}
	composed := service.RequestsFor("/v1/compose")
	if len(composed) != 4 {
		t.Fatalf("compose was asked %d times", len(composed))
	}
	for i, want := range [][]string{deckTitles, {"背景", "做法"}, deckTitles, deckTitles} {
		body := composed[i].JSON(t)
		content, titles := slideTitles(t, body)
		if strings.Join(titles, "|") != strings.Join(want, "|") {
			t.Errorf("compose %d was given the titles %v, want %v", i+1, titles, want)
		}
		if i == 1 && content["title"] != "全公司推广建议" {
			t.Errorf("the deck's own title was not passed on: %v", content["title"])
		}
		if i != 1 && content["title"] != nil {
			t.Errorf("compose %d was given a deck named %v", i+1, content["title"])
		}
		// Only a table of contents that was asked for is asked for.
		asked, has := body["toc"]
		switch {
		case i < 2 && has:
			t.Errorf("compose %d was asked for a table of contents nobody asked for: %v", i+1, asked)
		case i == 2 && asked != true, i == 3 && asked != false:
			t.Errorf("compose %d was asked for a table of contents as %v", i+1, asked)
		}
	}

	// The free path: the pages a model really wrote for the POC, then pages
	// that say nothing of themselves and are named by their first heading.
	service.Reset()
	bare := "<section class=\"page\" data-layout=\"bullets\"><h2>做法</h2><ul class=\"bullets\"><li>一</li></ul></section>\n--page--\n" +
		"<section class=\"page\" data-layout=\"bullets\"><div class=\"kicker\">02 栏目</div><h3>下一步</h3><ul class=\"bullets\"><li>二</li></ul></section>"
	writer = &scripted{answers: []string{fixture(t, "free-sections.txt"), bare}}
	g = generator(writer, nil, nil)
	for i := range 2 {
		if _, err := g.Generate(teamContext(t), Request{Text: noCountAsked, Path: PathFree}); err != nil {
			t.Fatalf("Generate on the free path %d: %v", i+1, err)
		}
	}
	sanitized := service.RequestsFor("/v1/sanitize")
	if len(sanitized) != 2 {
		t.Fatalf("sanitize was asked %d times", len(sanitized))
	}
	for i, want := range [][]string{pageTitles, {"做法", "下一步"}} {
		markup, _ := sanitized[i].JSON(t)["html"].(string)
		if titles := sectionTitles(markup); strings.Join(titles, "|") != strings.Join(want, "|") {
			t.Errorf("sanitize %d was given the page titles %v, want %v", i+1, titles, want)
		}
	}
}

// The free path as a model writes it when it leaves the page sections out:
// one page per part the service's page marker separates.
func TestAFreeDeckWrittenBareIsSplitAtThePageMarker(t *testing.T) {
	clientsvctest.Start(t)
	// The same pages with every section tag taken out.
	answer := regexp.MustCompile(`</?section[^>]*>`).ReplaceAllString(strings.TrimSpace(fixture(t, "free-sections.txt")), "")
	writer := &scripted{answers: []string{answer}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Path: PathFree})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	pages := result.Content.Pages
	if len(pages) != 10 || strings.Contains(pages[0].HTML, "<section") || !strings.HasPrefix(pages[0].HTML, "<div class=\"kicker\">内部汇报") || !strings.HasPrefix(pages[9].HTML, "<div class=\"kicker\">09 结语</div>") {
		t.Fatalf("pages %+v", pages)
	}
	// The service's page marker is what told them apart: with none known, the
	// answer is one page.
	bare, err := markupPages(answer, "")
	if err != nil || len(bare) != 1 {
		t.Fatalf("without the marker %d pages, %v", len(bare), err)
	}
}

// A free path answer that stops before its last page closes was cut off: it
// is never delivered without that page, and the model is asked again for
// markup, not for JSON.
func TestAFreeDeckCutOffBeforeItsLastPageIsAskedForAgain(t *testing.T) {
	clientsvctest.Start(t)
	whole := strings.TrimSpace(fixture(t, "free-sections.txt"))
	writer := &scripted{answers: []string{whole[:len(whole)-len("</section>")], whole}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Path: PathFree})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want twice", writer.calls())
	}
	if again := writer.lastSaid(2); !strings.Contains(again, "输出没有写完就被截断了") || !strings.Contains(again, "不要 JSON") || strings.Contains(again, "合法的 JSON") {
		t.Fatalf("the model was not asked again for markup: %q", again)
	}
	if len(result.Content.Pages) != 10 || result.Content.Count() != 10 {
		t.Fatalf("%d pages", len(result.Content.Pages))
	}
}

// The free path for a document: the model writes each chapter as a page
// section, and the document service paginates them.
func TestAFreeDocumentIsReadFromItsChapters(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	// A document's pages are A4, and the service measures them in fractions
	// of a pixel.
	pages := clientsvctest.Pages(3)
	pages[0].Width, pages[0].Height = 793.69, 1123.4
	service.Report(pages)
	writer := &scripted{answers: []string{
		"好的，以下是文档：\n<section class=\"page\" data-theme=\"fresh\" data-layout=\"flow\" data-title=\"背景\"><h2>背景</h2><p>企业知识库试点自三月起在三个部门运行。</p></section>\n--page--\n" +
			"<section class=\"page\" data-theme=\"fresh\" data-layout=\"flow\" data-title=\"做法\"><h2>做法</h2><ul class=\"bullets\"><li>先梳理知识域</li><li>再迁移文档</li></ul></section>",
	}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份试点总结", Format: "docx", Path: PathFree})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if system := writer.said(1, 0); system != saidOf(served(t, PathFree, KindDocument), "system") {
		t.Fatalf("the free document's system prompt is not the document service's prompt set: %s", system)
	}
	if user := writer.said(1, 1); user != "请写一份关于“写一份试点总结”的文档，面向未指明的读者，大约 若干 字，分 若干 章。" {
		t.Fatalf("the user prompt: %q", user)
	}
	// The model's prose around the pages is not a page.
	if result.Content.Count() != 2 || result.Content.Path != PathFree || result.Content.Kind != KindDocument || result.Content.Theme != "fresh" {
		t.Fatalf("content: %+v", result.Content)
	}
	if result.Content.Pages[1].Layout != LayoutFlow || result.Content.Pages[1].Title != "做法" {
		t.Fatalf("pages %+v", result.Content.Pages)
	}
	markup, _ := service.RequestsFor("/v1/sanitize")[0].JSON(t)["html"].(string)
	if !strings.Contains(markup, `<html lang="zh-CN" data-kind="document" data-theme="fresh">`) || !strings.Contains(markup, `data-title="背景">`) || strings.Contains(markup, "好的，以下是文档") {
		t.Fatalf("what was sent to be sanitized: %s", markup)
	}
	if result.Sizes[0] != (PageSize{Width: 794, Height: 1123}) {
		t.Fatalf("a document's page sizes %+v", result.Sizes)
	}
}

// A model that wraps the pages in the prototype's JSON answers is read as
// well: the document service takes that shape too.
func TestAFreeDeckWrappedInJSONIsReadToo(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{answers: []string{fixture(t, "free-deck.json.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Path: PathFree})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	markup, _ := service.RequestsFor("/v1/sanitize")[0].JSON(t)["html"].(string)
	if !strings.Contains(markup, `<html lang="zh-CN" data-kind="slides" data-theme="navy" data-title="企业知识库平台 三个月试点总结">`) || strings.Count(markup, `<section class="page`) != 10 {
		t.Fatalf("what was sent to be sanitized: %s", markup)
	}
	// Pages that say nothing of themselves are named by their first heading.
	if titles := sectionTitles(markup); titles[0] != "企业知识库平台 三个月试点总结" || titles[1] != "为什么要做知识库试点" {
		t.Fatalf("the page titles sent to be sanitized: %v", titles)
	}
	if result.Content.Path != PathFree || result.Content.Kind != KindSlides || result.Content.Count() != 10 || result.Content.Theme != "navy" {
		t.Fatalf("content: %+v", result.Content)
	}
}

// A text document asked for Word.
func TestADocumentIsWrittenAndRenderedAsWord(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{answers: []string{`{"title":"试点总结","subtitle":"三个月","meta":"信息化部","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文。"},{"type":"quote","text":"小步快跑。"},{"type":"table","header":["指标","数值"],"rows":[["耗时","8分钟"]],"caption":"试点前后"}]}`}}
	// A document that names what it is and nothing it is about is not planned
	// first: what the model is asked is the prompt set alone.
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份 Word 文档，大约 3000 字", Thinking: true})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if system := writer.said(1, 0); system != saidOf(served(t, PathTemplate, KindDocument), "system") {
		t.Fatalf("the document's system prompt is not the document service's prompt set: %s", system)
	}
	if user := writer.said(1, 1); user != "请写一份关于“写一份 Word 文档，大约 3000 字”的文档，面向未指明的读者，大约 3000 字，分 若干 章。" {
		t.Fatalf("the user prompt: %q", user)
	}
	if config := writer.configs[0]; config.Thinking == nil || !*config.Thinking {
		t.Fatalf("the thinking switch was not passed on: %+v", config)
	}
	body := service.RequestsFor("/v1/compose")[0].JSON(t)
	content, _ := body["content"].(map[string]any)
	blocks, _ := content["blocks"].([]any)
	if body["kind"] != "document" || content["title"] != "试点总结" || len(blocks) != 4 {
		t.Fatalf("what was laid out: %v", body)
	}
	// A quotation and a table's caption are the service's to lay out: they
	// reach it as the model wrote them.
	last, _ := blocks[3].(map[string]any)
	if quote, _ := blocks[2].(map[string]any); quote["type"] != "quote" || quote["text"] != "小步快跑。" || last["caption"] != "试点前后" {
		t.Fatalf("blocks %v, %v", blocks[2], blocks[3])
	}
	if rendered := service.RequestsFor("/v1/render")[0].JSON(t); rendered["formats"].([]any)[0] != "docx" {
		t.Fatalf("what was rendered: %v", rendered)
	}
	if result.Content.Kind != KindDocument || result.Content.Format != FormatDOCX || result.Content.Document == nil || len(result.Content.Document.Blocks) != 4 {
		t.Fatalf("content: %+v", result.Content)
	}
}

// A model that gets it wrong is asked again, with what was wrong, until it
// reads; the answer that reads is what the document is made of.
func TestTheModelIsAskedAgainUntilItsAnswerReads(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{answers: []string{
		"抱歉，我无法完成。",
		`{"theme":"navy","slides":[{"title":"A","bullets":["x","y`,
		`{"theme":"dark","slides":[{"title":"目标","bullets":["一","二"]}]}`,
	}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 3 {
		t.Fatalf("the model was asked %d times, want three", writer.calls())
	}
	second := writer.asks[1]
	if len(second) != 4 || second[2].Role != "assistant" || second[2].Content != "抱歉，我无法完成。" || second[3].Role != "user" || !strings.Contains(writer.said(2, 3), "上面的输出不能使用（no JSON value") {
		t.Fatalf("the second ask does not show the model its wrong answer: %+v", second)
	}
	if !strings.Contains(writer.said(3, 5), "输出没有写完就被截断了") {
		t.Fatalf("the third ask does not say the answer was cut off: %q", writer.said(3, 5))
	}
	if len(result.Content.Deck.Slides) != 1 || result.Content.Theme != "dark" {
		t.Fatalf("content: %+v", result.Content.Deck)
	}
	// Past the last attempt the failure is the answer's, and nothing is made.
	writer = &scripted{answers: []string{"一", "二", "三"}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if !errors.Is(err, ErrRedo) || result != nil || len(service.RequestsFor("/v1/render")) != 1 {
		t.Fatalf("a model that never reads: %+v, %v", result, err)
	}
}

// What the document service refuses to lay out is not made into a document:
// its words go back to the model, which is asked again.
func TestWhatTheServiceRefusesIsAskedOfTheModelAgain(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Refuse("/v1/compose", clientsvctest.Refusal("CONTENT_UNUSABLE", "the third slide holds nothing a layout can place", map[string]any{"page": 3}))
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt")}}
	if _, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || len(service.RequestsFor("/v1/compose")) != 2 || len(service.RequestsFor("/v1/render")) != 1 {
		t.Fatalf("writer asked %d times, compose %d, render %d", writer.calls(), len(service.RequestsFor("/v1/compose")), len(service.RequestsFor("/v1/render")))
	}
	if again := writer.lastSaid(2); !strings.Contains(again, "CONTENT_UNUSABLE") || !strings.Contains(again, "the third slide holds nothing a layout can place") {
		t.Fatalf("the service's words did not reach the model: %q", again)
	}
	// Nothing was rendered of the refused content.
	if html, _ := service.RequestsFor("/v1/render")[0].JSON(t)["html"].(string); !strings.Contains(html, `data-page="10"`) {
		t.Fatalf("what was rendered: %s", html)
	}
	// On the free path the service refuses markup it cannot trust in the same
	// way, and the model is asked again for markup.
	service.Reset()
	service.Refuse("/v1/sanitize", clientsvctest.Refusal("NESTED_PAGES", "a page is opened inside another page; every page must be closed before the next starts", map[string]any{"page": 2}))
	writer = &scripted{answers: []string{fixture(t, "free-sections.txt"), fixture(t, "free-sections.txt")}}
	if _, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Path: PathFree}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if again := writer.lastSaid(2); !strings.Contains(again, "NESTED_PAGES") || !strings.Contains(again, "不要 JSON") {
		t.Fatalf("the model was not asked again for markup: %q", again)
	}
	// A service that keeps refusing the content has the last word: no
	// document is made of it.
	service.Reset()
	renders := len(service.RequestsFor("/v1/render"))
	for range maxAttempts {
		service.Refuse("/v1/compose", clientsvctest.Refusal("TOO_MANY_PAGES", "content holds more pages than one render takes", nil))
	}
	writer = &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if !errors.Is(err, ErrRedo) || result != nil || writer.calls() != maxAttempts || len(service.RequestsFor("/v1/render")) != renders {
		t.Fatalf("a service that keeps refusing: %+v, %v, asked %d times", result, err, writer.calls())
	}
}

// The prompts are the document service's, asked for once; without them no
// document is written, and the failure says so.
func TestThePromptsAreAskedOfTheServiceOnce(t *testing.T) {
	service := clientsvctest.Start(t)
	// With no service to ask, the failure is the service's, it says what could
	// not be had, and no model is asked.
	service.Down()
	writer := &scripted{}
	_, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if !errors.Is(err, ErrServiceUnavailable) || writer.calls() != 0 || !strings.Contains(err.Error(), "the prompts a document is written with could not be had from the document service") {
		t.Fatalf("no prompts: %v, the model was asked %d times", err, writer.calls())
	}
	if strings.Contains(err.Error(), service.URL()) || strings.Contains(err.Error(), service.Token()) {
		t.Fatalf("the failure names the service's address or secret: %v", err)
	}
	// Nothing was kept of the call that failed: the next document asks again,
	// and the ones after it do not.
	service.Reset()
	writer = &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt"), fixture(t, "revise-wrong-closer.txt"), fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt"), fixture(t, "deck-fenced.txt")}}
	g := generator(writer, nil, nil)
	for range 2 {
		if _, err := g.Generate(teamContext(t), Request{Text: whatWasAsked}); err != nil {
			t.Fatalf("Generate: %v", err)
		}
	}
	if _, err := g.Revise(teamContext(t), &Result{Content: &Content{Path: PathTemplate, Kind: KindSlides, Format: FormatPPTX, Theme: "navy",
		Deck: NewDeck(map[string]any{"slides": []any{map[string]any{"title": "一", "bullets": []any{"a"}}}}, nil)}}, Request{Text: whatWasAsked}, "第一页再具体一点"); err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if asked := len(service.RequestsFor("/v1/prompt-sets")); asked != 2 {
		t.Fatalf("the prompt sets were asked for %d times, want the one that failed and the one that was kept", asked)
	}
	// A service of another version may hand out other prompts. The first
	// document after the change is still written to the sets that were kept;
	// its render says the service changed, and every document after it asks.
	service.OfVersion("0.2.0")
	for _, want := range []int{2, 3, 4} {
		if _, err := g.Generate(teamContext(t), Request{Text: whatWasAsked}); err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if asked := len(service.RequestsFor("/v1/prompt-sets")); asked != want {
			t.Fatalf("after a render by version 0.2.0 the prompt sets were asked for %d times, want %d", asked, want)
		}
	}
}

// The prompt sets a pipeline is written against are the real service's: the
// rules the POC learned the hard way are in them, and they come from its
// route and from nowhere else.
func TestThePromptsAreTheOnesTheServiceHandsOut(t *testing.T) {
	clientsvctest.Start(t)
	sets, err := clientsvc.Default().PromptSets(t.Context())
	if err != nil {
		t.Fatalf("PromptSets: %v", err)
	}
	for path, learned := range map[Path]string{
		PathTemplate: "不要放进同一张柱状图",
		PathFree:     "大数字卡片分开呈现",
	} {
		system := saidOf(served(t, path, KindSlides), "system")
		// A chart takes only numbers of one unit; others go on cards.
		if !strings.Contains(system, "单位不同的数字") || !strings.Contains(system, "stats") || !strings.Contains(system, learned) {
			t.Errorf("the %s slides prompt does not carry the chart rule and the cards", path)
		}
	}
	free := served(t, PathFree, KindSlides)
	if saidOf(free, "user") != "请做一份关于“{{topic}}”的汇报 PPT，面向{{audience}}，共 {{pages}} 页。{{requirements}}" || free.Output != "html" || free.Endpoint != "/v1/sanitize" {
		t.Fatalf("the free slides set: %+v", free)
	}
	if sets.PageMarker != "--page--" || strings.Join(sets.DesignSystem.Themes, ",") != "navy,dark,fresh" {
		t.Fatalf("page marker %q, themes %v", sets.PageMarker, sets.DesignSystem.Themes)
	}
	// A set with nothing in it is not a prompt.
	for name, sets := range map[string]*clientsvc.PromptSets{
		"no set":          {Sets: map[string]clientsvc.PromptSet{}},
		"no message":      {Sets: map[string]clientsvc.PromptSet{clientsvc.PromptTemplateSlides: {}}},
		"no user message": {Sets: map[string]clientsvc.PromptSet{clientsvc.PromptTemplateSlides: {Messages: []clientsvc.PromptMessage{{Role: "system", Content: "写。"}}}}},
	} {
		if _, err := promptSet(sets, PathTemplate, KindSlides); err == nil || !strings.Contains(err.Error(), clientsvc.PromptTemplateSlides) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A request fills a prompt set's placeholders with its own words: nothing is
// read into it that it does not say.
func TestARequestFillsThePlaceholdersWithItsOwnWords(t *testing.T) {
	ask := Request{Text: " 面向新员工写一份安全培训材料，大约两千字，分3章，每段不超过200字，第2章要配图 ", Material: "材料一\n材料二", Style: "轻松一些", Kind: KindDocument}
	set := clientsvc.PromptSet{Messages: []clientsvc.PromptMessage{{Role: "user", Content: "请写一份关于“{{topic}}”的文档，面向{{ audience }}，大约 {{words}} 字，分 {{chapters}} 章。{{requirements}}"}}}
	_, user := generationMessages(set, ask, "", nil)
	want := "请写一份关于“面向新员工写一份安全培训材料，大约两千字，分3章，每段不超过200字，第2章要配图”的文档，面向新员工，大约 若干 字，分 3 章。" +
		"请根据下面的材料做，不要编造材料里没有的数据，材料不够的地方宁可不写。\n【材料开始】\n材料一\n材料二\n【材料结束】\n风格要求：轻松一些。"
	if user != want {
		t.Fatalf("the user message:\n got %q\nwant %q", user, want)
	}
	// A deck the model writes page by page is asked for a cover first; a
	// document written the same way is not, the service makes its own.
	set.Messages[0].Content = "{{requirements}}"
	if _, user := generationMessages(set, Request{Text: "做一份汇报", Path: PathFree}, KindSlides, nil); user != "第一页用封面。" {
		t.Errorf("a free deck: %q", user)
	}
	if _, user := generationMessages(set, Request{Text: "写一份文档", Path: PathFree}, KindDocument, nil); user != "" {
		t.Errorf("a free document: %q", user)
	}
	// A count is the document's only where the request says so for the whole
	// of it: the number of a page and a limit on a part are not.
	for ask, want := range map[string]string{
		"做一份10页的PPT":               "10",
		"把第3页的内容展开":                "",
		"写一份3000字的总结":              "3000",
		"写一份每段不超过200字的报告":          "",
		"全文约5000字，分5章":             "5000",
		"做 12 页幻灯片":                "12",
		"共两百页":                     "",
		"做一份slides，约 20 pages 的材料": "",
	} {
		if got := countAsked(ask, pagesCue) + countAsked(ask, wordsCue); got != want {
			t.Errorf("%q: counted %q, want %q", ask, got, want)
		}
	}
	for ask, want := range map[string]string{"面向管理层，10页": "管理层", "给客户的技术团队看": "客户的技术团队", "面向初学者写一份教程": "初学者", "写一份总结": ""} {
		if got := audienceOf(ask); got != want {
			t.Errorf("%q: audience %q, want %q", ask, got, want)
		}
	}
	// A deck is named as its request names the document, in book marks or in
	// quotes, and nowhere else: what a request says about a page is not the
	// name of the deck.
	for _, named := range []struct{ ask, title string }{
		{"生成一份《企业AI知识库与智能办公解决方案》10页16:9深蓝科技商务风PPT", "企业AI知识库与智能办公解决方案"},
		{"做一份“季度总结”PPT", "季度总结"},
		{`做一份"年度回顾"的幻灯片`, "年度回顾"},
		{"标题为“智能办公落地总结”的10页PPT", "智能办公落地总结"},
		{`一份名为"新员工入职手册"的文档`, "新员工入职手册"},
		// A phrase in quotes that the request does not name the document by is not its name.
		{`包含"数据安全"和"权限管理"两部分的10页PPT`, ""},
		{`把"试点结论"总结成一页`, ""},
		// Nor is a book the document is made from.
		{`根据《2025年财务报表》做一份10页的汇报PPT`, ""},
		{`根据《2025年财务报表》做一份《年度经营分析》10页PPT`, "年度经营分析"},
		{"做一份关于知识库试点的汇报 PPT", ""},
	} {
		if got := titleOfAsk(named.ask); got != named.title {
			t.Errorf("%q: the deck is named %q, want %q", named.ask, got, named.title)
		}
	}
	// The pages a request asks for are the whole deck's, and only where it says
	// a number of pages for the whole of it.
	for _, counted := range []struct {
		ask   string
		pages int
	}{
		{"生成一份《企业AI知识库与智能办公解决方案》10页16:9深蓝科技商务风PPT", 10},
		{"把第3页的内容展开", 0},
		{"做一份汇报 PPT", 0},
	} {
		if got := askedPages(counted.ask); got != counted.pages {
			t.Errorf("%q: %d pages asked for, want %d", counted.ask, got, counted.pages)
		}
	}
	// A placeholder nothing is known for comes out empty, and one that is
	// known is filled wherever it stands.
	if filled := fillPrompt("{{topic}} 与 {{ unknown }} 与 {{topic}}", map[string]string{"topic": "试点"}); filled != "试点 与  与 试点" {
		t.Fatalf("filled %q", filled)
	}
}

// A document that fails the health check is shown to a vision model, revised
// by the model with what the check and the critic said, and rendered again.
func TestADocumentThatFailsTheCheckIsRevisedBeforeItIsDelivered(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Report(tooDense())
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "revise-wrong-closer.txt")}}
	critic := &scripted{answers: []string{fixture(t, "revise-critique.json")}}
	result, err := generator(writer, critic, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// The critic saw the pages, with what to hold them against.
	if critic.calls() != 1 {
		t.Fatalf("the critic was asked %d times", critic.calls())
	}
	if config := critic.configs[0]; config.Vision == nil || !*config.Vision || config.Thinking == nil || *config.Thinking || config.MaxTokens == nil || *config.MaxTokens != criticTokens {
		t.Fatalf("the critic's call: %+v", config)
	}
	parts := critic.content(1, 0)
	if len(parts) != 4 || !strings.Contains(parts[0].(map[string]any)["text"].(string), "这是为用户做的“"+whatWasAsked+"”的页面截图") {
		t.Fatalf("what the critic was shown: %+v", parts)
	}
	for _, part := range parts[1:] {
		image := part.(map[string]any)["image_url"].(map[string]any)["url"].(string)
		if !strings.HasPrefix(image, "data:image/png;base64,") {
			t.Fatalf("a page was not sent as an image: %s", image)
		}
	}
	// The model revised with the check's findings, the critic's words and the
	// original content.
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want twice", writer.calls())
	}
	system, user := writer.said(2, 0), writer.said(2, 1)
	if !strings.HasPrefix(system, saidOf(served(t, PathTemplate, KindSlides), "system")+revisionOpening) || !strings.Contains(system, changesRule) || !strings.Contains(system, `"deck":{`) || !strings.Contains(system, preciseRule) {
		t.Fatalf("the revision's system prompt: %s", system)
	}
	for _, want := range []string{`原稿：{"theme":"navy","slides":[`, "系统体检结果：", `"densePages":[2]`, `"overflowPages":[2]`, healthLegend, "设计评审意见：整体改为", "逐页问题：", selfCheckFeedback} {
		if !strings.Contains(user, want) {
			t.Errorf("the revision's user prompt lacks %q: %s", want, user)
		}
	}
	if strings.Contains(user, "data:image/") {
		t.Errorf("the original was shown with its images: %s", user)
	}
	// What is delivered is the revision, and it says what changed.
	if result.Rounds != 1 || !result.Checkup.OK || result.Content.Theme != "fresh" || len(result.Changes) != 6 {
		t.Fatalf("rounds %d, checkup %+v, theme %q, changes %+v", result.Rounds, result.Checkup, result.Content.Theme, result.Changes)
	}
	if len(service.RequestsFor("/v1/render")) != 2 {
		t.Fatalf("the revision was not rendered again: %d renders", len(service.RequestsFor("/v1/render")))
	}
}

// A document that still fails the check after the rounds is delivered with
// what is wrong with it, never as if nothing were.
func TestADocumentThatStillFailsTheCheckIsDeliveredWithWhatIsWrong(t *testing.T) {
	service := clientsvctest.Start(t)
	// The first version has two problems, the first revision one, and the
	// second revision no fewer: it is not kept, and the one problem is told.
	service.Report(tooDense())
	oneLeft := clientsvctest.Pages(3)
	oneLeft[1].Chars, oneLeft[1].Density = 600, 2.73
	for range maxSelfRounds {
		service.Report(oneLeft)
	}
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "revise-wrong-closer.txt"), fixture(t, "revise-missing-brace.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != maxSelfRounds+1 {
		t.Fatalf("the model was asked %d times, want %d", writer.calls(), maxSelfRounds+1)
	}
	if result.Checkup.OK || result.Checkup.Dense != 1 || result.Checkup.Overflow != 0 || result.Rounds != 1 || len(result.Changes) != 6 {
		t.Fatalf("checkup %+v, rounds %d, changes %+v", result.Checkup, result.Rounds, result.Changes)
	}
	if labels := tagsOf(result); strings.Join(labels, ",") != "文字太多,换个风格" {
		t.Fatalf("tags %v", labels)
	}
	if said := strings.Join(result.Checkup.Said(), "；"); said != "第 2 页文字过密" {
		t.Fatalf("what is wrong with it, in words: %s", said)
	}
	// No model that reads images: the check alone drove the revision, and no
	// critique was invented for the model.
	if strings.Contains(writer.said(2, 1), "设计评审意见") || !strings.Contains(writer.said(2, 1), `"densePages":[2]`) {
		t.Fatalf("what the model revised from: %s", writer.said(2, 1))
	}
}

// A revision that does not make the check better is not kept.
func TestARevisionThatDoesNotHelpIsNotKept(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Report(tooDense())
	// The revision comes back worse: an empty page and two overlapping pages.
	worse := clientsvctest.Pages(3)
	worse[0].Empty = true
	worse[2].Overlaps = []clientsvc.Overlap{{A: "h2", B: "ul.bullets", AText: "标题", BText: "要点", W: 120, H: 40, Kind: "text"}}
	service.Report(worse)
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "revise-wrong-closer.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if result.Rounds != 0 || result.Content.Theme != "navy" || result.Checkup.Problems() != 2 || len(result.Changes) != 0 {
		t.Fatalf("rounds %d, theme %q, problems %d, changes %+v", result.Rounds, result.Content.Theme, result.Checkup.Problems(), result.Changes)
	}
	if !strings.Contains(strings.Join(result.Notes, "\n"), "没有比原来更好，保留了原来的版本") {
		t.Fatalf("notes %v", result.Notes)
	}
	// When a revision cannot be had at all, the first version is delivered
	// with a note saying so.
	service.Reset()
	service.Report(tooDense())
	writer = &scripted{answers: []string{fixture(t, "deck-fenced.txt"), "改不了。", "还是改不了。", "第三次也不行。"}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if err != nil || result.Checkup.Problems() != 2 || !strings.Contains(strings.Join(result.Notes, "\n"), "自检后没有改出可用的版本") {
		t.Fatalf("checkup %+v, notes %v, %v", result.Checkup, result.Notes, err)
	}
}

// What the document service says of the content it laid out is put to the
// model once, the way a finding of the check is: here that no page carries a
// title, so no contents page was made. A revision that answers it is kept; one
// that does not is not, and is not asked for a second time, and the service's
// words stay among the notes of what is delivered.
func TestWhatTheDocumentServiceSaysOfTheContentIsRevisedOnce(t *testing.T) {
	const noTitles = "各页都没有标题，未自动生成目录"
	untitled := `{"theme":"navy","slides":[{"bullets":["一"]},{"bullets":["二"]}]}`
	service := clientsvctest.Start(t)
	service.Warn(noTitles)
	writer := &scripted{answers: []string{untitled, `{"theme":"navy","changes":"给每一页加了标题","deck":{"theme":"navy","slides":[{"title":"背景","bullets":["一"]},{"title":"做法","bullets":["二"]}]}}`}}
	critic := &scripted{answers: []string{fixture(t, "revise-critique.json")}}
	result, err := generator(writer, critic, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// One revision was asked for, with the service's words and which pages
	// have no title. The look of the pages was not in question, so no model
	// was shown them.
	if writer.calls() != 2 || critic.calls() != 0 {
		t.Fatalf("the model was asked %d times and the critic %d times", writer.calls(), critic.calls())
	}
	again := writer.said(2, 1)
	for _, want := range []string{"文档服务排版时提示：" + noTitles + "。", "第 1、2 页没有标题，请补上：每一页都要写 title", selfCheckOfContent} {
		if !strings.Contains(again, want) {
			t.Errorf("the revision was not asked with %q: %s", want, again)
		}
	}
	if strings.Contains(again, "设计评审意见") || strings.Contains(again, "上面体检列出的页面不好看") {
		t.Errorf("a finding about the look was invented: %s", again)
	}
	if result.Rounds != 1 || !result.Checkup.OK || len(result.Changes) != 1 || result.Content.Deck.Slides[0].Title != "背景" {
		t.Fatalf("rounds %d, checkup %+v, changes %+v", result.Rounds, result.Checkup, result.Changes)
	}
	// What the revision answered is no longer told.
	if strings.Contains(strings.Join(result.Notes, "\n"), noTitles) {
		t.Fatalf("the warning the revision answered is still told: %v", result.Notes)
	}

	// A revision that drops the pages it should have titled is no better than
	// what it was made of.
	service.Reset()
	service.Warn(noTitles)
	service.Warn(noTitles)
	writer = &scripted{answers: []string{untitled, `{"theme":"navy","changes":"换了说法","deck":{"theme":"navy","slides":[{"bullets":["一"]},{"bullets":["二"]}]}}`}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 0 || len(result.Changes) != 0 || len(result.Content.Deck.Slides) != 2 {
		t.Fatalf("asked %d times, rounds %d, changes %+v", writer.calls(), result.Rounds, result.Changes)
	}
	if notes := strings.Join(result.Notes, "\n"); !strings.Contains(notes, noTitles) || !strings.Contains(notes, "第 1、2 页没有标题，目录和导出的文件里没有它们的名字") || !strings.Contains(notes, "没有比原来更好，保留了原来的版本") {
		t.Fatalf("notes %v", result.Notes)
	}

	// With what the check found as well, the service's words go with the first
	// revision only, and the rounds are bounded as they ever were.
	service.Reset()
	service.Report(tooDense())
	oneLeft := clientsvctest.Pages(3)
	oneLeft[1].Chars, oneLeft[1].Density = 600, 2.73
	for range maxSelfRounds {
		service.Report(oneLeft)
		service.Warn(noTitles)
	}
	service.Warn(noTitles)
	writer = &scripted{answers: []string{untitled, fixture(t, "revise-wrong-closer.txt"), fixture(t, "revise-missing-brace.txt")}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != maxSelfRounds+1 || result.Rounds != 1 {
		t.Fatalf("asked %d times, rounds %d", writer.calls(), result.Rounds)
	}
	if !strings.Contains(writer.said(2, 1), "文档服务排版时提示："+noTitles) || !strings.Contains(writer.said(2, 1), "第 1、2 页没有标题，请补上") || !strings.Contains(writer.said(2, 1), selfCheckFeedback) {
		t.Errorf("the first revision was not asked with both: %s", writer.said(2, 1))
	}
	if strings.Contains(writer.said(3, 1), "文档服务排版时提示") || strings.Contains(writer.said(3, 1), "没有标题，请补上") {
		t.Errorf("what the service said was put a second time: %s", writer.said(3, 1))
	}
}

// A deck its model named nowhere goes to the document service under the name
// its request gave the document, with the number of pages the request asked
// for. The first page, titled "项目背景" and with a lead but no body, is not
// written up as a cover on the model's behalf: the service lays it out as the
// deck's cover under the deck's name. "项目背景" is never the name of the deck,
// above every page or on the file.
func TestADeckGoesToTheServiceUnderTheNameOfItsRequest(t *testing.T) {
	const asked = "生成一份《企业AI知识库与智能办公解决方案》10页16:9深蓝科技商务风PPT，包含项目背景和现有痛点。"
	service := clientsvctest.Start(t)
	// The deck was asked for exactly ten pages: it is planned page by page
	// before it is written, and what the model then wrote short of the count
	// is revised to it, without a model looking at the pages.
	var plan, whole []string
	for i := 1; i <= 10; i++ {
		layout, title := "bullets", "第"+strconv.Itoa(i)+"页"
		slide := `{"title":"第` + strconv.Itoa(i) + `页","bullets":["这一页的第一条要点"]}`
		switch i {
		case 1:
			layout, title = "cover", "企业AI知识库与智能办公解决方案"
			slide = `{"layout":"cover","title":"企业AI知识库与智能办公解决方案"}`
		case 2:
			layout, title = "process", "项目背景"
		case 3:
			layout, title = "compare", "方案对比"
		}
		plan = append(plan, `{"title":"`+title+`","layout":"`+layout+`","point":"这一页讲什么"}`)
		whole = append(whole, slide)
	}
	writer := &scripted{plans: []string{`{"pages":[` + strings.Join(plan, ",") + `]}`}, answers: []string{
		`{"theme":"navy","slides":[{"title":"项目背景","lead":"知识和经验散落在各处，找起来费时"},{"title":"现有痛点","bullets":["找一份资料要问好几个人"]}]}`,
		`{"changes":"补到十页","deck":{"slides":[` + strings.Join(whole, ",") + `]}}`,
	}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: asked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// The plan came first, asked for exactly the count and in the user's words.
	if writer.calls() != 3 {
		t.Fatalf("the model was asked %d times, want the plan, the deck and its revision", writer.calls())
	}
	if planned := writer.lastSaid(1); !strings.Contains(planned, "请给出正好 10 页的逐页计划") || !strings.Contains(planned, asked) {
		t.Fatalf("the plan was not asked for: %s", planned)
	}
	if told := writer.said(2, 1); !strings.Contains(told, "共 10 页") || !strings.Contains(told, "第 1 页｜企业AI知识库与智能办公解决方案｜cover｜") || !strings.Contains(told, "第 2 页｜项目背景｜process｜") {
		t.Fatalf("the model was not told the count and the plan: %s", told)
	}
	composed := service.RequestsFor("/v1/compose")
	if len(composed) != 2 {
		t.Fatalf("compose was asked %d times, want the deck and its revision", len(composed))
	}
	sent := composed[0].JSON(t)
	if sent["pages"] != float64(10) || sent["pages_rule"] != "exact" {
		t.Errorf("compose was sent pages = %v (%v), want the 10 the request asked for exactly", sent["pages"], sent["pages_rule"])
	}
	deck, _ := sent["content"].(map[string]any)
	slides, _ := deck["slides"].([]any)
	if deck["title"] != "企业AI知识库与智能办公解决方案" {
		t.Errorf("the deck was sent named %q", deck["title"])
	}
	if len(slides) != 2 {
		t.Fatalf("the deck was sent as %v", deck)
	}
	first, _ := slides[0].(map[string]any)
	if _, claimed := first["layout"]; claimed || first["title"] != "项目背景" {
		t.Errorf("the first page was sent as %v, want the page as the model wrote it, with no layout claimed for it", first)
	}
	// The revision was asked for with what is wrong with the count alone, and
	// was laid out as the plan said, page for page; the plan's lists are no
	// hint, and what the pages carry decides.
	revision := writer.lastSaid(3)
	if !strings.Contains(revision, "要求正好 10 页，现在只有 2 页，少了 8 页") || strings.Contains(revision, "设计评审意见") {
		t.Errorf("the revision was not asked for the count: %s", revision)
	}
	if hints, _ := composed[1].JSON(t)["layout_hints"].([]any); len(hints) != 10 || hints[0] != "cover" || hints[1] != "process" || hints[2] != "compare" || hints[3] != "" || hints[9] != "" {
		t.Errorf("the revision was not laid out as planned: %v", hints)
	}
	if result.Content.Deck.Title != "企业AI知识库与智能办公解决方案" || result.Content.Title() != "企业AI知识库与智能办公解决方案" || result.Content.Count() != 10 {
		t.Errorf("the deck that is kept is named %q, so neither is its file: %+v", result.Content.Deck.Title, result.Content.Deck)
	}
	if result.Rounds != 1 || !result.Checkup.OK || result.Checkup.PagesAsked != 10 || result.Checkup.CountOff != 0 || len(result.Changes) != 1 || result.Changes[0].What != "补到十页" {
		t.Errorf("rounds %d, checkup %+v, changes %+v", result.Rounds, result.Checkup, result.Changes)
	}
}

// The document service says that pages carry no title only where no page has
// one. Where some do, the system counts the pages that have none itself and
// puts them to the model once, by number, the way it puts the service's words;
// a page still without a title at the end is told. A page section that has no
// title of its own keeps its first heading, here as in the service, and is not
// counted.
func TestPagesWithoutATitleArePutToTheModelOnceByTheSystemItself(t *testing.T) {
	service := clientsvctest.Start(t)
	someUntitled := `{"theme":"navy","slides":[{"title":"背景","bullets":["一"]},{"bullets":["二"]},{"title":"成果","bullets":["三"]},{"bullets":["四"]}]}`
	// The service says nothing: two of the four pages carry a title.
	writer := &scripted{answers: []string{someUntitled, `{"theme":"navy","changes":"补了标题","deck":{"theme":"navy","slides":[{"title":"背景","bullets":["一"]},{"title":"做法","bullets":["二"]},{"title":"成果","bullets":["三"]},{"title":"下一步","bullets":["四"]}]}}`}}
	critic := &scripted{answers: []string{fixture(t, "revise-critique.json")}}
	result, err := generator(writer, critic, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || critic.calls() != 0 {
		t.Fatalf("the model was asked %d times and the critic %d times", writer.calls(), critic.calls())
	}
	again := writer.said(2, 1)
	for _, want := range []string{"第 2、4 页没有标题，请补上：每一页都要写 title（页标题）。", selfCheckOfContent} {
		if !strings.Contains(again, want) {
			t.Errorf("the revision was not asked with %q: %s", want, again)
		}
	}
	if strings.Contains(again, "文档服务排版时提示") {
		t.Errorf("the service said nothing, and its words were invented: %s", again)
	}
	if result.Rounds != 1 || len(result.Notes) != 0 || result.Content.Untitled() != nil {
		t.Fatalf("rounds %d, notes %v, pages without a title %v", result.Rounds, result.Notes, result.Content.Untitled())
	}

	// A revision that titles some of them is kept, and the one still without
	// a title is told; nothing is asked a second time.
	service.Reset()
	writer = &scripted{answers: []string{someUntitled, `{"theme":"navy","changes":"补了一个标题","deck":{"theme":"navy","slides":[{"title":"背景","bullets":["一"]},{"title":"做法","bullets":["二"]},{"title":"成果","bullets":["三"]},{"bullets":["四"]}]}}`}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 1 || len(result.Notes) != 1 || result.Notes[0] != "第 4 页没有标题，目录和导出的文件里没有它们的名字" {
		t.Fatalf("asked %d times, rounds %d, notes %v", writer.calls(), result.Rounds, result.Notes)
	}

	// A revision that titles none of them is not kept, and they are told.
	service.Reset()
	writer = &scripted{answers: []string{someUntitled, `{"theme":"navy","changes":"换了说法","deck":{"theme":"navy","slides":[{"title":"背景","bullets":["一"]},{"bullets":["二二"]},{"title":"成果","bullets":["三"]},{"bullets":["四四"]}]}}`}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 0 || len(result.Notes) != 2 || result.Notes[1] != "第 2、4 页没有标题，目录和导出的文件里没有它们的名字" {
		t.Fatalf("asked %d times, rounds %d, notes %v", writer.calls(), result.Rounds, result.Notes)
	}

	// Nor is one that drops the pages instead of titling them.
	service.Reset()
	writer = &scripted{answers: []string{someUntitled, `{"theme":"navy","changes":"精简了","deck":{"theme":"navy","slides":[{"title":"背景","bullets":["一"]},{"title":"成果","bullets":["三"]}]}}`}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 0 || len(result.Content.Deck.Slides) != 4 {
		t.Fatalf("asked %d times, rounds %d, %d slides", writer.calls(), result.Rounds, len(result.Content.Deck.Slides))
	}

	// On the free path a page section that has no title of its own is named by
	// its first heading; only one that says nothing at all is put to the model.
	service.Reset()
	bare := "<section class=\"page\" data-layout=\"bullets\"><h2>做法</h2><ul class=\"bullets\"><li>一</li></ul></section>\n--page--\n" +
		"<section class=\"page\" data-layout=\"bullets\"><ul class=\"bullets\"><li>二</li></ul></section>"
	writer = &scripted{answers: []string{bare, `{"theme":"navy","changes":"补了标题","slides":["<section class=\"page\" data-layout=\"bullets\" data-title=\"做法\"><h2>做法</h2><ul class=\"bullets\"><li>一</li></ul></section>","<section class=\"page\" data-layout=\"bullets\" data-title=\"下一步\"><ul class=\"bullets\"><li>二</li></ul></section>"]}`}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked, Path: PathFree})
	if err != nil {
		t.Fatalf("Generate on the free path: %v", err)
	}
	if writer.calls() != 2 || !strings.Contains(writer.said(2, 1), "第 2 页没有标题，请补上：每一页都要写 data-title") || strings.Contains(writer.said(2, 1), "第 1 页") {
		t.Fatalf("asked %d times, the revision asked: %s", writer.calls(), writer.said(2, 1))
	}
	if result.Rounds != 1 || len(result.Notes) != 0 || len(result.Content.Untitled()) != 0 {
		t.Fatalf("rounds %d, notes %v, pages without a title %v", result.Rounds, result.Notes, result.Content.Untitled())
	}

	// Text a caller already had is revised by no model, whatever the check
	// finds and however its pages are named.
	service.Reset()
	dense := clientsvctest.Pages(2)
	dense[1].Chars, dense[1].Density = 2000, 1.4
	service.Unhealthy(clientsvctest.HealthOf(clientsvc.KindDocument, dense), dense)
	result, err = generator(nil, nil, nil).Write(teamContext(t), Input{Text: "第一段正文。\n\n第二段正文。", Format: FormatPDF})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if result.Checkup.Problems() == 0 || len(result.Notes) != 0 {
		t.Fatalf("checkup %+v, notes %v", result.Checkup, result.Notes)
	}
}

// A page the document service itself failed on is not the model's to set
// right: it is delivered as it is, with the failure told, and no revision is
// asked for.
func TestAPageTheServiceFailedOnIsToldAndNotRevised(t *testing.T) {
	service := clientsvctest.Start(t)
	pages := clientsvctest.Pages(3)
	pages[1].File, pages[1].Error = nil, strPtr("net::ERR_TIMED_OUT")
	health := clientsvc.Health{Issues: []clientsvc.Issue{
		{Page: 2, Code: clientsvc.IssuePageFailed, Detail: "net::ERR_TIMED_OUT", Severity: clientsvc.SeverityError},
		{Page: 2, Code: clientsvc.IssueCaptureFailed, Detail: "net::ERR_TIMED_OUT", Severity: clientsvc.SeverityError},
		{Page: 0, Code: clientsvc.IssueTinyText, Detail: "text as small as 11px; the minimum is 14px", Severity: clientsvc.SeverityWarning},
		{Page: 0, Code: clientsvc.IssuePaginated, Detail: "the service split the document into 3 pages", Severity: clientsvc.SeverityInfo},
	}}
	service.Unhealthy(health, pages)
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt")}}
	result, err := generator(writer, writer, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 1 || result.Rounds != 0 {
		t.Fatalf("a revision was asked for a page the service failed on: %d calls", writer.calls())
	}
	if result.Checkup.OK || result.Checkup.Problems() != 0 || len(result.Checkup.Issues) != 3 {
		t.Fatalf("checkup %+v", result.Checkup)
	}
	// The page that has no picture keeps its place.
	if len(result.Pages) != 3 || len(result.Pages[1]) != 0 || len(result.Sizes) != 3 {
		t.Fatalf("pages %d (the second %d bytes), sizes %d", len(result.Pages), len(result.Pages[1]), len(result.Sizes))
	}
	if said := strings.Join(result.Checkup.Said(), "；"); said != "第 2 页：文档服务没能读取这一页；第 2 页：文档服务没能截下这一页的图；整个文档：有文字太小" {
		t.Fatalf("what is wrong with it, in words: %s", said)
	}
}

// The document service not being there is a clear failure. No document is
// made without it.
func TestAServiceThatIsNotThereIsAClearFailure(t *testing.T) {
	service := clientsvctest.Start(t)
	// The prompts were had; then the service goes away.
	if _, err := clientsvc.Default().PromptSets(t.Context()); err != nil {
		t.Fatalf("PromptSets: %v", err)
	}
	service.Down()
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	if !errors.Is(err, ErrServiceUnavailable) || result != nil {
		t.Fatalf("got %+v, %v", result, err)
	}
	if strings.Contains(err.Error(), service.URL()) || strings.Contains(err.Error(), service.Token()) {
		t.Fatalf("the failure names the service's address or secret: %v", err)
	}
	// What the service refuses for its own reasons is its refusal, not a
	// document and not a reason to ask the model again.
	service.Reset()
	service.Refuse("/v1/render", &clientsvc.Error{Status: 503, Code: "JOB_TIMEOUT", Message: "the job did not finish within 120000 ms"})
	writer = &scripted{answers: []string{fixture(t, "deck-fenced.txt")}}
	_, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked})
	var refusal *clientsvc.Error
	if !errors.As(err, &refusal) || refusal.Status != 503 || !errors.Is(err, clientsvc.ErrBusy) || writer.calls() != 1 {
		t.Fatalf("the service's own refusal: %v, the model was asked %d times", err, writer.calls())
	}
}

// What is asked for by name and cannot be made is refused before any model is
// asked.
func TestWhatCannotBeMadeIsRefusedBeforeAModelIsAsked(t *testing.T) {
	clientsvctest.Start(t)
	writer := &scripted{}
	var refusal *UnsupportedFormatError
	_, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked, Format: "csv"})
	if !errors.As(err, &refusal) || writer.calls() != 0 {
		t.Fatalf("a csv file: %+v, %v, the model was asked %d times", refusal, err, writer.calls())
	}
	_, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "做一份汇报", Format: "template"})
	if !errors.As(err, &refusal) || writer.calls() != 0 {
		t.Fatalf("a template through the pipeline: %+v, %v", refusal, err)
	}
	_, err = generator(writer, nil, nil).Generate(teamContext(t), Request{})
	if !errors.Is(err, ErrEmpty) || writer.calls() != 0 {
		t.Fatalf("nothing asked: %v", err)
	}
}

// A text format is the model's text written out as it wrote it: nothing is
// laid out, nothing is rendered, and no prompt set is needed.
func TestATextFormatIsTheModelsTextWrittenOut(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Down()
	writer := &scripted{answers: []string{"<think>想一想</think>\n```markdown\n# 总结\n\n**正文**\n\n```json\n{\"a\":1}\n```\n```"}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "把要点写成 Markdown", Format: "md"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if system := writer.said(1, 0); !strings.Contains(system, "Markdown 正文") || writer.said(1, 1) != "把要点写成 Markdown" {
		t.Fatalf("the prompts: %q, %q", writer.said(1, 0), writer.said(1, 1))
	}
	want := "# 总结\n\n**正文**\n\n```json\n{\"a\":1}\n```"
	if string(result.File) != want || result.Content.Path != PathText || result.Content.Format != FormatMarkdown || !result.Checkup.OK {
		t.Fatalf("file %q, content %+v", result.File, result.Content)
	}
	writer = &scripted{answers: []string{"<h1>页</h1><script>alert(1)</script>"}}
	result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一个网页", Format: "html", Style: "极简"})
	if err != nil || string(result.File) != "<h1>页</h1>" || writer.said(1, 1) != "写一个网页\n风格要求：极简。" {
		t.Fatalf("an HTML file: %q, %v, asked %q", result.File, err, writer.said(1, 1))
	}
}

// Text a caller already had is written up without a model, and without the
// prompts.
func TestCallersTextIsWrittenUpWithoutAModel(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{}
	result, err := generator(writer, nil, nil).Write(teamContext(t), Input{Text: "## 第一节\n\n正文一\n\n---\n\n## 第二节\n\n正文二\n\n---\n\n## 第三节\n\n正文三"})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if writer.calls() != 0 || result.Content.Path != PathMarkdown || result.Content.Kind != KindSlides || result.Content.Format != FormatPPTX {
		t.Fatalf("the model was asked %d times; content %+v", writer.calls(), result.Content)
	}
	if len(service.RequestsFor("/v1/sanitize")) != 1 || len(service.RequestsFor("/v1/render")) != 1 || len(service.RequestsFor("/v1/compose")) != 0 || len(service.RequestsFor("/v1/prompt-sets")) != 0 {
		t.Fatalf("requests %v", service.Requests())
	}
	// A text format is the caller's text as it is.
	result, err = generator(writer, nil, nil).Write(teamContext(t), Input{Text: "原文 <b>不动</b>", Format: "txt"})
	if err != nil || string(result.File) != "原文 <b>不动</b>" || result.Content.Path != PathText {
		t.Fatalf("a text file: %q, %v", result.File, err)
	}
	if _, err := generator(writer, nil, nil).Write(teamContext(t), Input{Text: "  "}); !errors.Is(err, ErrEmpty) {
		t.Fatalf("blank text: %v", err)
	}
}

// A model that cannot write enough for a document is refused before it is
// asked, and so is a document too long for the model to read back.
func TestAModelThatCannotHoldADocumentIsRefused(t *testing.T) {
	clientsvctest.Start(t)
	writer := &scripted{info: &models.ModelInfo{MaxOutput: 100}, answers: []string{"x"}}
	if _, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked}); err == nil || writer.calls() != 0 {
		t.Fatalf("a model with no room to write: %v, asked %d times", err, writer.calls())
	}
	writer = &scripted{info: &models.ModelInfo{ContextLength: 50}, answers: []string{"x"}}
	if _, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: whatWasAsked}); !errors.Is(err, ErrTooLong) || writer.calls() != 0 {
		t.Fatalf("a model with no room to read: %v", err)
	}
}

// What the user rejected before is told to the model before it writes.
func TestWhatTheUserRejectedIsToldToTheModel(t *testing.T) {
	clientsvctest.Start(t)
	memory := &fakeMemory{rejected: []Rejection{{Direction: "深蓝商务（navy）", Reason: "太素"}, {Direction: "深色科技（dark）", Reason: "太暗"}}}
	writer := &scripted{answers: []string{fixture(t, "deck-fenced.txt")}}
	if _, err := generator(writer, nil, memory).Generate(teamContext(t), Request{Text: whatWasAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	system := writer.said(1, 0)
	if !strings.HasSuffix(system, rejectedDirection+"\n- 深蓝商务（navy）：太素\n- 深色科技（dark）：太暗") || !strings.HasPrefix(system, saidOf(served(t, PathTemplate, KindSlides), "system")) {
		t.Fatalf("the model was not told what the user rejected: %q", system)
	}
}

// A conversation where the user says only that the document is not good: each
// round comes back with what was changed and tags to click, the critique is
// asked of the pages, the style is changed, and what was rejected is kept.
func TestSayingOnlyThatItIsNotGoodGetsChangesAndTags(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Report(tooDense())
	writer := &scripted{answers: []string{
		fixture(t, "deck-fenced.txt"),
		fixture(t, "revise-wrong-closer.txt"),
		`{"question":{"a":"改成深色科技风，图表为主","b":"保持浅色，只精简文字","why":"用户没有说清是风格还是内容的问题"}}`,
		`{"changes":"第三页精简","pages":[{"page":3,"slide":{"title":"试点核心成果","stats":[{"value":"8分钟","label":"查找耗时"}]}}]}`,
	}}
	critic := &scripted{answers: []string{fixture(t, "revise-critique.json"), `{"direction":"留白过多，建议增加图表","issues":[{"slide":2,"problem":"太空","fix":"加一张图"}]}`}}
	memory := &fakeMemory{}
	g := generator(writer, critic, memory)
	// No time for the system to revise on its own: this is the user's round.
	g.Budget = time.Nanosecond
	request := Request{Text: whatWasAsked}
	first, err := g.Generate(teamContext(t), request)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if labels := tagsOf(first); strings.Join(labels, ",") != "文字太多,排版太挤,换个风格" {
		t.Fatalf("the first version's tags %v", labels)
	}

	// Round one: "不好看".
	second, err := g.Revise(teamContext(t), first, request, "不好看")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 2 || critic.calls() != 1 {
		t.Fatalf("writer asked %d times, critic %d times", writer.calls(), critic.calls())
	}
	if said := critic.content(1, 0)[0].(map[string]any)["text"].(string); !strings.Contains(said, "用户看完后只说了一句：“不好看”没有说明具体哪里不好。") {
		t.Fatalf("the critic was not told what the user said: %s", said)
	}
	if system := writer.said(2, 0); !strings.Contains(system, vagueRule) || !strings.Contains(system, questionRule) || strings.Contains(system, "data-theme") {
		t.Fatalf("a vague feedback did not have the style changed: %s", system)
	}
	if user := writer.said(2, 1); !strings.Contains(user, "设计评审意见：整体改为") || !strings.Contains(user, "不好看") {
		t.Fatalf("the model was not shown the critique and the feedback: %s", user)
	}
	if len(second.Changes) != 6 || second.Changes[0].What == "" || second.Content.Theme != "fresh" || second.Question != nil {
		t.Fatalf("changes %+v, theme %q, question %+v", second.Changes, second.Content.Theme, second.Question)
	}
	if labels := tagsOf(second); strings.Join(labels, ",") != "换个风格" {
		t.Fatalf("the second version's tags %v", labels)
	}
	if len(memory.rejected) != 1 || memory.rejected[0].Direction != "深蓝商务（navy）" || memory.rejected[0].Reason != "不好看" {
		t.Fatalf("what was rejected was not kept: %+v", memory.rejected)
	}

	// Round two: still not good. The model asks which way to go, and the
	// document stays as it is until the user says.
	third, err := g.Revise(teamContext(t), second, request, "还是不满意")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if critic.calls() != 2 || writer.calls() != 3 {
		t.Fatalf("writer asked %d times, critic %d times", writer.calls(), critic.calls())
	}
	if third.Question == nil || third.Question.A == "" || third.Question.B == "" || third.Question.Why == "" {
		t.Fatalf("no question was asked: %+v", third.Question)
	}
	if string(third.File) != string(second.File) || third.Content.Theme != "fresh" || len(third.Changes) != 0 {
		t.Fatalf("a question made a new version: theme %q, changes %+v", third.Content.Theme, third.Changes)
	}
	if labels := tagsOf(third); strings.Join(labels, ",") != "按专家意见改,换个风格" {
		t.Fatalf("the tags with a question %v", labels)
	}
	if third.Tags[0].Feedback != "按设计评审的意见改：留白过多，建议增加图表" {
		t.Fatalf("the tag does not carry the critique: %+v", third.Tags[0])
	}
	if len(memory.rejected) != 2 || memory.rejected[1].Direction != "浅色清新（fresh）" || memory.rejected[1].Reason != "还是不满意" {
		t.Fatalf("what was rejected was not kept: %+v", memory.rejected)
	}

	// Round three: the user says what is wrong. No model looks at the pages,
	// the style stays, and only the page named is replaced.
	fourth, err := g.Revise(teamContext(t), third, request, "第三页文字太多，精简一下")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if critic.calls() != 2 || writer.calls() != 4 {
		t.Fatalf("writer asked %d times, critic %d times", writer.calls(), critic.calls())
	}
	if system := writer.said(4, 0); strings.Contains(system, vagueRule) || !strings.Contains(system, preciseRule) {
		t.Fatalf("a specific feedback had the style changed: %s", system)
	}
	if !strings.Contains(writer.said(4, 1), "第三页文字太多，精简一下") {
		t.Fatalf("the feedback was not passed on: %s", writer.said(4, 1))
	}
	if fourth.Content.Theme != "fresh" || fourth.Content.Count() != 10 || fourth.Content.Deck.Slides[2].Stats == nil || fourth.Content.Deck.Slides[1].Title != "试点背景与目标" {
		t.Fatalf("the named page was not the only one replaced: %+v", fourth.Content.Deck.Slides[1:3])
	}
	if len(fourth.Changes) != 1 || fourth.Changes[0].What != "第三页精简" || len(memory.rejected) != 2 {
		t.Fatalf("changes %+v, rejected %+v: a feedback about the words is not a rejected look", fourth.Changes, memory.rejected)
	}

	// Text the caller already had is not revised by a model.
	_, err = g.Revise(teamContext(t), &Result{Content: &Content{Path: PathText, Format: FormatTXT}}, request, "不好看")
	if !errors.Is(err, ErrNotReviseable) || writer.calls() != 4 {
		t.Fatalf("a text file was revised: %v", err)
	}
}

// A page set the model wrote is revised the way it was written: a page comes
// back as the page section in its place, with what it says of itself, and a
// revision that names another theme puts every page in it.
func TestAFreeDeckIsRevisedPageByPage(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{answers: []string{
		`{"changes":"第二页换成了图表","pages":[{"page":2,"html":"<section class=\"page\" data-theme=\"navy\" data-layout=\"chart\" data-title=\"趋势\">趋势</section>"}]}`,
		`{"theme":"dark","changes":"换成深色科技风","slides":["<section class=\"page cover\" data-theme=\"dark\" data-layout=\"cover\" data-title=\"标题\">标题</section>","<section class=\"page\" data-theme=\"dark\" data-layout=\"chart\" data-title=\"趋势\">趋势</section>"]}`,
	}}
	g := generator(writer, nil, nil)
	// No time for the system to revise on its own: these are the user's rounds.
	g.Budget = time.Nanosecond
	request := Request{Text: whatWasAsked, Path: PathFree}
	first := &Result{Content: &Content{Path: PathFree, Kind: KindSlides, Format: FormatPPTX, Theme: "navy", Pages: []Page{
		{Cover: true, Layout: LayoutCover, Theme: "navy", Title: "封面", HTML: "<h1>标题</h1>"},
		{Layout: LayoutBullets, Theme: "navy", Title: "第二页", HTML: "<h2>第二页</h2><ul class=\"bullets\"><li>很长的要点，文字太多，需要精简一些才好看</li></ul>"},
		{Layout: LayoutStats, Theme: "navy", Title: "第三页", HTML: "<h2>第三页</h2>"},
	}}, Checkup: Checkup{OK: true}}

	// The model is told to answer with the page sections it learned to write.
	second, err := g.Revise(teamContext(t), first, request, "第二页换成图表")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	system := writer.said(1, 0)
	if !strings.HasPrefix(system, saidOf(served(t, PathFree, KindSlides), "system")+revisionOpening) || !strings.Contains(system, `"slides":["一个完整的 <section class=\"page\" …>…</section>",...每页一个...]`) || strings.Contains(system, vagueRule) {
		t.Fatalf("the free path's revision prompt: %s", system)
	}
	if user := writer.said(1, 1); !strings.HasPrefix(user, `原稿：[{"layout":"cover","theme":"navy","title":"封面","cover":true,`) {
		t.Fatalf("the model was not shown the pages as it wrote them: %s", user)
	}
	// Only the second page is replaced, and the look stays.
	pages := second.Content.Pages
	if len(pages) != 3 || pages[0].HTML != "<h1>标题</h1>" || pages[1].Layout != LayoutChart || pages[1].Title != "趋势" || pages[1].HTML != "趋势" || pages[1].Theme != "navy" || pages[2].Layout != LayoutStats || second.Content.Theme != "navy" || len(second.Changes) != 1 {
		t.Fatalf("pages %+v, theme %q, changes %+v", pages, second.Content.Theme, second.Changes)
	}

	// A revision after "不好看" is asked for another theme on every page, and
	// a theme it names is the look of the whole document.
	third, err := g.Revise(teamContext(t), second, request, "不好看")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if system := writer.said(2, 0); !strings.Contains(system, vagueRule+"每页开头的 data-theme 都要改成新的 theme。") {
		t.Fatalf("a vague feedback on the free path: %s", system)
	}
	if third.Content.Theme != "dark" || len(third.Content.Pages) != 2 || len(service.RequestsFor("/v1/sanitize")) != 2 {
		t.Fatalf("theme %q, %d pages, %d sanitizes", third.Content.Theme, len(third.Content.Pages), len(service.RequestsFor("/v1/sanitize")))
	}
	for _, page := range third.Content.Pages {
		if page.Theme != "dark" {
			t.Fatalf("a page kept the theme the user rejected: %+v", page)
		}
	}
	markup, _ := service.RequestsFor("/v1/sanitize")[1].JSON(t)["html"].(string)
	for _, want := range []string{`<html lang="zh-CN" data-kind="slides" data-theme="dark" data-title="标题">`, `<section class="page cover" data-layout="cover" data-theme="dark" data-title="标题">`} {
		if !strings.Contains(markup, want) {
			t.Fatalf("what was sent to be sanitized lacks %q: %s", want, markup)
		}
	}
}

// What the document service says it did to markup is said in a note, in
// words: the pages dropped for being blank, what else it took out, and what
// it closed.
func TestWhatTheServiceTookOutOfMarkupIsSaid(t *testing.T) {
	notes := sanitizeNotes(&clientsvc.SanitizeResult{
		Removed: []clientsvc.Removal{
			{Page: 0, What: "blank-page", Count: 2},
			{Page: 3, What: "tag:script", Count: 1},
			{Page: 3, What: "attr:onclick", Count: 2},
			{Page: 0, What: "content-outside-pages", Count: 4},
			{Page: 5, What: "url:src", Count: 0},
		},
		Repaired: []clientsvc.Removal{{Page: 2, What: "closed:div", Count: 3}, {Page: 4, What: "stray-end:span", Count: 1}},
	})
	want := []string{
		"有 2 页是空页，已丢弃",
		"文档服务清理了页面里不允许的内容：第 3 页去掉 tag:script（1 处）；第 3 页去掉 attr:onclick（2 处）；整个文档去掉 content-outside-pages（4 处）",
		"文档服务修补了 4 处没有闭合或多出来的标签",
	}
	if strings.Join(notes, "\n") != strings.Join(want, "\n") {
		t.Fatalf("notes:\n got %q\nwant %q", notes, want)
	}
	// A long list is cut short, and a clean markup says nothing.
	many := &clientsvc.SanitizeResult{}
	for i := 1; i <= mostSaid+2; i++ {
		many.Removed = append(many.Removed, clientsvc.Removal{Page: i, What: "class:x", Count: 1})
	}
	if said := sanitizeNotes(many); len(said) != 1 || !strings.HasSuffix(said[0], "等 "+strconv.Itoa(mostSaid+2)+" 项") || strings.Count(said[0], "class:x") != mostSaid {
		t.Fatalf("a long list: %v", said)
	}
	if said := sanitizeNotes(&clientsvc.SanitizeResult{}); len(said) != 0 {
		t.Fatalf("a clean markup: %v", said)
	}
}

func strPtr(s string) *string { return &s }
