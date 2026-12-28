package docgen

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/entity/models"
)

// What a request asks is read off the user's own words, in the field of their
// own or behind the old mark; a count of pages is held to however strictly it
// was meant, on a document being made and on a revision that names one; and a
// document the system lays out is planned before it is written.

// The user's own words are a field of their own. Where a caller has them apart
// from what an assistant made of them, they are handed in UserText and what
// was made of them in Text: the brief reads the same of either way, the user's
// words name the file before the assistant's reading does, and a caller that
// still joins the two in Text behind the mark is read as it was. A revision
// is told of them the same way.
func TestTheUsersOwnWordsAreAFieldOfTheirOwn(t *testing.T) {
	const restated = "做一份十页的知识库汇报PPT，不要封面和目录，风格活泼一些"
	const original = "做一份12页的知识库汇报PPT，不要封面"
	joined := Request{Text: restated + "\n\n" + spokenMark + original}
	apart := Request{UserText: original, Text: restated}
	a, b := briefOf(joined), briefOf(apart)
	if a.original != b.original || a.restated != b.restated || a.pages != b.pages || a.rule != b.rule || *a.cover != *b.cover || a.toc != b.toc || a.wording() != b.wording() {
		t.Fatalf("the same request read two ways:\n joined %+v\n apart  %+v", a, b)
	}
	set := clientsvc.PromptSet{Messages: []clientsvc.PromptMessage{{Role: "user", Content: "请做一份关于“{{topic}}”的演示文稿，共 {{pages}} 页。{{requirements}}"}}}
	_, joinedUser := generationMessages(set, joined, KindSlides, nil)
	_, apartUser := generationMessages(set, apart, KindSlides, nil)
	if joinedUser != apartUser || !strings.Contains(apartUser, "共 12 页") {
		t.Fatalf("the model is told different things of the same request:\n joined %q\n apart  %q", joinedUser, apartUser)
	}
	// Both ways at once: what stands before the mark in Text is the assistant's reading, and the words after it are UserText's to say.
	if both := briefOf(Request{UserText: original, Text: joined.Text}); both.original != original || both.restated != restated {
		t.Fatalf("both ways at once were read as %q and %q", both.original, both.restated)
	}
	// The same words in both fields are said once, and the user's words alone are a request.
	if same := briefOf(Request{UserText: original, Text: original}); same.restated != "" || same.wording() != original {
		t.Fatalf("the same words said twice: %q and %q", same.original, same.restated)
	}
	if err := Check(Request{UserText: original}); err != nil {
		t.Fatalf("the user's words alone: %v", err)
	}
	if err := Check(Request{Text: "\n\n" + spokenMark}); !errors.Is(err, ErrEmpty) {
		t.Fatalf("a mark and nothing else: %v", err)
	}
	// The user's words name the file, and choose the path; what an assistant
	// made of them does so only where the user said nothing.
	if outline, err := OutlineOf(Request{UserText: "做一份知识库试点的汇报", Text: "写成一份 Word 文档"}); err != nil || outline.Format != FormatDOCX {
		t.Fatalf("a format only the assistant named: %+v, %v", outline, err)
	}
	if outline, err := OutlineOf(Request{UserText: "做一份知识库试点汇报的 Word 文档", Text: "做一份汇报 PPT"}); err != nil || outline.Format != FormatDOCX {
		t.Fatalf("the user's format gave way to the assistant's: %+v, %v", outline, err)
	}
	var refusal *UnsupportedFormatError
	if _, err := OutlineOf(Request{UserText: "整理成一份csv", Text: "做成 Excel 表格"}); !errors.As(err, &refusal) {
		t.Fatalf("what the user asked for by name and cannot be made: %+v, %v", refusal, err)
	}
	if outline, err := OutlineOf(Request{UserText: "做一场产品发布会的演示文稿", Text: "做一份发布会PPT，10页"}); err != nil || outline.Path != PathFree {
		t.Fatalf("the user's words did not choose the path: %+v, %v", outline, err)
	}

	clientsvctest.Start(t)
	// A revision shows a model that reads the pages the user's words first.
	critic := &scripted{answers: []string{fixture(t, "revise-critique.json")}}
	writer := &scripted{answers: []string{revisedDeck(10)}}
	first := &Result{Content: deckContent(t, 10), Pages: [][]byte{[]byte("a page")}, Checkup: Checkup{OK: true}}
	if _, err := generator(writer, critic, nil).Revise(teamContext(t), first, apart, "不好看"); err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if critic.calls() != 1 {
		t.Fatalf("the critic was asked %d times", critic.calls())
	}
	if said := critic.content(1, 0)[0].(map[string]any)["text"].(string); !strings.Contains(said, "这是为用户做的“"+original+restatedMark+restated+"”的页面截图") {
		t.Fatalf("what the critic was shown: %s", said)
	}
}

// writtenDeck is a deck a model writes of count slides, in the shape a first
// answer has: a cover and lists.
func writtenDeck(count int) string {
	var slides []string
	for i := 1; i <= count; i++ {
		slide := `{"title":"第` + strconv.Itoa(i) + `页","bullets":["这一页的要点"]}`
		if i == 1 {
			slide = `{"layout":"cover","title":"企业知识库试点汇报"}`
		}
		slides = append(slides, slide)
	}
	return `{"theme":"navy","slides":[` + strings.Join(slides, ",") + `]}`
}

// revisedDeck is writtenDeck in the shape a revision answers in.
func revisedDeck(count int) string {
	return `{"changes":"改了一版","deck":` + writtenDeck(count) + `}`
}

