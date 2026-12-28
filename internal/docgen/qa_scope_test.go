package docgen

import (
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"testing"
	"time"
)

func TestQAOnlySecondBlock(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{answers: []string{`{"changes":"改预算","edits":[{"index":1,"blocks":[{"type":"p","text":"备用金120万元"}]},{"index":2,"blocks":[{"type":"p","text":"预算120万元"}]}]}`}}
	g := generator(writer, nil, nil)
	g.Budget = time.Nanosecond
	first := report()
	first.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}, {Type: "p", Text: "预算100万元"}}
	second, e := g.Revise(teamContext(t), first, Request{Text: "撰写一份预算"}, "只改第二段预算100万元为120万元，其他不变")
	if e != nil {
		t.Fatal(e)
	}
	if second.Question != nil || second.Content.Document.Blocks[1].Text != "预算120万元" || first.Content.Document.Blocks[1].Text != "预算100万元" {
		t.Fatal("target not revised independently")
	}
	if second.Content.Document.Blocks[0].Text != "备用金100万元" {
		t.Error("changed an unrelated paragraph with same number")
	}
}
func TestQABudgetNumbers(t *testing.T) {
	if len(feedbackNumbers("预算100万元改成120万元")) != 2 {
		t.Errorf("numbers parsed: %v", feedbackNumbers("预算100万元改成120万元"))
	}
}

func TestScopeRefusesAmbiguousOrAbsentValue(t *testing.T) {
	first := report()
	first.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}, {Type: "p", Text: "预算100万元"}}
	for _, feedback := range []string{"只把100万元改为120万元", "只把第三段100万元改为120万元", "只把第二段100万元改为120亿元", "只把第二段10万元改为12万元"} {
		if _, changed, err := scopedWordEdit(first.Content, feedback); err == nil || changed != nil {
			t.Errorf("expected clarification for %q", feedback)
		}
	}
}

func TestScopeCountsOnlyBodyParagraphs(t *testing.T) {
	first := report()
	first.Content.Document.Blocks = []Block{{Type: "h1", Text: "预算"}, {Type: "p", Text: "备用金100万元"}, {Type: "p", Text: "预算100万元"}}
	i, changed, err := scopedWordEdit(first.Content, "只将第2段100万元改为120万元，其他不变")
	if err != nil || i != 3 || changed == nil || changed.content.Document.Blocks[2].Text != "预算120万元" || changed.content.Document.Blocks[1].Text != "备用金100万元" {
		t.Fatalf("expected the second paragraph, index=%d err=%v", i, err)
	}
}

// 工单 P0-3.2/3.3 与复核工单 P0-1: the natural phrasings on a draft where
// both paragraphs carry 100万元, plus ambiguity, single match and refusal.
func TestScopeNaturalPhrasingsOnTwoSameAmounts(t *testing.T) {
	first := report()
	first.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}, {Type: "p", Text: "预算100万元"}}
	// ① 自然说法（段落+金额，无"只"/"不变"）→ 只改第二段。
	i, changed, err := scopedWordEdit(first.Content, "帮我把第二段预算从100万元改为120万元")
	if err != nil || i != 2 || changed == nil {
		t.Fatalf("natural scoped edit: i=%d changed=%v err=%v", i, changed, err)
	}
	if changed.content.Document.Blocks[1].Text != "预算120万元" || changed.content.Document.Blocks[0].Text != "备用金100万元" {
		t.Fatalf("the natural scoped edit: %v", changed.content.Document.Blocks)
	}
	// ② "第二段换成120万元"（无原值引用）→ 目标段恰好一处数字，只改它。
	i, changed, err = scopedWordEdit(first.Content, "第二段换成120万元")
	if err != nil || i != 2 || changed == nil {
		t.Fatalf("replace-with scoped edit: i=%d changed=%v err=%v", i, changed, err)
	}
	if changed.content.Document.Blocks[1].Text != "预算120万元" || changed.content.Document.Blocks[0].Text != "备用金100万元" {
		t.Fatalf("the replace-with edit: %v", changed.content.Document.Blocks)
	}
	// ③ 无段落引用、两处命中 → 澄清，原稿不动。
	if _, changed, err := scopedWordEdit(first.Content, "把100万元改成120万元"); err == nil || changed != nil {
		t.Fatalf("expected clarification for the ambiguous amount: %v %v", changed, err)
	}
	// ④ 无段落引用、单处命中 → 确定性修改。
	single := report()
	single.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}}
	i, changed, err = scopedWordEdit(single.Content, "把100万元改成120万元")
	if err != nil || i != 1 || changed == nil || changed.content.Document.Blocks[0].Text != "备用金120万元" {
		t.Fatalf("soft single match: i=%d changed=%v err=%v", i, changed, err)
	}
	// ⑤ 引用的原值原文没有 → 拒绝并澄清（复核工单改保守规则：用户明确
	// 引用了原值却找不到时，放开范围整篇改写有改错数据的风险）。
	if i, changed, err := scopedWordEdit(first.Content, "把500万元改成600万元"); err == nil || changed != nil {
		t.Fatalf("soft zero match should refuse: %d %v %v", i, changed, err)
	}
}

// 复核工单 P0-1.3: an ambiguous amount asks a question through the
// pipeline (status clarify), the model is not called, and the draft the
// question points at is unchanged.
func TestAnAmbiguousAmountRevisionAsksAndKeepsTheDraft(t *testing.T) {
	service := clientsvctest.Start(t)
	service.OfKind(clientsvc.KindDocument)
	writer := &scripted{}
	g := generator(writer, nil, nil)
	g.Budget = time.Nanosecond
	first := report()
	first.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}, {Type: "p", Text: "预算100万元"}}
	second, err := g.Revise(teamContext(t), first, Request{Text: "撰写一份预算"}, "把100万元改成120万元")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if second.Question == nil || second.Question.Why == "" || second.Question.A == "" || second.Question.B == "" {
		t.Fatalf("the ambiguous revision asked nothing: %+v", second)
	}
	if second.Content.Document.Blocks[1].Text != "预算100万元" || second.Content.Document.Blocks[0].Text != "备用金100万元" {
		t.Fatalf("the draft changed under the question: %v", second.Content.Document.Blocks)
	}
	if writer.calls() != 0 {
		t.Fatalf("the model was asked %d times", writer.calls())
	}
}
