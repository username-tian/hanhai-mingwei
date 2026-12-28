//go:build integration

package component

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/permission"
)

// Drive the actual agent tools and renderer with a scripted writer, in-memory
// SQLite and object storage. No application login or real inference is involved.
func TestAgentDocumentDeliveryAcrossRetries(t *testing.T) {
	url, token := os.Getenv("DOCUMENT_SERVICE_E2E_URL"), os.Getenv("DOCUMENT_SERVICE_E2E_TOKEN")
	if url == "" || token == "" {
		t.Skip("requires an isolated document service")
	}
	const prompt = "请生成一份《企业 AI 知识库与智能办公解决方案》的 10 页 PPT，用于向企业管理层汇报。要求：16:9 宽屏，深蓝色科技商务风，简洁高级。包含项目背景、现有痛点、解决方案、系统架构、团队协作、知识库检索、智能文档生成、数据安全、实施计划和总结。每页突出一个主题，合理使用流程图、架构图和对比表格，避免大段文字。标题、文字、图表尽量可编辑，不编造实际业务数据。全程不依赖联网获取素材。必须实际生成可下载的 .pptx 文件，而不是仅输出内容大纲。"
	topics := []string{"项目背景", "现有痛点", "解决方案", "系统架构", "团队协作", "知识库检索", "智能文档生成", "数据安全", "实施计划", "总结"}
	deck := docgen.Deck{Title: "企业 AI 知识库与智能办公解决方案"}
	var pages []map[string]string
	for _, topic := range topics {
		pages = append(pages, map[string]string{"title": topic, "point": "验证" + topic, "layout": "bullets"})
		deck.Slides = append(deck.Slides, docgen.Slide{Title: topic, Bullets: []string{"先验证" + topic + "的可行性", "按试用反馈调整方案"}})
	}
	deck.Slides[1] = docgen.Slide{Title: topics[1], Layout: "table", Table: &docgen.Table{Header: []string{"现状", "改进方向"}, Rows: [][]string{{"资料分散", "统一检索"}, {"核对困难", "引用原文"}}}}
	deck.Slides[3] = docgen.Slide{Title: topics[3], Layout: "architecture", Layers: []docgen.Layer{{Name: "交互层", Items: []string{"对话", "文件预览"}}, {Name: "服务层", Items: []string{"权限校验", "检索"}}, {Name: "数据层", Items: []string{"原始资料", "索引"}}}}
	deck.Slides[5] = docgen.Slide{Title: topics[5], Layout: "process", Steps: []docgen.Step{{Title: "提问"}, {Title: "查找资料"}, {Title: "核对原文"}}}
	for _, i := range []int{1, 3, 5} {
		pages[i]["layout"] = deck.Slides[i].Layout
	}
	content, err := json.Marshal(deck)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := json.Marshal(map[string]any{"pages": pages})
	if err != nil {
		t.Fatal(err)
	}
	b := openDocuments(t, string(content))
	b.store.WithService(clientsvc.New(clientsvc.Options{BaseURL: url, Token: token}))
	planned(b, string(plan))
	ctx, state := documentsContext(t)
	state.Sys["message_id"], state.Sys["query"] = "agent-delivery-1", prompt
	run := func(tool, args string) string {
		t.Helper()
		out, err := documentTool(t, tool).InvokableRun(ctx, args)
		if err != nil {
			t.Fatal(err)
		}
		_, card := told(t, out)
		id, _ := card["doc_id"].(string)
		if id == "" {
			t.Fatal("no download id")
		}
		return id
	}
	const args = `{"request":"做 11 页，添加单独目录和封面","output_format":"pptx","style":"dark"}`
	first := run("GenerateDocument", args)
	if again := run("GenerateDocument", `{"request":"再做一遍","output_format":"pptx","variant":"新版本"}`); again != first || b.writer.asks != 2 {
		t.Fatalf("unexpected second delivery or model calls: same=%v calls=%d", again == first, b.writer.asks)
	}
	_, original, err := b.store.File(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	state.Sys["message_id"], state.Sys["query"] = "agent-delivery-2", "再生成一份，换浅色科技风"
	revised := run("ReviseDocument", toolArgs(t, map[string]string{"document_id": first, "feedback": "换浅色科技风"}))
	if revised == first {
		t.Fatal("explicit revision did not create a new version")
	}
	reopened, _ := documentsContext(t)
	history, err := b.store.Versions(reopened, revised)
	if err != nil || len(history) != 2 {
		t.Fatalf("history: %d versions, %v", len(history), err)
	}
	for _, id := range []string{first, revised} {
		view, err := b.store.Get(reopened, id)
		if err != nil || view.Health == nil || view.Health.Pages != 10 || view.Health.DeliveryError() != nil {
			t.Fatalf("invalid persisted delivery check: %v", err)
		}
		for _, issue := range view.Health.Issues {
			t.Logf("revised=%t page=%d %s %s", id == revised, issue.Page, issue.Severity, issue.Code)
		}
		_, file, err := b.store.File(reopened, id)
		if err != nil || (id == first) != bytes.Equal(file, original) {
			t.Fatalf("incorrect file version: %v", err)
		}
		if _, data, err := b.store.File(permission.WithIdentity(t.Context(), "member-2", "tenant-1"), id); err == nil || len(data) > 0 {
			t.Fatal("member read a private document")
		}
		z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
		if err != nil {
			t.Fatal(err)
		}
		xml := func(name string) string {
			t.Helper()
			r, err := z.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			p, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			return string(p)
		}
		meta := xml("ppt/presentation.xml")
		if strings.Count(meta, "<p:sldId ") != 10 || !strings.Contains(meta, `cx="12192000" cy="6858000"`) {
			t.Fatal("wrong slide count or aspect ratio")
		}
		for i, title := range topics {
			if !strings.Contains(xml(fmt.Sprintf("ppt/slides/slide%d.xml", i+1)), "<a:t>"+title+"</a:t>") {
				t.Fatalf("slide %d lacks editable heading %s", i+1, title)
			}
		}
		t.Logf("revised=%t 10 slides, %d bytes", id == revised, len(file))
	}
}