// deckContent is writtenDeck as content.
func deckContent(t *testing.T, count int) *Content {
	t.Helper()
	spec, err := Prepare(Input{Text: writtenDeck(count), Kind: KindSlides, Format: FormatPPTX})
	if err != nil || spec.Content.Deck == nil || spec.Content.Count() != count {
		t.Fatalf("the deck of %d slides could not be read: %v", count, err)
	}
	return &spec.Content
}

func TestACountIsMetAsItWasMeant(t *testing.T) {
	for _, tc := range []struct {
		rule  pagesRule
		asked int
		has   int
		off   int
	}{
		{pagesExact, 5, 4, -1}, {pagesExact, 5, 5, 0}, {pagesExact, 5, 6, 1},
		{pagesAbout, 5, 3, -2}, {pagesAbout, 5, 4, 0}, {pagesAbout, 5, 5, 0}, {pagesAbout, 5, 6, 0}, {pagesAbout, 5, 7, 2},
		{pagesAbout, 15, 12, -3}, {pagesAbout, 15, 13, 0}, {pagesAbout, 15, 17, 0}, {pagesAbout, 15, 18, 3},
		{pagesLeast, 5, 4, -1}, {pagesLeast, 5, 5, 0}, {pagesLeast, 5, 9, 0},
		{pagesMost, 5, 3, 0}, {pagesMost, 5, 5, 0}, {pagesMost, 5, 6, 1},
	} {
		if off := tc.rule.off(tc.asked, tc.has); off != tc.off {
			t.Errorf("%s %d, with %d pages: off by %d, want %d", tc.rule, tc.asked, tc.has, off, tc.off)
		}
	}
	// How the user is told what was asked.
	for rule, said := range map[pagesRule]string{pagesExact: "正好 5 页", pagesAbout: "5 页左右（4 到 6 页）", pagesLeast: "至少 5 页", pagesMost: "不超过 5 页"} {
		if got := rule.askedSaid(5); got != said {
			t.Errorf("%s is said as %q, want %q", rule, got, said)
		}
	}
	// What "左右" allows grows with the count, and is never less than a page.
	if aboutSlack(4) != 1 || aboutSlack(10) != 1 || aboutSlack(15) != 2 || aboutSlack(25) != 3 || aboutSlack(60) != 6 {
		t.Fatalf("what 左右 allows: %d %d %d %d %d", aboutSlack(4), aboutSlack(10), aboutSlack(15), aboutSlack(25), aboutSlack(60))
	}
}

// What a user says against a version of the number of pages. A number of
// pages said in passing is a page's own, not the document's count.
func TestWhatAFeedbackSaysOfThePageCountIsReadAsLittleAsThat(t *testing.T) {
	current := 10
	for feedback, want := range map[string]struct {
		pages int
		rule  pagesRule
		said  bool
		kept  bool
	}{
		// What the document is brought to.
		"扩到15页":         {15, pagesExact, true, false},
		"内容再充实一些，扩到15页": {15, pagesExact, true, false},
		"压缩到8页左右":       {8, pagesAbout, true, false},
		"改成12页":         {12, pagesExact, true, false},
		"总共12页左右":       {12, pagesAbout, true, false},
		"页数改成7":         {7, pagesExact, true, false},
		"至多15页":         {15, pagesMost, true, false},
		"至少15页才够":       {15, pagesLeast, true, false},
		"不超过8页":         {8, pagesMost, true, false},
		// By how many pages it changes.
		"加两页":         {12, pagesExact, true, false},
		"再加三页":        {13, pagesExact, true, false},
		"删掉两页":        {8, pagesExact, true, false},
		"减少三页":        {7, pagesExact, true, false},
		"两页并成一页":      {9, pagesExact, true, false},
		"把第3、4页合并成一页": {9, pagesExact, true, false},
		"扩到15页，再加两页":  {15, pagesExact, true, false},
		// A page's own number, a limit on a part, a change asked not to be made.
		"第三页文字太多，精简一下":  {0, pagesExact, false, false},
		"有一页是空页，删掉":     {0, pagesExact, false, false},
		"前3页内容重复":       {0, pagesExact, false, false},
		"最后两页是空的":       {0, pagesExact, false, false},
		"每章不超过10页":      {0, pagesExact, false, false},
		"把第3页改成两页":      {0, pagesExact, false, false},
		"不要合并成一页":       {0, pagesExact, false, false},
		"不好看":           {0, pagesExact, false, false},
		"把100万元改成120万元": {0, pagesExact, false, false},
		"文字太多：请精简每页的文字，一页只讲一件事。":    {0, pagesExact, false, false},
		"排版太挤：有内容溢出和文字重叠，请减少每页内容。":  {0, pagesExact, false, false},
		"有空页：请删掉空页，或者补上内容。":         {0, pagesExact, false, false},
		"缺图缺表：全是文字，请把合适的内容做成流程图或对比": {0, pagesExact, false, false},
		// The count is to stay.
		"页数不变，换个配色": {0, pagesExact, false, true},
		"版式太单一：请保持内容和页数不变，把合适的内容换成流程图、架构图或对比表。": {0, pagesExact, false, true},
	} {
		pages, rule, said, kept := pagesSaid(feedback, current)
		if pages != want.pages || rule != want.rule || said != want.said || kept != want.kept {
			t.Errorf("%q: read as %d pages %s (said %v, kept %v), want %d %s (said %v, kept %v)",
				feedback, pages, rule, said, kept, want.pages, want.rule, want.said, want.kept)
		}
	}
	// By how many pages a document changes cannot be said of one whose pages are not known.
	if pages, _, said, _ := pagesSaid("加两页", 0); pages != 0 || said {
		t.Fatalf("with no pages known, %q was read as %d pages (said %v)", "加两页", pages, said)
	}
}

