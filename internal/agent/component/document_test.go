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

package component

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/glebarez/sqlite"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hanhai-mingwei/internal/agent/canvas"
	agenttool "hanhai-mingwei/internal/agent/tool"
	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	docgenstore "hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
)

// The documents of a conversation over a register, an object storage and the
// document service of clientsvctest, with a model that answers as the test
// wrote. What is read is what the model and the user are told.

// scriptedWriter is the model that writes a document; it answers as the test
// wrote, one answer per call. A document the pipeline plans before it is
// written costs a call of its own: it is answered from plans where the test
// wrote one, and otherwise as it was asked, from nothing the test wrote, and
// that call is neither counted nor kept, so that what a test reads of the
// model is what it wrote answers for.
type scriptedWriter struct {
	answers []string
	// plans are the answers to the calls that plan a document, one per call.
	plans []string
	// asks counts the calls answered from what the test wrote.
	asks int
	// messages is what the model was asked on those calls, one list per call.
	messages [][]models.Message
}

func (w *scriptedWriter) ChatWithMessages(_ context.Context, messages []models.Message, _ *models.ChatConfig, _ *common.ModelUsage) (*models.ChatResponse, error) {
	plan := clientsvctest.PlanAsked(messages)
	if plan && len(w.plans) == 0 {
		said := clientsvctest.PlannedAsAsked(messages)
		return &models.ChatResponse{Answer: &said}, nil
	}
	w.asks++
	w.messages = append(w.messages, messages)
	var said string
	if plan {
		said, w.plans = w.plans[0], w.plans[1:]
	} else {
		if len(w.answers) == 0 {
			return nil, errors.New("the model was asked more often than the test wrote answers")
		}
		said, w.answers = w.answers[0], w.answers[1:]
	}
	return &models.ChatResponse{Answer: &said}, nil
}

func (w *scriptedWriter) Info() *models.ModelInfo { return nil }

// scriptedModels is a team whose only model writes documents and reads no
// images.
type scriptedModels struct{ writer *scriptedWriter }

func (s scriptedModels) Writer(context.Context, string) (docgen.ChatModel, error) {
	return s.writer, nil
}
func (s scriptedModels) Critic(context.Context) (docgen.ChatModel, error) { return nil, nil }

// documentAudit is what the audit was asked to record.
type documentAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (l *documentAudit) record(event audit.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

// operations lists what was recorded, as operation and resource.
func (l *documentAudit) operations() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var done []string
	for _, event := range l.events {
		done = append(done, event.Operation+" "+event.ResourceID)
	}
	return done
}

// documentsBench is the store that stands in for the running process's.
type documentsBench struct {
	store   *docgenstore.Store
	service *clientsvctest.Service
	objects storage.Storage
	writer  *scriptedWriter
	events  *documentAudit
}

// deckSaid is the model's answer to a request for a deck, as a real model
// gave it.
func deckSaid(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../docgen/testdata/deck-fenced.txt")
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	return "以下是 PPT 内容：\n```json\n" + string(raw) + "\n```"
}

// revisedSaid is the model's answer when a deck is revised: another theme,
// what changed, and the pages that replace the old ones.
const revisedSaid = `{"theme":"fresh","changes":"换了风格","deck":{"slides":[{"layout":"cover","title":"新的总结","lead":"导语"},{"title":"目标","bullets":["一","二"]}]}}`

func openDocuments(t *testing.T, answers ...string) *documentsBench {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	// One pinned connection keeps every query on the one in-memory database.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.GeneratedDocument{}, &entity.GeneratedDesignMemory{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	b := &documentsBench{service: clientsvctest.Start(t), objects: storage.NewMemoryStorage(), writer: &scriptedWriter{answers: answers}, events: &documentAudit{}}
	previousRecord := audit.Record
	audit.Record = b.events.record
	t.Cleanup(func() { audit.Record = previousRecord })
	// The process's object storage is the bench's: a template the user
	// uploaded is read from it.
	factory := storage.GetStorageFactory()
	previousStorage := factory.GetStorage()
	factory.SetStorage(b.objects)
	t.Cleanup(func() { factory.SetStorage(previousStorage) })
	b.store = docgenstore.New(7 * 24 * time.Hour).
		WithService(clientsvc.Default()).
		WithModels(scriptedModels{writer: b.writer}).
		WithObjects(func() storage.Storage { return b.objects })
	previousStore := documents
	documents = func() *docgenstore.Store { return b.store }
	t.Cleanup(func() { documents = previousStore })
	return b
}

// documentsContext is the context of a run in a conversation: who asks, their
// team, the session, and what the user asked. The state is returned for a
// test to add to.
func documentsContext(t *testing.T) (context.Context, *canvas.CanvasState) {
	t.Helper()
	state := canvas.NewCanvasState("run-1", "task-1")
	state.Sys["user_id"] = "user-1"
	state.Sys["tenant_id"] = "tenant-1"
	state.Sys["session_id"] = "session-1"
	state.Sys["canvas_id"] = "canvas-1"
	state.Sys["query"] = "请做一份关于“企业知识库试点”的汇报 PPT"
	return permission.WithIdentity(canvas.WithState(t.Context(), state), "user-1", "tenant-1"), state
}

// documentTool is the tool a canvas names by its component name.
func documentTool(t *testing.T, name string) tool.InvokableTool {
	t.Helper()
	base, err := agenttool.BuildByName(name, map[string]any{"component_name": name})
	if err != nil {
		t.Fatalf("BuildByName(%s): %v", name, err)
	}
	generated, ok := base.(tool.InvokableTool)
	if !ok || base == nil {
		t.Fatalf("BuildByName(%s) built %T, want an invokable tool", name, base)
	}
	return generated
}

// told reads a tool's result: what the model is told, and its first download.
func told(t *testing.T, out string) (string, map[string]any) {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("the tool's result is not a JSON object: %v (%s)", err, out)
	}
	if refused, _ := envelope["_ERROR"].(string); refused != "" {
		t.Fatalf("the tool refused: %s", refused)
	}
	said, _ := envelope["content"].(string)
	downloads, _ := envelope["_DOWNLOADS"].([]any)
	if len(downloads) != 1 {
		t.Fatalf("the result does not carry one download: %s", out)
	}
	download, _ := downloads[0].(map[string]any)
	return said, download
}

// refused reads what a tool refused with.
func refused(t *testing.T, out string) string {
	t.Helper()
	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("the tool's result is not a JSON object: %v (%s)", err, out)
	}
	refusal, _ := envelope["_ERROR"].(string)
	if refusal == "" {
		t.Fatalf("the tool did not refuse: %s", out)
	}
	return refusal
}

// docxTemplate is a Word file holding one document part.
func docxTemplate(t *testing.T, document string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("create the template's part: %v", err)
	}
	if _, err := w.Write([]byte(document)); err != nil {
		t.Fatalf("write the template's part: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close the template: %v", err)
	}
	return buf.Bytes()
}

// docxPart reads a part of a Word file.
func docxPart(t *testing.T, file []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatalf("open the Word file: %v", err)
	}
	for _, part := range zr.File {
		if part.Name != name {
			continue
		}
		rc, err := part.Open()
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		defer rc.Close()
		var out bytes.Buffer
		if _, err := out.ReadFrom(rc); err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return out.String()
	}
	t.Fatalf("the Word file has no %s", name)
	return ""
}

// The tools are registered under their names and under the names a canvas
// gives them, and take no node-level params.
func TestTheDocumentToolsAreRegistered(t *testing.T) {
	openDocuments(t)
	for name, want := range map[string]string{"GenerateDocument": generateDocumentToolName, "ReviseDocument": reviseDocumentToolName} {
		info, err := documentTool(t, name).Info(t.Context())
		if err != nil || info == nil || info.Name != want {
			t.Fatalf("%s: %+v, %v", name, info, err)
		}
		if _, err := agenttool.BuildByName(name, map[string]any{"component_name": name, "output_format": "docx"}); err == nil || !strings.Contains(err.Error(), "does not accept node-level params") {
			t.Fatalf("%s took node-level params: %v", name, err)
		}
		if name == "GenerateDocument" {
			// A finished text alone is a document: what the model is told of
			// the tool must let it leave the request out.
			parameters, err := info.ParamsOneOf.ToJSONSchema()
			if err != nil {
				t.Fatalf("%s: the parameters are not a schema: %v", name, err)
			}
			if slices.Contains(parameters.Required, "request") {
				t.Fatalf("%s asks for a request, although content alone makes a document: required %v", name, parameters.Required)
			}
		}
	}
}

// A document a model writes from what was asked and the material given is
// kept with its pages, and the model is told of it with what the user can
// pick next.
func TestGenerateDocumentWritesADocumentAndTellsTheModelOfIt(t *testing.T) {
	b := openDocuments(t, deckSaid(t))
	ctx, _ := documentsContext(t)
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, `{"request":"请做一份汇报 PPT","content":"试点三个月，效率提升 20%。","output_format":"PPT","filename":"试点汇报"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, download := told(t, out)
	id, _ := download["doc_id"].(string)
	if id == "" || download["filename"] != "试点汇报.pptx" || download["mime_type"] != "application/vnd.openxmlformats-officedocument.presentationml.presentation" {
		t.Fatalf("the download: %v", download)
	}
	if pages := download["pages"].([]any); len(pages) != 3 {
		t.Fatalf("the document has %d pages: %v", len(pages), pages)
	}
	if tags := download["tags"].([]any); len(tags) == 0 || strings.Contains(said, id) || strings.Contains(said, reviseDocumentToolName) || !strings.Contains(said, "试点汇报.pptx") {
		t.Fatalf("tags %v, said %q", tags, said)
	}
	// The model was asked once, for the request and the material.
	if b.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.writer.asks)
	}
	view, err := b.store.Get(ctx, id)
	if err != nil || view.SessionID != "session-1" || view.CanvasID != "canvas-1" || view.ParentID != "" {
		t.Fatalf("kept: %+v, %v", view, err)
	}
	if done := b.events.events; len(done) == 0 || done[0].Operation != "document.generate" || done[0].ResourceID != id || done[0].UserID != "user-1" {
		t.Fatalf("the record: %+v", done)
	}
}

// Content without a request is a finished text: it is laid out as it is and
// no model rewrites it. A format name is read in any spelling.
func TestGenerateDocumentLaysOutAFinishedTextAsItIs(t *testing.T) {
	b := openDocuments(t)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "请按原文导出 Word 周报"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, `{"content":"<think>先想想</think># 周报\n\n本周完成智能助手改造。","output_format":"Word 文档","filename":"周报"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, download := told(t, out)
	if download["filename"] != "周报.docx" || download["mime_type"] != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatalf("the download: %v", download)
	}
	if b.writer.asks != 0 {
		t.Fatalf("a model was asked %d times for a finished text", b.writer.asks)
	}
	// The file is the pages the document service rendered, and the reasoning
	// the model opened with is in none of them.
	file, err := b.objects.Get(ctx, docgenstore.Bucket("tenant-1"), docgenstore.FileKey(download["doc_id"].(string), docgen.FormatDOCX))
	if err != nil || string(file) != "the docx file" {
		t.Fatalf("the file: %q, %v", file, err)
	}
	for _, request := range b.service.RequestsFor("/v1/sanitize") {
		if strings.Contains(string(request.Body), "先想想") {
			t.Fatalf("the reasoning was laid out: %s", request.Body)
		}
		if !strings.Contains(string(request.Body), "本周完成智能助手改造") {
			t.Fatalf("the text was not laid out: %s", request.Body)
		}
	}
}

