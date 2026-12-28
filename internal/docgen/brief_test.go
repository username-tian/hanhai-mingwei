package docgen

import (
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
)

// What a request asks of a document, read off the user's own words, and what
// is done about it: planned page by page, held against the count when it is
// made, and restyled without a word of it changing.

func TestAPageCountIsReadWithHowStrictlyItIsMeant(t *testing.T) {
	for wanted, read := range map[string]struct {
		pages int
		rule  pagesRule
	}{
		"请做10页PPT，总页数不要超过11页":       {10, pagesExact},
		"做十页汇报，最多11页":               {10, pagesExact},
		"做一份10页的PPT":                {10, pagesExact},
		"生成一份《年度经营分析》10页PPT，包含项目背景": {10, pagesExact},
		"做一份十页的PPT":                 {10, pagesExact},
		"十五页讲清楚":                    {15, pagesExact},
		"做一份二十页的汇报":                 {20, pagesExact},
		"10页左右":                     {10, pagesAbout},
		"做一份二十页左右的幻灯片":              {20, pagesAbout},
		"大约 12 页":                   {12, pagesAbout},
		"至少10页":                     {10, pagesLeast},
		"10页以上":                     {10, pagesLeast},
		"不少于8页":                     {8, pagesLeast},
		"不超过10页":                    {10, pagesMost},
		"10页以内":                     {10, pagesMost},
		"不要超过10页":                   {10, pagesMost},
		"控制在12页以内":                  {12, pagesMost},
		"把第3页的内容展开":                 {0, pagesExact},
		"第二页再详细一点":                  {0, pagesExact},
		"写一份每段不超过200字的报告":           {0, pagesExact},
		"数十页就好":                     {0, pagesExact},
		"十几页":                       {0, pagesExact},
		"共两百页":                      {0, pagesExact},
		"做一份汇报":                     {0, pagesExact},
		"做一份slides，约 20 pages 的材料":  {0, pagesExact},
	} {
		pages, rule := pageCountOf(wanted)
		if pages != read.pages || rule != read.rule {
			t.Errorf("%q: read as %d pages asked %s, want %d %s", wanted, pages, rule, read.pages, read.rule)
		}
		if asked := askedPages(wanted); asked != read.pages {
			t.Errorf("%q: %d pages asked for, want %d", wanted, asked, read.pages)
		}
	}
}

// A request an assistant restated carries the user's words after them: the
// user's words decide where the two differ, and the model is shown the user's
// first.
func TestTheUsersOwnWordsDecideWhereARestatementDiffers(t *testing.T) {
	const restated = "做一份十页的知识库汇报PPT，不要封面和目录，风格活泼一些"
	const original = "做一份12页的知识库汇报PPT，不要封面"
	b := briefOf(Request{Text: restated + "\n\n" + spokenMark + original})
	if b.original != original || b.restated != restated {
		t.Fatalf("the request was split into %q and %q", b.original, b.restated)
	}
	// The count is the user's, and so is what is said of a cover; what only the
	// restatement said of a table of contents is not the user's word.
	if b.pages != 12 || b.rule != pagesExact || b.cover == nil || *b.cover || b.toc != nil {
		t.Fatalf("the brief: %d pages %s, cover %v, contents %v", b.pages, b.rule, b.cover, b.toc)
	}
	set := clientsvc.PromptSet{Messages: []clientsvc.PromptMessage{{Role: "user", Content: "请做一份关于“{{topic}}”的演示文稿，共 {{pages}} 页。{{requirements}}"}}}
	_, user := generationMessages(set, Request{Text: restated + "\n\n" + spokenMark + original}, KindSlides, nil)
	want := "请做一份关于“" + original + restatedMark + restated + "”的演示文稿，共 12 页。"
	if user != want {
		t.Fatalf("the user message:\n got %q\nwant %q", user, want)
	}
	// What the user said not to put in is said to the model again, as a requirement.
	made, err := plan(Request{Text: "做一份10页的PPT，不要流程图和架构图，不要封面", Format: FormatPPTX})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if made.Cover == nil || *made.Cover || made.Pages != 10 || !made.asked.refuses(LayoutProcess) || !made.asked.refuses(LayoutArchitecture) || made.asked.refuses(LayoutTable) {
		t.Fatalf("what was planned: cover %v, %d pages, not wanted %v", made.Cover, made.Pages, made.asked.notWanted)
	}
	_, user = generationMessages(set, Request{Text: "做一份10页的PPT，不要流程图和架构图", Path: PathFree}, KindSlides, nil)
	if !strings.HasSuffix(user, "用户明确不要：流程图、架构图，文档里不要出现。") {
		t.Fatalf("what the user said not to put in was not said: %q", user)
	}
	// A word that merely looks like one of refusal is not one.
	if not := notWantedOf("分别用表格和图展示各季度数据"); len(not) != 0 {
		t.Fatalf("分别 was read as a refusal: %v", not)
	}
}