// A document being made is held to the count its request asked for, however
// strictly it was meant: one asked for no more than a number of pages that
// has more is revised towards it, so is one asked for at least a number that
// has fewer, and one asked for about a number that is out of its room. The
// plan is asked for under the same rule, and so is the layout. What comes no
// closer is delivered as it is, and does not pass.
func TestADeckIsHeldToItsCountHoweverStrictlyItWasMeant(t *testing.T) {
	service := clientsvctest.Start(t)
	for _, tc := range []struct {
		asked, rule, told string
		first, then       int
	}{
		{"做一份企业知识库三个月试点的汇报PPT，不超过8页", "most", "用户要求不超过 8 页，现在有 10 页，多出 2 页", 10, 8},
		{"做一份企业知识库三个月试点的汇报PPT，至少12页", "least", "用户要求至少 12 页，现在只有 10 页，少了 2 页", 10, 12},
		{"做一份企业知识库三个月试点的汇报PPT，大约10页", "about", "用户要求10 页左右（9 到 11 页），现在只有 7 页，少了 3 页", 7, 10},
	} {
		service.Reset()
		before := len(service.RequestsFor("/v1/compose"))
		writer := &scripted{answers: []string{writtenDeck(tc.first), revisedDeck(tc.then)}}
		result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: tc.asked})
		if err != nil {
			t.Fatalf("%q: Generate: %v", tc.asked, err)
		}
		// Planned under the rule, written, and revised towards the count.
		if writer.calls() != 2 {
			t.Fatalf("%q: the model was asked %d times, want the deck and one revision", tc.asked, writer.calls())
		}
		if said := writer.said(2, 1); !strings.Contains(said, tc.told) {
			t.Errorf("%q: the revision was not asked for the count: %s", tc.asked, said)
		}
		composed := service.RequestsFor("/v1/compose")
		if len(composed) != before+2 {
			t.Fatalf("expected original and revision for %q, got %d calls", tc.asked, len(composed)-before)
		}
		if sent := composed[before].JSON(t); sent["pages_rule"] != tc.rule {
			t.Errorf("%q: the layout was asked for the rule %v, want %s", tc.asked, sent["pages_rule"], tc.rule)
		}
		if result.Rounds != 1 || !result.Checkup.OK || result.Checkup.CountOff != 0 || result.Checkup.PagesRule != tc.rule || result.Content.Count() != tc.then {
			t.Errorf("%q: rounds %d, checkup %+v, %d pages", tc.asked, result.Rounds, result.Checkup, result.Content.Count())
		}
	}

	// Out of its room, and a revision that comes closer without reaching it:
	// the revision is kept, and the deck does not pass.
	service.Reset()
	writer := &scripted{answers: []string{writtenDeck(4), revisedDeck(8), revisedDeck(8)}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "做一份企业知识库三个月试点的汇报PPT，大约10页"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 3 {
		t.Fatalf("the model was asked %d times, want the deck and two revisions towards the count", writer.calls())
	}
	if said := writer.said(3, 1); !strings.Contains(said, "用户要求10 页左右（9 到 11 页），现在只有 8 页，少了 2 页") {
		t.Errorf("the second revision was not asked for the count: %s", said)
	}
	if said := strings.Join(result.Notes, "\n"); !strings.Contains(said, "自检后改了一版，但没有比原来更好，保留了原来的版本") {
		t.Errorf("the revision that came no closer was not left aside: %v", result.Notes)
	}
	if result.Rounds != 1 || result.Checkup.OK || result.Checkup.CountOff != -2 || result.Checkup.PagesRule != "about" || result.Content.Count() != 8 {
		t.Fatalf("rounds %d, checkup %+v, %d pages", result.Rounds, result.Checkup, result.Content.Count())
	}
	if said := strings.Join(result.Checkup.Said(), "；"); said != "页数不符合要求：要求10 页左右（9 到 11 页），成品是 8 页" {
		t.Errorf("what is wrong with it, in words: %s", said)
	}
}

// What the user says against a version of the number of pages is what the new
// version is held to: a count named against it takes the place of the one the
// document was first asked for, and the new version is revised towards it and
// does not pass with another number. A feedback that says nothing of the count
// leaves the new version to its own length.
func TestARevisionIsHeldToThePageCountItsFeedbackNames(t *testing.T) {
	service := clientsvctest.Start(t)
	first := &Result{Content: deckContent(t, 10), Checkup: Checkup{OK: true}}
	request := Request{Text: whatWasAsked}

	// Brought to a count of its own.
	writer := &scripted{answers: []string{revisedDeck(12), revisedDeck(15)}}
	second, err := generator(writer, nil, nil).Revise(teamContext(t), first, request, "内容再充实一些，扩到15页")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want the revision and one towards the count", writer.calls())
	}
	for i, want := range []string{"内容再充实一些，扩到15页", "用户要求正好 15 页，现在只有 12 页，少了 3 页"} {
		if said := writer.said(i+1, 1); !strings.Contains(said, want) {
			t.Errorf("ask %d was not put %q: %s", i+1, want, said)
		}
	}
	if sent := service.RequestsFor("/v1/compose")[0].JSON(t); sent["pages"] != float64(15) || sent["pages_rule"] != "exact" {
		t.Errorf("the new version was laid out towards %v pages (%v), want the 15 the feedback named", sent["pages"], sent["pages_rule"])
	}
	if second.Rounds != 1 || !second.Checkup.OK || second.Checkup.CountOff != 0 || second.Checkup.PagesAsked != 15 || second.Checkup.PagesRule != "exact" {
		t.Fatalf("rounds %d, checkup %+v", second.Rounds, second.Checkup)
	}

	// Two more pages than it has.
	service.Reset()
	writer = &scripted{answers: []string{revisedDeck(12)}}
	more, err := generator(writer, nil, nil).Revise(teamContext(t), first, request, "再加两页案例")
	if err != nil || writer.calls() != 1 || more.Checkup.PagesAsked != 12 || more.Checkup.CountOff != 0 || !more.Checkup.OK {
		t.Fatalf("two more pages: %v, asked %d times, checkup %+v", err, writer.calls(), more.Checkup)
	}

	// A feedback that says nothing of the count leaves the new version to its own length.
	service.Reset()
	writer = &scripted{answers: []string{revisedDeck(4)}}
	shorter, err := generator(writer, nil, nil).Revise(teamContext(t), first, request, "第三页文字太多，精简一下")
	if err != nil || writer.calls() != 1 || !shorter.Checkup.OK || shorter.Checkup.PagesAsked != 0 || shorter.Checkup.CountOff != 0 {
		t.Fatalf("a feedback with no count: %v, asked %d times, checkup %+v", err, writer.calls(), shorter.Checkup)
	}

	// A feedback that says the count is to stay holds the new version to what was asked at first.
	service.Reset()
	writer = &scripted{answers: []string{revisedDeck(8)}}
	kept, err := generator(writer, nil, nil).Revise(teamContext(t), first, request, "版式太单一：请保持内容和页数不变，把合适的内容换成流程图、架构图或对比表。")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want the revision and one towards the count", writer.calls())
	}
	if said := writer.said(2, 1); !strings.Contains(said, "用户要求10 页左右（9 到 11 页），现在只有 8 页，少了 2 页") {
		t.Errorf("the revision was not asked for the count that was to stay: %s", said)
	}
	if kept.Checkup.OK || kept.Checkup.CountOff != -2 || kept.Checkup.PagesAsked != 10 || kept.Checkup.PagesRule != "about" {
		t.Fatalf("checkup %+v", kept.Checkup)
	}
}