// What cannot be made is refused and told to the model, and nothing is kept.
func TestGenerateDocumentRefusesWhatItCannotMake(t *testing.T) {
	b := openDocuments(t, deckSaid(t))
	ctx, _ := documentsContext(t)
	generated := documentTool(t, "GenerateDocument")
	for _, tc := range []struct{ name, args, want string }{
		{"a csv file", `{"request":"做一张表","output_format":"csv"}`, "cannot be generated"},
		{"no path", `{"request":"做一份汇报","path":"nope"}`, "not a path"},
		{"a template not named", `{"request":"填表","output_format":"template","content":"{\"姓名\":\"张三\"}"}`, "template_file"},
		{"a template not uploaded", `{"request":"填表","output_format":"template","template_file":"申请表.docx","content":"{\"姓名\":\"张三\"}"}`, "申请表.docx"},
		{"not JSON", `{`, "parse arguments"},
	} {
		out, err := generated.InvokableRun(ctx, tc.args)
		if err != nil {
			t.Fatalf("%s: InvokableRun: %v", tc.name, err)
		}
		if refusal := refused(t, out); !strings.Contains(refusal, tc.want) {
			t.Fatalf("%s: refused with %q, want it to say %q", tc.name, refusal, tc.want)
		}
	}
	// Nothing is made of nothing, in a turn where the user asked nothing.
	blank := canvas.NewCanvasState("run-1", "task-1")
	blank.Sys["user_id"], blank.Sys["tenant_id"] = "user-1", "tenant-1"
	if out, _ := generated.InvokableRun(canvas.WithState(t.Context(), blank), `{"content":"  "}`); !strings.Contains(refused(t, out), "nothing to make a document of") {
		t.Fatalf("blank: %s", out)
	}
	if _, total, err := b.store.List(ctx, "", 1, 10); err != nil || total != 0 {
		t.Fatalf("%d documents were kept of what was refused, %v", total, err)
	}
	// With no document service the failure says so, and is registered as the
	// document's: an empty document is never given for a made one.
	clientsvc.Reset()
	t.Cleanup(func() { clientsvc.Configure(b.service.URL(), b.service.Token()) })
	b.store = docgenstore.New(7 * 24 * time.Hour).
		WithService(clientsvc.Default()).
		WithModels(scriptedModels{writer: b.writer}).
		WithObjects(func() storage.Storage { return b.objects })
	out, err := generated.InvokableRun(ctx, `{"request":"请做一份汇报 PPT"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if refusal := refused(t, out); !strings.Contains(refusal, "document service is unavailable") {
		t.Fatalf("without a document service: %s", out)
	}
	if mine, total, err := b.store.List(ctx, "", 1, 10); err != nil || total != 1 || mine[0].Status != "failed" || !strings.Contains(mine[0].Error, "document service is unavailable") || mine[0].DownloadURL != "" {
		t.Fatalf("what was kept without a document service: %d, %+v, %v", total, mine, err)
	}
}

// An uploaded Word template is filled with the fields a model wrote, read as
// a model's answer: taken out of the prose and the code fence around it.
func TestGenerateDocumentFillsAnUploadedTemplate(t *testing.T) {
	b := openDocuments(t)
	ctx, state := documentsContext(t)
	template := docxTemplate(t, `<w:document><w:body><w:p><w:r><w:t>姓名：____</w:t></w:r></w:p><w:p><w:r><w:t>部门：{{dept}}</w:t></w:r></w:p></w:body></w:document>`)
	if err := b.objects.Put(ctx, "user-1-downloads", "upload-1", template); err != nil {
		t.Fatalf("keep the upload: %v", err)
	}
	state.Sys["file_refs"] = []map[string]any{{"id": "upload-1", "name": "申请表.docx", "created_by": "user-1"}}

	args, err := json.Marshal(map[string]string{
		"request": "帮我填一下申请表", "output_format": "template", "template_file": "申请表.docx",
		"content": "好的，字段如下：\n```json\n{\"姓名\": \"张三\", \"dept\": \"市场部\"}\n```",
	})
	if err != nil {
		t.Fatalf("marshal the arguments: %v", err)
	}
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, string(args))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, download := told(t, out)
	id, _ := download["doc_id"].(string)
	if download["filename"] != "申请表.docx" || download["status"] != "ready" || !strings.Contains(said, "申请表.docx") {
		t.Fatalf("the download: %v, said %q", download, said)
	}
	file, err := b.objects.Get(ctx, docgenstore.Bucket("tenant-1"), docgenstore.FileKey(id, docgen.FormatDOCX))
	if err != nil {
		t.Fatalf("the filled template was not kept: %v", err)
	}
	if document := docxPart(t, file, "word/document.xml"); !strings.Contains(document, "姓名：张三") || !strings.Contains(document, "部门：市场部") {
		t.Fatalf("the template was not filled: %s", document)
	}
	if b.writer.asks != 0 {
		t.Fatalf("a model was asked %d times", b.writer.asks)
	}
	// A filled template is not a model's document: it has no pages to look at
	// and is not revised.
	if _, err := b.store.OpenRevision(ctx, id); !errors.Is(err, docgen.ErrNotReviseable) {
		t.Fatalf("a filled template was opened for revision: %v", err)
	}
}