// A notice, an application or minutes opens on its own first page: no cover
// is made before it and no table of contents. Any other document keeps both,
// as the document service lays it out.
func TestAnOfficialPaperOpensOnItsOwnFirstPage(t *testing.T) {
	notice, err := plan(Request{Text: "写一份关于调整作息时间的通知", Format: FormatDOCX})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if notice.Cover == nil || *notice.Cover || notice.TOC == nil || *notice.TOC {
		t.Fatalf("a notice was planned with a cover %v and a table of contents %v", notice.Cover, notice.TOC)
	}
	report, err := plan(Request{Text: "写一份试点总结 Word 文档", Format: FormatDOCX})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if report.Cover != nil || report.TOC != nil {
		t.Fatalf("a report was planned with a cover %v and a table of contents %v", report.Cover, report.TOC)
	}
	// What the caller said is the caller's.
	said := true
	kept, err := plan(Request{Text: "写一份通知", Format: FormatDOCX, Cover: &said})
	if err != nil || kept.Cover == nil || !*kept.Cover {
		t.Fatalf("a cover the caller asked for: %v, %v", kept.Cover, err)
	}
}

// A colour a request names the document by is the document's own, in place of
// its theme's; a theme named stays the theme it is.
func TestAColourNamedIsTheDocumentsOwn(t *testing.T) {
	green, err := plan(Request{Text: "做一份绿色环保行动方案的PPT", Format: FormatPPTX})
	if err != nil || green.Look == nil || green.Look.Brand == nil || green.Look.Brand.Primary != "#0F766E" {
		t.Fatalf("a green deck was planned %v, %v", green.Look, err)
	}
	plain, err := plan(Request{Text: "做一份企业知识库试点总结的PPT", Format: FormatPPTX, Style: "商务"})
	if err != nil || plain.Look != nil || plain.style() != nil {
		t.Fatalf("a deck that names no colour was given a look: %v, %v", plain.Look, plain.style())
	}
	// A theme the request names in words is that theme, as before. The themes
	// are the service's own, as it says of itself before anything is laid out.
	dark, err := plan(Request{Text: "做一份企业知识库试点总结的PPT", Format: FormatPPTX, Style: "dark"})
	if err != nil || asServed(dark).style() == nil || asServed(dark).style().Theme != "dark" {
		t.Fatalf("a theme the request named: %v, %v", dark.style(), err)
	}
}

// The few documents whose whole point is how they look are designed page by
// page by the model, where the caller left the path open and no number of
// pages was asked for. Every other document the system lays out.
func TestThePathIsChosenAsTheDocumentCallsForIt(t *testing.T) {
	for wanted, path := range map[string]Path{
		"做一场产品发布会的演示文稿":           PathFree,
		"做一份产品宣传册":                PathFree,
		"做一场产品发布会，正好10页":          PathTemplate,
		"做一份发布会之后的工作汇报 PPT，10页左右": PathTemplate,
	} {
		if outline, err := OutlineOf(Request{Text: wanted, Format: FormatPPTX}); err != nil || outline.Path != path {
			t.Errorf("%q: made on the %q path, %v; want %q", wanted, outline.Path, err, path)
		}
	}
	if outline, err := OutlineOf(Request{Text: "写一份发布会的申请", Format: FormatDOCX}); err != nil || outline.Path != PathTemplate {
		t.Errorf("a document is laid out by the system: %q, %v", outline.Path, err)
	}
}