// A deck the request only named is planned in the same answer as its content:
// the model is asked for the plan at the head of its JSON, and how each page
// was planned is how it is laid out. No plan is asked for on its own, and
// nothing is said of a plan where the model wrote none.
func TestADeckLeftToItsOwnLengthIsPlannedWithItsContent(t *testing.T) {
	service := clientsvctest.Start(t)
	planned := `{"theme":"navy","plan":[{"title":"企业知识库试点汇报","layout":"cover","point":"封面"},{"title":"为什么要做","layout":"process","point":"三个阶段"},{"title":"成果","layout":"stats","point":"四项指标"}],` +
		`"slides":[{"layout":"cover","title":"企业知识库试点汇报"},{"title":"为什么要做","bullets":["一","二"]},{"title":"成果","bullets":["三"]}]}`
	writer := &scripted{answers: []string{planned}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 1 {
		t.Fatalf("the model was asked %d times, want once", writer.calls())
	}
	if user := writer.said(1, 1); !strings.Contains(user, `先在 JSON 的最前面写 "plan"`) || !strings.HasSuffix(user, layoutRules) || !strings.Contains(user, "共 若干 页") {
		t.Fatalf("the model was not asked to plan before it writes: %s", user)
	}
	sent := service.RequestsFor("/v1/compose")[0].JSON(t)
	hints, _ := sent["layout_hints"].([]any)
	if len(hints) != 3 || hints[0] != "cover" || hints[1] != "process" || hints[2] != "stats" {
		t.Errorf("the pages were not laid out as planned: %v", hints)
	}
	if content, _ := sent["content"].(map[string]any); content["plan"] != nil {
		t.Errorf("the plan was sent to be laid out as content: %v", content["plan"])
	}
	if len(result.Notes) != 0 || !result.Checkup.OK || result.Content.Count() != 3 {
		t.Fatalf("notes %v, checkup %+v, %d pages", result.Notes, result.Checkup, result.Content.Count())
	}

	// A model that writes no plan is not asked for one, and nothing says there was.
	service.Reset()
	writer = &scripted{answers: []string{writtenDeck(4)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked}); err != nil || writer.calls() != 1 || len(result.Notes) != 0 {
		t.Fatalf("a deck written with no plan: %v, asked %d times, notes %v", err, writer.calls(), result.Notes)
	}
	sentAgain := service.RequestsFor("/v1/compose")
	if len(sentAgain) != 2 {
		t.Fatalf("expected one composition per request, got %d", len(sentAgain))
	}
	if hints, _ := sentAgain[1].JSON(t)["layout_hints"].([]any); len(hints) != 0 {
		t.Errorf("a layout was planned where the model wrote none: %v", hints)
	}

	// A deck the model designs page by page is told nothing of a plan.
	writer = &scripted{answers: []string{fixture(t, "free-sections.txt")}}
	if _, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: noCountAsked, Path: PathFree}); err != nil {
		t.Fatalf("Generate on the free path: %v", err)
	}
	if user := writer.said(1, 1); strings.Contains(user, `"plan"`) || !strings.HasSuffix(user, "第一页用封面。") {
		t.Errorf("the free path was told of a plan: %s", user)
	}
}