// A revision makes a version of its own from what the user said, and the
// model is told of what changed and why.
func TestReviseDocumentMakesANewVersionAndTellsWhatChanged(t *testing.T) {
	b := openDocuments(t, deckSaid(t), revisedSaid)
	ctx, state := documentsContext(t)
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, `{"request":"请做一份汇报 PPT"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)
	firstID, _ := first["doc_id"].(string)

	// With no document named, what the user means is the one made last.
	state.Sys["query"] = "不好看"
	out, err = documentTool(t, "ReviseDocument").InvokableRun(ctx, `{"feedback":"不好看"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, second := told(t, out)
	secondID, _ := second["doc_id"].(string)
	if secondID == "" || secondID == firstID {
		t.Fatalf("the revision is not a document of its own: %v", second)
	}
	if !strings.Contains(said, "已按要求修改文档") || !strings.Contains(said, "换了风格") || strings.Contains(said, secondID) || strings.Contains(said, reviseDocumentToolName) {
		t.Fatalf("the model is told: %q", said)
	}
	if changes := second["changes"].([]any); len(changes) != 1 {
		t.Fatalf("changes: %v", changes)
	}
	view, err := b.store.Get(ctx, secondID)
	if err != nil || view.ParentID != firstID || len(view.Changes) != 1 || len(view.Tags) == 0 {
		t.Fatalf("the revision: %+v, %v", view, err)
	}
	// What was rejected of the look is remembered for the next document.
	memory, err := dao.NewGeneratedDesignMemoryDAO().GetForUser(t.Context(), dao.DB, "tenant-1", "user-1")
	if err != nil || memory.Rejected == nil || !strings.Contains(*memory.Rejected, "不好看") {
		t.Fatalf("the design memory: %+v, %v", memory, err)
	}
	// A document that is not there is said so, and nothing is made.
	state.Sys["query"] = "再改改"
	out, err = documentTool(t, "ReviseDocument").InvokableRun(ctx, `{"document_id":"no-such-document","feedback":"再改改"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if refusal := refused(t, out); !strings.Contains(refusal, "not found") {
		t.Fatalf("a document that is not there: %s", out)
	}
}

// What a model answers for a text document, and when the user says what to
// change in it: only the block that changes, as it is told to.
const (
	reportSaid        = `{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"},{"type":"quote","text":"小步快跑。"}]}`
	reportRevisedSaid = `{"changes":"精简了第二段","edits":[{"index":2,"blocks":[{"type":"p","text":"精简后的正文。"}]}]}`
	wordMimeType      = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	pdfMimeType       = "application/pdf"
)

// In a conversation a user asks for a Word document and then says what to
// change in it. Both come back as documents to download; the second is a
// version of the first, and the model is told of what changed.
func TestAWordDocumentIsMadeAndThenRevisedByWhatTheUserSaid(t *testing.T) {
	b := openDocuments(t, reportSaid, reportRevisedSaid)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "帮我生成试点总结 Word"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, `{"request":"写一份试点总结","content":"试点三个月，检索耗时下降。","output_format":"Word","filename":"试点总结"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)
	firstID, _ := first["doc_id"].(string)
	if firstID == "" || first["filename"] != "试点总结.docx" || first["mime_type"] != wordMimeType {
		t.Fatalf("the download: %v", first)
	}
	if file := keptFile(t, b, ctx, firstID, docgen.FormatDOCX); string(file) != "the docx file" {
		t.Fatalf("the file kept: %q", file)
	}

	// The user says what to change and names no document: the one made last is
	// the one they mean, and their words are passed on as they are.
	state.Sys["query"] = "第二段精简一些"
	out, err = documentTool(t, "ReviseDocument").InvokableRun(ctx, `{"feedback":"第二段精简一些"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, second := told(t, out)
	secondID, _ := second["doc_id"].(string)
	if secondID == "" || secondID == firstID || second["filename"] != "试点总结.docx" || second["mime_type"] != wordMimeType {
		t.Fatalf("the revision: %v", second)
	}
	if !strings.Contains(said, "已按要求修改文档") || !strings.Contains(said, "精简了第二段") || strings.Contains(said, secondID) || strings.Contains(said, reviseDocumentToolName) {
		t.Fatalf("the model is told: %q", said)
	}
	if changes := second["changes"].([]any); len(changes) != 1 {
		t.Fatalf("changes: %v", changes)
	}
	view, err := b.store.Get(ctx, secondID)
	if err != nil || view.ParentID != firstID || view.Format != string(docgen.FormatDOCX) || len(view.Changes) != 1 {
		t.Fatalf("the revision: %+v, %v", view, err)
	}
	if file := keptFile(t, b, ctx, secondID, docgen.FormatDOCX); string(file) != "the docx file" {
		t.Fatalf("the file kept for the revision: %q", file)
	}
}

// A PDF is made from what the model wrote, as a Word document is, and named as
// the format's file.
func TestAPDFIsMadeFromWhatTheModelWrote(t *testing.T) {
	b := openDocuments(t, reportSaid)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "写一份试点总结，导出 PDF"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, `{"request":"写一份试点总结，导出 PDF","output_format":"Word"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, download := told(t, out)
	id, _ := download["doc_id"].(string)
	if id == "" || download["filename"] != "试点总结.pdf" || download["mime_type"] != pdfMimeType {
		t.Fatalf("the download: %v", download)
	}
	if file := keptFile(t, b, ctx, id, docgen.FormatPDF); len(file) == 0 {
		t.Fatalf("no PDF file was kept for %s", id)
	}
}

// What a model answers when the user says what to change in a Word document
// the user had as a finished text: the piece of the page that changes.
const weeklyRevisedSaid = `{"changes":"补了一句进度","edits":[{"page":1,"find":"<p>本周完成智能助手改造。</p>","replace":"<p>本周完成智能助手改造，下周开始试用。</p>"}]}`

// A Word document the user had as a finished text is revised the same way from
// a conversation: the user says what to change, and the page comes back with
// that one piece replaced and everything else as it was.
func TestAWordDocumentOfAFinishedTextIsRevisedByWhatTheUserSaid(t *testing.T) {
	b := openDocuments(t, weeklyRevisedSaid)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "请把周报原文写成 Word 文档"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, `{"content":"# 周报\n\n本周完成智能助手改造。","output_format":"Word","filename":"周报"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)
	firstID, _ := first["doc_id"].(string)
	if firstID == "" || first["filename"] != "周报.docx" || first["mime_type"] != wordMimeType {
		t.Fatalf("the download: %v", first)
	}

	state.Sys["query"] = "补一句下周开始试用"
	out, err = documentTool(t, "ReviseDocument").InvokableRun(ctx, `{"feedback":"补一句下周开始试用"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, second := told(t, out)
	secondID, _ := second["doc_id"].(string)
	if secondID == "" || secondID == firstID || second["filename"] != "周报.docx" || second["mime_type"] != wordMimeType {
		t.Fatalf("the revision: %v", second)
	}
	if !strings.Contains(said, "已按要求修改文档") || !strings.Contains(said, "补了一句进度") {
		t.Fatalf("the model is told: %q", said)
	}
	if file := keptFile(t, b, ctx, secondID, docgen.FormatDOCX); string(file) != "the docx file" {
		t.Fatalf("the file kept for the revision: %q", file)
	}
	view, err := b.store.Get(ctx, secondID)
	if err != nil || view.ParentID != firstID || view.Format != string(docgen.FormatDOCX) || len(view.Changes) != 1 {
		t.Fatalf("the revision: %+v, %v", view, err)
	}
	// The revision was asked of the model once, and what was laid out for it is
	// the page with the one piece replaced.
	if b.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.writer.asks)
	}
	laid := b.service.RequestsFor("/v1/sanitize")
	if len(laid) < 2 {
		t.Fatalf("the document service was asked to lay out %d times, want once for each version", len(laid))
	}
	before, after := laid[0].JSON(t)["html"].(string), laid[len(laid)-1].JSON(t)["html"].(string)
	if !strings.Contains(before, "<p>本周完成智能助手改造。</p>") ||
		!strings.Contains(after, "<p>本周完成智能助手改造，下周开始试用。</p>") || strings.Contains(after, "<p>本周完成智能助手改造。</p>") || !strings.Contains(after, "周报") {
		t.Fatalf("what was laid out:\n%s\n%s", before, after)
	}
}

// weeklyFiller fills a paragraph of a long finished text.
const weeklyFiller = "各项工作按计划推进，下周继续跟进并同步进展。"

// longWeekly is a finished text too long for its markup to be sent whole in a
// revision: a title and ten long paragraphs, the third of them the fourth
// piece of the page.
func longWeekly() string {
	lines := []string{"# 周报"}
	for _, name := range []string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"} {
		lines = append(lines, "本周第"+name+"项进展。"+strings.Repeat(weeklyFiller, 16))
	}
	return strings.Join(lines, "\n\n")
}

// A long Word document the user had as a finished text is revised from a
// conversation without its whole text being sent: the model first names the
// paragraph to change from an outline of the page, then reads that paragraph
// only and rewrites it. The first version is left as it was.
func TestALongWordDocumentOfAFinishedTextIsRevisedWithoutItsWholeTextBeingSent(t *testing.T) {
	b := openDocuments(t,
		`{"pieces":[4]}`,
		`{"changes":"精简了第三项进展","edits":[{"index":4,"html":"<p>第三项进展精简后的正文。</p>"}]}`,
	)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "把周报完整保存为 Word 文档"
	args, err := json.Marshal(map[string]string{"content": longWeekly(), "output_format": "Word", "filename": "周报"})
	if err != nil {
		t.Fatalf("marshal the arguments: %v", err)
	}
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, string(args))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)
	firstID, _ := first["doc_id"].(string)

	state.Sys["query"] = "第三项进展精简一下"
	out, err = documentTool(t, "ReviseDocument").InvokableRun(ctx, `{"feedback":"整个报告重写"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, second := told(t, out)
	secondID, _ := second["doc_id"].(string)
	if secondID == "" || secondID == firstID || second["mime_type"] != wordMimeType || !strings.Contains(said, "精简了第三项进展") {
		t.Fatalf("the revision: %v, the model told %q", second, said)
	}
	// The model is asked twice: which piece, then that piece. The first round
	// reads an outline of the page and not its text; the second reads the one
	// paragraph named.
	if b.writer.asks != 2 || len(b.writer.messages) != 2 {
		t.Fatalf("the model was asked %d times, want twice", b.writer.asks)
	}
	outline, _ := b.writer.messages[0][1].Content.(string)
	if !strings.HasPrefix(outline, `原稿提纲：{"title":"","blocks":[{"index":1,"page":1,"type":"h1","text":"周报"},{"index":2,"page":1,"type":"p","text":"本周第一项进展。`) || !strings.Contains(outline, "第三项进展精简一下") || strings.Contains(outline, strings.Repeat(weeklyFiller, 3)) {
		t.Fatalf("the first round was not shown an outline with what the user said: %s", outline)
	}
	shown, _ := b.writer.messages[1][1].Content.(string)
	if !strings.Contains(shown, `原稿：[{"index":4,"page":1,"html":"<p>本周第三项进展。`) || strings.Contains(shown, "本周第五项进展。") {
		t.Fatalf("the second round was not shown the paragraph named and no other: %s", shown)
	}
	// The revision is a version of the first, which is left as it was, and
	// what is laid out for it is the page with that one paragraph replaced.
	view, err := b.store.Get(ctx, secondID)
	if err != nil || view.ParentID != firstID || len(view.Changes) != 1 {
		t.Fatalf("the revision: %+v, %v", view, err)
	}
	if origin, err := b.store.Get(ctx, firstID); err != nil || origin.ParentID != "" {
		t.Fatalf("the first version: %+v, %v", origin, err)
	}
	laid := b.service.RequestsFor("/v1/sanitize")
	if len(laid) < 2 {
		t.Fatalf("the document service was asked to lay out %d times, want once for each version", len(laid))
	}
	before, after := laid[0].JSON(t)["html"].(string), laid[len(laid)-1].JSON(t)["html"].(string)
	if !strings.Contains(before, "<p>本周第三项进展。") || !strings.Contains(after, "<p>第三项进展精简后的正文。</p>") || strings.Contains(after, "<p>本周第三项进展。") || !strings.Contains(after, "<p>本周第五项进展。") {
		t.Fatalf("what was laid out:\n%s\n%s", before, after)
	}
}

// What a model answers for a spreadsheet: the workbook when it is asked for,
// and the whole of it again, with what changed, when it is revised.
const (
	sheetSaid        = `{"title":"部门预算","sheets":[{"name":"预算","header":["部门","预算（万元）"],"rows":[["研发",120.5],["市场",80]]}]}`
	sheetRevisedSaid = `{"changes":"加了一列合计","sheets":[{"name":"预算","header":["部门","预算（万元）","合计（万元）"],"rows":[["研发",120.5,120.5],["市场",80,80]]}]}`
	sheetType        = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

// toolArgs is what a model sends a tool, as the JSON the tool reads.
func toolArgs(t *testing.T, values map[string]string) string {
	t.Helper()
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatalf("marshal the arguments: %v", err)
	}
	return string(raw)
}

// keptFile is the file a document was kept as.
func keptFile(t *testing.T, b *documentsBench, ctx context.Context, id string, format docgen.Format) []byte {
	t.Helper()
	file, err := b.objects.Get(ctx, docgenstore.Bucket("tenant-1"), docgenstore.FileKey(id, format))
	if err != nil {
		t.Fatalf("the file of %s was not kept: %v", id, err)
	}
	return file
}

// workbook opens a kept spreadsheet as a workbook, as Excel reads one.
func workbook(t *testing.T, file []byte) *excelize.File {
	t.Helper()
	book, err := excelize.OpenReader(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("what was kept is not a workbook: %v", err)
	}
	t.Cleanup(func() { _ = book.Close() })
	return book
}

// cell is what a workbook holds in a cell.
func cell(t *testing.T, book *excelize.File, sheet, axis string) string {
	t.Helper()
	got, err := book.GetCellValue(sheet, axis, excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatalf("read %s!%s: %v", sheet, axis, err)
	}
	return got
}

// A spreadsheet is made when Excel is asked for by name, and then without a
// model: the finished tables are written to their file as they are. The same
// tables where Excel was not named are a document, as before.
func TestASpreadsheetIsMadeOnlyWhenExcelIsAskedFor(t *testing.T) {
	b := openDocuments(t)
	ctx, state := documentsContext(t)
	// A finished table, as a model delivers one: its heading and its rows.
	const table = "## 部门预算\n\n| 部门 | 预算（万元） |\n| --- | --- |\n| 研发 | 120.5 |\n| 市场 | 80 |"
	finished := toolArgs(t, map[string]string{"content": table, "output_format": "auto"})

	state.Sys["query"] = "把这些整理成 Excel 表格"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, finished)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, sheet := told(t, out)
	id, _ := sheet["doc_id"].(string)
	if id == "" || sheet["filename"] != "部门预算.xlsx" || sheet["mime_type"] != sheetType || sheet["status"] != "ready" {
		t.Fatalf("the download: %v", sheet)
	}
	// A spreadsheet has no page to look at.
	if pages, _ := sheet["pages"].([]any); len(pages) != 0 {
		t.Fatalf("pages were offered of a spreadsheet: %v", pages)
	}
	book := workbook(t, keptFile(t, b, ctx, id, docgen.FormatXLSX))
	if sheets := book.GetSheetList(); len(sheets) != 1 || sheets[0] != "部门预算" {
		t.Fatalf("the sheets: %v", sheets)
	}
	if got := []string{cell(t, book, "部门预算", "A1"), cell(t, book, "部门预算", "B1"), cell(t, book, "部门预算", "A2"), cell(t, book, "部门预算", "B2"), cell(t, book, "部门预算", "A3"), cell(t, book, "部门预算", "B3")}; strings.Join(got, "|") != "部门|预算（万元）|研发|120.5|市场|80" {
		t.Fatalf("the cells: %v", got)
	}

	// Excel is not named: nothing makes a spreadsheet of the same tables.
	state.Sys["query"] = "帮我看看这些数据"
	out, err = documentTool(t, "GenerateDocument").InvokableRun(ctx, finished)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, document := told(t, out)
	if name, _ := document["filename"].(string); !strings.HasSuffix(name, ".docx") ||
		document["mime_type"] != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatalf("a spreadsheet was made where Excel was not asked for: %v", document)
	}
	// No model wrote anything either time.
	if b.writer.asks != 0 {
		t.Fatalf("a model was asked %d times", b.writer.asks)
	}
}

// A spreadsheet a model writes is asked for in its own shape and written to
// its file here. The document service is asked nothing of it, so it is made
// where there is none, and what is kept opens as a workbook that holds the
// cells as they were written.
func TestASpreadsheetIsWrittenByAModelWithoutTheDocumentService(t *testing.T) {
	b := openDocuments(t, sheetSaid)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "请把部门预算整理成 Excel 表格"
	// With no document service: a deck cannot be made here, a spreadsheet can.
	clientsvc.Reset()
	t.Cleanup(func() { clientsvc.Configure(b.service.URL(), b.service.Token()) })
	b.store = docgenstore.New(7 * 24 * time.Hour).
		WithService(clientsvc.Default()).
		WithModels(scriptedModels{writer: b.writer}).
		WithObjects(func() storage.Storage { return b.objects })

	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, toolArgs(t, map[string]string{
		"request": "把这些整理成 Excel 表格", "content": "研发 120.5 万元，市场 80 万元", "output_format": "xlsx",
	}))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, sheet := told(t, out)
	id, _ := sheet["doc_id"].(string)
	if id == "" || sheet["filename"] != "部门预算.xlsx" || sheet["mime_type"] != sheetType || sheet["status"] != "ready" ||
		!strings.Contains(said, "Excel") || strings.Contains(said, reviseDocumentToolName) {
		t.Fatalf("the download: %v, said %q", sheet, said)
	}
	if b.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.writer.asks)
	}
	book := workbook(t, keptFile(t, b, ctx, id, docgen.FormatXLSX))
	if sheets := book.GetSheetList(); len(sheets) != 1 || sheets[0] != "预算" {
		t.Fatalf("the sheets: %v", sheets)
	}
	if got := []string{cell(t, book, "预算", "A1"), cell(t, book, "预算", "B1"), cell(t, book, "预算", "A2"), cell(t, book, "预算", "B2"), cell(t, book, "预算", "A3"), cell(t, book, "预算", "B3")}; strings.Join(got, "|") != "部门|预算（万元）|研发|120.5|市场|80" {
		t.Fatalf("the cells: %v", got)
	}
	view, err := b.store.Get(ctx, id)
	if err != nil || view.Format != "xlsx" || view.Path != "sheet" || len(view.Pages) != 0 || view.SessionID != "session-1" {
		t.Fatalf("kept: %+v, %v", view, err)
	}
}

// What the user means without naming a document is the one made last that a
// model can revise: a file only kept after it, a message's export among them,
// is stepped over. The revision is a version of its own that names the first
// one, and the versions are found again from the first one's id alone: by the
// same user with nothing of the conversation in hand, and by nobody else.
func TestTheSpreadsheetOfAConversationIsRevisedAndItsVersionsAreFoundAgain(t *testing.T) {
	b := openDocuments(t, sheetSaid, sheetRevisedSaid)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "请生成部门预算 Excel 表格"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, toolArgs(t, map[string]string{
		"request": "整理成 Excel 表格", "content": "研发 120.5 万元，市场 80 万元", "output_format": "xlsx",
	}))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)
	firstID, _ := first["doc_id"].(string)

	// A message's export is kept after it in the same conversation: it is the
	// document made last, and no model can revise it.
	exported, err := exportMessageAttachment(ctx, "md", "# 纪要\n\n- 一")
	if err != nil {
		t.Fatalf("export a message: %v", err)
	}
	exportID, _ := exported["doc_id"].(string)

	state.Sys["query"] = "加一列合计"
	out, err = documentTool(t, "ReviseDocument").InvokableRun(ctx, fmt.Sprintf(`{"feedback":"加一列合计","document_id":%q}`, firstID))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	said, second := told(t, out)
	secondID, _ := second["doc_id"].(string)
	if secondID == "" || secondID == firstID || !strings.Contains(said, "加了一列合计") || second["mime_type"] != sheetType {
		t.Fatalf("the revision: %v, said %q", second, said)
	}
	if changes := second["changes"].([]any); len(changes) != 1 {
		t.Fatalf("changes: %v", changes)
	}
	view, err := b.store.Get(ctx, secondID)
	if err != nil || view.ParentID != firstID || view.Format != "xlsx" || view.Filename != "部门预算.xlsx" || len(view.Pages) != 0 {
		t.Fatalf("the revision as kept: %+v, %v", view, err)
	}
	// The new version is the workbook with the change in it, and the first one
	// is still the workbook it was.
	revisedFile := workbook(t, keptFile(t, b, ctx, secondID, docgen.FormatXLSX))
	if got := []string{cell(t, revisedFile, "预算", "C1"), cell(t, revisedFile, "预算", "C2"), cell(t, revisedFile, "预算", "C3")}; strings.Join(got, "|") != "合计（万元）|120.5|80" {
		t.Fatalf("the cells of the revision: %v", got)
	}
	firstFile := workbook(t, keptFile(t, b, ctx, firstID, docgen.FormatXLSX))
	if got := cell(t, firstFile, "预算", "C1"); got != "" {
		t.Fatalf("the first version was changed: %q", got)
	}

	// Signed in again: nothing of the conversation is in hand but the id.
	again := permission.WithIdentity(t.Context(), "user-1", "tenant-1")
	for _, named := range []string{firstID, secondID} {
		versions, err := b.store.Versions(again, named)
		if err != nil || len(versions) != 2 || versions[0].ID != firstID || versions[1].ID != secondID || versions[1].ParentID != firstID ||
			versions[0].Status != "ready" || versions[1].Status != "ready" || versions[0].Filename != "部门预算.xlsx" {
			t.Fatalf("the versions of %s: %+v, %v", named, versions, err)
		}
	}
	// The export is a document of its own: it is none of the spreadsheet's
	// versions.
	if versions, err := b.store.Versions(again, exportID); err != nil || len(versions) != 1 || versions[0].ID != exportID || versions[0].ParentID != "" {
		t.Fatalf("the versions of the export: %+v, %v", versions, err)
	}
	if _, err := b.store.Versions(permission.WithIdentity(t.Context(), "user-1", "tenant-2"), firstID); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("a caller of another team found the versions: %v", err)
	}
	if _, err := b.store.Versions(t.Context(), firstID); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("nobody in particular found the versions: %v", err)
	}
	if _, err := b.store.Versions(again, "no-such-document"); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("the versions of a document that is not: %v", err)
	}
}

