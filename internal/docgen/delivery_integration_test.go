//go:build integration

package docgen

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// Exercise the Go planning, delivery and revision code with the real renderer.
// The content is a fixture. No chat model, account or object store is used.
func deliveryGenerator(t *testing.T) *Generator {
	t.Helper()
	url, token := os.Getenv("DOCUMENT_SERVICE_E2E_URL"), os.Getenv("DOCUMENT_SERVICE_E2E_TOKEN")
	if url == "" || token == "" {
		t.Skip("requires an isolated document service")
	}
	return &Generator{Service: clientsvc.New(clientsvc.Options{BaseURL: url, Token: token})}
}

func deliveryXML(t *testing.T, data []byte, part string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open(part)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	text, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestRealDeliveryAndRestyle(t *testing.T) {
	g := deliveryGenerator(t)
	req := Request{UserText: managementBrief}
	made, err := plan(req)
	if err != nil {
		t.Fatal(err)
	}
	topics := made.asked.slideTopics()
	if len(topics) != 10 {
		t.Fatalf("missing topics %v", topics)
	}
	deck := &Deck{Title: "项目背景"}
	for _, title := range topics {
		deck.Slides = append(deck.Slides, Slide{Title: title, Bullets: []string{"试点范围待评审", "以实际验证结果为准"}})
	}
	deck.Slides[1] = Slide{Title: topics[1], Layout: LayoutTable, Table: &Table{Header: []string{"现状", "建议"}, Rows: [][]string{{"人工查找", "按权限检索"}, {"手工整理", "辅助起草"}}}}
	deck.Slides[3] = Slide{Title: topics[3], Layout: LayoutArchitecture, Layers: []Layer{{Name: "交互层", Items: []string{"对话", "来源预览"}}, {Name: "服务层", Items: []string{"权限复核", "知识检索"}}, {Name: "数据层", Items: []string{"原始文件", "索引"}}}}
	deck.Slides[5] = Slide{Title: topics[5], Layout: LayoutProcess, Steps: []Step{{Title: "提出问题"}, {Title: "查询资料"}, {Title: "核对引用"}}}
	if err := made.checkAgenda(deck); err != nil {
		t.Fatal(err)
	}
	first := &Result{Content: &Content{Format: FormatPPTX, Kind: KindSlides, Path: PathTemplate, Deck: deck}}
	made.themed(first.Content)
	if err := g.deliver(t.Context(), first, &run{scoped: true, count: true, made: made}, nil); err != nil {
		t.Fatal(err)
	}
	second, err := g.Revise(t.Context(), first, req, "再生成一份，换浅色科技风")
	if err != nil {
		t.Fatal(err)
	}
	if first.Content.Theme != "navy" || second.Content.Theme != "fresh" || first.Content.Deck.Title != made.Title {
		t.Fatalf("themes %s/%s title %q", first.Content.Theme, second.Content.Theme, first.Content.Deck.Title)
	}
	// Random shape IDs also differ between renders. Compare the actual colors
	// and all editable text, so a new UUID cannot pass for a new style.
	colors := regexp.MustCompile(`<a:srgbClr val="[0-9a-fA-F]{6}"`)
	text := regexp.MustCompile(`<a:t>[^<]*</a:t>`)
	for i := range topics {
		part := fmt.Sprintf("ppt/slides/slide%d.xml", i+1)
		before, after := deliveryXML(t, first.File, part), deliveryXML(t, second.File, part)
		if strings.Join(colors.FindAllString(before, -1), "") == strings.Join(colors.FindAllString(after, -1), "") {
			t.Fatalf("unchanged colors on slide %d", i+1)
		}
		if strings.Join(text.FindAllString(before, -1), "") != strings.Join(text.FindAllString(after, -1), "") {
			t.Fatalf("changed text on slide %d", i+1)
		}
	}
	for _, result := range []*Result{first, second} {
		if err := result.Checkup.DeliveryError(); err != nil {
			t.Fatal(err)
		}
		presentation := deliveryXML(t, result.File, "ppt/presentation.xml")
		if strings.Count(presentation, "<p:sldId ") != 10 || result.Checkup.Pages != 10 {
			t.Fatalf("unexpected slide count: %+v", result.Checkup)
		}
		if !regexp.MustCompile(`<p:sldSz cx="12192000" cy="6858000"`).MatchString(presentation) {
			t.Fatal("not widescreen")
		}
		for i, title := range topics {
			slide := deliveryXML(t, result.File, fmt.Sprintf("ppt/slides/slide%d.xml", i+1))
			if !strings.Contains(slide, title) || !strings.Contains(slide, "<a:t>") {
				t.Fatalf("missing editable heading %s", title)
			}
			if i > 0 && strings.Contains(slide, "项目背景") {
				t.Fatalf("duplicated topic on slide %d", i+1)
			}
			if i == 1 && (!strings.Contains(slide, "人工查找") || !strings.Contains(slide, "按权限检索")) {
				t.Fatal("comparison text missing")
			}
			if i == 5 && (!strings.Contains(slide, "提出问题") || !strings.Contains(slide, "核对引用")) {
				t.Fatal("process steps missing")
			}
			if i == 3 && (!strings.Contains(slide, "权限复核") || !strings.Contains(slide, "交互层") || strings.Count(slide, "<p:sp>") < 6) {
				t.Fatal("architecture missing text or shapes")
			}
		}
		t.Logf("PPTX %s: %d slides, %d bytes", result.Content.Theme, result.Checkup.Pages, len(result.File))
	}
}

func TestRealDeliveryOfScopedWordEditAndPDF(t *testing.T) {
	g := deliveryGenerator(t)
	first := report()
	first.Content.Document.Blocks = []Block{{Type: "p", Text: "备用金100万元"}, {Type: "p", Text: "预算100万元"}}
	req := Request{Text: "生成一份预算 Word，不加封面和目录", Format: FormatDOCX}
	made, err := plan(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = g.deliver(t.Context(), first, &run{made: made, scoped: true}, nil); err != nil {
		t.Fatal(err)
	}
	second, err := g.Revise(t.Context(), first, req, "只改第二段预算100万元为120万元，其他内容保持不变")
	if err != nil {
		t.Fatal(err)
	}
	for i, result := range []*Result{first, second} {
		if err := result.Checkup.DeliveryError(); err != nil {
			t.Fatal(err)
		}
		body := deliveryXML(t, result.File, "word/document.xml")
		if !strings.Contains(body, "备用金100万元") || !strings.Contains(body, []string{"预算100万元", "预算120万元"}[i]) || strings.Contains(body, []string{"预算120万元", "预算100万元"}[i]) {
			t.Fatalf("incorrect Word revision %d", i)
		}
		t.Logf("Word revision %d, %d bytes", i, len(result.File))
	}
	mixed, err := g.Revise(t.Context(), first, req, "把第二段预算100万元改为120万元，配色换成绿色")
	if err != nil {
		t.Fatal(err)
	}
	if mixed.Question != nil || len(mixed.Changes) != 2 || mixed.Content.Design == nil || mixed.Content.Design.Brand == nil || mixed.Content.Design.Brand.Primary != "#0F766E" {
		t.Fatalf("combined revision missing a change: %+v, %+v", mixed.Changes, mixed.Question)
	}
	body := deliveryXML(t, mixed.File, "word/document.xml")
	if !strings.Contains(body, "预算120万元") || !strings.Contains(body, "备用金100万元") {
		t.Fatal("combined edit lost its target or changed other amounts")
	}
	if first.Content.Document.Blocks[1].Text != "预算100万元" {
		t.Fatal("changed original")
	}
	pdf, err := g.Write(t.Context(), Input{Format: FormatPDF, Kind: KindDocument, Request: "生成1页PDF，不加封面和目录", Text: "# 试点报告\n\n仅作合成测试，不含业务资料。"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf.File, []byte("%PDF-")) || pdf.Checkup.Pages != 1 || pdf.Checkup.DeliveryError() != nil {
		t.Fatalf("bad PDF: %+v", pdf.Checkup)
	}
	t.Logf("PDF %d pages, %d bytes", pdf.Checkup.Pages, len(pdf.File))
}
