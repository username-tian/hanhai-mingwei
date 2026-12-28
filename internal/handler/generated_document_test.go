//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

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
	"hanhai-mingwei/internal/service/document"
	"hanhai-mingwei/internal/service/file"
	"hanhai-mingwei/internal/storage"
)

// The generated document routes over a register, an object storage and the
// document service of clientsvctest, with a model that answers as the test
// wrote. What is read is what a client is answered.

const (
	documentsTeam  = "tenant-1"
	documentsOwner = "user-1"
	documentsMate  = "user-2"
	documentsAdmin = "user-3"
)

// documentWriter is a chat model that answers as the test wrote, one answer
// per call. Asked to plan a document before it is written, it plans as it was
// asked to, from nothing the test wrote: that call takes no answer.
type documentWriter struct{ answers []string }

func (w *documentWriter) ChatWithMessages(_ context.Context, messages []models.Message, _ *models.ChatConfig, _ *common.ModelUsage) (*models.ChatResponse, error) {
	if clientsvctest.PlanAsked(messages) {
		plan := clientsvctest.PlannedAsAsked(messages)
		return &models.ChatResponse{Answer: &plan}, nil
	}
	if len(w.answers) == 0 {
		return nil, errors.New("the model was asked more often than the test wrote answers")
	}
	said := w.answers[0]
	w.answers = w.answers[1:]
	return &models.ChatResponse{Answer: &said}, nil
}

func (w *documentWriter) Info() *models.ModelInfo { return nil }

// documentModels is a team whose only model writes documents and reads no
// images.
type documentModels struct{ writer *documentWriter }

func (s *documentModels) Writer(context.Context, string) (docgen.ChatModel, error) {
	return s.writer, nil
}
func (s *documentModels) Critic(context.Context) (docgen.ChatModel, error) {
	return nil, nil
}

// documentLinks is what links a saved file to datasets, as the test decides.
type documentLinks struct {
	refuse error
	asked  []*document.LinkToDatasetsRequest
}

func (l *documentLinks) LinkToDatasets(_ context.Context, req *document.LinkToDatasetsRequest, _ string) error {
	l.asked = append(l.asked, req)
	return l.refuse
}

// documentEvents is what the audit was asked to record.
type documentEvents struct {
	mu     sync.Mutex
	events []audit.Event
}

func (l *documentEvents) record(event audit.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

// operations lists what was recorded, as operation and resource.
func (l *documentEvents) operations() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var done []string
	for _, event := range l.events {
		done = append(done, event.Operation+" "+event.ResourceID)
	}
	return done
}

// documentBench is the routes with everything a test reads back. who is the
// user the next request is made as.
type documentBench struct {
	engine  *gin.Engine
	db      *gorm.DB
	objects storage.Storage
	links   *documentLinks
	events  *documentEvents
	who     string
}

func deckAnswerOf(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../docgen/testdata/deck-fenced.txt")
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	return "以下是 PPT 内容：\n```json\n" + string(raw) + "\n```"
}