// The canvas node makes a document of a request through a model, and of text
// alone as it is; what it cannot make is refused when the canvas is loaded.
func TestTheCanvasNodeMakesDocuments(t *testing.T) {
	b := openDocuments(t, deckSaid(t))
	ctx, _ := documentsContext(t)

	node, err := New(componentNameDocsGenerator, map[string]any{"request": "请做一份汇报 PPT", "output_format": "pptx", "style": "商务"})
	if err != nil {
		t.Fatalf("New(DocsGenerator): %v", err)
	}
	out, err := node.Invoke(ctx, nil, map[string]any{"content": "试点三个月。"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	downloads, _ := out["downloads"].([]DownloadInfo)
	if len(downloads) != 1 || downloads[0].DocID == "" || downloads[0].Filename == "" || len(downloads[0].Pages) != 3 || out["doc_id"] != downloads[0].DocID {
		t.Fatalf("the node's output: %v", out)
	}
	if b.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.writer.asks)
	}

	// The alias makes a document of text alone, from the upstream node's
	// answer, with no model.
	alias, err := New(componentNameDocGenerator, map[string]any{"output_format": "docx"})
	if err != nil {
		t.Fatalf("New(DocGenerator): %v", err)
	}
	if alias.Name() != componentNameDocsGenerator || alias.Inputs() == nil || alias.Outputs() == nil {
		t.Fatalf("the alias: %+v", alias)
	}
	out, err = alias.Invoke(ctx, nil, map[string]any{"output": "# 纪要\n\n- 一\n- 二"})
	if err != nil {
		t.Fatalf("Invoke with an upstream answer: %v", err)
	}
	if made := out["downloads"].([]DownloadInfo); len(made) != 1 || made[0].DocID == "" || made[0].DocID == downloads[0].DocID || out["filename"] != "纪要.docx" {
		t.Fatalf("a document of text alone: %v", out)
	}
	if b.writer.asks != 1 {
		t.Fatalf("a model was asked %d times for text alone", b.writer.asks)
	}
	if form, ok := alias.(interface{ GetInputForm() map[string]any }); !ok || form.GetInputForm()["content"] == nil {
		t.Fatalf("the node does not say what it asks for")
	}

	for _, params := range []map[string]any{{"output_format": "xlsx"}, {"path": "nope"}} {
		if _, err := New(componentNameDocsGenerator, params); err == nil {
			t.Fatalf("a canvas with %v was loaded", params)
		}
	}
	empty, err := New(componentNameDocsGenerator, map[string]any{})
	if err != nil {
		t.Fatalf("New(DocsGenerator): %v", err)
	}
	if _, err := empty.Invoke(canvas.WithState(t.Context(), canvas.NewCanvasState("run-2", "task-1")), nil, nil); err == nil || !strings.Contains(err.Error(), "nothing to make a document of") {
		t.Fatalf("a document was made of nothing: %v", err)
	}
}

