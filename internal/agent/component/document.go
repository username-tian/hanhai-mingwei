//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

// Documents made in a conversation. A model writes one from what was asked and
// the material given, or text a caller already had is written up; the document
// service lays it out and renders it, except a spreadsheet, whose tables are
// written to their file as they are; what comes out is kept with the image of
// each page, and told about with what is wrong with it, what a revision
// changed and why, and quick tags to pick from. The agent tools, the canvas
// node and a message's export all go the same way. The one thing kept as it
// is, is a file a caller filled in itself: an uploaded Word or Excel template.

package component

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	office "hanhai-mingwei/internal/agent/component/officetemplate"
	"hanhai-mingwei/internal/agent/runtime"
	agenttool "hanhai-mingwei/internal/agent/tool"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/docgen"
	docgenstore "hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
)

// documents is the store of the running process's generated documents. A test
// puts a store of its own here.
var documents = docgenstore.Default

// documentContext is the context and the conversation a document of this run
// belongs to. Who asks is read off the canvas state when the context does not
// say. It names no user message: what a canvas node delivers is told apart by
// the node, and only the Agent's tools tell a document by the turn.
func documentContext(ctx context.Context) (context.Context, docgenstore.Conversation) {
	var conversation docgenstore.Conversation
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return ctx, conversation
	}
	userID, _ := state.GetSysString("user_id")
	tenantID, _ := state.GetSysString("tenant_id")
	if tenantID == "" {
		tenantID = userID
	}
	if userID != "" && permission.UserIDFromContext(ctx) == "" {
		ctx = permission.WithIdentity(ctx, userID, tenantID)
	}
	conversation.SessionID, _ = state.GetSysString("session_id")
	conversation.CanvasID, _ = state.GetSysString("canvas_id")
	return ctx, conversation
}

// turnID is the user message that asked in this turn, when the run is a turn
// of a conversation.
func turnID(ctx context.Context) string {
	if state, err := runtime.GetStateFromContext(ctx); err == nil && state != nil {
		messageID, _ := state.GetSysString("message_id")
		return strings.TrimSpace(messageID)
	}
	return ""
}

// asked is what the user said in this turn, word for word.
func asked(ctx context.Context) string {
	if state, err := runtime.GetStateFromContext(ctx); err == nil && state != nil {
		if query, _ := state.GetSysString("query"); query != "" {
			return query
		}
	}
	return ""
}

// lookSpoken is a turn that speaks of how a document is to look.
var lookSpoken = regexp.MustCompile(`风格|画风|配色|颜色|色调|色系|字体|版式|版面|排版|留白|观感|外观|简约|简洁|极简|科技感|科技风|商务[风蓝]|活泼|清新|复古|卡通|深色|暗色|暗黑|浅色|亮色|明亮|衬线|宋体|楷体|黑体|红色|绿色|蓝色|橙色|黄色|紫色|金色|青色|棕色|(?i:style|theme|colou?r|palette|font)`)

// lookRefusal is a refusal that stands by a look a turn names. 别 is one only
// at the start of a clause, as elsewhere.
var lookRefusal = regexp.MustCompile(`(?:不要|不用|不需要|不想|不喜欢|别再|换掉|去掉|去除|[，。；,;\n！!？?]\s*别)[^，。；,;\n！!？?]{0,4}$`)

// theLook is the look a document is asked for beside the request: what the
// model wrote of it, where those are the user's own words of the turn, or where
// the turn said nothing of the look, as on a turn that only says to go on.
// Where the user spoke of the look and the model wrote what the user did not,
// or a look the user just refused, the model's words are left out: they would
// be asked for as a requirement, over the user's words.
func theLook(written, spoken string) string {
	written = strings.TrimSpace(written)
	if written == "" || spoken == "" || !lookSpoken.MatchString(spoken) {
		return written
	}
	if strings.Contains(strings.ToLower(spoken), strings.ToLower(written)) && !lookRefused(spoken, written) {
		return written
	}
	return ""
}

// lookRefused says a turn refuses a look wherever it names it, as "不要深色"
// refuses 深色: a refusal stands right before each place the look is named.
func lookRefused(spoken, look string) bool {
	// The pause put in front makes the start of the turn the start of a clause.
	spoken, look = "，"+strings.ToLower(spoken), strings.ToLower(look)
	refused := false
	for at := 0; ; {
		found := strings.Index(spoken[at:], look)
		if found < 0 {
			return refused
		}
		at += found
		before := []rune(spoken[:at])
		if edge := strings.TrimSpace(string(before[max(0, len(before)-8):])); !lookRefusal.MatchString(edge) {
			return false
		}
		refused = true
		at += len(look)
	}
}

// DocumentTold is what a generated document adds to its download entry: the
// image of each page, what is wrong with them if anything, what a revision
// changed, the quick tags offered and a question asked instead of a revision.
type DocumentTold struct {
	Status    string             `json:"status,omitempty"`
	ExpiresAt *time.Time         `json:"expires_at,omitempty"`
	Expired   bool               `json:"expired,omitempty"`
	Saved     bool               `json:"saved,omitempty"`
	Pages     []docgenstore.Page `json:"pages,omitempty"`
	Health    *docgen.Checkup    `json:"health,omitempty"`
	Issues    []string           `json:"issues,omitempty"`
	Changes   []docgen.Change    `json:"changes,omitempty"`
	Tags      []docgen.Tag       `json:"tags,omitempty"`
	Question  *docgen.EitherOr   `json:"question,omitempty"`
	Notes     []string           `json:"notes,omitempty"`
}