// A deck asked for exactly a number of pages that the model could not bring
// to it is delivered with what is wrong: it does not pass the check, and the
// count it has is said.
func TestADeckThatIsNotTheCountAskedForIsNotDeliveredAsIfNothingWereWrong(t *testing.T) {
	const asked = "生成一份《企业AI知识库与智能办公解决方案》10页PPT。"
	clientsvctest.Start(t)
	writer := &scripted{plans: []string{
		// A plan of another number of pages than was asked for is asked for
		// again; so is one with no cover to open it, and the third answer is
		// no plan at all.
		`{"pages":[{"title":"企业AI知识库与智能办公解决方案","layout":"cover","point":"封面"},{"title":"项目背景","layout":"bullets","point":"背景"}]}`,
		`{"pages":[` + strings.TrimSuffix(strings.Repeat(`{"title":"一页","layout":"bullets","point":"要点"},`, 10), ",") + `]}`,
		"做不了计划。",
	}, answers: []string{
		`{"theme":"navy","slides":[{"title":"项目背景","lead":"知识和经验散落在各处"},{"title":"现有痛点","bullets":["找一份资料要问好几个人"]}]}`,
	}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: asked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 5 {
		t.Fatalf("the model was asked %d times, want three tries at a plan, the deck and one revision", writer.calls())
	}
	if again := writer.lastSaid(2); !strings.Contains(again, "the plan has 2 pages and the document was asked for 正好 10 页") {
		t.Errorf("the plan was not asked for again with what was wrong: %s", again)
	}
	if result.Content.Count() != 2 || result.Checkup.OK || result.Checkup.CountOff != -8 || result.Checkup.PagesAsked != 10 || result.Checkup.PagesRule != "exact" {
		t.Fatalf("the deck of %d pages was delivered as %+v", result.Content.Count(), result.Checkup)
	}
	notes := strings.Join(result.Notes, "\n")
	if !strings.Contains(notes, "页数不符合要求：要求正好 10 页，成品是 2 页") || !strings.Contains(notes, "自检后没有改出可用的版本") {
		t.Errorf("what is wrong was not said: %v", result.Notes)
	}
	// No plan was had: that is said as it is, and the deck is not passed off as planned.
	if !strings.Contains(notes, "逐页计划没有做成：模型没有给出符合页数要求的计划，这一版是按页数要求直接写的，没有按计划生成") || strings.Contains(notes, "按逐页计划") {
		t.Errorf("that no plan was made was not said: %v", result.Notes)
	}
	if said := strings.Join(result.Checkup.Said(), "；"); said != "页数不符合要求：要求正好 10 页，成品是 2 页" {
		t.Errorf("what is wrong with it, in words: %s", said)
	}
	if labels := tagsOf(result); strings.Join(labels, ",") != "调整页数,换个风格" {
		t.Errorf("tags %v", labels)
	}
}

// A text document is counted as the document service prints it. One asked
// for exactly a number of pages is held to that number page for page: the
// service is asked to set the size of its type to it, what is printed longer
// is revised towards it, and a page over is still said of what is delivered.
// A page or two is no tolerance.
func TestADocumentIsHeldAgainstThePagesItPrintsAs(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	service.Report(clientsvctest.Pages(9))
	service.Report(clientsvctest.Pages(6))
	writer := &scripted{answers: []string{
		`{"title":"试点总结报告","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文"}]}`,
		`{"changes":"精简了篇幅","document":{"title":"试点总结报告","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文"}]}}`,
	}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份正好 5 页的试点总结报告", Format: FormatDOCX})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// The model was asked for the document, for a revision towards the count,
	// and then for another: six pages is a page over five.
	if writer.calls() != 3 {
		t.Fatalf("the model was asked %d times, want the document and two revisions towards the count", writer.calls())
	}
	if said := writer.said(2, 1); !strings.Contains(said, "要求正好 5 页，A4 排版后有 9 页，多出 4 页") {
		t.Errorf("the revision was not asked for the count: %s", said)
	}
	// The revision came closer and is kept; it is not the count, and does not pass.
	if result.Rounds != 1 || result.Checkup.OK || result.Checkup.CountOff != 1 || result.Checkup.PagesAsked != 5 || result.Checkup.PagesRule != "exact" || result.Checkup.Pages != 6 {
		t.Fatalf("rounds %d, checkup %+v", result.Rounds, result.Checkup)
	}
	if said := strings.Join(result.Checkup.Said(), "；"); said != "页数不符合要求：要求正好 5 页，成品是 6 页" {
		t.Errorf("what is wrong with it, in words: %s", said)
	}
	if notes := strings.Join(result.Notes, "\n"); !strings.Contains(notes, "页数不符合要求：要求正好 5 页，成品是 6 页（A4 排版后）") {
		t.Errorf("what is wrong was not said: %v", result.Notes)
	}
	// Every time it was printed, the service was asked to print it as exactly
	// the count: the pages are cut by printing, and the size of the type is
	// what brings them to a number.
	for i, rendered := range service.RequestsFor("/v1/render") {
		if fitted, _ := rendered.JSON(t)["fit_pages"].(float64); fitted != 5 {
			t.Errorf("render %d was asked to fit %v pages, want the 5 the request asked for exactly", i+1, fitted)
		}
	}
}

func TestFeedbackKeepsRequestedTotalAndUpperBound(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
		rule pagesRule
	}{
		{"不要超过10页", 10, pagesMost},
		{"别超过10页", 10, pagesMost},
		{"压缩到10页，不要超过11页", 10, pagesExact},
		{"扩到10页左右", 10, pagesAbout},
		{"页数改成10，最多11页", 10, pagesExact},
	} {
		if got, rule, ok := feedbackCount(tc.text); !ok || got != tc.want || rule != tc.rule {
			t.Errorf("%q: got %d %s, want %d %s", tc.text, got, rule, tc.want, tc.rule)
		}
	}
}