func openDocuments(t *testing.T, answers ...string) *documentBench {
	t.Helper()
	gin.SetMode(gin.TestMode)
	clientsvctest.Start(t)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.GeneratedDocument{}, &entity.GeneratedDesignMemory{}, &entity.UserTenant{}, &entity.File{}, &entity.File2Document{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	for _, row := range []*entity.UserTenant{
		{ID: "membership-owner", UserID: documentsOwner, TenantID: documentsTeam, Role: string(permission.RoleOwner), Status: &joined},
		{ID: "membership-mate", UserID: documentsMate, TenantID: documentsTeam, Role: string(permission.RoleNormal), Status: &joined},
		{ID: "membership-admin", UserID: documentsAdmin, TenantID: documentsTeam, Role: string(permission.RoleAdmin), Status: &joined},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	events := &documentEvents{}
	previousRecord := audit.Record
	audit.Record = events.record
	t.Cleanup(func() { audit.Record = previousRecord })
	objects := storage.NewMemoryStorage()
	factory := storage.GetStorageFactory()
	previousStorage := factory.GetStorage()
	factory.SetStorage(objects)
	t.Cleanup(func() { factory.SetStorage(previousStorage) })

	links := &documentLinks{}
	documents := docgenstore.New(7 * 24 * time.Hour).
		WithService(clientsvc.Default()).
		WithModels(&documentModels{writer: &documentWriter{answers: answers}}).
		WithObjects(func() storage.Storage { return objects })
	handler := NewGeneratedDocumentHandler(documents, file.NewFileService(nil), links)
	b := &documentBench{db: db, objects: objects, links: links, events: events, who: documentsOwner, engine: gin.New()}
	b.engine.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), b.who, documentsTeam))
		c.Next()
	})
	v1 := b.engine.Group("/api/v1")
	RegisterGeneratedDocumentRoutes(v1, handler)
	// The attachment routes of an agent handler: a conversation's download
	// card asks them with a generated document's id.
	agent := &AgentHandler{generatedDocuments: handler}
	agents := v1.Group("/agents")
	agents.GET("/attachments/:attachment_id/download", agent.DownloadAttachment)
	agents.GET("/attachments/:attachment_id/preview", agent.PreviewAttachment)
	return b
}

// call makes a request and reads the JSON answer's application code, or the
// HTTP status of an answer that is not JSON. body is sent as it is when it is
// a string, and as JSON otherwise.
func (b *documentBench) call(t *testing.T, method, path string, body any) (common.ErrorCode, map[string]any, *httptest.ResponseRecorder) {
	t.Helper()
	var reader *bytes.Reader
	switch body := body.(type) {
	case nil:
		reader = bytes.NewReader(nil)
	case string:
		reader = bytes.NewReader([]byte(body))
	default:
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal the body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	b.engine.ServeHTTP(recorder, request)
	var answer struct {
		Code    common.ErrorCode `json:"code"`
		Message string           `json:"message"`
		Data    map[string]any   `json:"data"`
		Total   *int64           `json:"total"`
	}
	if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
			return common.ErrorCode(recorder.Code), nil, recorder
		}
	}
	return answer.Code, answer.Data, recorder
}

// data is the object an answer's data holds under a key.
func data(t *testing.T, answer map[string]any, key string) map[string]any {
	t.Helper()
	value, _ := answer[key].(map[string]any)
	if value == nil {
		t.Fatalf("the answer has no %s: %v", key, answer)
	}
	return value
}