// What a download entry says of a generated document survives the way the
// Message node reads entries: written as JSON, read back as a value tree.
func TestADownloadEntryKeepsWhatTheDocumentIsTold(t *testing.T) {
	openDocuments(t)
	view := &docgenstore.View{ID: "doc-1", Filename: "总结.pptx", MimeType: "application/x-pptx", Status: "ready", ExpiresAt: time.Date(2026, 3, 8, 9, 0, 0, 0, time.UTC),
		DownloadURL: docgenstore.DownloadURL("doc-1"), Pages: []docgenstore.Page{{Index: 1, URL: docgenstore.PageURL("doc-1", 1)}},
		Issues: []string{"第 2 页文字过密"}, Changes: []docgen.Change{{What: "换了风格", Why: "太素"}}, Tags: []docgen.Tag{{Label: "文字太多", Feedback: "精简"}},
		Question: &docgen.EitherOr{A: "深色", B: "浅色"}}
	entry := downloadOf(view)
	raw, err := json.Marshal(map[string]any{"_DOWNLOADS": []DownloadInfo{entry}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var envelope any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	read := ExtractDownloads(envelope)
	if len(read) != 1 {
		t.Fatalf("%d entries were read: %s", len(read), raw)
	}
	got := read[0]
	if got.DocID != "doc-1" || got.Filename != "总结.pptx" || got.MimeType != "application/x-pptx" || got.URL != docgenstore.DownloadURL("doc-1") ||
		got.Status != "ready" || got.ExpiresAt == nil || !got.ExpiresAt.Equal(view.ExpiresAt) || len(got.Pages) != 1 || got.Pages[0].URL != docgenstore.PageURL("doc-1", 1) ||
		len(got.Issues) != 1 || len(got.Changes) != 1 || got.Changes[0].Why != "太素" || len(got.Tags) != 1 || got.Question == nil || got.Question.A != "深色" {
		t.Fatalf("read back: %+v", got)
	}
	// An entry of another kind is read as before.
	plain := downloadFromMap(map[string]any{"doc_id": "attach-1", "filename": "a.pdf", "mime_type": "application/pdf", "download": "/api/v1/agents/attachments/attach-1/download", "size": float64(12)})
	if plain.DocID != "attach-1" || plain.URL != "/api/v1/agents/attachments/attach-1/download" || plain.Size != 12 || plain.Status != "" || plain.ExpiresAt != nil {
		t.Fatalf("an attachment of another kind: %+v", plain)
	}
	if plain := downloadFromMap(map[string]any{"doc_id": "attach-2", "filename": "b", "mime_type": "text/plain", "preview_url": "/p", "size": 3}); plain.URL != "/p" || plain.Size != 3 {
		t.Fatalf("an entry with a preview alone: %+v", plain)
	}
}

// What the user said in the turn is the request, passed on in a field of its
// own, and what the model wrote of it stands after it as a reading of the
// same. The writer is shown the user's words first, and the request kept is
// the model's reading alone: a model that kept the user's words inside a
// request of its own does not have that request passed off as the user's
// words. A document is made from what was kept, so the words the writer is
// shown are the words the store gave back. Where it wrote the user's words and
// nothing else, they are said once; where the turn said nothing, the request
// is the model's alone.
func TestGenerateDocumentKeepsWhatTheUserSaid(t *testing.T) {
	answer := deckSaid(t)
	b := openDocuments(t, answer, answer, answer, answer, answer)
	generated := documentTool(t, "GenerateDocument")
	const supplement = "\n\n（助手对上面要求的归纳，仅作补充；与用户原话不一致时，以用户原话为准）\n"

	ctx, state := documentsContext(t)
	const words = "帮我做一份企业知识库解决方案PPT，面向公司领导，重点突出部署成本和数据安全。"
	state.Sys["query"] = words
	out, err := generated.InvokableRun(ctx, `{"request":"制作企业知识库解决方案PPT","output_format":"pptx","content":"试点三个月，效率提升 20%。"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, download := told(t, out)
	shown, _ := b.writer.messages[0][1].Content.(string)
	if !strings.HasPrefix(shown, "请做一份关于“"+words+supplement+"制作企业知识库解决方案PPT”的汇报 PPT，面向公司领导，") {
		t.Fatalf("the writer was shown:\n%s", shown)
	}
	// The user's words are the request and the material is the material: one
	// is not read as the other.
	if at, material := strings.Index(shown, words), strings.Index(shown, "【材料开始】"); at < 0 || material < at || !strings.Contains(shown[material:], "试点三个月，效率提升 20%。") {
		t.Fatalf("the request and the material:\n%s", shown)
	}
	if got := keptRequest(t, b, ctx, download["doc_id"].(string)); got != "制作企业知识库解决方案PPT" {
		t.Fatalf("the request kept: %q", got)
	}

	// A model that kept the user's words inside a request of its own: that
	// request is a reading of them, and is not passed off as them.
	b.writer.answers = []string{answer}
	state.Sys["query"] = "做一份方案PPT"
	const own = "做一份面向公司领导的方案汇报。用户原话：做一份方案PPT"
	out, err = generated.InvokableRun(ctx, `{"request":"`+own+`","output_format":"pptx"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, second := told(t, out)
	if later := lastAsked(b); !strings.HasPrefix(later, "请做一份关于“做一份方案PPT"+supplement+own+"”的汇报 PPT，") {
		t.Fatalf("the writer was shown:\n%s", later)
	}
	if got := keptRequest(t, b, ctx, second["doc_id"].(string)); got != own {
		t.Fatalf("the request kept: %q", got)
	}

	// A turn that only says to go on: what was asked before is the model's to
	// carry, after the user's words.
	b.writer.answers = []string{answer}
	state.Sys["query"] = "好的，开始吧"
	out, err = generated.InvokableRun(ctx, `{"request":"做一份关于企业知识库试点的汇报PPT，面向公司领导","output_format":"pptx"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, third := told(t, out)
	if later := lastAsked(b); !strings.HasPrefix(later, "请做一份关于“好的，开始吧"+supplement) || !strings.Contains(later, "面向公司领导，共 若干 页。") {
		t.Fatalf("the writer was shown:\n%s", later)
	}
	if got := keptRequest(t, b, ctx, third["doc_id"].(string)); got != "做一份关于企业知识库试点的汇报PPT，面向公司领导" {
		t.Fatalf("the request kept: %q", got)
	}

	// What the model wrote word for word is said once.
	b.writer.answers = []string{answer}
	state.Sys["query"] = "请做一份汇报 PPT"
	out, err = generated.InvokableRun(ctx, `{"request":"请做一份汇报 PPT","output_format":"pptx"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, fourth := told(t, out)
	if got := keptRequest(t, b, ctx, fourth["doc_id"].(string)); got != "请做一份汇报 PPT" {
		t.Fatalf("the request kept: %q", got)
	}

	// Where the turn said nothing, the request is the model's alone.
	b.writer.answers = []string{answer}
	blank := canvas.NewCanvasState("run-1", "task-1")
	out, err = generated.InvokableRun(permission.WithIdentity(canvas.WithState(t.Context(), blank), "user-1", "tenant-1"), `{"request":"制作企业知识库解决方案PPT","output_format":"pptx"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, fifth := told(t, out)
	if got := keptRequest(t, b, ctx, fifth["doc_id"].(string)); got != "制作企业知识库解决方案PPT" {
		t.Fatalf("the request kept: %q", got)
	}
	if b.writer.asks != 5 {
		t.Fatalf("the model was asked %d times", b.writer.asks)
	}
}

// keptRequest is the request a kept document was asked with.
func keptRequest(t *testing.T, b *documentsBench, ctx context.Context, id string) string {
	t.Helper()
	view, err := b.store.Get(ctx, id)
	if err != nil {
		t.Fatalf("the document %s was not kept: %v", id, err)
	}
	return view.Request
}

// planSaid is the model's answer where a deck is planned page by page: n
// pages, each titled, the first a cover or not as was asked.
func planSaid(t *testing.T, n int, cover bool) string {
	t.Helper()
	pages := make([]map[string]string, 0, n)
	for i := 0; i < n; i++ {
		page := map[string]string{"title": fmt.Sprintf("要点%d", i+1), "layout": "bullets", "point": "这一页讲一件事"}
		if i == 0 && cover {
			page = map[string]string{"title": "汇报", "layout": "cover", "point": "封面"}
		}
		pages = append(pages, page)
	}
	encoded, err := json.Marshal(map[string]any{"pages": pages})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return string(encoded)
}

// planned queues what the model answers where a document is planned before it
// is written, one answer per call.
func planned(b *documentsBench, answers ...string) {
	b.writer.plans = append(b.writer.plans, answers...)
}

// outlineSaid is the model's answer where a text document is planned: n parts,
// each with a title and its length.
func outlineSaid(t *testing.T, n int) string {
	t.Helper()
	parts := make([]map[string]string, 0, n)
	for i := 0; i < n; i++ {
		parts = append(parts, map[string]string{"title": fmt.Sprintf("第%d部分", i+1), "point": "这一部分讲什么，约 700 字"})
	}
	encoded, err := json.Marshal(map[string]any{"pages": parts})
	if err != nil {
		t.Fatalf("write the outline: %v", err)
	}
	return string(encoded)
}

// deckOf is the model's answer with a deck of n slides, each titled, the first
// a cover or not as was asked.
func deckOf(t *testing.T, n int, cover bool) string {
	t.Helper()
	slides := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		slide := map[string]any{"title": fmt.Sprintf("要点%d", i+1), "bullets": []string{"一个要点", "另一个要点"}}
		if i == 0 && cover {
			slide = map[string]any{"layout": "cover", "title": "汇报", "lead": "导语"}
		}
		slides = append(slides, slide)
	}
	encoded, err := json.Marshal(map[string]any{"theme": "navy", "slides": slides})
	if err != nil {
		t.Fatalf("write the deck: %v", err)
	}
	return string(encoded)
}

// lastAsked is what the model was asked on its last call.
func lastAsked(b *documentsBench) string {
	call := b.writer.messages[len(b.writer.messages)-1]
	said, _ := call[1].Content.(string)
	return said
}

// composed is the body of what the document service was last asked to lay out.
func composed(t *testing.T, b *documentsBench) map[string]any {
	t.Helper()
	asks := b.service.RequestsFor("/v1/compose")
	if len(asks) == 0 {
		t.Fatalf("the document service was asked to lay nothing out")
	}
	return asks[len(asks)-1].JSON(t)
}

// rendered is the body of what the document service was last asked to render.
func rendered(t *testing.T, b *documentsBench) map[string]any {
	t.Helper()
	asks := b.service.RequestsFor("/v1/render")
	if len(asks) == 0 {
		t.Fatalf("the document service was asked to render nothing")
	}
	return asks[len(asks)-1].JSON(t)
}

// Finished content may be laid out directly only in the requested format.
func TestTextAloneIsAFinishedTextInTheRequestedFormat(t *testing.T) {
	b := openDocuments(t)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "帮我做一份10页的企业知识库方案PPT，不要封面，不要目录"
	args := `{"content":"# 纪要\n\n- 一\n- 二","output_format":"Word"}`
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, args)
	if err != nil || !strings.Contains(out, "_ERROR") || !strings.Contains(out, "pptx") || strings.Contains(out, "_DOWNLOADS") {
		t.Fatalf("a Word draft must not be delivered for the ten-slide request: %s, %v", out, err)
	}
	state.Sys["query"] = "请生成会议纪要 Word 文档"
	out, err = documentTool(t, "GenerateDocument").InvokableRun(ctx, args)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, download := told(t, out)
	if b.writer.asks != 0 {
		t.Fatalf("a model was asked %d times for a finished text", b.writer.asks)
	}
	if got := keptRequest(t, b, ctx, download["doc_id"].(string)); got != "# 纪要\n\n- 一\n- 二" {
		t.Fatalf("the request kept: %q", got)
	}
}

// What is passed on of the look, read off what the model wrote and what the
// user said alone.
func TestTheLookPassedOnIsTheUsers(t *testing.T) {
	for _, tc := range []struct{ style, turn, want string }{
		{"dark", "做一份方案PPT，风格浅色简洁", ""},
		{"深色", "做个PPT，不要用深色，换成浅色", ""},
		{"dark", "做一份方案PPT，风格不要 dark，换成清新的", ""},
		{"深色", "做一份方案PPT，风格用深色", "深色"},
		{"深色", "做一份方案PPT，不要浅色，深色大气一点", "深色"},
		{"深色", "做一份方案PPT，不要浅色，也不要深色", ""},
		{"dark", "好的，开始吧", "dark"},
		{"", "做一份方案PPT，风格浅色简洁", ""},
		{"dark", "", "dark"},
	} {
		if got := theLook(tc.style, tc.turn); got != tc.want {
			t.Errorf("theLook(%q, %q) = %q, want %q", tc.style, tc.turn, got, tc.want)
		}
	}
}

// Where the model's reading of a request says another number of pages, another
// cover and table of contents and another look than the user's words of the
// turn, the document is made to the user's: planned and written to their count,
// and laid out with the cover and the table of contents they asked for. The
// numbers that stand in the material are the material's, and are shown as it.
func TestTheUsersWordsDecideAgainstTheModelsReading(t *testing.T) {
	const words = "帮我做一份10页的企业知识库解决方案PPT，风格浅色简洁，面向公司领导，不要封面，不要目录，重点突出部署成本和数据安全。"
	const material = "全年预算 3500 万元。材料共 35 页，其中第 3 页提到一份 12 页的附录。"
	for _, tc := range []struct{ name, reading string }{
		{"a reading of its own", "制作企业知识库解决方案PPT，共12页，要封面和目录，风格深色大气，用表格展示"},
		{"the user's words kept after a reading that says more", "制作一份12页的演示文稿，要封面和目录。用户原话：" + words},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openDocuments(t, deckOf(t, 10, false))
			planned(b, planSaid(t, 10, false))
			ctx, state := documentsContext(t)
			state.Sys["query"] = words
			args, err := json.Marshal(map[string]any{"request": tc.reading, "content": material, "output_format": "pptx", "style": "dark"})
			if err != nil {
				t.Fatalf("write the arguments: %v", err)
			}
			out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, string(args))
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			_, download := told(t, out)
			if b.writer.asks != 2 || !clientsvctest.PlanAsked(b.writer.messages[0]) || clientsvctest.PlanAsked(b.writer.messages[1]) {
				t.Fatalf("the model was asked %d times, want a plan of the deck and then the deck", b.writer.asks)
			}
			// The plan is asked for to the user's count, and without a cover.
			if said, _ := b.writer.messages[0][0].Content.(string); !strings.Contains(said, "正好 10 项") || !strings.Contains(said, "用户不要封面") || strings.Contains(said, "正好 12") {
				t.Fatalf("the planner was told:\n%s", said)
			}
			if plan, _ := b.writer.messages[0][1].Content.(string); !strings.HasPrefix(plan, words) || !strings.HasSuffix(plan, "正好 10 页的逐页计划。") {
				t.Fatalf("the planner was asked:\n%s", plan)
			}
			// The deck is written to the same count. The user's words come first
			// and the material is shown as the material.
			written := lastAsked(b)
			for _, want := range []string{
				"“" + words, "面向公司领导，共 10 页。", "页数要求：正好 10 页", "用户不要封面",
				"【材料开始】\n" + material + "\n【材料结束】",
			} {
				if !strings.Contains(written, want) {
					t.Fatalf("the writer was not shown %q:\n%s", want, written)
				}
			}
			for _, not := range []string{"共 12 页。", "共 35 页。", "正好 12", "正好 35", "风格要求："} {
				if strings.Contains(written, not) {
					t.Fatalf("the writer was shown %q:\n%s", not, written)
				}
			}
			// What is laid out is asked for as the user asked.
			laid := composed(t, b)
			if style, _ := laid["style"].(map[string]any); laid["pages"] != float64(10) || laid["pages_rule"] != "exact" || laid["cover"] != false || laid["toc"] != false || style["theme"] != "fresh" {
				t.Fatalf("the document service was asked for %v pages %v, a cover %v, contents %v and the look %v; want 10 pages exactly, no cover, no contents and the requested light theme",
					laid["pages"], laid["pages_rule"], laid["cover"], laid["toc"], laid["style"])
			}
			// What is kept carries the model's reading as the request and the
			// user's words apart, and the document passed its check.
			view, err := b.store.Get(ctx, download["doc_id"].(string))
			if err != nil {
				t.Fatalf("the document was not kept: %v", err)
			}
			if view.Request != tc.reading {
				t.Fatalf("the request kept: %q", view.Request)
			}
			if view.Health == nil || !view.Health.OK {
				t.Fatalf("the document was checked as %+v", view.Health)
			}
		})
	}
}

// The look asked for beside the request is the user's own words of the turn.
// What the model wrote of the look is passed on where it is those words, or
// where the turn said nothing of the look and the model carried what was asked
// before. Where the user spoke of the look and the model wrote another, or one
// the user just refused, it is left out: nothing is asked for over the user's
// words, and no theme is forced on the document.
func TestALookTheUserDidNotAskForIsNotPassedOn(t *testing.T) {
	answer := deckSaid(t)
	b := openDocuments(t, answer, answer, answer, answer, answer)
	ctx, state := documentsContext(t)
	generated := documentTool(t, "GenerateDocument")
	for _, tc := range []struct{ name, turn, style, reading, asked, theme string }{
		{"another look than the user's", "做一份企业知识库方案PPT，风格浅色简洁，不要太多字", "dark", "制作企业知识库方案PPT，风格深色大气", "", "fresh"},
		{"a look the user just refused", "做个PPT，不要用深色，换成浅色", "深色", "重做一份PPT，风格深色", "", "fresh"},
		{"the user's own words", "做一份企业知识库方案PPT，风格用深色", "深色", "制作企业知识库方案PPT", "风格要求：深色。", "dark"},
		{"a theme the user named", "做一份企业知识库方案PPT，风格用 dark 主题", "dark", "制作企业知识库方案PPT", "风格要求：dark。", "dark"},
		{"a turn that says nothing of the look", "好的，开始吧", "dark", "做一份企业知识库方案PPT，风格深色", "风格要求：dark。", "dark"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := b.writer.asks
			state.Sys["query"] = tc.turn
			b.writer.answers = []string{answer}
			args, err := json.Marshal(map[string]any{"request": tc.reading, "output_format": "pptx", "style": tc.style})
			if err != nil {
				t.Fatalf("write the arguments: %v", err)
			}
			out, err := generated.InvokableRun(ctx, string(args))
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			told(t, out)
			if b.writer.asks != before+1 {
				t.Fatalf("the model was asked %d times", b.writer.asks-before)
			}
			// The user's words come first, and the model's look is asked for only
			// where it is the user's.
			written := lastAsked(b)
			if !strings.HasPrefix(written, "请做一份关于“"+tc.turn) || strings.Contains(written, "风格要求：") != (tc.asked != "") || !strings.Contains(written, tc.asked) {
				t.Fatalf("the writer was shown:\n%s", written)
			}
			style, _ := composed(t, b)["style"].(map[string]any)
			if (style == nil) != (tc.theme == "") || (style != nil && style["theme"] != tc.theme) {
				t.Fatalf("the document service was asked for the look %v, want the theme %q", style, tc.theme)
			}
		})
	}
}

// A cover and a table of contents are made as the user's words of the turn ask
// for them, and what the user said not to put in is said to the writer again.
// What the model's reading says of them is not asked for over the user's words.
func TestACoverAndContentsAreMadeAsTheUserSaid(t *testing.T) {
	answer := deckSaid(t)
	b := openDocuments(t, answer, answer, answer)
	ctx, state := documentsContext(t)
	generated := documentTool(t, "GenerateDocument")
	for _, tc := range []struct {
		name, turn, reading, notWanted string
		cover, contents                any
	}{
		{"refused by the user, asked for by the model", "做一份企业知识库解决方案PPT，不要封面，不要目录", "制作企业知识库解决方案PPT，要封面和目录", "", false, false},
		{"asked for by the user, refused by the model", "做一份企业知识库解决方案PPT，要封面和目录", "制作企业知识库解决方案PPT，不要封面，不要目录", "", true, true},
		{"what the user said not to put in", "做一份企业知识库方案PPT，不要表格，不要流程图", "制作企业知识库方案PPT，用表格和流程图展示", "用户明确不要：表格、流程图，文档里不要出现。", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := b.writer.asks
			state.Sys["query"] = tc.turn
			b.writer.answers = []string{answer}
			args, err := json.Marshal(map[string]any{"request": tc.reading, "output_format": "pptx"})
			if err != nil {
				t.Fatalf("write the arguments: %v", err)
			}
			out, err := generated.InvokableRun(ctx, string(args))
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			told(t, out)
			if b.writer.asks != before+1 {
				t.Fatalf("the model was asked %d times", b.writer.asks-before)
			}
			if written := lastAsked(b); !strings.HasPrefix(written, "请做一份关于“"+tc.turn) || strings.Contains(written, "用户明确不要") != (tc.notWanted != "") || !strings.Contains(written, tc.notWanted) {
				t.Fatalf("the writer was shown:\n%s", written)
			}
			laid := composed(t, b)
			if laid["cover"] != tc.cover || laid["toc"] != tc.contents {
				t.Fatalf("the document service was asked for a cover %v and contents %v, want %v and %v", laid["cover"], laid["toc"], tc.cover, tc.contents)
			}
		})
	}
}

// The numbers that stand in the material are the material's. Where the user
// named no number of pages, none is asked of the plan, none is written as a
// requirement and the document is not held to one: the plan settles a count of
// its own, and the deck is written to that. The material is passed on as the
// material and never as the request, and its own count of its pages is not
// taken for what was asked, not even where the model's reading repeats it.
func TestTheMaterialsNumbersAreNotWhatWasAskedFor(t *testing.T) {
	const words = "根据材料做一份预算汇报PPT，重点写全年预算"
	const material = "全年预算 3500 万元。材料共 35 页，其中第 3 页提到一份 12 页的附录。"
	for _, tc := range []struct{ name, reading string }{
		{"the numbers stand in the material alone", "制作预算汇报PPT，重点写全年预算"},
		{"the reading repeats the material's count of its pages", "根据35页的材料制作预算汇报PPT，附录12页"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openDocuments(t, deckOf(t, 6, true))
			planned(b, planSaid(t, 6, true))
			ctx, state := documentsContext(t)
			state.Sys["query"] = words
			args, err := json.Marshal(map[string]any{"request": tc.reading, "content": material, "output_format": "pptx"})
			if err != nil {
				t.Fatalf("write the arguments: %v", err)
			}
			out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, string(args))
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			_, download := told(t, out)
			if b.writer.asks != 2 || !clientsvctest.PlanAsked(b.writer.messages[0]) || clientsvctest.PlanAsked(b.writer.messages[1]) {
				t.Fatalf("the model was asked %d times, want a plan of the deck and then the deck", b.writer.asks)
			}
			// No count is asked of the plan: the user named none, and what the
			// material counts its pages as is the material's.
			said, _ := b.writer.messages[0][0].Content.(string)
			if !strings.Contains(said, "用户没有指定页数") || strings.Contains(said, "正好 12") || strings.Contains(said, "正好 35") {
				t.Fatalf("the planner was told:\n%s", said)
			}
			if plan, _ := b.writer.messages[0][1].Content.(string); !strings.HasPrefix(plan, words) || !strings.HasSuffix(plan, "请给出逐页计划。") {
				t.Fatalf("the planner was asked:\n%s", plan)
			}
			// The deck is written to the count the plan settled, and the material
			// is shown as the material.
			written := lastAsked(b)
			for _, want := range []string{"共 若干 页。", "页数：用户没有指定，按下面的逐页计划写，共 6 页", "【材料开始】\n" + material + "\n【材料结束】"} {
				if !strings.Contains(written, want) {
					t.Fatalf("the writer was not shown %q:\n%s", want, written)
				}
			}
			for _, not := range []string{"页数要求：", "共 35 页。", "共 12 页。", "正好 12", "正好 35"} {
				if strings.Contains(written, not) {
					t.Fatalf("the writer was shown %q:\n%s", not, written)
				}
			}
			if laid := composed(t, b); laid["pages"] != nil || laid["pages_rule"] != nil {
				t.Fatalf("the document service was asked for %v pages %v; no number of pages was asked for", laid["pages"], laid["pages_rule"])
			}
			view, err := b.store.Get(ctx, download["doc_id"].(string))
			if err != nil {
				t.Fatalf("the document was not kept: %v", err)
			}
			if view.Health == nil || !view.Health.OK {
				t.Fatalf("the document was checked as %+v", view.Health)
			}
		})
	}
}

// reportOfSaid is the model's answer with a text document of three parts.
const reportOfSaid = `{"title":"企业知识库试点总结报告","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"试点从研发、产品、客服三个部门开始。"},{"type":"h2","text":"成效"},{"type":"p","text":"检索耗时下降，知识沉淀增加。"},{"type":"h2","text":"不足"},{"type":"p","text":"权限配置较复杂。"}]}`

// A deck the request says enough of is planned before it is written, and the
// plan is asked for to the user's words and not to the model's reading of
// them: what the user said of a cover, of a table of contents and of what is
// not to be in the deck is what the plan is held to, and the user's words come
// first in what the planner and then the writer read. Where the user named no
// count, the plan settles one and the deck is written to it, with no count
// asked of the document service.
func TestADeckThatTakesSomeWritingIsPlannedToTheUsersWords(t *testing.T) {
	const words = "根据材料做一份企业知识库解决方案PPT，面向公司领导，不要封面，不要目录，不要表格，重点突出部署成本和数据安全。"
	const reading = "制作企业知识库解决方案PPT，要封面和目录，用表格展示"
	const material = "部署成本约 15 万元，数据不出内网。"
	const supplement = "\n\n（助手对上面要求的归纳，仅作补充；与用户原话不一致时，以用户原话为准）\n"
	b := openDocuments(t, deckOf(t, 8, false))
	planned(b, planSaid(t, 8, false))
	ctx, state := documentsContext(t)
	state.Sys["query"] = words
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, toolArgs(t, map[string]string{"request": reading, "content": material, "output_format": "pptx"}))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, download := told(t, out)
	if b.writer.asks != 2 || len(b.writer.messages) != 2 || !clientsvctest.PlanAsked(b.writer.messages[0]) || clientsvctest.PlanAsked(b.writer.messages[1]) {
		t.Fatalf("the model was asked %d times, want a plan of the deck and then the deck", b.writer.asks)
	}
	// The plan is asked for to the user's words: no count, no cover, no table.
	rules, _ := b.writer.messages[0][0].Content.(string)
	for _, want := range []string{"用户没有指定页数", "用户不要封面", "用户明确不要：表格"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("the planner was not told %q:\n%s", want, rules)
		}
	}
	plan, _ := b.writer.messages[0][1].Content.(string)
	if !strings.HasPrefix(plan, words) || !strings.Contains(plan, supplement+reading) || !strings.HasSuffix(plan, "请给出逐页计划。") {
		t.Fatalf("the planner was asked:\n%s", plan)
	}
	// The deck is asked for in the same words, and to the plan.
	written := lastAsked(b)
	for _, want := range []string{
		"请做一份关于“" + words + supplement + reading + "”的汇报 PPT，面向公司领导，共 若干 页。",
		"用户明确不要：表格，文档里不要出现。",
		"页数：用户没有指定，按下面的逐页计划写，共 8 页",
		"请严格按下面的逐页计划写",
	} {
		if !strings.Contains(written, want) {
			t.Fatalf("the writer was not shown %q:\n%s", want, written)
		}
	}
	if laid := composed(t, b); laid["pages"] != nil || laid["cover"] != false || laid["toc"] != false {
		t.Fatalf("the document service was asked for %v pages, a cover %v and contents %v; want no count, no cover and no contents", laid["pages"], laid["cover"], laid["toc"])
	}
	if got := keptRequest(t, b, ctx, download["doc_id"].(string)); got != reading {
		t.Fatalf("the request kept: %q", got)
	}
}

// A text document the request says enough of is planned before it is written,
// the same way: the plan is asked for to the user's words, which say for whom
// the document is, what is to stand out in it and what is not to be made, and
// the writer is given the outline. Where the user named no count of pages,
// the length is the plan's to settle.
func TestADocumentThatTakesSomeWritingIsPlannedToTheUsersWords(t *testing.T) {
	const words = "根据材料写一份企业知识库试点总结报告，面向公司领导，重点写成效和不足，不要封面，不要目录"
	const reading = "写一份企业知识库试点总结报告，要封面和目录"
	const material = "试点三个月，检索耗时下降；权限配置较复杂。"
	const supplement = "\n\n（助手对上面要求的归纳，仅作补充；与用户原话不一致时，以用户原话为准）\n"
	b := openDocuments(t, reportOfSaid)
	planned(b, outlineSaid(t, 3))
	ctx, state := documentsContext(t)
	state.Sys["query"] = words
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, toolArgs(t, map[string]string{"request": reading, "content": material, "output_format": "Word"}))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, download := told(t, out)
	if b.writer.asks != 2 || !clientsvctest.PlanAsked(b.writer.messages[0]) || clientsvctest.PlanAsked(b.writer.messages[1]) {
		t.Fatalf("the model was asked %d times, want the outline of the document and then the document", b.writer.asks)
	}
	// The outline is asked for to the user's words, and for no length the user
	// did not name.
	_, ofDocuments := clientsvctest.PlannerOpenings()
	rules, _ := b.writer.messages[0][0].Content.(string)
	plan, _ := b.writer.messages[0][1].Content.(string)
	if !strings.HasPrefix(rules, ofDocuments) || !strings.Contains(plan, "篇幅要求：用户没有指定页数") {
		t.Fatalf("the planner was told:\n%s\nand asked:\n%s", rules, plan)
	}
	if !strings.HasPrefix(plan, words) || !strings.Contains(plan, supplement+reading) || !strings.HasSuffix(plan, "请给出这份文档的提纲。") {
		t.Fatalf("the planner was asked:\n%s", plan)
	}
	written := lastAsked(b)
	for _, want := range []string{"请写一份关于“" + words + supplement + reading + "”的文档，面向公司领导，", "请按下面的提纲写"} {
		if !strings.Contains(written, want) {
			t.Fatalf("the writer was not shown %q:\n%s", want, written)
		}
	}
	if laid := composed(t, b); laid["kind"] != "document" || laid["pages"] != nil || laid["cover"] != false || laid["toc"] != false {
		t.Fatalf("the document service was asked for a %v of %v pages, a cover %v and contents %v; want a document of no count, no cover and no contents", laid["kind"], laid["pages"], laid["cover"], laid["toc"])
	}
	view, err := b.store.Get(ctx, download["doc_id"].(string))
	if err != nil || view.Format != "docx" || view.Request != reading || view.Health == nil || !view.Health.OK {
		t.Fatalf("the document was kept as %+v, %v", view, err)
	}
}

// A count and a format the user named are not given up by the plan. A document
// asked for as exactly five pages and as a PDF is planned to that count,
// written to it, laid out to it and printed as exactly that many pages, and
// kept as a PDF, though the model's reading of the request speaks of a Word
// file and the model named no format.
func TestAPDFIsPlannedAndPrintedToTheCountAndTheFormatTheUserNamed(t *testing.T) {
	const words = "写一份5页的试点总结报告，不要封面，导出成PDF"
	const reading = "写一份试点总结报告，存成 Word 文档"
	const supplement = "\n\n（助手对上面要求的归纳，仅作补充；与用户原话不一致时，以用户原话为准）\n"
	b := openDocuments(t, reportOfSaid)
	planned(b, outlineSaid(t, 3))
	// A document is counted as the document service prints it: as five pages.
	b.service.OfKind(clientsvc.KindDocument)
	b.service.Report(clientsvctest.Pages(5))
	ctx, state := documentsContext(t)
	state.Sys["query"] = words
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, toolArgs(t, map[string]string{"request": reading}))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, download := told(t, out)
	if b.writer.asks != 2 || !clientsvctest.PlanAsked(b.writer.messages[0]) || clientsvctest.PlanAsked(b.writer.messages[1]) {
		t.Fatalf("the model was asked %d times, want the outline of the document and then the document", b.writer.asks)
	}
	plan, _ := b.writer.messages[0][1].Content.(string)
	if !strings.HasPrefix(plan, words) || !strings.Contains(plan, supplement+reading) || !strings.Contains(plan, "篇幅要求：正好 5 页") || !strings.HasSuffix(plan, "请给出这份文档的提纲。") {
		t.Fatalf("the planner was asked:\n%s", plan)
	}
	written := lastAsked(b)
	if !strings.HasPrefix(written, "请写一份关于“"+words) || !strings.Contains(written, "篇幅要求：正好 5 页") || !strings.Contains(written, "请按下面的提纲写") {
		t.Fatalf("the writer was shown:\n%s", written)
	}
	laid := composed(t, b)
	if laid["kind"] != "document" || laid["pages"] != float64(5) || laid["pages_rule"] != "exact" || laid["cover"] != false {
		t.Fatalf("the document service was asked for a %v of %v pages %v and a cover %v; want a document of exactly 5 pages and no cover", laid["kind"], laid["pages"], laid["pages_rule"], laid["cover"])
	}
	if printed := rendered(t, b)["fit_pages"]; printed != float64(5) {
		t.Fatalf("the document service was asked to print the document as %v pages; want exactly 5", printed)
	}
	view, err := b.store.Get(ctx, download["doc_id"].(string))
	if err != nil || view.Format != "pdf" || view.Request != reading || view.Health == nil || !view.Health.OK || download["mime_type"] != pdfMimeType {
		t.Fatalf("the document was kept as %+v, %v, with the download %v", view, err, download)
	}
}

// deckDetailedSaid is the model's answer where the user asks for more on a page
// of a deck: what changed, and the slides as revised, with no cover.
const deckDetailedSaid = `{"theme":"navy","changes":"第二页写详细了","deck":{"slides":[{"title":"背景","bullets":["一","二"]},{"title":"目标","bullets":["一","二","三"]}]}}`

// A revision is asked for in the words of its own turn, passed on as the user
// said them and not as the model read them. It keeps what the first version was
// asked in the user's words: what they said of a cover and a table of contents
// holds for the new version too, with nothing of it passed on the call. So it
// is for a document kept before the words were passed apart, whose request is
// the reading joined to the words by the label older entries used.
func TestARevisionKeepsWhatTheUserSaidOfTheDocument(t *testing.T) {
	const words = "做一份企业知识库方案PPT，不要封面，不要目录"
	const reading = "制作企业知识库方案PPT，要封面和目录"
	const revision = "第二页再详细一点"
	const joined = "\n\n（用户本轮原话。与上面的归纳不一致时，以用户原话为准）"
	for _, tc := range []struct {
		name, kept string
		older      bool
	}{
		{"a document asked for with the words apart", reading, false},
		{"a document kept before the words were passed apart", reading + joined + words, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := openDocuments(t, deckSaid(t), deckDetailedSaid)
			ctx, state := documentsContext(t)
			state.Sys["query"] = words
			out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, `{"request":"`+reading+`","output_format":"pptx"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			_, first := told(t, out)
			firstID, _ := first["doc_id"].(string)
			if got := keptRequest(t, b, ctx, firstID); got != reading {
				t.Fatalf("the request kept: %q", got)
			}
			if tc.older {
				// The row as an older entry wrote it: the request is the reading
				// joined to the words, and no words are kept apart.
				older := map[string]any{"request": reading + joined + words, "options": "{}"}
				if err := dao.DB.Model(&entity.GeneratedDocument{}).Where("id = ?", firstID).Updates(older).Error; err != nil {
					t.Fatalf("write the row as an older entry did: %v", err)
				}
			}

			// The user asks for a change in their own words; the model passes a
			// reading of them.
			state.Sys["query"] = revision
			out, err = documentTool(t, "ReviseDocument").InvokableRun(ctx, `{"document_id":"`+firstID+`","feedback":"内容再丰富一些"}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			_, second := told(t, out)
			secondID, _ := second["doc_id"].(string)
			if secondID == "" || secondID == firstID {
				t.Fatalf("the revision is not a document of its own: %v", second)
			}
			if b.writer.asks != 2 {
				t.Fatalf("the model was asked %d times, want the deck and its revision", b.writer.asks)
			}
			if shown := lastAsked(b); !strings.Contains(shown, "\n\n"+revision+"\n") || strings.Contains(shown, "内容再丰富一些") {
				t.Fatalf("the model was asked:\n%s", shown)
			}
			// The new version is laid out as the user said of the first.
			if laid := composed(t, b); laid["cover"] != false || laid["toc"] != false {
				t.Fatalf("the document service was asked for a cover %v and contents %v; the user said neither", laid["cover"], laid["toc"])
			}
			revised, err := b.store.Get(ctx, secondID)
			if err != nil || revised.ParentID != firstID || revised.Request != tc.kept {
				t.Fatalf("the revision: %+v, %v", revised, err)
			}
		})
	}
}

// A user message asks for a document of a format once. Called again for the
// same message, the tool answers with the document the message already has,
// and nothing is made twice. Another delivery of the format, another message,
// and a turn that names no message are a document each.
func TestAMessageAsksForADocumentOnceHoweverManyTimesTheModelCalls(t *testing.T) {
	answer := deckSaid(t)
	b := openDocuments(t, answer)
	ctx, state := documentsContext(t)
	generated := documentTool(t, "GenerateDocument")
	state.Sys["message_id"] = "message-1"

	out, err := generated.InvokableRun(ctx, `{"request":"请做一份汇报 PPT","output_format":"pptx"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)

	// The model calls again for the same message, in other words and in
	// another spelling of the format. It is answered with the same document,
	// and no model is asked again: the writer has no answer left to give.
	out, err = generated.InvokableRun(ctx, `{"request":"再做一份汇报 PPT","output_format":"PPT"}`)
	if err != nil {
		t.Fatalf("InvokableRun again: %v", err)
	}
	if _, again := told(t, out); again["doc_id"] != first["doc_id"] {
		t.Fatalf("the message was answered with %v after it had %v", again["doc_id"], first["doc_id"])
	}
	if b.writer.asks != 1 {
		t.Fatalf("the model was asked %d times for one message's document", b.writer.asks)
	}

	// A model inventing labels on retries must not multiply a single request.
	for _, variant := range []string{"方案二", "改进版"} {
		out, err = generated.InvokableRun(ctx, `{"request":"再做一份汇报 PPT","output_format":"pptx","variant":"`+variant+`"}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, same := told(t, out); same["doc_id"] != first["doc_id"] || b.writer.asks != 1 {
			t.Fatal("one user request was delivered more than once")
		}
	}

	// An explicitly requested second version keeps its delivery name.
	state.Sys["query"] = "请做两份关于企业知识库试点的汇报 PPT"
	b.writer.answers = []string{answer}
	out, err = generated.InvokableRun(ctx, `{"request":"请做一份汇报 PPT","output_format":"pptx","variant":"方案二"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, second := told(t, out)
	if second["doc_id"] == "" || second["doc_id"] == first["doc_id"] {
		t.Fatalf("the second delivery: %v, the first %v", second["doc_id"], first["doc_id"])
	}

	// Another message asks for the document again.
	state.Sys["query"] = "再做一份关于企业知识库试点的汇报 PPT"
	b.writer.answers = []string{answer}
	state.Sys["message_id"] = "message-2"
	out, err = generated.InvokableRun(ctx, `{"request":"请做一份汇报 PPT","output_format":"pptx"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, third := told(t, out)

	// So does a turn that names no message: such a document is no task, and
	// is made each time it is asked for.
	delete(state.Sys, "message_id")
	b.writer.answers = []string{answer}
	out, err = generated.InvokableRun(ctx, `{"request":"请做一份汇报 PPT","output_format":"pptx"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, fourth := told(t, out)
	seen := map[string]bool{}
	for _, download := range []map[string]any{first, second, third, fourth} {
		id, _ := download["doc_id"].(string)
		if id == "" || seen[id] {
			t.Fatalf("the documents of the message, its second delivery, the next message and an unnamed turn: %v, %v, %v, %v", first["doc_id"], second["doc_id"], third["doc_id"], fourth["doc_id"])
		}
		seen[id] = true
	}
	if b.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want once for each document made", b.writer.asks)
	}
	if mine, total, err := b.store.List(ctx, "session-1", 1, 10); err != nil || total != 4 || len(mine) != 4 {
		t.Fatalf("%d documents were kept, want four, %v", total, err)
	}
}

// A model may call the tool for a turn that asked no file. Nothing is made of
// such a turn, whatever the arguments: no model is asked, nothing is kept or
// recorded, and the model is told to answer in the conversation, in a result
// that is not an error. A turn that asks for a file is made one as before.
func TestGenerateDocumentMakesNothingOfATurnThatAskedNoFile(t *testing.T) {
	answer := deckSaid(t)
	b := openDocuments(t, answer)
	ctx, state := documentsContext(t)
	generated := documentTool(t, "GenerateDocument")
	for _, tc := range []struct{ turn, told string }{
		{"你好", "打招呼"},
		{"帮我分析这份PDF，不要生成文件", "明确不要文件"},
		{"帮我起草一份通知，先在聊天里看", "先在对话里看到文字"},
		{"PPT应该怎么做？", "是在问怎么做"},
	} {
		state.Sys["query"] = tc.turn
		out, err := documentTool(t, "ReviseDocument").InvokableRun(ctx, `{"feedback":"更新文档"}`)
		if err != nil || !strings.Contains(out, "没有生成") || strings.Contains(out, "_DOWNLOADS") {
			t.Fatalf("revision should have declined before looking up a file: %s, %v", out, err)
		}
		for _, args := range []string{
			`{"request":"做一份汇报 PPT","output_format":"pptx"}`,
			`{"content":"# 通知\n\n下周一体检。","output_format":"Word"}`,
			`{"request":"填表","output_format":"template","template_file":"申请表.docx","content":"{\"姓名\":\"张三\"}"}`,
			`{`,
		} {
			out, err := generated.InvokableRun(ctx, args)
			if err != nil {
				t.Fatalf("%s: InvokableRun(%s): %v", tc.turn, args, err)
			}
			var envelope map[string]any
			if err := json.Unmarshal([]byte(out), &envelope); err != nil {
				t.Fatalf("%s: the result is not a JSON object: %v (%s)", tc.turn, err, out)
			}
			if refused, _ := envelope["_ERROR"].(string); refused != "" || envelope["_DOWNLOADS"] != nil {
				t.Fatalf("%s: no file was asked for, and the result is %s", tc.turn, out)
			}
			if said, _ := envelope["content"].(string); !strings.Contains(said, tc.told) || !strings.Contains(said, "没有生成") {
				t.Fatalf("%s: the model is told %q, want it to say %q and that nothing was made", tc.turn, said, tc.told)
			}
		}
	}
	if b.writer.asks != 0 {
		t.Fatalf("a model was asked %d times for turns that asked no file", b.writer.asks)
	}
	if mine, total, err := b.store.List(ctx, "", 1, 10); err != nil || total != 0 || len(mine) != 0 {
		t.Fatalf("%d documents were kept of turns that asked no file, %v", total, err)
	}
	if done := b.events.events; len(done) != 0 {
		t.Fatalf("what was recorded: %+v", done)
	}

	// A turn that asks for a file, in as many words, is made one. A deck is
	// planned before it is written, to the ten pages and without the cover of
	// the turn that says so; a plan the test wrote nothing of is answered as it
	// was asked.
	for _, tc := range []struct {
		turn    string
		answers []string
	}{
		{turn: "做一份10页PPT，不要封面，不要目录", answers: []string{deckOf(t, 10, false)}},
		{turn: "给我PPT，不要Word", answers: []string{answer}},
		{turn: "怎么做PPT？帮我生成一份", answers: []string{answer}},
		{turn: "能不能帮我做一份PPT？", answers: []string{answer}},
		{turn: "不要", answers: []string{answer}},
		{turn: "好的，开始生成吧", answers: []string{answer}},
	} {
		state.Sys["query"] = tc.turn
		b.writer.answers = tc.answers
		out, err := generated.InvokableRun(ctx, `{"request":"请做一份汇报 PPT","output_format":"pptx"}`)
		if err != nil {
			t.Fatalf("%s: InvokableRun: %v", tc.turn, err)
		}
		if _, download := told(t, out); download["doc_id"] == "" {
			t.Fatalf("%s: no file was made: %s", tc.turn, out)
		}
	}
	if b.writer.asks != 6 {
		t.Fatalf("the model was asked %d times, want once for each turn that asked for a file", b.writer.asks)
	}
}

func TestUserDestinationIsNotAnInputOrAnAlternative(t *testing.T) {
	for turn, want := range map[string]docgen.Format{
		"请生成一份《企业 AI 知识库与智能办公解决方案》的 10 页 PPT": docgen.FormatPPTX,
		"请把这份 PDF 转成 Word":         docgen.FormatDOCX,
		"根据上传的 PPT 做一份 Word":       docgen.FormatDOCX,
		"请生成 PPT 和 PDF":            "",
		"分析这份 PDF":                 "",
		"不要 Word，生成 PDF":           docgen.FormatPDF,
		"改成 Word，不要 PPT":           docgen.FormatDOCX,
		"请给我一个 PPT，另一个 PDF":        "",
		"帮我生成一份 PDF 使用教程的 Word 文档": "",
		"Give me a Word document":  docgen.FormatDOCX,
	} {
		if got := requestedOutput(turn); got != want {
			t.Errorf("%s: got %q, want %q", turn, got, want)
		}
	}
}