// downloadOf is the download entry of a kept document.
func downloadOf(view *docgenstore.View) DownloadInfo {
	return DownloadInfo{
		DocID: view.ID, Filename: view.Filename, MimeType: view.MimeType, Size: int(view.Size),
		URL: view.DownloadURL, PreviewURL: view.PreviewURL,
		DocumentTold: DocumentTold{
			Status: view.Status, ExpiresAt: &view.ExpiresAt, Expired: view.Expired, Saved: view.Saved,
			Pages: view.Pages, Health: view.Health, Issues: view.Issues, Changes: view.Changes, Tags: view.Tags,
			Question: view.Question, Notes: view.Notes,
		},
	}
}

// documentSaid is what the model is told of a finished document, to tell the
// user: the file, what a revision changed and why, what is still wrong with
// the pages, a question it must pass on, and the quick tags the user can pick.
func documentSaid(view *docgenstore.View, revised bool) string {
	var said strings.Builder
	kind := docgen.Format(view.Format).Label()
	if len(view.Pages) > 0 {
		kind = fmt.Sprintf("%s，%d 页", kind, len(view.Pages))
	}
	// 工单 P0-4 t9A4: 待澄清（Question）是询问，不是成功——不再先写
	// "已按要求修改"，也不附下载卡；原稿引用由调用方给出。
	if view.Question != nil {
		// 工单 GLM复核-1223 P0-1.3: 拒绝原因（Why）要能让用户看见。
		if view.Question.Why != "" {
			fmt.Fprintf(&said, "《%s》还没改：%s。A. %s；B. %s。选择后我再修改。",
				view.Filename, view.Question.Why, view.Question.A, view.Question.B)
		} else {
			fmt.Fprintf(&said, "《%s》还没改：需要你先选一个修改方向。A. %s；B. %s。选择后我再修改。",
				view.Filename, view.Question.A, view.Question.B)
		}
	} else if revised {
		fmt.Fprintf(&said, "已按要求修改文档《%s》（%s），新版本可在下方下载。", view.Filename, kind)
		said.WriteString("改动：")
		for i, change := range view.Changes {
			fmt.Fprintf(&said, "%d. %s", i+1, change.What)
			if change.Why != "" {
				said.WriteString("（" + change.Why + "）")
			}
			said.WriteString(" ")
		}
	} else {
		fmt.Fprintf(&said, "已生成文档《%s》（%s），可在下方下载。", view.Filename, kind)
	}
	if len(view.Issues) > 0 {
		said.WriteString("请核对以下问题：" + strings.Join(view.Issues, "；") + "。")
	}
	if len(view.Tags) > 0 {
		labels := make([]string, 0, len(view.Tags))
		for _, tag := range view.Tags {
			labels = append(labels, tag.Label)
		}
		said.WriteString("可继续修改：" + strings.Join(labels, "、") + "。")
	}
	// The attachment carries the document ID. Tool instructions must not enter the answer.
	return said.String()
}

// documentAnswer is a tool's result: what the model is told, and the file as
// a download entry, which the Message node renders as a download card.
func documentAnswer(said string, downloads ...DownloadInfo) (string, error) {
	reply := map[string]any{"content": said}
	if len(downloads) > 0 {
		reply["_DOWNLOADS"] = downloads
	}
	out, err := json.Marshal(reply)
	if err != nil {
		return "", fmt.Errorf("marshal the document's result: %w", err)
	}
	return string(out), nil
}

// documentError is a tool's failure, told to the model with a nil Go error:
// it tells the user, or tries another way.
func documentError(name string, err error) (string, error) {
	out, marshalErr := json.Marshal(map[string]string{"_ERROR": name + ": " + err.Error()})
	if marshalErr != nil {
		return fmt.Sprintf(`{"_ERROR":%q}`, name+": the result could not be written"), nil
	}
	return string(out), nil
}

// kindOf folds what a model wrote for a kind to the kind.
func kindOf(raw string) docgen.Kind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "slides", "slide", "ppt", "deck", "幻灯片", "演示文稿":
		return docgen.KindSlides
	case "document", "doc", "文档", "报告":
		return docgen.KindDocument
	}
	return ""
}

// pathOf folds what a model wrote for a layout path to the path. What is not
// a path is an error.
func pathOf(raw string) (docgen.Path, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "template", "模板":
		return docgen.PathTemplate, nil
	case "free", "自由":
		return docgen.PathFree, nil
	case "markdown", "定稿":
		return docgen.PathMarkdown, nil
	}
	return "", fmt.Errorf("%q is not a path: template, free or markdown", raw)
}

const generateDocumentToolName = "generate_document"