// A deck the model wrote in answer to a plan is not a plan: the model is asked
// again, and where it keeps to the deck, the document is written without a
// plan and says so.
func TestADeckAnsweredWhereAPlanWasAskedForIsNoPlan(t *testing.T) {
	clientsvctest.Start(t)
	writer := &scripted{plans: []string{fixture(t, "deck-fenced.txt"), `{"pages":10}`, `{"pages":[{"title":"一页","bullets":["已写好的正文"]}]}`}, answers: []string{fixture(t, "deck-fenced.txt")}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "做一份10页的PPT"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 4 {
		t.Fatalf("the model was asked %d times, want three tries at a plan and the deck", writer.calls())
	}
	if again := writer.lastSaid(2); !strings.Contains(again, "plan page by page before anything is written") {
		t.Errorf("a deck was not refused as a plan: %s", again)
	}
	notes := strings.Join(result.Notes, "\n")
	if !strings.Contains(notes, "逐页计划没有做成") || result.Checkup.OK != true || result.Checkup.CountOff != 0 {
		t.Errorf("notes %v, checkup %+v", result.Notes, result.Checkup)
	}
}

// A text document asked for exactly a number of pages is planned against it:
// the outline is told how long the text is to be, and the cover and the
// contents page are settled beforehand, so that the pages left to the text are
// known. The document is not allowed a page either way.
func TestADocumentAskedForExactlySomePagesIsPlannedAgainstItsLength(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{
		plans:   []string{`{"pages":[{"title":"背景","point":"这一部分讲什么，约 800 字"},{"title":"做法","point":"这一部分讲什么，约 800 字"},{"title":"成果","point":"这一部分讲什么，约 800 字"}]}`},
		answers: []string{`{"title":"试点总结报告","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文"}]}`},
	}
	_, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份正好 5 页的试点总结报告", Format: FormatDOCX})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	planned, written := writer.said(1, 1), writer.said(2, 1)
	if !strings.HasPrefix(writer.said(1, 0), documentPlannerOpening) || !strings.Contains(planned, "篇幅要求：正好 5 页") || !strings.Contains(planned, "系统会生成封面和目录，各占一页") ||
		!strings.Contains(planned, "正文按约 3 页的篇幅规划，合计约 2400 字") || !strings.HasSuffix(planned, "请给出这份文档的提纲。") {
		t.Errorf("the outline was not asked for against the length: %s", planned)
	}
	if !strings.Contains(written, "篇幅要求：正好 5 页") || !strings.Contains(written, "请按下面的提纲写") || !strings.Contains(written, "第 1 部分｜背景｜这一部分讲什么，约 800 字") {
		t.Errorf("the document was not written against the outline: %s", written)
	}
	// Cover and contents page are asked for, as the outline was told they would be.
	sent := service.RequestsFor("/v1/compose")[0].JSON(t)
	if sent["cover"] != true || sent["toc"] != true || sent["pages"] != float64(5) || sent["pages_rule"] != "exact" {
		t.Errorf("what the layout was asked for: cover %v, contents %v, pages %v %v", sent["cover"], sent["toc"], sent["pages"], sent["pages_rule"])
	}
}

// agreed is what an assistant wrote of a request the user agreed to before a
// turn that only went ahead with it.
const agreed = "做一份10页的企业知识库解决方案PPT，要封面和目录，不要流程图"

// A turn that only goes ahead with what was agreed inherits what was agreed:
// the count of pages, a cover, a table of contents and what is not to be in
// the document are read off the assistant's reading of the request, where the
// words of the turn say nothing of them. A row that keeps the words joined
// behind the mark is read the same way. What the words of the turn say
// themselves is the user's over the reading, and where the user asked for the
// document in the words themselves, the reading adds nothing.
func TestATurnThatOnlyGoesAheadInheritsWhatWasAgreed(t *testing.T) {
	apart := Request{UserText: "好的，开始生成吧", Text: agreed}
	b := briefOf(apart)
	if b.pages != 10 || b.rule != pagesExact || b.cover == nil || !*b.cover || b.toc == nil || !*b.toc || strings.Join(b.notWanted, "、") != "流程图" {
		t.Fatalf("what was agreed was not inherited: %d pages %s, cover %v, contents %v, not wanted %v", b.pages, b.rule, b.cover, b.toc, b.notWanted)
	}
	old := briefOf(Request{Text: agreed + "\n\n" + spokenMark + "好的，开始生成吧"})
	if old.pages != b.pages || old.rule != b.rule || old.cover == nil || !*old.cover || old.toc == nil || !*old.toc || strings.Join(old.notWanted, "、") != "流程图" {
		t.Fatalf("a row with the words joined behind the mark: %d pages %s, cover %v, contents %v, not wanted %v", old.pages, old.rule, old.cover, old.toc, old.notWanted)
	}
	// What the words of the turn say themselves is the user's, over the reading.
	if own := briefOf(Request{UserText: "8页，不要封面", Text: agreed}); own.pages != 8 || own.cover == nil || *own.cover || own.toc == nil || !*own.toc {
		t.Fatalf("what the turn said itself: %d pages, cover %v, contents %v", own.pages, own.cover, own.toc)
	}
	// Where the user asked for the document in the words themselves, the reading adds nothing.
	if asked := briefOf(Request{UserText: "帮我做一份企业知识库解决方案PPT，风格浅色简洁", Text: "制作一份12页的演示文稿，要封面和目录"}); asked.pages != 0 || asked.cover != nil || asked.toc != nil {
		t.Fatalf("the reading added what the user did not ask: %d pages, cover %v, contents %v", asked.pages, asked.cover, asked.toc)
	}

	// The deck is planned to the count that was agreed and held to it: one of
	// four pages is revised to ten.
	clientsvctest.Start(t)
	writer := &scripted{answers: []string{writtenDeck(4), revisedDeck(10)}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), apart)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if said := writer.said(1, 1); !strings.Contains(said, "页数要求：正好 10 页") || !strings.Contains(said, "请严格按下面的逐页计划写") {
		t.Fatalf("the deck was not written to the count that was agreed:\n%s", said)
	}
	if result.Content.Count() != 10 || result.Checkup.PagesAsked != 10 || result.Checkup.CountOff != 0 || !result.Checkup.OK || result.Rounds != 1 {
		t.Fatalf("%d pages, rounds %d, checkup %+v", result.Content.Count(), result.Rounds, result.Checkup)
	}
}

