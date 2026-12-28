package docgen

import (
	"slices"
	"strings"
	"testing"
)

const managementBrief = "请生成一份《企业 AI 知识库与智能办公解决方案》的 10 页 PPT，用于向企业管理层汇报。要求：16:9 宽屏，深蓝色科技商务风，简洁高级。包含项目背景、现有痛点、解决方案、系统架构、团队协作、知识库检索、智能文档生成、数据安全、实施计划和总结。每页突出一个主题，合理使用流程图、架构图和对比表格，避免大段文字。标题、文字、图表尽量可编辑，不编造实际业务数据。全程不依赖联网获取素材。必须实际生成可下载的 .pptx 文件，而不是仅输出内容大纲。"

func TestManagementBriefReservesExactlyTenContentSlides(t *testing.T) {
	request := Request{UserText: managementBrief, Text: "生成 11 页 PPT，另加封面和目录"}
	made, err := plan(request)
	if err != nil {
		t.Fatal(err)
	}
	topics := []string{"项目背景", "现有痛点", "解决方案", "系统架构", "团队协作", "知识库检索", "智能文档生成", "数据安全", "实施计划", "总结"}
	if made.Kind != KindSlides || made.Format != FormatPPTX || made.Path != PathTemplate || made.Title != "企业 AI 知识库与智能办公解决方案" || made.Pages != 10 || !made.noCover() || made.TOC == nil || *made.TOC || made.Look == nil || made.Look.Theme != "navy" || !slices.Equal(made.asked.slideTopics(), topics) {
		t.Fatalf("unexpected brief %+v, topics %v", made, made.asked.slideTopics())
	}
	_, planning := planMessages(request, made)
	requirements := askedOf(request, KindSlides)["requirements"]
	for _, text := range []string{planning, requirements} {
		for _, phrase := range []string{"第1页：项目背景", "第10页：总结", "architecture", "待验证"} {
			if !strings.Contains(text, phrase) {
				t.Errorf("missing %q in %s", phrase, text)
			}
		}
	}
	deck := &Deck{}
	for _, topic := range topics {
		deck.Slides = append(deck.Slides, Slide{Title: topic})
	}
	if made.checkAgenda(deck) == nil {
		t.Fatal("accepted a missing architecture diagram")
	}
	deck.Slides[3].Layout = LayoutArchitecture
	deck.Slides[3].Layers = []Layer{{Name: "应用", Items: []string{"对话"}}, {Name: "存储", Items: []string{"索引"}}}
	if err := made.checkAgenda(deck); err != nil {
		t.Fatal(err)
	}
	deck.Slides[4].Title = topics[0]
	if made.checkAgenda(deck) == nil {
		t.Fatal("accepted a displaced topic")
	}
	deck.Slides[4].Title = topics[4]
	deck.Slides = append(deck.Slides, Slide{Title: "结束"})
	if made.checkAgenda(deck) == nil {
		t.Fatal("accepted an eleventh slide")
	}
}

func TestShortListsDoNotSilentlyOverrideCoverChoices(t *testing.T) {
	for _, text := range []string{
		"做3页PPT，要封面，包含甲、乙和丙。每页一个主题",
		"做3页PPT，要目录，包含甲、乙和丙。每页一个主题",
		"做3页PPT，包含甲、乙和丙",
		"做3页PPT，包含甲、乙和乙。每页一个主题",
		"做约3页PPT，包含甲、乙和丙。每页一个主题",
		"做3页PPT，不要包含甲、乙和丙。每页一个主题",
	} {
		if got := briefOf(Request{Text: text}).slideTopics(); len(got) != 0 {
			t.Errorf("%s: %v", text, got)
		}
	}
	if got := askedOf(Request{Path: PathFree, Text: "做一份PPT，不要封面"}, KindSlides)["requirements"]; strings.Contains(got, "第一页用封面") {
		t.Fatal(got)
	}
}

func TestNamedTechStyleIsNotRelativeToPreviousTheme(t *testing.T) {
	for _, current := range []string{"navy", "fresh", "dark"} {
		style, _, ok := restyleOf("再生成一份，换浅色科技风", &Content{Theme: current})
		if !ok || style.Theme != "fresh" {
			t.Errorf("%s: %+v", current, style)
		}
	}
	if got := themeOfWords("不要深蓝色科技商务风，换成浅色科技风"); got != "fresh" {
		t.Fatal(got)
	}
}