const generateDocumentToolDescription = "按用户的要求生成文档（Word、PPT、PDF、Excel、Markdown、HTML、TXT），以可下载附件的形式返回给用户；Word、PPT、PDF 另带逐页预览图。" +
	"只在用户明确要求把内容整理成文档、报告、演示文稿，或要求导出、下载为上述任一格式时调用；用户没有要文件时直接在回答里作答，不要主动生成。" +
	"用户明确说不要文件、不用生成、只要正文或先在聊天里看时不要调用，直接在回答里给出内容；用户只是打招呼或在问怎么做时，直接回答。" +
	"output_format 用 xlsx 只在用户明确要 Excel、电子表格或 .xlsx 文件时（如“整理成 Excel 表格”），并把表格的行列数据完整写进 content；用户没有提到 Excel 就不要生成表格文件。" +
	"request 用用户的话写全用户提出的要求：主题、页数、读者、用途、风格、要什么和不要什么，不要只留主题。" +
	"用户这一轮说得明确的要求以用户原话为准：request 和 style 里不要写成与之不同的页数、风格或封面目录；用户这一轮换了风格时，style 只传新的。" +
	"request 和 content 都传时，由模型依据 content 里的资料按 request 撰写：资料里没有的数字和事实不要编，检索到的原文要点、数据、表格都要放进 content。" +
	"只传 content 时，content 被当作定稿，只排版、不改写。" +
	"用户上传了 Word/Excel 模板并要求按模板填写时，output_format 用 template，template_file 传上传的文件名，content 写成字段名到取值的 JSON 对象。" +
	"生成文档只用这一个工具，不要在回答里粘贴整篇正文；同一条用户消息里，同一份文档只调用一次，重复调用不会得到新的文件。" +
	"用户一次要同一格式的几份不同方案时才调用几次，并用 variant 给每套一个不同的名字。"

// generateDocumentArgs is the JSON shape the model sends into InvokableRun.
type generateDocumentArgs struct {
	Request      string `json:"request" doc:"要生成的文档是什么，用用户的话：主题、用途、读者、页数或结构上的要求。content 已经是定稿、只需要排版时可以不传。"`
	Content      string `json:"content" doc:"写进文档的资料：检索到的原文要点、数据、表格、草稿；只传它时它就是定稿。output_format 为 template 时，这里是字段名到取值的 JSON 对象，例如 {\"姓名\": \"张三\", \"日期\": \"2026-01-01\"}。"`
	OutputFormat string `json:"output_format" doc:"文档格式：docx、pptx、pptx-images（图片版 PPT）、pdf、xlsx（Excel 表格）、markdown、html、txt、template。不传或传 auto 时根据要求自动判断。"`
	Path         string `json:"path" doc:"版式怎么来：template（默认，系统版式，只写内容）、free（模型自己写每页版式，要求很高时才用）、markdown（content 是定稿，只排版不改写）。"`
	Filename     string `json:"filename" doc:"文件名，不含扩展名。不传时按文档标题命名。"`
	Style        string `json:"style" doc:"风格要求，用用户的话，如“商务”“深蓝”“简洁”。"`
	Kind         string `json:"kind" doc:"幻灯片还是文档：slides、document。不传时按格式判断。"`
	Thinking     bool   `json:"thinking" doc:"用户打开了深度思考时为 true。"`
	TemplateFile string `json:"template_file" doc:"用户已上传的模板文件名。output_format 为 template 时必填。"`
	Variant      string `json:"variant" doc:"用户一次要同一格式的几份不同方案时，用来区分每一套的名字，如“方案一”“方案二”，每次调用各传一个；只要一份时不传。"`
}

// generateDocumentTool lets an Agent have a document made. The tool result
// carries the file as a `_DOWNLOADS` entry, so the Message node renders it as
// a download card, and says what is still wrong with the pages and what the
// user can pick next.
type generateDocumentTool struct {
	info *schema.ToolInfo
}

func newGenerateDocumentTool(params map[string]any) (tool.BaseTool, error) {
	if len(params) != 0 {
		return nil, fmt.Errorf("agent tool: tool %q does not accept node-level params", generateDocumentToolName)
	}
	info, err := agenttool.BuildToolInfo(generateDocumentToolName, generateDocumentToolDescription, generateDocumentArgs{})
	if err != nil {
		return nil, err
	}
	return &generateDocumentTool{info: info}, nil
}

var _ tool.InvokableTool = (*generateDocumentTool)(nil)

// Info returns the tool's metadata for the chat model.
func (g *generateDocumentTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return g.info, nil
}