// The colour the user's own words name the document by is the document's,
// whatever colour an assistant's reading of them names. Where the words of the
// turn only went ahead with what was agreed, the colour agreed is the
// reading's to say; where the user asked for the document in the words
// themselves and named no colour, the reading names none.
func TestTheUsersOwnColourIsTheDocumentsOverTheReadings(t *testing.T) {
	green, err := plan(Request{UserText: "做一份10页的知识库汇报PPT，用绿色", Text: "做一份知识库汇报PPT，主色用红色"})
	if err != nil || green.Look == nil || green.Look.Brand == nil || green.Look.Brand.Primary != "#0F766E" {
		t.Fatalf("the user's green was not the document's: %+v, %v", green.Look, err)
	}
	joined, err := plan(Request{Text: "做一份知识库汇报PPT，主色用红色\n\n" + spokenMark + "做一份知识库汇报PPT，用绿色"})
	if err != nil || joined.Look == nil || joined.Look.Brand == nil || joined.Look.Brand.Primary != "#0F766E" {
		t.Fatalf("a row with the words joined behind the mark: %+v, %v", joined.Look, err)
	}
	// The look the caller hands over beside the words is the user's too.
	if styled, err := plan(Request{UserText: "做一份知识库汇报PPT", Style: "绿色", Text: "做一份知识库汇报PPT，主色用红色"}); err != nil || styled.Look == nil || styled.Look.Brand == nil || styled.Look.Brand.Primary != "#0F766E" {
		t.Fatalf("the style the caller handed over: %+v, %v", styled.Look, err)
	}
	// The colour that was agreed, where the words of the turn only went ahead.
	if agreedTo, err := plan(Request{UserText: "好的，开始生成吧", Text: "做一份知识库汇报PPT，主色用红色"}); err != nil || agreedTo.Look == nil || agreedTo.Look.Brand == nil || agreedTo.Look.Brand.Primary != "#B91C1C" {
		t.Fatalf("the colour that was agreed was not the document's: %+v, %v", agreedTo.Look, err)
	}
	// A colour only the reading of a request the user made themselves names is not the document's.
	if none, err := plan(Request{UserText: "做一份知识库汇报PPT", Text: "做一份知识库汇报PPT，主色用红色"}); err != nil || none.Look != nil {
		t.Fatalf("the reading's colour was made the document's: %+v, %v", none.Look, err)
	}
}

// A count of pages that is the material's, the source file's or a part's is
// not the document's: of fifty pages of material and a report of five, the
// report is asked for five. Where only the source's count is named, the
// document is asked for none.
func TestASourceCountIsNotTakenForTheDocumentsCount(t *testing.T) {
	for asked, want := range map[string]int{
		"这份材料50页，帮我做成一份5页的汇报PPT":  5,
		"把这份50页的材料压缩成5页的汇报":       5,
		"根据50页的材料制作一份5页的汇报PPT":    5,
		"材料共50页，整理成5页的纪要":         5,
		"把这份报告从50页压缩到5页":          5,
		"写一份5页的报告，附录12页":          5,
		"这份材料五十页，做成一份八页的汇报":       8,
		"做一份10页的PPT":              10,
		"写一份5页的材料":                5,
		"这份材料50页，帮我做成一份汇报PPT":     0,
		"根据35页的材料制作预算汇报PPT，附录12页": 0,
	} {
		if pages, _ := pageCountOf(asked); pages != want {
			t.Errorf("%q was read as %d pages, want %d", asked, pages, want)
		}
	}
	// What was agreed is read the same way, and the deck is planned to five.
	made, err := plan(Request{UserText: "好的，开始生成吧", Text: "根据50页的材料制作一份5页的汇报PPT"})
	if err != nil || made.Pages != 5 || made.PagesRule != pagesExact || !made.planWanted() {
		t.Fatalf("of fifty pages of material and five of report: %d pages %s, %v", made.Pages, made.PagesRule, err)
	}
}

// What is planned before it is written, and what is written as it comes. A
// deck is planned wherever the request says what it is about, or hands
// material over; a text document where enough is asked of it. A request that
// only names the document is written directly, and so is a turn that only went
// ahead with what was agreed and names a bare deck. These are the requests the
// store, the entry and the handler test their models with: what is planned
// here is what those models are asked for a plan before the document.
func TestWhatIsPlannedBeforeItIsWritten(t *testing.T) {
	for _, tc := range []struct {
		request Request
		planned bool
	}{
		{Request{Text: "请做一份关于“企业知识库试点”的汇报 PPT，面向管理层。", Style: "商务"}, true},
		{Request{Text: aboutAsked}, true},
		{Request{Text: "请做一份企业知识库解决方案PPT"}, true},
		{Request{Text: "把聊天里讨论的要点整理成一份PPT"}, true},
		{Request{Text: "请做一份汇报 PPT", Material: "第一季度营收 1200 万元。"}, true},
		{Request{Text: "写一份3000字的年度总结报告", Format: FormatDOCX}, true},
		{Request{Text: "写一份企业知识库试点总结报告，面向管理层", Format: FormatDOCX}, true},
		{Request{UserText: "好的，开始生成吧", Text: "做一份企业知识库解决方案PPT"}, true},
		{Request{Text: "做个PPT"}, false},
		{Request{Text: "请做一份汇报 PPT"}, false},
		{Request{Text: "给我PPT，不要Word"}, false},
		{Request{Text: "怎么做PPT？帮我生成一份"}, false},
		{Request{Text: "能不能帮我做一份PPT？"}, false},
		{Request{Text: "做个PPT，不要用深色，换成浅色"}, false},
		{Request{Text: "写一份预算", Format: FormatDOCX}, false},
		{Request{Text: "写一份总结", Format: FormatDOCX}, false},
		{Request{Text: "写一份关于调整作息时间的通知", Format: FormatDOCX}, false},
		{Request{Text: "写一份试点总结 Word 文档", Format: FormatDOCX}, false},
		{Request{Text: "写一份 Word 文档，大约 3000 字", Format: FormatDOCX}, false},
		{Request{UserText: "好的，开始生成吧", Text: "请做一份汇报 PPT"}, false},
		{Request{Text: "做一场产品发布会的演示文稿", Format: FormatPPTX}, false},
	} {
		made, err := plan(tc.request)
		if err != nil {
			t.Errorf("%+v: plan: %v", tc.request, err)
			continue
		}
		if planned := made.planWanted(); planned != tc.planned {
			t.Errorf("user %q, reading %q: planned %v, want %v", tc.request.UserText, tc.request.Text, planned, tc.planned)
		}
	}
}