// until reads a document until it has the status, and fails when it fails.
func (b *documentBench) until(t *testing.T, id, status string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, view, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil)
		if view["status"] == status {
			return view
		}
		if view["status"] == "failed" {
			t.Fatalf("the document failed: %v", view["error"])
		}
		if time.Now().After(deadline) {
			t.Fatalf("the document is still %v", view["status"])
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A document is started and answered pending, read back when it is ready with
// its pages and tags, previewed and downloaded through both its own route and
// the attachment route the download card uses; only who made it, or an
// administrator of the team, gets it; a tag revises it; and it is saved.
func TestAGeneratedDocumentIsMadeReadRevisedAndSaved(t *testing.T) {
	b := openDocuments(t, deckAnswerOf(t),
		`{"theme":"fresh","changes":"换了风格","deck":{"slides":[{"layout":"cover","title":"新的总结","lead":"导语"},{"title":"目标","bullets":["一","二"]}]}}`)
	code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份关于“企业知识库试点”的汇报 PPT。", "format": "ppt"})
	if code != common.CodeSuccess || view["status"] != "pending" || view["id"] == "" || view["download_url"] != nil {
		t.Fatalf("started: code %d, %v", code, view)
	}
	id := view["id"].(string)
	ready := b.until(t, id, entity.GeneratedDocumentStatusReady)
	pages := ready["pages"].([]any)
	if ready["download_url"] != docgenstore.DownloadURL(id) || len(pages) != 3 || ready["filename"] != "企业知识库平台三个月试点总结.pptx" || ready["size"] == float64(0) {
		t.Fatalf("ready: %v", ready)
	}
	if health := data(t, ready, "health"); health["ok"] != true {
		t.Fatalf("health: %v", health)
	}
	if len(ready["tags"].([]any)) == 0 {
		t.Fatalf("no tag was offered: %v", ready)
	}

	// A page and the file, under the document's own name and type.
	_, _, page := b.call(t, http.MethodGet, docgenstore.PageURL(id, 2), nil)
	if page.Code != http.StatusOK || page.Header().Get("Content-Type") != "image/png" || page.Body.Len() == 0 {
		t.Fatalf("the page: %d %s", page.Code, page.Header())
	}
	_, _, download := b.call(t, http.MethodGet, docgenstore.DownloadURL(id), nil)
	if want := "the pptx file"; download.Code != http.StatusOK || download.Body.String() != want ||
		!strings.Contains(download.Header().Get("Content-Disposition"), "attachment") || download.Header().Get("Content-Type") == "" {
		t.Fatalf("the download: %d %s %q", download.Code, download.Header(), download.Body.String())
	}
	// The attachment routes of a conversation's download card.
	_, _, attachment := b.call(t, http.MethodGet, "/api/v1/agents/attachments/"+id+"/download?ext=pptx", nil)
	if attachment.Code != http.StatusOK || attachment.Body.String() != "the pptx file" || !strings.Contains(attachment.Header().Get("Content-Disposition"), ".pptx") {
		t.Fatalf("the attachment download: %d %s %q", attachment.Code, attachment.Header(), attachment.Body.String())
	}
	_, _, preview := b.call(t, http.MethodGet, "/api/v1/agents/attachments/"+id+"/preview", nil)
	if preview.Code != http.StatusOK || preview.Body.String() != "the pptx file" || !strings.Contains(preview.Header().Get("Content-Disposition"), "inline") ||
		!strings.Contains(preview.Header().Get("Content-Disposition"), ".pptx") {
		t.Fatalf("the attachment preview: %d %s", preview.Code, preview.Header())
	}

	// Who did not make it gets nothing on every entry, an administrator
	// included: a private file is read by its maker alone (工单 GLM复核-1223
	// P0-2: 管理员默认无权下载他人文件，与 revise/save 同一原则).
	b.who = documentsMate
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil); code != common.CodeForbidden {
		t.Fatalf("a teammate read it: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, "/api/v1/agents/attachments/"+id+"/download", nil); code != common.CodeForbidden {
		t.Fatalf("a teammate downloaded it through the attachment route: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, "/api/v1/agents/attachments/"+id+"/preview", nil); code != common.CodeForbidden {
		t.Fatalf("a teammate previewed it through the attachment route: code %d", code)
	}
	b.who = documentsAdmin
	// A file of somebody else's is refused on all three entries alike.
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.DownloadURL(id), nil); code != common.CodeForbidden {
		t.Fatalf("an administrator got the file: %d", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, "/api/v1/agents/attachments/"+id+"/download", nil); code != common.CodeForbidden {
		t.Fatalf("an administrator downloaded it through the attachment route: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, "/api/v1/agents/attachments/"+id+"/preview", nil); code != common.CodeForbidden {
		t.Fatalf("an administrator previewed it through the attachment route: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", map[string]any{"feedback": "不好看"}); code != common.CodeForbidden {
		t.Fatalf("an administrator revised another's document: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/save", nil); code != common.CodeForbidden {
		t.Fatalf("an administrator saved another's document: code %d", code)
	}
	b.who = documentsOwner

	// A document that is still there is not generated again; a tag that was
	// not offered is not understood; a bad body is refused.
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/regenerate", nil); code != common.CodeConflict {
		t.Fatalf("a document that did not expire was generated again: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", map[string]any{"tags": []string{"没有的标签"}}); code != common.CodeBadRequest {
		t.Fatalf("a tag that was not offered: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route, `{`); code != common.CodeBadRequest {
		t.Fatalf("a body that is not JSON: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"format": "csv", "request": "做一张表"}); code != common.CodeBadRequest {
		t.Fatalf("a csv file was asked for: code %d", code)
	}

	// A tag the document was offered with revises it, as a version of its own.
	code, revision, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", map[string]any{"tags": []string{"换个风格"}})
	if code != common.CodeSuccess || revision["status"] != "pending" || revision["parent_id"] != id || revision["id"] == id {
		t.Fatalf("the revision was not started: code %d, %v", code, revision)
	}
	revised := b.until(t, revision["id"].(string), entity.GeneratedDocumentStatusReady)
	if revised["parent_id"] != id || len(revised["changes"].([]any)) != 1 || revised["filename"] != ready["filename"] {
		t.Fatalf("the revision: %v", revised)
	}

	// Saving it to a dataset the caller may not edit is refused, and nothing
	// is left of it: the copy is taken back and the document stays unsaved.
	b.links.refuse = permission.ErrPermissionDenied
	reviseID := revision["id"].(string)
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+reviseID+"/save", map[string]any{"dataset_ids": []string{"kb-1"}}); code != common.CodeForbidden {
		t.Fatalf("a dataset the caller may not edit was written: code %d", code)
	}
	if asked := b.links.asked; len(asked) != 1 || len(asked[0].FileIDs) != 1 || asked[0].KbIDs[0] != "kb-1" {
		t.Fatalf("what was asked to link: %+v", asked)
	}
	var copies int64
	if err := b.db.Model(&entity.File{}).Where("type <> ?", file.FileTypeFolder).Count(&copies).Error; err != nil || copies != 0 {
		t.Fatalf("%d copies were left of a refused save, %v", copies, err)
	}
	if _, kept, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+reviseID, nil); kept["saved"] != false {
		t.Fatalf("a refused save marked the document saved: %v", kept)
	}

	// Saved to the caller's files and to a dataset, the document is kept for
	// good, and is saved once.
	b.links.refuse = nil
	code, saved, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+reviseID+"/save", map[string]any{"dataset_ids": []string{"kb-1", "kb-2"}})
	document := data(t, saved, "document")
	copied := data(t, saved, "file")
	if code != common.CodeSuccess || document["saved"] != true || copied["name"] != "企业知识库平台三个月试点总结.pptx" ||
		!strings.HasPrefix(document["saved_to"].(string), "dataset:kb-1,kb-2") {
		t.Fatalf("saved: code %d, %v", code, saved)
	}
	if linked := b.links.asked[1]; len(linked.FileIDs) != 1 || linked.FileIDs[0] != copied["id"] || len(linked.KbIDs) != 2 {
		t.Fatalf("the copy was not linked: %+v", linked)
	}
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+reviseID+"/save", nil); code != common.CodeConflict {
		t.Fatalf("a document was saved twice: code %d", code)
	}
	// Saved to the files alone.
	if code, saved, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/save", nil); code != common.CodeSuccess ||
		!strings.HasPrefix(data(t, saved, "document")["saved_to"].(string), "file:") {
		t.Fatalf("saved to the files: code %d, %v", code, saved)
	}

	// The caller's documents are listed, newest first.
	b.who = documentsOwner
	_, _, listed := b.call(t, http.MethodGet, docgenstore.Route, nil)
	var documents []map[string]any
	if err := json.Unmarshal(listed.Body.Bytes(), &struct {
		Data *[]map[string]any `json:"data"`
	}{&documents}); err != nil || listed.Code != http.StatusOK || len(documents) != 2 || documents[0]["parent_id"] != id || documents[1]["id"] != id {
		t.Fatalf("listed: %d %s, %v", listed.Code, listed.Body.String(), err)
	}
	done := strings.Join(b.events.operations(), ";")
	for _, want := range []string{"document.generate " + id, "document.download " + id, "document.preview " + id, "document.revise " + reviseID, "document.save " + reviseID} {
		if !strings.Contains(done, want+";") && !strings.HasSuffix(done, want) {
			t.Fatalf("%s is not on the record: %s", want, done)
		}
	}
}

// blocksOf names each block of a kept document's content, to compare versions.
func blocksOf(t *testing.T, b *documentBench, id string) string {
	t.Helper()
	row := new(entity.GeneratedDocument)
	// The primary key is bound by a condition: a bare id would be read as SQL.
	if err := b.db.Where("id = ?", id).Take(row).Error; err != nil || row.Content == nil {
		t.Fatalf("read the content of %s: %v", id, err)
	}
	var content docgen.Content
	if err := json.Unmarshal([]byte(*row.Content), &content); err != nil || content.Document == nil {
		t.Fatalf("the content of %s is not a text document: %v", id, err)
	}
	texts := make([]string, len(content.Document.Blocks))
	for i, block := range content.Document.Blocks {
		texts[i] = block.Type + ":" + block.Text
	}
	return strings.Join(texts, "|")
}

// A Word document is made and revised through the routes the download card
// uses: said against it, what the user wants changed comes back as a version of
// its own in which only the block the model named is replaced, and both
// versions download as Word.
func TestAWordDocumentIsRevisedThroughItsRoutesByWhatTheUserSaid(t *testing.T) {
	b := openDocuments(t,
		`{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"},{"type":"quote","text":"小步快跑。"}]}`,
		`{"changes":"精简了第二段","edits":[{"index":2,"blocks":[{"type":"p","text":"精简后的正文。"}]}]}`,
	)
	code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "写一份试点总结 Word 文档", "format": "docx"})
	if code != common.CodeSuccess {
		t.Fatalf("started: code %d, %v", code, view)
	}
	id := view["id"].(string)
	first := b.until(t, id, entity.GeneratedDocumentStatusReady)
	if !strings.HasSuffix(first["filename"].(string), ".docx") || blocksOf(t, b, id) != "h2:背景|p:正文，讲试点从哪里开始。|quote:小步快跑。" {
		t.Fatalf("the first version: %v, blocks %s", first, blocksOf(t, b, id))
	}

	// What the user says against it, in their own words.
	code, revision, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", map[string]any{"feedback": "第二段精简一些"})
	if code != common.CodeSuccess || revision["status"] != "pending" || revision["parent_id"] != id {
		t.Fatalf("the revision was not started: code %d, %v", code, revision)
	}
	reviseID := revision["id"].(string)
	revised := b.until(t, reviseID, entity.GeneratedDocumentStatusReady)
	changes := revised["changes"].([]any)
	if revised["parent_id"] != id || revised["filename"] != first["filename"] || len(changes) != 1 || changes[0].(map[string]any)["what"] != "精简了第二段" {
		t.Fatalf("the revision: %v", revised)
	}
	// Only the second block is another, and the first version is left as it was.
	if got := blocksOf(t, b, reviseID); got != "h2:背景|p:精简后的正文。|quote:小步快跑。" {
		t.Fatalf("the revised blocks: %s", got)
	}
	if got := blocksOf(t, b, id); got != "h2:背景|p:正文，讲试点从哪里开始。|quote:小步快跑。" {
		t.Fatalf("the first version was changed: %s", got)
	}
	for _, version := range []string{id, reviseID} {
		_, _, download := b.call(t, http.MethodGet, docgenstore.DownloadURL(version), nil)
		if download.Code != http.StatusOK || download.Body.Len() == 0 || !strings.Contains(download.Header().Get("Content-Disposition"), ".docx") {
			t.Fatalf("the download of %s: %d %s %q", version, download.Code, download.Header(), download.Body.String())
		}
	}
}

// A document whose generation failed is generated again in place: the route
// answers a new pending version that names the failed one as its parent, and
// it is made in the background like a first document.
func TestAFailedDocumentIsGeneratedAgainInPlace(t *testing.T) {
	b := openDocuments(t, "改不了。", "还是改不了。", "第三次也不行。", deckAnswerOf(t))
	_, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份关于“企业知识库试点”的汇报 PPT。", "format": "pptx"})
	id := view["id"].(string)
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, failed, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil)
		if failed["status"] == entity.GeneratedDocumentStatusFailed {
			if failed["error"] == "" {
				t.Fatalf("a failed document says nothing of why: %v", failed)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the document is still %v", failed["status"])
		}
		time.Sleep(20 * time.Millisecond)
	}
	code, again, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/regenerate", nil)
	if code != common.CodeSuccess || again["status"] != "pending" || again["parent_id"] != id || again["id"] == id {
		t.Fatalf("generated again: code %d, %v", code, again)
	}
	ready := b.until(t, again["id"].(string), entity.GeneratedDocumentStatusReady)
	if ready["parent_id"] != id || ready["filename"] != "企业知识库平台三个月试点总结.pptx" {
		t.Fatalf("the new version: %v", ready)
	}
	if _, failed, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil); failed["status"] != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("the failed version was changed: %v", failed)
	}
	// Only who made it generates it again.
	b.who = documentsMate
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/regenerate", nil); code != common.CodeForbidden {
		t.Fatalf("a teammate generated it again: code %d", code)
	}
}

