package component

import (
	"strings"
	"testing"
)

// A turn that asks for no file is told apart by the user's own words, and a
// turn that asks for one, by what it says of parts and of one format against
// another, is not.
func TestATurnThatAsksNoFileIsToldApart(t *testing.T) {
	for _, tc := range []struct {
		turn, cue string
		kind      int
	}{
		{"你好", "你好", turnGreets},
		{"  谢谢，再见 ", "谢谢，再见", turnGreets},
		{"hello", "hello", turnGreets},
		{"帮我分析这份PDF，不要生成文件", "不要生成文件", turnRefusesFile},
		{"不用生成文档，直接告诉我就行", "不用生成文档", turnRefusesFile},
		{"总结一下这段话，不需要做成Word", "不需要做成Word", turnRefusesFile},
		{"帮我看看这个方案哪里有问题，不要任何附件", "不要任何附件", turnRefusesFile},
		{"这份PPT不要生成了", "不要生成了", turnRefusesFile},
		{"这个文档不用导出了", "不用导出了", turnRefusesFile},
		{"你直接告诉我就好，不用做PPT", "不用做PPT", turnRefusesFile},
		{"把要点列出来就行，不用导出", "不用导出", turnRefusesFile},
		{"先别生成文件", "先别生成文件", turnRefusesFile},
		{"别给我发文件", "别给我发文件", turnRefusesFile},
		{"这份文件不要了", "这份文件不要了", turnRefusesFile},
		{"不要生成文件，我自己做", "不要生成文件", turnRefusesFile},
		{"帮我起草一份通知，先在聊天里看", "先在聊天里看", turnWantsText},
		{"先在对话里给我看看正文，可以的话再生成PPT", "先在对话里给我看看", turnWantsText},
		{"这份材料不用导出，文字回复就行", "文字回复就行", turnWantsText},
		{"写一份通知，正文直接发出来", "正文直接发出来", turnWantsText},
		{"PPT应该怎么做？", "怎么做", turnAsksHow},
		{"PPT应该怎么做", "怎么做", turnAsksHow},
		{"请问如何导出 PDF。", "如何导出", turnAsksHow},
		{"How do I make a PPT", "do I make", turnAsksHow},
		{"怎么做一份10页的PPT？", "怎么做", turnAsksHow},
		{"请问如何写一份通知？", "如何写", turnAsksHow},
		{"Analyze this PDF and tell me the key points, don't generate any file.", "don't generate any file", turnRefusesFile},
		{"Draft a notice, just show it in the chat first.", "show it in the chat", turnWantsText},
		{"How do I make a 10-page PPT?", "do I make", turnAsksHow},
	} {
		kind, cue := whyNoFile(tc.turn, true)
		if kind != tc.kind || !strings.Contains(cue, tc.cue) || !strings.Contains(tc.turn, cue) {
			t.Errorf("%q: read as (%d, %q), want (%d, a cue holding %q)", tc.turn, kind, cue, tc.kind, tc.cue)
		}
	}
	// A turn that asks for a file is not read as asking for none: not by what
	// it says of a cover, a table or a color, of a format chosen against
	// another, by a verb of making in another word, or by asking how beside
	// asking for one.
	for _, turn := range []string{
		"帮我做一份10页的企业知识库解决方案PPT，深蓝科技风，面向公司领导，不要目录，重点突出部署成本和数据安全。",
		"做一份10页PPT，不要封面，不要目录", "写一份通知，不要太正式，不要套话", "做个PPT，不要用红色，不要动画效果，不要太多字",
		"帮我写个方案，不用太长", "不要只给文字，我要Word文件", "给我PPT，不要Word", "PPT，不要Word", "不要Word也不要PDF，我要PPT",
		"做成PDF，不要可编辑的Word", "保持Word就行，不要转成PDF", "做成PPT，不要生成Word文档", "不要做成PPT，做成Word就行", "不要做成文档，做成PPT就行",
		"不用写报告，只做PPT", "这个PPT不要了，重新生成一份", "这份不要了，换一份新的",
		"表格不用生成，用图表代替", "做一份PPT，不用生成封面", "页眉页脚不用生成", "分析过程不用输出，直接给结论",
		"请分别导出Word", "分别生成一份PPT", "把聊天里讨论的要点整理成一份PPT", "PPT里不要表格，用图表",
		"不用问我，直接做", "我不管你怎么做，明天要一份PPT", "不要先在聊天里给我看，直接生成Word",
		"能不能帮我做一份PPT？", "怎么做PPT？帮我生成一份", "怎么做PPT，直接生成一份", "怎么做一份10页的PPT？可以直接生成吗？", "请做一份汇报PPT，可以吗？",
		"10页", "好的，开始生成吧", "不要", "不用了", "不需要",
		"Don't make a PPT, make a Word document instead", "Can you make a PPT for me?", "How do I make a PPT? Please generate one for me.",
		"I have no file to upload, just make a PPT from the text below.",
	} {
		if kind, cue := whyNoFile(turn, true); kind != 0 || cue != "" {
			t.Errorf("%q was read as asking for no file: (%d, %q)", turn, kind, cue)
		}
	}
	// A greeting is read only in a conversation: elsewhere the turn may be
	// what a canvas was started with, and the request is the model's. What
	// refuses a file stands wherever the turn is.
	if kind, cue := whyNoFile("你好", false); kind != 0 || cue != "" {
		t.Fatalf("a greeting outside a conversation: (%d, %q)", kind, cue)
	}
	if kind, cue := whyNoFile("不要生成文件", false); kind != turnRefusesFile || cue != "不要生成文件" {
		t.Fatalf("a refused file outside a conversation: (%d, %q)", kind, cue)
	}
	if kind, cue := whyNoFile("", true); kind != 0 || cue != "" {
		t.Fatalf("nothing was said: (%d, %q)", kind, cue)
	}
}

