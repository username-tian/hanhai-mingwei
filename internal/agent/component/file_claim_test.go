package component

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/agent/runtime"
)

// An answer that is wrong about a file gets a note that says what happened;
// one that is right about it, or that answers a question which asked for no
// file, gets none.
func TestFileClaimNoteCorrectsWhatIsWrongAboutAFile(t *testing.T) {
	asked := "请把制度整理成一份 Word 文档，生成后给我下载。"
	for _, tc := range []struct {
		name, content, question string
		downloads                int
		want                     string
	}{
		{"claims a file where none was made", "已生成新版本，请点击附件卡片下载。", asked, 0, noteNoFile},
		{"claims in English where none was made", "The document has been generated, download it below.", "Generate a PDF report for me.", 0, noteNoFileEN},
		{"says it could not where one was made", "我无法执行这个请求，我看不到任何附件。", "只把第三条的标题改一下，给我新版本。", 1, noteHasFile},
		{"says it could not where none was made", "我无法执行这个请求，没有实际的文档生成能力。", asked, 0, ""},
		{"says it made one and one was made", "已生成新版本，请点击附件卡片下载。", asked, 1, ""},
		{"is asked no file", "在卡片上点击下载即可下载。", "怎么下载文件？", 0, ""},
		{"names a file without asking for one", "可以下载附件", "附件卡片是什么？", 0, ""},
		{"says it failed and none was made", "生成失败，请稍后再试。", asked, 0, ""},
	} {
		if got := fileClaimNote(tc.content, tc.downloads, tc.question); got != tc.want {
			t.Errorf("%s: note = %q, want %q", tc.name, strings.TrimSpace(got), strings.TrimSpace(tc.want))
		}
	}
}

// The note reaches the answer a user reads: the Agent adds it to its content
// when the model says a file was made and the run made none.
func TestTheAgentAnswersWithTheNoteWhenNoFileWasMade(t *testing.T) {
	withAgentRunner(t, func(_ context.Context, _ AgentParam) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, Content: "已生成新版本，请点击附件卡片下载。"}, nil
	})
	state := canvas.NewCanvasState("r1", "t1")
	if state.Sys == nil {
		state.Sys = map[string]any{}
	}
	state.Sys["query"] = "请把制度整理成一份 Word 文档，生成后给我下载。"
	out, err := NewAgentComponent(AgentParam{ModelID: "stub"}).Invoke(runtime.WithState(t.Context(), state), nil, map[string]any{"user_prompt": "q"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	content, _ := out["content"].(string)
	if !strings.Contains(content, "已生成新版本，请点击附件卡片下载。") || !strings.Contains(content, "系统提示：本次并没有生成或修改文件") {
		t.Fatalf("content = %q, want the model's words followed by the note", content)
	}
	if _, has := out["downloads"]; has {
		t.Fatalf("no file was made, and the output says one was: %v", out["downloads"])
	}
}