// InvokableRun has the document made and returns what the model is told plus
// the `_DOWNLOADS` entry. What the user said in this turn comes first: a model
// may call the tool for a turn that asked no file, and what it wrote of the
// request and of the look is passed on beside the user's words, never in their
// place. A turn that says nothing leaves the request to the model.
func (g *generateDocumentTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	ctx, conversation := documentContext(ctx)
	spoken := asked(ctx)
	if kind, cue := whyNoFile(spoken, conversation.SessionID != ""); cue != "" {
		return documentAnswer(noFileSaid(kind, cue))
	}
	var args generateDocumentArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return documentError(generateDocumentToolName, fmt.Errorf("parse arguments: %w", err))
	}
	// A model may open what it wrote with a reasoning block.
	request := strings.TrimSpace(common.StripThinkTrailing(args.Request))
	content := strings.TrimSpace(common.StripThinkTrailing(args.Content))
	// What the message already has of this format and this delivery is
	// answered, and not made again.
	conversation.MessageID, conversation.Variant = turnID(ctx), requestedVariant(spoken, args.Variant, conversation.SessionID != "")
	format, err := docgen.NormalizeFormat(args.OutputFormat)
	if err != nil {
		return documentError(generateDocumentToolName, err)
	}
	// A model can name the wrong output type. Only override it for an
	// unambiguous destination, never for an input attachment or a template.
	if format != docgen.FormatTemplate && conversation.SessionID != "" {
		if wanted := requestedOutput(spoken); wanted != "" && wanted != format {
			if request == "" && format != "" {
				return documentError(generateDocumentToolName, fmt.Errorf("用户要求 %s，请按原要求重新生成内容和文件，不要改用 %s", wanted, format))
			}
			format = wanted
		}
	}
	path, err := pathOf(args.Path)
	if err != nil {
		return documentError(generateDocumentToolName, err)
	}

	var view *docgenstore.View
	switch {
	case format == docgen.FormatTemplate:
		view, err = fillTemplate(ctx, args.TemplateFile, content, request, args.Filename, conversation)
	case path == docgen.PathMarkdown || request == "":
		// The text is the document, when it is all the model gave or was said
		// to be final: it is laid out as it is, and no model rewrites it.
		// What the user asked in this turn is read for a format it names. A
		// call with no request comes here as well, so that the request kept of
		// a document a model writes is never empty.
		view, err = documents().Write(ctx, docgen.Input{Text: content, Format: format, Kind: kindOf(args.Kind), Request: spoken}, conversation)
	default:
		// The user's words of the turn are the request, in a field of their
		// own; what the model wrote of them is a reading of them that stands in
		// only where the user said nothing.
		view, err = documents().Generate(ctx, docgen.Request{
			UserText: spoken, Text: request, Material: content, Format: format, Kind: kindOf(args.Kind), Path: path,
			Filename: args.Filename, Style: theLook(args.Style, spoken), Thinking: args.Thinking,
		}, conversation)
	}
	if err != nil {
		return documentError(generateDocumentToolName, err)
	}
	return documentAnswer(documentSaid(view, false), downloadOf(view))
}

const reviseDocumentToolName = "revise_document"

const reviseDocumentToolDescription = "按用户的意见修改已生成的文档，返回新版本的下载附件，并说明改了什么、为什么。" +
	"用户看了 generate_document 或 revise_document 的结果后提出修改意见时调用，例如“文字太多”“换个风格”“第三页重做”“表格加一列合计”，也包括只说了“不好看”。" +
	"feedback 原样传用户的话，不要自己概括；用户只说不好看时系统会先看图评审再改，可能反问一个二选一的问题。表格没有页面可看，直接按意见改出新一版。" +
	"同一条用户消息里对同一份文档只调用一次，这条消息里的全部修改意见都放进 feedback：重复调用不会得到新的版本，返回的是这条消息已经改出的那一版。" +
	"用户一次要同一份文档的几种不同改法时才调用几次，并用 variant 给每种改法一个不同的名字。"

// reviseDocumentArgs is the JSON shape the model sends into InvokableRun.
type reviseDocumentArgs struct {
	DocumentID string `json:"document_id" doc:"要修改的文档的 id，取自上一次 generate_document 或 revise_document 结果里的 doc_id。本轮对话只生成过一份文档时可以不传。"`
	Feedback   string `json:"feedback" doc:"用户的修改意见，原话。"`
	Variant    string `json:"variant" doc:"用户一次要同一份文档的几种不同改法时，用来区分每种改法的名字，如“保守”“大胆”，每次调用各传一个；只要一种改法时不传。"`
}

// mostRecent is how many of a conversation's latest documents are looked
// through for the one the user means.
const mostRecent = 20

// currentDocument is the document of a conversation the user means when they
// name none: the one made last that a model can revise again. A file only
// kept, a message's export and a version that is not finished are stepped
// over.
// 工单 P0-4: 会话 ID 为空时禁止跨会话查找；可修改候选按原文链分组——同一份
// 原稿的多个版本只算一个候选，多个候选时不猜，报错让模型向用户要 doc_id。
func currentDocument(ctx context.Context, sessionID string) (string, error) {
	if sessionID == "" {
		return "", errors.New("no conversation id in this turn: the document to revise must be named by its doc_id")
	}
	latest, total, err := documents().List(ctx, sessionID, 1, mostRecent)
	if err != nil {
		return "", err
	}
	return selectRevisionTarget(latest, total)
}

// Infer a target only for one unambiguous revision chain. Never pick a
// different file because the newest file cannot be revised.
func selectRevisionTarget(latest []*docgenstore.View, total int64) (string, error) {
	if len(latest) == 0 {
		return "", errors.New("当前会话没有可修改的文件，请先生成文件")
	}
	choose := errors.New("请在要修改的文件卡片上选择修改，避免改错原稿")
	if total > int64(len(latest)) {
		return "", choose
	}
	byID := make(map[string]*docgenstore.View, len(latest))
	for _, v := range latest {
		byID[v.ID] = v
	}
	head := latest[0]
	if head.Status == entity.GeneratedDocumentStatusClarify {
		head = byID[head.ParentID]
	}
	if head == nil || head.Status != entity.GeneratedDocumentStatusReady || docgen.CheckRevision(&docgen.Content{Path: docgen.Path(head.Path), Format: docgen.Format(head.Format)}) != nil {
		return "", choose
	}
	for v := head; v != nil; v = byID[v.ParentID] {
		delete(byID, v.ID)
	}
	for _, v := range byID {
		if v.Status != entity.GeneratedDocumentStatusClarify {
			return "", choose
		}
	}
	return head.ID, nil
}