func TestFileIntentForExplicitManagementBrief(t *testing.T) {
	for _, turn := range []string{"请生成一份《企业 AI 知识库与智能办公解决方案》的 10 页 PPT，用于向企业管理层汇报。要求：16:9 宽屏，深蓝色科技商务风，简洁高级。包含项目背景、现有痛点、解决方案、系统架构、团队协作、知识库检索、智能文档生成、数据安全、实施计划和总结。每页突出一个主题，合理使用流程图、架构图和对比表格，避免大段文字。标题、文字、图表尽量可编辑，不编造实际业务数据。全程不依赖联网获取素材。必须实际生成可下载的 .pptx 文件，而不是仅输出内容大纲。", "再生成一份，换浅色科技风", "不要给大纲，直接生成可以下载的 PPTX"} {
		if got := requestedVariant(turn, "模型猜测的版本二", true); got != "" {
			t.Errorf("one requested file acquired an extra delivery %q", got)
		}
		if kind, cue := whyNoFile(turn, true); cue != "" {
			t.Errorf("request denied (%d, %q)", kind, cue)
		}
	}
}

func TestOnlyExplicitMultipleDeliveriesKeepModelVariants(t *testing.T) {
	for _, turn := range []string{"做两份PPT，每份10页", "出 2 个版本", "深色和浅色各一份", "请生成一份正式稿，一份简报", "Make two different presentations"} {
		if got := requestedVariant(turn, " 方案乙 ", true); got != "方案乙" {
			t.Errorf("lost requested second version for %q", turn)
		}
	}
	for _, turn := range []string{"2026版 10页PPT", "不用两份，只要一份", "请修改第二版，导出PDF", "做一份12页的PPT", "把第二段改为120万元", "生成10页PPT，每页一个主题", "再生成一份，换浅色科技风"} {
		if got := requestedVariant(turn, "重试2", true); got != "" {
			t.Errorf("unexpected extra version for %q", turn)
		}
	}
	if requestedVariant("单个节点", " A ", false) != "A" || requestedVariant("", " A ", true) != "A" {
		t.Fatal("a non-conversational variant was removed")
	}
}
