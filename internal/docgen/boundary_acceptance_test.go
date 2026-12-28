package docgen

import "testing"

func TestAcceptanceWordBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, source, ask, mode string }{
		{"valid", "预算100万元", "第二段换成120万元", "edit"},
		{"unit", "预算100元", "第二段换成120万元", "refuse"},
		{"wrongMetric", "工期30天", "第二段换成120万元", "refuse"},
		{"wrongOriginal", "预算100万元", "把第二段的500万元换成120万元", "refuse"},
		{"noChange", "预算120万元", "第二段换成120万元", "refuse"},
		{"explicitScope", "预算100万元", "第二段预算改为120万元", "scope"},
		{"missingValue", "预算100万元", "把500万元改成600万元", "refuse"},
		{"ambiguous", "预算100万元", "把100万元改成120万元", "refuse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := report()
			f.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}, {Type: "p", Text: tc.source}}
			i, r, e := scopedWordEdit(f.Content, tc.ask)
			after := "no edit"
			if r != nil {
				after = r.content.Document.Blocks[1].Text
			}
			t.Logf("%s | %s | block=%d result=%s err=%v", tc.source, tc.ask, i, after, e)
			if tc.mode == "refuse" && (e == nil || r != nil) {
				t.Error("expected clarification or no-change notice, without general rewrite")
			}
			if tc.mode == "scope" && i != 2 && e == nil {
				t.Error("expected scoped paragraph or clarification")
			}
			if tc.mode == "edit" && (e != nil || i != 2 || after != "预算120万元") {
				t.Error("expected scoped edit")
			}
			if f.Content.Document.Blocks[1].Text != tc.source {
				t.Error("source modified")
			}
		})
	}
}

func TestWordRevisionWholeNumericTokens(t *testing.T) {
	for _, tc := range []struct{ source, instruction, want string }{
		{"租金100万元", "请把第二段押金改为120万元", ""},
		{"尾款100万元", "请把第二段订金改为120万元", ""},
		{"租金100万元", "请把第二段租金调到120万元", "租金120万元"},
		{"预算100万元", "第二段预算调到120万元", "预算120万元"},
		{"预算100万元", "第二段预算改一下", ""},
		{"预算100万元", "第二段预算改一下会怎么样", ""},
		{"预算100万元", "第二段预算别动，改为120万元", ""},
		{"预算100万元", "第二段预算变为120万元", "预算120万元"},
		{"预算800万元", "第二段预算改为1,200万元", "预算1,200万元"},
		{"预算1,000万元", "把第二段的1,000万元改为120万元", "预算120万元"},
		{"预算1,000.50万元", "第二段从1000.5万元改为2,000.25万元", "预算2,000.25万元"},
		{"利润-100万元", "把第二段的-100万元改为120万元", "利润120万元"},
		{"合格率95％", "第二段改为96%", "合格率96％"},
		{"工期30个月", "第二段改成28个月", "工期28个月"},
		{"工期30个月", "第二段换成120万元", ""},
		{"合格率95％", "第二段换成120万元", ""},
		{"编号100", "第二段改为120万元", ""},
		{"利润-100万元", "把第二段的100万元改为120万元", ""},
		{"预算100万元", "第二段不要把100万元改为120万元，保持原样", ""},
		{"预算100万元", "第二段改为120万元或者改为130万元", ""},
		{"预算100万元", "把第二段预算改成一百二十万元", ""},
		{"预算100万元", "第二段改成1,20万元", ""},
		{"预算100万元", "第二段改成100.00万元", ""},
		{"利润100万元", "第二段预算改成120万元", ""},
		{"预算100万元，利润80万元", "把第二段预算从80万元改成120万元", ""},
		{"预算100万元，利润80万元", "把第二段预算从100万元改成120万元", "预算120万元，利润80万元"},
		{"利润- 100万元", "第二段利润改为120万元", ""},
		{"利润100万元", "第二段利润从负100万元改成120万元", ""},
		{"到场100万人", "第二段改为120万美元", ""},
		{"预算100万元", "第二段改为120万元左右合适不", ""},
		{"预算100万元", "如果把第二段改为120万元会怎样", ""},
		{"预算100万元", "第二段预算改为120万元/年", ""},
	} {
		t.Run(tc.instruction+tc.source, func(t *testing.T) {
			f := report().Content
			f.Document.Blocks = []Block{{Type: "p", Text: "另一段100万元"}, {Type: "p", Text: tc.source}}
			index, edit, err := scopedWordEdit(f, tc.instruction)
			if tc.want == "" {
				if err == nil || edit != nil {
					t.Fatal("ambiguous instruction should ask without changing the draft")
				}
			} else if err != nil || edit == nil || index != 2 || edit.content.Document.Blocks[1].Text != tc.want || edit.content.Document.Blocks[0].Text != "另一段100万元" {
				t.Fatalf("expected only second paragraph to become %q, err=%v", tc.want, err)
			}
			if f.Document.Blocks[1].Text != tc.source {
				t.Fatal("mutated original")
			}
		})
	}
}