// reviseDocumentTool lets an Agent have a document revised from what the user
// said against it.
type reviseDocumentTool struct {
	info *schema.ToolInfo
}

func newReviseDocumentTool(params map[string]any) (tool.BaseTool, error) {
	if len(params) != 0 {
		return nil, fmt.Errorf("agent tool: tool %q does not accept node-level params", reviseDocumentToolName)
	}
	info, err := agenttool.BuildToolInfo(reviseDocumentToolName, reviseDocumentToolDescription, reviseDocumentArgs{})
	if err != nil {
		return nil, err
	}
	return &reviseDocumentTool{info: info}, nil
}

var _ tool.InvokableTool = (*reviseDocumentTool)(nil)

// Info returns the tool's metadata for the chat model.
func (r *reviseDocumentTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return r.info, nil
}

// InvokableRun has the document revised and returns the new version as a
// `_DOWNLOADS` entry with what changed.
func (r *reviseDocumentTool) InvokableRun(ctx context.Context, argsJSON string, _ ...tool.Option) (string, error) {
	ctx, conversation := documentContext(ctx)
	spoken := strings.TrimSpace(asked(ctx))
	if kind, cue := whyNoFile(spoken, conversation.SessionID != ""); cue != "" {
		return documentAnswer(noFileSaid(kind, cue))
	}
	var args reviseDocumentArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return documentError(reviseDocumentToolName, fmt.Errorf("parse arguments: %w", err))
	}
	// The tool call may paraphrase away a negation, amount or paragraph.
	// Prefer the user's actual turn whenever this is a conversational run.
	feedback := spoken
	if feedback == "" {
		feedback = strings.TrimSpace(common.StripThinkTrailing(args.Feedback))
	}
	id := strings.TrimSpace(args.DocumentID)
	if id == "" {
		// What the user means is the document this conversation made last.
		found, err := currentDocument(ctx, conversation.SessionID)
		if err != nil {
			return documentError(reviseDocumentToolName, err)
		}
		id = found
	} else {
		source, err := documents().Get(ctx, id)
		if err != nil {
			return documentError(reviseDocumentToolName, err)
		}
		if conversation.SessionID == "" || source.SessionID != conversation.SessionID {
			return documentError(reviseDocumentToolName, errors.New("请在原会话中选择要修改的文件"))
		}
	}
	// What the message already changed of the document, in this delivery, is
	// answered, and not revised again.
	conversation.MessageID, conversation.Variant = turnID(ctx), requestedVariant(spoken, args.Variant, conversation.SessionID != "")
	view, err := documents().ReviseIn(ctx, id, feedback, conversation)
	if err != nil {
		return documentError(reviseDocumentToolName, err)
	}
	if view.Question != nil {
		return documentAnswer(documentSaid(view, true))
	}
	return documentAnswer(documentSaid(view, true), downloadOf(view))
}

func init() {
	agenttool.Register(generateDocumentToolName, newGenerateDocumentTool)
	agenttool.Register(reviseDocumentToolName, newReviseDocumentTool)
	Register(componentNameDocsGenerator, NewDocsGenerator)
	Register(componentNameDocGenerator, NewDocsGenerator)
}

// A Word or Excel template the user uploaded, filled with the fields a model
// wrote.

// uploadedFile is the descriptor of one file the user uploaded in a
// conversation. service/agent.go keeps the same map under sys.file_refs, so
// the original bytes can be read back.
type uploadedFile struct {
	ID        string
	Name      string
	CreatedBy string
}

// uploadedTemplate is the uploaded Word or Excel file a template was asked to
// be by name. Nothing is picked on the model's or the user's behalf: a name
// that names none of the uploads is refused.
func uploadedTemplate(ctx context.Context, name string) (uploadedFile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return uploadedFile{}, errors.New("output_format is template: template_file must name the Word or Excel template the user uploaded")
	}
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return uploadedFile{}, fmt.Errorf("no file was uploaded in this conversation: ask the user to upload the template %q", name)
	}
	raw, _ := state.GetSys("file_refs")
	var refs []uploadedFile
	appendRef := func(item any) {
		m, ok := item.(map[string]any)
		if !ok {
			return
		}
		ref := uploadedFile{}
		ref.ID, _ = m["id"].(string)
		ref.Name, _ = m["name"].(string)
		ref.CreatedBy, _ = m["created_by"].(string)
		if ref.ID != "" && ref.Name != "" && ref.CreatedBy != "" {
			refs = append(refs, ref)
		}
	}
	switch list := raw.(type) {
	case []map[string]any:
		for _, item := range list {
			appendRef(item)
		}
	case []any:
		for _, item := range list {
			appendRef(item)
		}
	}
	for _, ref := range refs {
		if strings.EqualFold(ref.Name, name) || strings.EqualFold(strings.TrimSuffix(ref.Name, filepath.Ext(ref.Name)), name) {
			return ref, nil
		}
	}
	return uploadedFile{}, fmt.Errorf("the template %q is not among the files uploaded in this conversation; ask the user to upload it", name)
}