// A deck the request says what it is about is planned before it is written,
// though no count of pages was named: the model settles the count in the plan,
// and the deck is written to the plan and not held to a count. Where no plan
// can be had, the deck plans itself as it writes, and that is said of it.
func TestADeckIsPlannedWhereTheRequestSaysWhatItIsAbout(t *testing.T) {
	service := clientsvctest.Start(t)
	writer := &scripted{answers: []string{writtenDeck(10)}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: aboutAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 1 {
		t.Fatalf("the model was asked %d times, want the deck alone", writer.calls())
	}
	if user := writer.said(1, 1); !strings.Contains(user, "页数：用户没有指定，按下面的逐页计划写，共 10 页") || !strings.Contains(user, "请严格按下面的逐页计划写，每一页的标题、版式和要点照计划：") {
		t.Fatalf("the deck was not written to a plan:\n%s", user)
	}
	if hints, _ := service.RequestsFor("/v1/compose")[0].JSON(t)["layout_hints"].([]any); len(hints) != 10 || hints[0] != "cover" {
		t.Errorf("the pages were not laid out as planned: %v", hints)
	}
	if result.Content.Count() != 10 || result.Checkup.PagesAsked != 0 || result.Checkup.CountOff != 0 || !result.Checkup.OK || len(result.Notes) != 0 {
		t.Fatalf("%d pages, checkup %+v, notes %v", result.Content.Count(), result.Checkup, result.Notes)
	}

	// Where no plan can be had, the deck plans itself as it writes, and that is said.
	service.Reset()
	writer = &scripted{plans: []string{"做不了。", "做不了。", "做不了。"}, answers: []string{writtenDeck(4)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: aboutAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 4 {
		t.Fatalf("the model was asked %d times, want three tries at a plan and the deck", writer.calls())
	}
	if user := writer.said(4, 1); !strings.Contains(user, `先在 JSON 的最前面写 "plan"`) {
		t.Errorf("the deck was not asked to plan itself where no plan was had: %s", user)
	}
	if notes := strings.Join(result.Notes, "\n"); !strings.Contains(notes, "逐页计划没有做成：模型没有给出可用的逐页计划，这一版是直接写的，没有按计划生成") {
		t.Errorf("that no plan was made was not said: %v", result.Notes)
	}
}

// A text document asked for at length is planned against it, though no count
// of pages was named: the outline is told how long the text is to be, and the
// document is written to it. It is not held to a count of pages.
func TestADocumentAskedForAtLengthIsPlannedAgainstIt(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{
		plans:   []string{`{"pages":[{"title":"回顾","point":"这一年做了什么，约 1000 字"},{"title":"成效","point":"做成了什么，约 1000 字"},{"title":"计划","point":"明年做什么，约 1000 字"}]}`},
		answers: []string{`{"title":"年度总结报告","blocks":[{"type":"h2","text":"回顾"},{"type":"p","text":"正文"}]}`},
	}
	if _, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "写一份3000字的年度总结报告", Format: FormatDOCX}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	planned, written, opening := writer.said(1, 1), writer.said(2, 1), writer.said(1, 0)
	if !strings.HasPrefix(opening, documentPlannerOpening) || !strings.Contains(opening, "分几部分由你按内容定") ||
		!strings.Contains(planned, "篇幅要求：用户没有指定页数，全文约 3000 字") || !strings.HasSuffix(planned, "请给出这份文档的提纲。") {
		t.Errorf("the outline was not asked for against the length:\n%s\n%s", opening, planned)
	}
	if !strings.Contains(written, "篇幅要求：用户没有指定页数，全文约 3000 字") || !strings.Contains(written, "请按下面的提纲写") ||
		!strings.Contains(written, "第 1 部分｜回顾｜这一年做了什么，约 1000 字") {
		t.Errorf("the document was not written against the outline: %s", written)
	}
	// Not held to a count of pages: the service is asked to fit none.
	for i, rendered := range service.RequestsFor("/v1/render") {
		if fitted, has := rendered.JSON(t)["fit_pages"]; has {
			t.Errorf("render %d was asked to fit %v pages, want none", i+1, fitted)
		}
	}
}

// A deck the document service measured as one list after another is revised
// for it before it is delivered, with what was measured, page by page; the
// revision is kept where the deck no longer reads so. One that still reads so
// does not pass the check, and what was done about it is said. A deck of
// lists is what was asked for where the user said so: it is not revised for
// it, and passes.
func TestADeckThatReadsAsOneListAfterAnotherIsRelaidOutAndDoesNotPassWhileItDoes(t *testing.T) {
	service := clientsvctest.Start(t)
	monotonous := func() {
		service.Unhealthy(clientsvc.Health{OK: true, Issues: []clientsvc.Issue{{Page: 0, Code: clientsvc.IssueMonotonous, Severity: clientsvc.SeverityInfo,
			Detail: "6 content pages in a row are laid out the same way (bullets); the deck reads as one long list"}}}, clientsvctest.Pages(7))
	}
	// Revised, and no longer one list after another.
	monotonous()
	writer := &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	result, err := generator(writer, nil, nil).Generate(teamContext(t), Request{Text: aboutAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 {
		t.Fatalf("the model was asked %d times, want the deck and one revision for how it reads", writer.calls())
	}
	if said := writer.said(2, 1); !strings.Contains(said, "这是系统实测，不是用户的意见：版式太单一：6 个内容页里有 6 页是要点列表，第 2、3、4、5、6、7 页连续 6 页都排成了 bullets") {
		t.Errorf("the revision was not asked for what was measured: %s", said)
	}
	if result.Rounds != 1 || result.Checkup.Monotonous || !result.Checkup.OK || len(result.Notes) != 0 {
		t.Fatalf("rounds %d, checkup %+v, notes %v", result.Rounds, result.Checkup, result.Notes)
	}

	// Still one list after another: it does not pass, and what was done is said.
	service.Reset()
	monotonous()
	monotonous()
	writer = &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: aboutAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 2 || result.Rounds != 0 || !result.Checkup.Monotonous || result.Checkup.OK || result.Checkup.Problems() != 0 {
		t.Fatalf("asked %d times, rounds %d, checkup %+v", writer.calls(), result.Rounds, result.Checkup)
	}
	if notes := strings.Join(result.Notes, "\n"); !strings.Contains(notes, "版式太单一：系统请模型重排过，成品仍然是同一种版式连着排，没有通过") || !strings.Contains(notes, "自检后改了一版，但没有比原来更好，保留了原来的版本") {
		t.Errorf("what was done and what is still wrong were not said: %v", result.Notes)
	}
	if said := strings.Join(result.Checkup.Said(), "；"); !strings.Contains(said, "版式太单一：内容页大多是同一种版式，看起来像一页页文字") {
		t.Errorf("what is wrong with it, in words: %s", said)
	}
	if labels := tagsOf(result); !slices.Contains(labels, "版式太单一") {
		t.Errorf("tags %v", labels)
	}

	// A deck of lists is what was asked for: it is not revised for it, and passes.
	service.Reset()
	monotonous()
	writer = &scripted{answers: []string{writtenDeck(7)}}
	if result, err = generator(writer, nil, nil).Generate(teamContext(t), Request{Text: "做一份关于知识库试点的汇报PPT，纯文字要点就行"}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if writer.calls() != 1 || !result.Checkup.Monotonous || !result.Checkup.OK || len(result.Notes) != 0 {
		t.Fatalf("asked %d times, checkup %+v, notes %v", writer.calls(), result.Checkup, result.Notes)
	}
}

// The models the store, the entry and the handler test with answer as a test
// wrote, one answer per call. A plan is asked for first wherever the request
// asks for a number of pages or says what the document is about, so such a
// model is told a plan by the helper the test service hands out: by the
// pipeline's own openings, and answered as it was asked. What it answers is a
// plan the pipeline takes.
func TestAModelOfATestIsToldAPlanByThePipelinesOwnWords(t *testing.T) {
	deck, document := clientsvctest.PlannerOpenings()
	if deck != deckPlannerOpening || document != documentPlannerOpening {
		t.Fatalf("the planner's openings moved: %q, %q", deck, document)
	}
	asked := func(system, user string) []models.Message {
		return []models.Message{{Role: "system", Content: system}, {Role: "user", Content: user}}
	}
	pages := func(said string) int { return strings.Count(said, `"point"`) }
	if !clientsvctest.PlanAsked(asked(deckPlannerOpening, "")) || !clientsvctest.PlanAsked(asked(documentPlannerOpening, "")) || clientsvctest.PlanAsked(asked("你是汇报材料撰写助手", "")) {
		t.Fatalf("a plan is not told by the planner's openings alone")
	}
	if said := clientsvctest.PlannedAsAsked(asked(deckPlannerOpening, "做一份试点总结的汇报PPT\n请给出正好 4 页的逐页计划。")); pages(said) != 4 || !strings.Contains(said, `"layout":"cover"`) {
		t.Errorf("a deck of four pages with a cover: %s", said)
	}
	if said := clientsvctest.PlannedAsAsked(asked(deckPlannerOpening+"用户不要封面", "做一份试点总结的汇报PPT\n请给出正好 4 页的逐页计划。")); pages(said) != 4 || strings.Contains(said, `"layout":"cover"`) {
		t.Errorf("a deck of four pages and no cover: %s", said)
	}
	// Where the request named no count, a count in its words is not the plan's.
	if said := clientsvctest.PlannedAsAsked(asked(deckPlannerOpening, "这份材料50页，帮我做成一份汇报PPT\n请给出逐页计划。")); pages(said) != 10 {
		t.Errorf("a deck no count was named for: %d pages", pages(said))
	}
	if said := clientsvctest.PlannedAsAsked(asked(documentPlannerOpening, "写一份总结\n请给出这份文档的提纲。")); pages(said) != 3 || strings.Contains(said, `"layout"`) {
		t.Errorf("the outline of a text document: %s", said)
	}
	// What it answers is taken as each kind of plan.
	four, err := preparePlan(clientsvctest.PlannedAsAsked(asked(deckPlannerOpening, "做一份试点总结的汇报PPT\n请给出正好 4 页的逐页计划。")))
	if err != nil || len(four.Plan) != 4 || four.Plan[0].Layout != LayoutCover {
		t.Errorf("the plan of a deck was not read: %+v, %v", four, err)
	}
	outline, err := preparePlan(clientsvctest.PlannedAsAsked(asked(documentPlannerOpening, "")))
	if err != nil || len(outline.Plan) != 3 {
		t.Errorf("the outline was not read: %+v, %v", outline, err)
	}
}