// What cannot be made is refused with its code: an empty request, a document
// that is not there, and a page that is not there.
func TestWhatCannotBeDoneWithAGeneratedDocumentIsRefusedWithACode(t *testing.T) {
	b := openDocuments(t, deckAnswerOf(t))
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "  "}); code != common.CodeBadRequest {
		t.Fatalf("an empty request: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.Route+"/no-such-document", nil); code != common.CodeNotFound {
		t.Fatalf("a document that is not there: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, "/api/v1/agents/attachments/no-such-document/download", nil); code != common.CodeServerError {
		t.Fatalf("an attachment that is not there went looking for a generated document: code %d", code)
	}
	_, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份汇报 PPT。", "format": "pptx"})
	id := view["id"].(string)
	b.until(t, id, entity.GeneratedDocumentStatusReady)
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.PageURL(id, 9), nil); code != common.CodeNotFound {
		t.Fatalf("a page that is not there: code %d", code)
	}
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id+"/pages/x", nil); code != common.CodeNotFound {
		t.Fatalf("a page that is not a number: code %d", code)
	}
	// A caller with no name is refused.
	b.who = ""
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.Route, nil); code != common.CodeUnauthorized {
		t.Fatalf("a caller with no name listed documents: code %d", code)
	}
}

// What a model answers for a spreadsheet: the workbook when it is asked for,
// and the whole of it again when it is revised.
const (
	sheetAnswer  = `{"title":"部门预算","sheets":[{"name":"预算","header":["部门","预算（万元）"],"rows":[["研发",120.5],["市场",80]]}]}`
	sheetChanged = `{"changes":"加了一列合计","sheets":[{"name":"预算","header":["部门","预算（万元）","合计（万元）"],"rows":[["研发",120.5,120.5],["市场",80,80]]}]}`
	sheetType    = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

// workbookCell is what a downloaded spreadsheet holds in a cell, as Excel
// reads it.
func workbookCell(t *testing.T, file []byte, sheet, axis string) string {
	t.Helper()
	book, err := excelize.OpenReader(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("what was downloaded is not a workbook: %v", err)
	}
	defer book.Close()
	got, err := book.GetCellValue(sheet, axis, excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatalf("read %s!%s: %v", sheet, axis, err)
	}
	return got
}

// versionsAnswer is what the versions route answers.
type versionsAnswer struct {
	Code  common.ErrorCode `json:"code"`
	Data  []map[string]any `json:"data"`
	Total int64            `json:"total"`
}

// listedVersions reads a document's versions as a client is answered them.
func listedVersions(t *testing.T, b *documentBench, id string) []map[string]any {
	t.Helper()
	_, _, versions := b.call(t, http.MethodGet, docgenstore.VersionsURL(id), nil)
	var answer versionsAnswer
	if err := json.Unmarshal(versions.Body.Bytes(), &answer); err != nil || versions.Code != http.StatusOK || answer.Code != common.CodeSuccess ||
		len(answer.Data) != 2 || answer.Total != 2 {
		t.Fatalf("the versions of %s: %d %s, %v", id, versions.Code, versions.Body.String(), err)
	}
	return answer.Data
}

// A spreadsheet is started through the routes and made with no document
// service: the test's model answers alone. It is downloaded as a workbook,
// revised into a version of its own, and its versions are listed, oldest
// first, for the user who made them alone. The history of a private document
// is not read by an administrator of the team, any more than by a teammate.
func TestASpreadsheetIsMadeRevisedAndItsVersionsAreListed(t *testing.T) {
	b := openDocuments(t, sheetAnswer, sheetChanged)
	code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{
		"request": "整理成 Excel 表格", "material": "研发 120.5 万元，市场 80 万元", "format": "xlsx", "session_id": "session-1",
	})
	if code != common.CodeSuccess || view["status"] != "pending" || view["format"] != "xlsx" || view["id"] == "" {
		t.Fatalf("started: code %d, %v", code, view)
	}
	id := view["id"].(string)
	ready := b.until(t, id, entity.GeneratedDocumentStatusReady)
	if ready["filename"] != "部门预算.xlsx" || ready["path"] != "sheet" || ready["mime_type"] != sheetType || ready["download_url"] != docgenstore.DownloadURL(id) ||
		ready["parent_id"] != nil || ready["preview_url"] != nil || ready["pages"] != nil {
		t.Fatalf("ready: %v", ready)
	}

	// The file is a workbook, under its own name and type.
	_, _, download := b.call(t, http.MethodGet, docgenstore.DownloadURL(id), nil)
	if download.Code != http.StatusOK || !strings.Contains(download.Header().Get("Content-Disposition"), ".xlsx") ||
		!strings.HasPrefix(download.Header().Get("Content-Type"), sheetType) {
		t.Fatalf("the download: %d %s", download.Code, download.Header())
	}
	for cell, want := range map[string]string{"A1": "部门", "B1": "预算（万元）", "A2": "研发", "B2": "120.5", "A3": "市场", "B3": "80"} {
		if got := workbookCell(t, download.Body.Bytes(), "预算", cell); got != want {
			t.Fatalf("%s of the downloaded file holds %q, want %q", cell, got, want)
		}
	}

	// A revision is a version of its own that names the first one, and is a
	// workbook too.
	code, revision, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/revise", map[string]any{"feedback": "加一列合计"})
	if code != common.CodeSuccess || revision["status"] != "pending" || revision["parent_id"] != id || revision["format"] != "xlsx" {
		t.Fatalf("the revision was not started: code %d, %v", code, revision)
	}
	revisedID := revision["id"].(string)
	revised := b.until(t, revisedID, entity.GeneratedDocumentStatusReady)
	if revised["filename"] != "部门预算.xlsx" || len(revised["changes"].([]any)) != 1 {
		t.Fatalf("the revision: %v", revised)
	}
	_, _, downloaded := b.call(t, http.MethodGet, docgenstore.DownloadURL(revisedID), nil)
	if got := workbookCell(t, downloaded.Body.Bytes(), "预算", "C1"); got != "合计（万元）" {
		t.Fatalf("C1 of the revised file holds %q", got)
	}

	// Who made them reads the same two from either of them, oldest first.
	for _, named := range []string{id, revisedID} {
		versions := listedVersions(t, b, named)
		if versions[0]["id"] != id || versions[1]["id"] != revisedID || versions[1]["parent_id"] != id ||
			versions[0]["status"] != "ready" || versions[1]["status"] != "ready" || versions[1]["filename"] != "部门预算.xlsx" {
			t.Fatalf("the versions of %s: %v", named, versions)
		}
	}

	// The history of a private document is its maker's alone: an administrator
	// of the team is refused as a teammate is, by the first version and by the
	// revision alike.
	b.who = documentsMate
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.VersionsURL(id), nil); code != common.CodeForbidden {
		t.Fatalf("a teammate read the versions: code %d", code)
	}
	b.who = documentsAdmin
	for _, named := range []string{id, revisedID} {
		if code, _, _ := b.call(t, http.MethodGet, docgenstore.VersionsURL(named), nil); code != common.CodeForbidden {
			t.Fatalf("an administrator read the versions of %s: code %d", named, code)
		}
	}
	b.who = ""
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.VersionsURL(id), nil); code != common.CodeUnauthorized {
		t.Fatalf("a caller with no name read the versions: code %d", code)
	}
	b.who = documentsOwner
	if code, _, _ := b.call(t, http.MethodGet, docgenstore.VersionsURL("no-such-document"), nil); code != common.CodeNotFound {
		t.Fatalf("the versions of a document that is not there: code %d", code)
	}
}