// fillTemplate fills the uploaded template a model's fields were written for,
// and keeps the file as a document.
func fillTemplate(ctx context.Context, templateFile, fields, request, filename string, conversation docgenstore.Conversation) (*docgenstore.View, error) {
	// The fields are a model's answer, and are read as one: taken out of the
	// prose and the code fence, and repaired where the repair cannot change
	// what was meant.
	spec, err := docgen.Prepare(docgen.Input{Text: fields, Shape: docgen.ShapeFields})
	if err != nil {
		return nil, fmt.Errorf("the fields to fill the template with could not be read; answer a JSON object of field names to values: %w", err)
	}
	upload, err := uploadedTemplate(ctx, templateFile)
	if err != nil {
		return nil, err
	}
	objects := storage.GetStorageFactory().GetStorage()
	if objects == nil {
		return nil, errors.New("the file storage is not available")
	}
	data, err := objects.Get(ctx, upload.CreatedBy+"-downloads", upload.ID)
	if err != nil || len(data) == 0 {
		if err == nil {
			err = errors.New("the upload is empty")
		}
		return nil, fmt.Errorf("read the template %q: %w", upload.Name, err)
	}
	file, format, err := fillUpload(data, upload.Name, spec.Content.Fields)
	if err != nil {
		return nil, err
	}
	if request == "" {
		request = "填写模板 " + upload.Name
	}
	if filename == "" {
		filename = upload.Name
	}
	return documents().Keep(ctx, docgen.Request{Text: request, Filename: filename}, file, format, conversation)
}

// fillUpload fills the placeholders of an uploaded Word or Excel file with the
// fields. A legacy .doc or .xls is converted first, so its layout survives.
func fillUpload(data []byte, name string, fields map[string]string) ([]byte, docgen.Format, error) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".docx":
		file, err := office.FillDOCXTemplate(data, fields)
		return file, docgen.FormatDOCX, err
	case ".doc":
		converted, err := office.ConvertLegacyOffice(data, "doc", "docx")
		if err != nil {
			return nil, "", fmt.Errorf("convert .doc: %w", err)
		}
		file, err := office.FillDOCXTemplate(converted, fields)
		return file, docgen.FormatDOCX, err
	case ".xlsx":
		file, err := office.FillXLSXTemplate(data, fields)
		return file, docgen.FormatXLSX, err
	case ".xls":
		converted, err := office.ConvertLegacyOffice(data, "xls", "xlsx")
		if err != nil {
			return nil, "", fmt.Errorf("convert .xls: %w", err)
		}
		file, err := office.FillXLSXTemplate(converted, fields)
		return file, docgen.FormatXLSX, err
	}
	return nil, "", fmt.Errorf("%q is not a Word or Excel template", name)
}

// A message's export: the "Download file type" selector of the Message node.

// messageExportFormat normalizes the raw output_format value to a format a
// file is made in. It returns "" when the value only selects a text rendering
// style (plain / empty) or is not a file format the pipeline makes, in which
// case no attachment is exported.
func messageExportFormat(raw string) string {
	format, err := docgen.NormalizeFormat(raw)
	if err != nil {
		return ""
	}
	if format == docgen.FormatTemplate || format == docgen.FormatXLSX {
		return ""
	}
	return string(format)
}

// exportMessageAttachment keeps a message of a conversation as a document of
// the format and returns what the front-end's download button reads, as the
// document card reads a generated document: doc_id, format, file_name,
// filename, download_url, preview_url, status, expires_at, expired and saved.
// expires_at is when the file is removed unless it is saved. Errors are
// returned to the caller, which logs them and continues: a failed export must
// not break the message itself.
func exportMessageAttachment(ctx context.Context, format, content string) (map[string]any, error) {
	ctx, conversation := documentContext(ctx)
	// What the message already exported, the same text in the same format, is
	// answered, and not made again: another text is a file of its own.
	conversation.MessageID = turnID(ctx)
	view, err := documents().Export(ctx, content, docgen.Format(format), conversation)
	if err != nil {
		return nil, fmt.Errorf("export to %s: %w", format, err)
	}
	return map[string]any{
		"doc_id":       view.ID,
		"format":       view.Format,
		"file_name":    view.Filename,
		"filename":     view.Filename,
		"download_url": view.DownloadURL,
		"preview_url":  view.PreviewURL,
		"status":       view.Status,
		"expires_at":   view.ExpiresAt,
		"expired":      view.Expired,
		"saved":        view.Saved,
	}, nil
}

// The canvas node.

const (
	componentNameDocsGenerator = "DocsGenerator"
	componentNameDocGenerator  = "DocGenerator"
)

// docsGeneratorParam is the static DSL param surface.
type docsGeneratorParam struct {
	Request      string `json:"request"`
	Content      string `json:"content"`
	OutputFormat string `json:"output_format"`
	Path         string `json:"path"`
	Style        string `json:"style"`
	Kind         string `json:"kind"`
	Filename     string `json:"filename"`
	TemplateFile string `json:"template_file"`
	Thinking     bool   `json:"thinking"`
}

// Update copies a fresh params map into the receiver.
func (p *docsGeneratorParam) Update(conf map[string]any) error {
	if conf == nil {
		conf = map[string]any{}
	}
	for _, field := range []struct {
		name   string
		target *string
	}{
		{"request", &p.Request}, {"content", &p.Content}, {"output_format", &p.OutputFormat}, {"path", &p.Path},
		{"style", &p.Style}, {"kind", &p.Kind}, {"filename", &p.Filename},
	} {
		if v, ok := stringFrom(conf, field.name); ok {
			*field.target = v
		}
	}
	if v, ok := stringFrom(conf, "template_file"); ok {
		p.TemplateFile = v
	} else if v, ok := stringFrom(conf, "template"); ok {
		p.TemplateFile = v
	}
	if v, ok := boolFrom(conf, "thinking"); ok {
		p.Thinking = v
	}
	return nil
}

// Check validates the param: the format must be one a document is made in.
func (p *docsGeneratorParam) Check() error {
	format, err := docgen.NormalizeFormat(p.OutputFormat)
	if err != nil || format == docgen.FormatXLSX {
		return &ParamError{Field: "output_format", Reason: "must be one of: docx, pptx, pptx-images, pdf, markdown, html, txt, template"}
	}
	if _, err := pathOf(p.Path); err != nil {
		return &ParamError{Field: "path", Reason: err.Error()}
	}
	return nil
}

// nodeDelivery is the name of what a canvas node delivers, as its task is
// told apart by: a print of the node, the variant it was named with, and what
// the document is made of.
func nodeDelivery(node, variant string, madeOf ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(append([]string{node, strings.TrimSpace(variant)}, madeOf...), "\x1f")))
	return hex.EncodeToString(sum[:8])
}

// DocsGenerator makes a document in a canvas. With a request, a model writes
// it from the material; with text alone, the text is the document and is laid
// out as it is; with a template format, an uploaded Word or Excel template is
// filled. What the node delivers is told apart by the node and by what the
// document is made of, so that several nodes and the turns of a loop each make
// a document of their own.
type DocsGenerator struct {
	name  string
	param docsGeneratorParam
}

// NewDocsGenerator builds a DocsGenerator from a DSL params map.
func NewDocsGenerator(params map[string]any) (Component, error) {
	p := &docsGeneratorParam{}
	if err := p.Update(params); err != nil {
		return nil, fmt.Errorf("DocsGenerator: param update: %w", err)
	}
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("DocsGenerator: param check: %w", err)
	}
	return &DocsGenerator{name: componentNameDocsGenerator, param: *p}, nil
}

// Name returns the registered component name.
func (d *DocsGenerator) Name() string { return d.name }

// Invoke has the document made. Input overrides for request, content,
// filename, output_format and path are honored.
func (d *DocsGenerator) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	param := d.param
	for _, field := range []struct {
		name   string
		target *string
	}{
		{"request", &param.Request}, {"content", &param.Content}, {"filename", &param.Filename}, {"output_format", &param.OutputFormat},
		{"path", &param.Path}, {"style", &param.Style}, {"template_file", &param.TemplateFile},
	} {
		if v, ok := stringFrom(inputs, field.name); ok && strings.TrimSpace(v) != "" {
			*field.target = v
		}
	}
	content, err := resolveDocumentText(ctx, param.Content, inputs)
	if err != nil {
		return nil, fmt.Errorf("DocsGenerator: %w", err)
	}
	request, err := resolveDocumentText(ctx, param.Request, nil)
	if err != nil {
		return nil, fmt.Errorf("DocsGenerator: %w", err)
	}
	if strings.TrimSpace(content) == "" && strings.TrimSpace(request) == "" {
		return nil, fmt.Errorf("DocsGenerator: nothing to make a document of: give a request or content")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("DocsGenerator: %w", err)
	}
	format, err := docgen.NormalizeFormat(param.OutputFormat)
	if err != nil {
		return nil, fmt.Errorf("DocsGenerator: %w", err)
	}
	path, err := pathOf(param.Path)
	if err != nil {
		return nil, fmt.Errorf("DocsGenerator: %w", err)
	}
	if v, ok := boolFrom(inputs, "thinking"); ok {
		param.Thinking = v
	}
	ctx, conversation := documentContext(ctx)
	// What a canvas node delivers is told apart by the node, by the variant
	// it was named with and by what the document is made of, and only within
	// the user message that ran the canvas. Another node, another turn of a
	// loop that makes another document, and another message make documents of
	// their own; a request the client sends again makes none of them twice.
	conversation.MessageID = turnID(ctx)
	variant, _ := stringFrom(inputs, "variant")
	conversation.Delivery = nodeDelivery(runtime.ComponentExecutionOptionsFromContext(ctx).ComponentID, variant,
		string(format), string(path), param.Kind, param.Filename, param.Style, param.TemplateFile, request, content)

	var view *docgenstore.View
	switch {
	case format == docgen.FormatTemplate:
		view, err = fillTemplate(ctx, param.TemplateFile, content, request, param.Filename, conversation)
	case path == docgen.PathMarkdown || request == "":
		// The text is the document: it is laid out as it is, and no model
		// rewrites it.
		view, err = documents().Write(ctx, docgen.Input{Text: content, Format: format, Kind: kindOf(param.Kind)}, conversation)
	default:
		view, err = documents().Generate(ctx, docgen.Request{
			Text: request, Material: content, Format: format, Kind: kindOf(param.Kind), Path: path,
			Filename: param.Filename, Style: param.Style, Thinking: param.Thinking,
		}, conversation)
	}
	if err != nil {
		return nil, fmt.Errorf("DocsGenerator: %w", err)
	}
	if strings.TrimSpace(view.Filename) == "" {
		view.Filename = "document" + docgen.Format(view.Format).Extension()
	}
	return map[string]any{
		"content":      documentSaid(view, false),
		"downloads":    []DownloadInfo{downloadOf(view)},
		"doc_id":       view.ID,
		"filename":     view.Filename,
		"mime_type":    view.MimeType,
		"size":         view.Size,
		"download_url": view.DownloadURL,
		"preview_url":  view.PreviewURL,
	}, nil
}