func TestDocumentStartRetryReturnsSameTaskWithinSession(t *testing.T) {
	b := openDocuments(t, deckAnswerOf(t), deckAnswerOf(t))
	body := map[string]any{"request": "请制作企业知识库试点汇报 PPT。", "format": "ppt", "request_key": "retry-20261226", "session_id": "s-a"}
	start := func() string {
		t.Helper()
		code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, body)
		id, _ := view["id"].(string)
		if code != common.CodeSuccess || id == "" {
			t.Fatalf("start failed: %v, %v", code, view)
		}
		return id
	}
	first := start()
	b.until(t, first, entity.GeneratedDocumentStatusReady)
	if start() != first {
		t.Fatal("retry created a second document")
	}
	body["session_id"] = "s-b"
	second := start()
	if second == first {
		t.Fatal("two sessions shared one request")
	}
	b.until(t, second, entity.GeneratedDocumentStatusReady)
}

func TestTeamDocumentDesignRequiresActiveOwner(t *testing.T) {
	b := openDocuments(t)
	if err := b.db.AutoMigrate(&entity.TenantDocumentDesign{}); err != nil {
		t.Fatal(err)
	}
	route := "/api/v1/tenants/:tenant_id/document-design"
	h := &TenantHandler{}
	b.engine.GET(route, h.DocumentDesign)
	b.engine.PUT(route, h.DocumentDesign)
	path := "/api/v1/tenants/" + documentsTeam + "/document-design"
	body := map[string]string{"theme": "dark", "fonts": "sans", "primary": "#123456", "accent": "#ABCDEF"}
	if code, _, _ := b.call(t, http.MethodPut, path, body); code != common.CodeSuccess {
		t.Fatalf("owner write: %v", code)
	}
	if code, _, _ := b.call(t, http.MethodPut, "/api/v1/tenants/other/document-design", body); code != common.CodeForbidden {
		t.Fatalf("wrong active team: %v", code)
	}
	if code, _, _ := b.call(t, http.MethodPut, path, map[string]string{}); code != common.CodeBadRequest {
		t.Fatalf("incomplete draft: %v", code)
	}
	b.who = documentsMate
	body["theme"] = "navy"
	if code, _, _ := b.call(t, http.MethodPut, path, body); code == common.CodeSuccess {
		t.Fatal("member saved team defaults")
	}
	b.who = documentsOwner
	if code, saved, _ := b.call(t, http.MethodGet, path, nil); code != common.CodeSuccess || saved["tenant_id"] != documentsTeam || saved["theme"] != "dark" {
		t.Fatalf("saved defaults changed: %v, %v", code, saved)
	}
}