// Stream mirrors Invoke; DocsGenerator is a single-shot generator.
func (d *DocsGenerator) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	out, err := d.Invoke(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	ch := make(chan map[string]any, 1)
	ch <- out
	close(ch)
	return ch, nil
}

// Inputs returns parameter metadata.
func (d *DocsGenerator) Inputs() map[string]string {
	return map[string]string{
		"request":       "Override: what to make the document of, in the user's words. With it, a model writes the document from the content.",
		"content":       "Override: the text to make the document of: material for a model to write from, or the document itself when no request is given.",
		"filename":      "Override: output filename without extension.",
		"output_format": "Override: docx | pptx | pptx-images | pdf | markdown | html | txt | template (template fills an uploaded Word/Excel file).",
		"path":          "Override: template | free | markdown.",
		"variant":       "Override: a name that tells this delivery apart from the others of the same node, for when what they are made of is the same.",
	}
}

// GetInputForm returns the runtime input-form schema for dynamic component
// input requests.
func (d *DocsGenerator) GetInputForm() map[string]any {
	return map[string]any{
		"request": map[string]any{
			"name": "Request",
			"type": "line",
		},
		"content": map[string]any{
			"name": "Content",
			"type": "line",
		},
	}
}

// Outputs returns the response surface.
func (d *DocsGenerator) Outputs() map[string]string {
	return map[string]string{
		"content":      "What is told of the document: the file, what is still wrong with it, what the user can pick next.",
		"downloads":    "Download descriptors in the shape Message nodes emit, with the pages, the issues, the changes and the tags.",
		"doc_id":       "Generated document id.",
		"filename":     "The document's file name.",
		"mime_type":    "MIME type for the file.",
		"size":         "The file's size in bytes.",
		"download_url": "URL path of the file.",
		"preview_url":  "URL path of the first page's image.",
	}
}

// resolveDocumentText is a param's text for this run: the override when one is
// given, else the configured text, with variable references resolved, and
// without a reasoning block around it. fallbacks are inputs read when the
// text is empty altogether.
func resolveDocumentText(ctx context.Context, configured string, inputs map[string]any) (string, error) {
	content := configured
	if inputs != nil {
		if v, ok := stringFrom(inputs, "content"); ok && strings.TrimSpace(v) != "" {
			content = v
		}
	}
	if strings.TrimSpace(content) == "" {
		for _, key := range []string{"query", "output", "text"} {
			if v, ok := stringFrom(inputs, key); ok && strings.TrimSpace(v) != "" {
				content = v
				break
			}
		}
	}
	if !strings.Contains(content, "{") {
		// Nothing to resolve: only what a model wrote before its answer is
		// taken off.
		return strings.TrimSpace(common.StripThinkTrailing(content)), nil
	}
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return "", err
	}
	if state == nil {
		return "", fmt.Errorf("nil canvas state")
	}
	resolved, err := runtime.ResolveTemplate(content, state)
	if err != nil {
		return "", fmt.Errorf("resolve content template: %w", err)
	}
	return strings.TrimSpace(common.StripThinkTrailing(resolved)), nil
}

// requestedOutput leaves ambiguous requests and multiple deliveries to the tool.
func requestedOutput(turn string) docgen.Format {
	var wanted docgen.Format
	for _, at := range fileFormatIn.FindAllStringIndex(turn, -1) {
		before := strings.TrimSpace(afterPause(turn[:at[0]]))
		if fileReadBefore.MatchString(before) || lookRefusal.MatchString("，"+before) {
			continue
		}
		if !fileAskedBefore.MatchString(before) {
			if wanted != "" && formatFamily(turn[at[0]:at[1]]) != formatFamily(string(wanted)) {
				return ""
			}
			continue
		}
		var format docgen.Format
		switch formatFamily(turn[at[0]:at[1]]) {
		case "slides":
			format = docgen.FormatPPTX
		case "word":
			format = docgen.FormatDOCX
		case "sheet":
			format = docgen.FormatXLSX
		case "pdf":
			format = docgen.FormatPDF
		}
		if wanted != "" && wanted != format {
			return ""
		}
		wanted = format
	}
	return wanted
}
