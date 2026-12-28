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

package store

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
)

// The store over an in-memory register and an in-memory object storage, with
// the document service of clientsvctest behind it and a model that answers as
// the test wrote.

const (
	team     = "tenant-1"
	owner    = "user-1"
	mate     = "user-2"
	admin    = "user-3"
	stranger = "user-9"
)

var retention = 7 * 24 * time.Hour

// asOf is the context of a user of the team.
func asOf(t *testing.T, userID string) context.Context {
	t.Helper()
	return permission.WithIdentity(t.Context(), userID, team)
}

// eventLog is what the audit was asked to record.
type eventLog struct {
	mu     sync.Mutex
	events []audit.Event
}

func (l *eventLog) record(event audit.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

// operations lists what was recorded, as operation and resource.
func (l *eventLog) operations() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var done []string
	for _, event := range l.events {
		done = append(done, event.Operation+" "+event.ResourceID)
	}
	return done
}

// fakeChat is a chat model that answers as the test wrote, one answer per
// call. Asked to plan a document before it is written, it plans as it was
// asked to, from nothing the test wrote: that call takes no answer and is
// counted among none.
type fakeChat struct {
	answers    []string
	asks       int
	lastSystem string
}

func (c *fakeChat) ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	if clientsvctest.PlanAsked(messages) {
		plan := clientsvctest.PlannedAsAsked(messages)
		return &models.ChatResponse{Answer: &plan}, nil
	}
	c.asks++
	c.lastSystem, _ = messages[0].Content.(string)
	if len(c.answers) == 0 {
		return nil, errors.New("the model was asked more often than the test wrote answers")
	}
	said := c.answers[0]
	c.answers = c.answers[1:]
	return &models.ChatResponse{Answer: &said}, nil
}

func (c *fakeChat) Info() *models.ModelInfo { return nil }

// fakeSource is a model source whose models answer as the test wrote. A nil
// critic is a team with no model that reads images.
type fakeSource struct {
	writer *fakeChat
	critic *fakeChat
}

func (s *fakeSource) Writer(context.Context, string) (docgen.ChatModel, error) { return s.writer, nil }
func (s *fakeSource) Critic(context.Context) (docgen.ChatModel, error) {
	if s.critic == nil {
		return nil, nil
	}
	return s.critic, nil
}

// bench is a store with everything a test reads back.
type bench struct {
	store   *Store
	objects storage.Storage
	models  *fakeSource
	events  *eventLog
	clock   time.Time
	// db is the register, service the document service the store talks to.
	db      *gorm.DB
	service *clientsvctest.Service
}

// deckAnswer is the model's answer to a request for a deck, as a real model
// gave it.
func deckAnswer(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../testdata/deck-fenced.txt")
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	return "以下是 PPT 内容：\n```json\n" + string(raw) + "\n```"
}

func open(t *testing.T, writer *fakeChat, critic *fakeChat) *bench {
	t.Helper()
	service := clientsvctest.Start(t)
	b := opened(t, clientsvc.Default(), &fakeSource{writer: writer, critic: critic})
	b.service = service
	return b
}

// opened is the register, the audit and the object storage of a test, and a
// store over them: what lays a document out and renders it is service, and
// what writes it is models.
func opened(t *testing.T, service docgen.Service, models docgen.ModelSource) *bench {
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
	joined := entity.TenantMembershipStatusJoined
	for _, row := range []*entity.UserTenant{
		{ID: "membership-owner", UserID: owner, TenantID: team, Role: string(permission.RoleOwner), Status: &joined},
		{ID: "membership-mate", UserID: mate, TenantID: team, Role: string(permission.RoleNormal), Status: &joined},
		{ID: "membership-admin", UserID: admin, TenantID: team, Role: string(permission.RoleAdmin), Status: &joined},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	events := &eventLog{}
	previousRecord := audit.Record
	audit.Record = events.record
	t.Cleanup(func() { audit.Record = previousRecord })
	objects := storage.NewMemoryStorage()
	b := &bench{db: db, objects: objects, events: events, clock: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
	if fake, ok := models.(*fakeSource); ok {
		b.models = fake
	}
	b.store = &Store{
		objects: func() storage.Storage { return objects }, dao: dao.NewGeneratedDocumentDAO(),
		service: service, models: models, retention: retention, budget: time.Minute,
		// The clock moves a second each time it is read: documents made one
		// after the other are told apart by when they were made.
		now: func() time.Time {
			b.clock = b.clock.Add(time.Second)
			return b.clock
		},
	}
	return b
}

// keys lists what the store kept in the team's bucket.
func (b *bench) keys(t *testing.T) []string {
	t.Helper()
	keys, err := b.objects.ListObjects(t.Context(), Bucket(team))
	if err != nil {
		return nil
	}
	return keys
}

var ask = docgen.Request{Text: "请做一份关于“企业知识库试点”的汇报 PPT，面向管理层。", Style: "商务"}

// A document is generated, kept with the image of each page, and told about.
func TestADocumentIsKeptWithItsPagesAndToldAbout(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	view, err := b.store.Generate(asOf(t, owner), ask, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if view.ID == "" || view.Status != entity.GeneratedDocumentStatusReady || view.Kind != "slides" || view.Format != "pptx" || view.Path != "template" {
		t.Fatalf("view: %+v", view)
	}
	// The name is the deck's own title, and the format's extension.
	if view.Filename != "企业知识库平台三个月试点总结.pptx" || view.MimeType != "application/vnd.openxmlformats-officedocument.presentationml.presentation" || view.Size == 0 {
		t.Fatalf("name %q, type %q, size %d", view.Filename, view.MimeType, view.Size)
	}
	if view.DownloadURL != DownloadURL(view.ID) || view.PreviewURL != PageURL(view.ID, 1) || len(view.Pages) != 3 || view.Pages[2].URL != PageURL(view.ID, 3) {
		t.Fatalf("download %q, preview %q, pages %+v", view.DownloadURL, view.PreviewURL, view.Pages)
	}
	if view.Health == nil || !view.Health.OK || len(view.Issues) != 0 || len(view.Tags) != 1 || view.Tags[0].Label != "换个风格" {
		t.Fatalf("health %+v, issues %v, tags %+v", view.Health, view.Issues, view.Tags)
	}
	if !view.ExpiresAt.Equal(view.CreatedAt.Add(retention)) || view.Expired || view.Saved || view.SessionID != "session-1" || view.Request != ask.Text {
		t.Fatalf("expires %v, expired %v, saved %v, session %q", view.ExpiresAt, view.Expired, view.Saved, view.SessionID)
	}
	// The file and each page are under the document's own name.
	prefix := view.ID + "/"
	if keys := b.keys(t); len(keys) != 4 {
		t.Fatalf("kept %v, want the file and three pages", keys)
	} else {
		for _, key := range keys {
			if !strings.HasPrefix(key, prefix) {
				t.Fatalf("an object outside the document's name: %s", key)
			}
		}
	}
	if file, err := b.objects.Get(t.Context(), Bucket(team), prefix+"file.pptx"); err != nil || string(file) != "the pptx file" {
		t.Fatalf("the file: %q, %v", file, err)
	}
	// The file is read back as it was kept.
	row, file, err := b.store.File(asOf(t, owner), view.ID)
	if err != nil || row.ID != view.ID || string(file) != "the pptx file" {
		t.Fatalf("File: %+v, %q, %v", row, file, err)
	}
	if page, err := b.store.Page(asOf(t, owner), view.ID, 2); err != nil || len(page) == 0 {
		t.Fatalf("Page: %d bytes, %v", len(page), err)
	}
	if _, err := b.store.Page(asOf(t, owner), view.ID, 4); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("a page the document does not have: %v", err)
	}
	// Every step is on the record.
	done := strings.Join(b.events.operations(), "; ")
	for _, want := range []string{"document.generate " + view.ID, "document.download " + view.ID, "document.preview " + view.ID} {
		if !strings.Contains(done, want) {
			t.Errorf("not recorded: %q (%s)", want, done)
		}
	}
	if event := b.events.events[0]; event.Category != audit.CategoryDocument || event.UserID != owner || event.TenantID != team || event.ResourceKind != "generated_document" {
		t.Fatalf("the event: %+v", event)
	}
}

// The documents of the user a team belongs to are that user's alone. In the
// community edition that user's team is their personal one, so nobody else in
// the team, an administrator included, looks into it.
func TestTheUserBehindTheTeamKeepsTheirDocumentsToThemselves(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	own := permission.WithIdentity(t.Context(), team, team)
	view, err := b.store.Generate(own, ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for name, caller := range map[string]context.Context{
		"an administrator": asOf(t, admin),
		"a teammate":       asOf(t, mate),
	} {
		if _, err := b.store.Get(caller, view.ID); !errors.Is(err, docgen.ErrForbidden) {
			t.Fatalf("%s opened the user's document: %v, want forbidden", name, err)
		}
	}
	if _, err := b.store.Get(own, view.ID); err != nil {
		t.Fatalf("the user opened their own document: %v", err)
	}
}

func TestOnlyTheCreatorOpensADocument(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	view, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := b.store.Get(asOf(t, mate), view.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate opened it: %v", err)
	}
	if _, _, err := b.store.File(asOf(t, mate), view.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate downloaded it: %v", err)
	}
	if _, err := b.store.Get(permission.WithIdentity(t.Context(), stranger, "tenant-2"), view.ID); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("a stranger found it: %v", err)
	}
	if _, err := b.store.Get(t.Context(), view.ID); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("nobody opened it: %v", err)
	}
	if _, err := b.store.Get(asOf(t, admin), view.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("administrator opened another user's file: %v", err)
	}
	if _, _, err := b.store.File(asOf(t, admin), view.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("administrator downloaded another user's file: %v", err)
	}
	if _, err := b.store.Page(asOf(t, admin), view.ID, 1); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("administrator previewed another user's file: %v", err)
	}
	if _, err := b.store.Get(asOf(t, owner), "no-such-document"); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("a document that is not: %v", err)
	}
	// The list is the caller's own.
	mine, total, err := b.store.List(asOf(t, owner), "", 1, 10)
	if err != nil || total != 1 || len(mine) != 1 {
		t.Fatalf("the owner's list: %d of %d, %v", len(mine), total, err)
	}
	if theirs, total, err := b.store.List(asOf(t, mate), "", 1, 10); err != nil || total != 0 || len(theirs) != 0 {
		t.Fatalf("a teammate's list: %d of %d, %v", len(theirs), total, err)
	}
	if _, _, err := b.store.List(t.Context(), "", 1, 10); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("nobody's list: %v", err)
	}
}

// What cannot be generated is registered with why, and nothing is kept.
func TestAFailedGenerationIsRegisteredWithWhy(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{"改不了。", "还是改不了。", "第三次也不行。"}}, nil)
	view, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if !errors.Is(err, docgen.ErrRedo) || view != nil {
		t.Fatalf("Generate: %+v, %v", view, err)
	}
	rows, total, err := b.store.List(asOf(t, owner), "", 1, 10)
	if err != nil || total != 1 || rows[0].Status != entity.GeneratedDocumentStatusFailed || !strings.Contains(rows[0].Error, "no JSON value") {
		t.Fatalf("the register: %+v of %d, %v", rows, total, err)
	}
	if keys := b.keys(t); len(keys) != 0 {
		t.Fatalf("a failed generation kept something: %v", keys)
	}
	if _, _, err := b.store.File(asOf(t, owner), rows[0].ID); !errors.Is(err, ErrFailed) {
		t.Fatalf("a failed document's file: %v", err)
	}
	// A format that cannot be made is refused before anything is registered.
	// A spreadsheet is made; a csv file is not, and is not swapped for one.
	if _, err := b.store.Generate(asOf(t, owner), docgen.Request{Text: ask.Text, Format: "csv"}, Conversation{}); err == nil {
		t.Fatalf("a csv file was generated")
	}
	var refused *docgen.UnsupportedFormatError
	if _, err := b.store.Open(asOf(t, owner), docgen.Request{Text: ask.Text, Format: "csv"}, Conversation{}); !errors.As(err, &refused) {
		t.Fatalf("a csv file: %v", err)
	}
	if _, err := b.store.Open(asOf(t, owner), docgen.Request{}, Conversation{}); !errors.Is(err, docgen.ErrEmpty) {
		t.Fatalf("nothing asked: %v", err)
	}
	if _, err := b.store.Open(t.Context(), ask, Conversation{}); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("nobody's document: %v", err)
	}
	if rows, total, err := b.store.List(asOf(t, owner), "", 1, 10); err != nil || total != 1 || len(rows) != 1 {
		t.Fatalf("a refused request was registered: %d of %d, %v", len(rows), total, err)
	}
	if err := b.store.Run(asOf(t, owner), rows[0].ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("a finished document was run again: %v", err)
	}
}

// A request made once is one document: a row of the register, a file and pages
// of its own, and one generation on the record. Made again, the same request is
// another document with another id and files of its own, never the same row
// written twice. So three cards of one text in a conversation are three
// documents, each with its own id: the store does not multiply a request. Which
// it was, three requests or one card shown three times, is read off the ids of
// the cards and the generations on the record, not off the files being alike:
// two files with one hash are one file, or two written in the same second.
// That is how it is for a request that names no user message, as here; one the
// same user message asks for again is answered with the document it already
// has (task_test.go).
func TestARequestMadeOnceIsOneDocumentAndMadeAgainIsAnother(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t)}}, nil)
	first, err := b.store.Generate(asOf(t, owner), ask, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	mine, total, err := b.store.List(asOf(t, owner), "session-1", 1, 10)
	if err != nil || total != 1 || len(mine) != 1 || mine[0].ID != first.ID || first.ParentID != "" {
		t.Fatalf("after one request: %d documents: %+v, %v", total, mine, err)
	}
	if keys := b.keys(t); len(keys) != 4 {
		t.Fatalf("one document kept %v, want its file and three pages", keys)
	}
	second, err := b.store.Generate(asOf(t, owner), ask, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate again: %v", err)
	}
	if second.ID == first.ID || second.ParentID != "" || second.Filename != first.Filename || second.Request != first.Request {
		t.Fatalf("the same request made again: %+v", second)
	}
	if mine, total, err = b.store.List(asOf(t, owner), "session-1", 1, 10); err != nil || total != 2 || len(mine) != 2 {
		t.Fatalf("after two requests: %d documents: %+v, %v", total, mine, err)
	}
	// Each keeps its own file and pages: nothing is shared, and nothing doubles.
	if keys := b.keys(t); len(keys) != 8 {
		t.Fatalf("two documents kept %v, want two files and six pages", keys)
	}
	// One generation on the record for each, and a document already made is not run again.
	generated := 0
	for _, done := range b.events.operations() {
		if done == "document.generate "+first.ID || done == "document.generate "+second.ID {
			generated++
		}
	}
	if generated != 2 {
		t.Fatalf("%d generations on the record for two documents: %v", generated, b.events.operations())
	}
	if err := b.store.Run(asOf(t, owner), first.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("a document already made was run again: %v", err)
	}
	if mine, total, err = b.store.List(asOf(t, owner), "session-1", 1, 10); err != nil || total != 2 || len(mine) != 2 {
		t.Fatalf("after a refused second run: %d documents: %+v, %v", total, mine, err)
	}
}

// A revision is a document of its own that names the first version; a
// question makes none; and only the creator revises.
func TestARevisionIsANewVersionAndAQuestionMakesNone(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{
		deckAnswer(t),
		`{"theme":"fresh","changes":"换了风格","deck":{"slides":[{"layout":"cover","title":"新的总结","lead":"导语"},{"title":"目标","bullets":["一","二"]}]}}`,
		`{"question":{"a":"深色科技风","b":"保持浅色","why":"说不清是风格还是内容"}}`,
	}}, nil)
	first, err := b.store.Generate(asOf(t, owner), ask, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := b.store.Revise(asOf(t, mate), first.ID, "不好看"); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate revised it: %v", err)
	}
	if _, err := b.store.Revise(asOf(t, admin), first.ID, "不好看"); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("an administrator revised another's document: %v", err)
	}
	second, err := b.store.Revise(asOf(t, owner), first.ID, "太素了，换个配色")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if second.ID == first.ID || second.ParentID != first.ID || second.Status != entity.GeneratedDocumentStatusReady || second.SessionID != "session-1" {
		t.Fatalf("the revision: %+v", second)
	}
	// The revision keeps the first version's name and what was asked for.
	if second.Filename != first.Filename || second.Request != first.Request || len(second.Changes) != 1 || second.Changes[0].What != "换了风格" {
		t.Fatalf("name %q (first %q), request %q, changes %+v", second.Filename, first.Filename, second.Request, second.Changes)
	}
	if firstAgain, err := b.store.Get(asOf(t, owner), first.ID); err != nil || firstAgain.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the first version is gone: %+v, %v", firstAgain, err)
	}
	if mine, total, err := b.store.List(asOf(t, owner), "session-1", 1, 10); err != nil || total != 2 || mine[0].ID != second.ID {
		t.Fatalf("the conversation's documents: %d of %d, %v", len(mine), total, err)
	}
	// The revision starts from what was kept of the first version.
	if !strings.Contains(b.models.writer.lastSystem, `"deck":{`) {
		t.Fatalf("the revision was not asked for a deck: %s", b.models.writer.lastSystem)
	}
	// A clarification is kept against the original without publishing a new file.
	row, err := b.store.OpenRevision(asOf(t, owner), second.ID)
	if err != nil || row.Status != entity.GeneratedDocumentStatusPending || row.ParentID != second.ID {
		t.Fatalf("the revision was not registered pending: %+v, %v", row, err)
	}
	if before, err := b.store.Get(asOf(t, owner), row.ID); err != nil || before.Status != entity.GeneratedDocumentStatusPending || before.DownloadURL != "" {
		t.Fatalf("a pending revision: %+v, %v", before, err)
	}
	if err := b.store.RunRevision(asOf(t, owner), row.ID, ""); err != nil {
		t.Fatalf("RunRevision: %v", err)
	}
	if err := b.store.RunRevision(asOf(t, owner), row.ID, ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("a revision was run again: %v", err)
	}
	asked, err := b.store.Get(asOf(t, owner), row.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if asked.ParentID != second.ID || asked.Question == nil || asked.Question.A == "" || asked.Status != entity.GeneratedDocumentStatusClarify || asked.DownloadURL != "" || len(asked.Pages) != 0 || len(asked.Changes) != 0 {
		t.Fatalf("a question made a version: %+v", asked)
	}
	if _, total, err := b.store.List(asOf(t, owner), "", 1, 10); err != nil || total != 3 {
		t.Fatalf("after a question there are %d documents, %v", total, err)
	}
	done := b.events.operations()
	for _, id := range []string{second.ID, asked.ID} {
		if !slices.Contains(done, "document.revise "+id) {
			t.Fatalf("revision %s is not on the record: %v", id, done)
		}
	}
}

// A document no model wrote is not revised: the caller is told so before
// anything is registered or asked.
func TestATextDocumentIsNotRevised(t *testing.T) {
	writer := &fakeChat{}
	b := open(t, writer, nil)
	written, err := b.store.Write(asOf(t, owner), docgen.Input{Text: "# 纪要\n\n- 一", Format: docgen.FormatMarkdown}, Conversation{})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := b.store.OpenRevision(asOf(t, owner), written.ID); !errors.Is(err, docgen.ErrNotReviseable) {
		t.Fatalf("a text document was opened for revision: %v", err)
	}
	if _, total, err := b.store.List(asOf(t, owner), "", 1, 10); err != nil || total != 1 {
		t.Fatalf("a revision of it was registered: %d, %v", total, err)
	}
	if writer.asks != 0 {
		t.Fatalf("a model was asked %d times", writer.asks)
	}
}

// A generation a stop of the service cut off does not stay running for good:
// the cleanup pass marks it failed, with why, long before it would expire.
func TestAnInterruptedGenerationIsMarkedFailed(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	first, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	row, err := b.store.Open(asOf(t, owner), docgen.Request{Text: ask.Text, Format: "pptx"}, Conversation{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Two hours later nothing finished it.
	b.clock = b.clock.Add(2 * time.Hour)
	if expired, err := b.store.Expire(context.Background()); err != nil || expired != 0 {
		t.Fatalf("Expire: %d, %v", expired, err)
	}
	stalled, err := b.store.Get(asOf(t, owner), row.ID)
	if err != nil || stalled.Status != entity.GeneratedDocumentStatusFailed || stalled.Error != interrupted {
		t.Fatalf("the interrupted generation: %+v, %v", stalled, err)
	}
	if kept, err := b.store.Get(asOf(t, owner), first.ID); err != nil || kept.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("a finished document was touched: %+v, %v", kept, err)
	}
}

// An unsaved document expires when its retention is over: its file and its
// content go, its row stays with what was asked, and it can be generated
// again. A saved one stays.
func TestAnUnsavedDocumentExpiresAndASavedOneStays(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t), deckAnswer(t)}}, nil)
	first, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	saved, err := b.store.Generate(asOf(t, owner), docgen.Request{Text: ask.Text, Format: "pptx"}, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := b.store.MarkSaved(asOf(t, mate), saved.ID, "file:1"); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate saved it: %v", err)
	}
	marked, err := b.store.MarkSaved(asOf(t, owner), saved.ID, "file:1")
	if err != nil || !marked.Saved || marked.SavedTo != "file:1" || marked.SavedAt == nil {
		t.Fatalf("MarkSaved: %+v, %v", marked, err)
	}
	if _, err := b.store.MarkSaved(asOf(t, owner), saved.ID, "file:2"); !errors.Is(err, docgen.ErrAlreadySaved) {
		t.Fatalf("saved twice: %v", err)
	}
	// Nothing is over yet.
	if count, err := b.store.Expire(t.Context()); err != nil || count != 0 {
		t.Fatalf("expired %d before the retention was over, %v", count, err)
	}
	if _, err := b.store.OpenAgain(asOf(t, owner), first.ID); !errors.Is(err, ErrNotExpired) {
		t.Fatalf("a document that is still there was generated again: %v", err)
	}
	b.clock = b.clock.Add(retention + time.Minute)
	if count, err := b.store.Expire(t.Context()); err != nil || count != 1 {
		t.Fatalf("expired %d, want the one unsaved document, %v", count, err)
	}
	gone, err := b.store.Get(asOf(t, owner), first.ID)
	if err != nil || !gone.Expired || gone.Status != entity.GeneratedDocumentStatusExpired || gone.ExpiredAt == nil || gone.DownloadURL != "" || len(gone.Pages) != 0 || gone.Request != ask.Text {
		t.Fatalf("the expired document: %+v, %v", gone, err)
	}
	if _, _, err := b.store.File(asOf(t, owner), first.ID); !errors.Is(err, docgen.ErrExpired) {
		t.Fatalf("an expired document's file: %v", err)
	}
	if _, err := b.store.Revise(asOf(t, owner), first.ID, "不好看"); !errors.Is(err, docgen.ErrExpired) {
		t.Fatalf("an expired document was revised: %v", err)
	}
	row, err := b.store.dao.GetByID(t.Context(), dao.DB, first.ID)
	if err != nil || row.Content != nil || row.Result != nil || row.Options == nil {
		t.Fatalf("what the expired row keeps: content %v, result %v, %v", row.Content, row.Result, err)
	}
	// The saved document's file and pages are all that is left.
	keys := b.keys(t)
	if len(keys) != 4 {
		t.Fatalf("what is kept after the cleanup: %v", keys)
	}
	for _, key := range keys {
		if !strings.HasPrefix(key, saved.ID+"/") {
			t.Fatalf("the expired document's file is still there: %s", key)
		}
	}
	if kept, err := b.store.Get(asOf(t, owner), saved.ID); err != nil || kept.Expired {
		t.Fatalf("a saved document expired: %+v, %v", kept, err)
	}
	if done := strings.Join(b.events.operations(), "; "); !strings.Contains(done, "document.save "+saved.ID) || !strings.Contains(done, "document.cleanup ") {
		t.Fatalf("saving and the cleanup are not on the record: %s", done)
	}
	// The expired document is generated again from what was asked, under its
	// name.
	row, err = b.store.OpenAgain(asOf(t, owner), first.ID)
	if err != nil || row.ParentID != first.ID || row.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("OpenAgain: %+v, %v", row, err)
	}
	if err := b.store.Run(asOf(t, owner), row.ID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	again, err := b.store.Get(asOf(t, owner), row.ID)
	if err != nil || again.ParentID != first.ID || again.Status != entity.GeneratedDocumentStatusReady || again.Filename != first.Filename {
		t.Fatalf("generated again: %+v, %v", again, err)
	}
}

// A tag the user picks is told to the model in the words the document offered
// it with; one that was not offered is refused.
func TestAPickedTagIsToldInItsOwnWords(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	view, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	tag := view.Tags[0]
	told, err := b.store.Feedback(asOf(t, owner), view.ID, []string{tag.Label}, "标题再大一点")
	if err != nil || told != tag.Feedback+"\n标题再大一点" {
		t.Fatalf("Feedback: %q, %v", told, err)
	}
	if told, err := b.store.Feedback(asOf(t, owner), view.ID, nil, "  太素了 "); err != nil || told != "太素了" {
		t.Fatalf("Feedback without tags: %q, %v", told, err)
	}
	if _, err := b.store.Feedback(asOf(t, owner), view.ID, []string{tag.Label, "没有的标签"}, ""); !errors.Is(err, ErrUnknownTag) {
		t.Fatalf("a tag that was not offered: %v", err)
	}
	if _, err := b.store.Feedback(asOf(t, mate), view.ID, []string{tag.Label}, ""); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate picked a tag: %v", err)
	}
	// Only who made a document has its file to save it.
	if _, _, err := b.store.Ready(asOf(t, admin), view.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("an administrator took another's document to save it: %v", err)
	}
	if _, file, err := b.store.Ready(asOf(t, owner), view.ID); err != nil || string(file) != "the pptx file" {
		t.Fatalf("Ready: %q, %v", file, err)
	}
}

// What the user rejected is remembered, and the next document is not
// proposed that way again.
func TestWhatTheUserRejectedIsRememberedForTheNextDocument(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{
		deckAnswer(t),
		`{"theme":"fresh","changes":"换了风格","deck":{"slides":[{"title":"新的总结","bullets":["一"]}]}}`,
		deckAnswer(t),
	}}, nil)
	first, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, err := b.store.Revise(asOf(t, owner), first.ID, "不好看"); err != nil {
		t.Fatalf("Revise: %v", err)
	}
	memory, err := dao.NewGeneratedDesignMemoryDAO().GetForUser(t.Context(), dao.DB, team, owner)
	if err != nil || memory.Rejected == nil || !strings.Contains(*memory.Rejected, `"direction":"深蓝商务（navy）"`) || !strings.Contains(*memory.Rejected, `"reason":"不好看"`) {
		t.Fatalf("the design memory: %+v, %v", memory, err)
	}
	next, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !strings.HasSuffix(b.models.writer.lastSystem, "这位用户之前否决过的方向，不要再走：\n- 深蓝商务（navy）：不好看") {
		t.Fatalf("the model was not told what the user rejected: %q", b.models.writer.lastSystem)
	}
	if next.DesignMemoryID != memory.ID {
		t.Fatalf("the document does not name the memory it was told of: %q", next.DesignMemoryID)
	}
}

// Text a caller already had is kept without a model.
func TestCallersTextIsKeptWithoutAModel(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{`{"theme":"dark","changes":"重排","slides":[{"html":"<h2>页</h2><ul class=\"bullets\"><li>一</li></ul>"}]}`}}, nil)
	view, err := b.store.Write(asOf(t, owner), docgen.Input{Text: "## 第一节\n\n正文一\n\n---\n\n## 第二节\n\n正文二\n\n---\n\n## 第三节\n\n正文三"}, Conversation{})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if b.models.writer.asks != 0 || view.Status != entity.GeneratedDocumentStatusReady || view.Path != "markdown" || view.Kind != "slides" || view.Format != "pptx" || view.Filename != "第一节.pptx" {
		t.Fatalf("the model was asked %d times; view: %+v", b.models.writer.asks, view)
	}
	// Pages nobody wrote for a model are revised the way a model writes pages.
	revised, err := b.store.Revise(asOf(t, owner), view.ID, "不好看")
	if err != nil || revised.Path != "free" || revised.ParentID != view.ID || len(revised.Changes) != 1 {
		t.Fatalf("Revise: %+v, %v", revised, err)
	}
	kept, err := b.store.Write(asOf(t, owner), docgen.Input{Text: "**要点**\n\n正文", Format: "markdown"}, Conversation{})
	if err != nil || kept.Path != "text" || kept.Filename != "要点.md" || kept.MimeType != "text/markdown; charset=utf-8" {
		t.Fatalf("a text file: %+v, %v", kept, err)
	}
	if _, err := b.store.Revise(asOf(t, owner), kept.ID, "不好看"); !errors.Is(err, docgen.ErrNotReviseable) {
		t.Fatalf("a text file was revised by a model: %v", err)
	}
	if _, err := b.store.Write(asOf(t, owner), docgen.Input{Text: " "}, Conversation{}); !errors.Is(err, docgen.ErrEmpty) {
		t.Fatalf("blank text: %v", err)
	}
}

// A file kept as it was has no pages, is not revised and is not made again
// once it expired. A document made of text is made again of that text when it
// expired, and no model is asked for it either time.
func TestAKeptFileIsNotMadeAgainAndATextDocumentIs(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	if _, err := b.store.Keep(asOf(t, owner), docgen.Request{Text: "填写"}, []byte("x"), docgen.FormatPPTX, Conversation{}); err == nil {
		t.Fatalf("a presentation was kept as a file as it was")
	}
	kept, err := b.store.Keep(asOf(t, owner), docgen.Request{Text: "填写模板 申请表", Filename: "申请表.xlsx"}, []byte("the filled workbook"), docgen.FormatXLSX, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if kept.Filename != "申请表.xlsx" || kept.MimeType != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || kept.Format != "xlsx" || kept.Size != 19 ||
		kept.DownloadURL != DownloadURL(kept.ID) || kept.PreviewURL != "" || len(kept.Pages) != 0 || kept.SessionID != "session-1" {
		t.Fatalf("the kept file: %+v", kept)
	}
	if _, file, err := b.store.File(asOf(t, owner), kept.ID); err != nil || string(file) != "the filled workbook" {
		t.Fatalf("the file: %q, %v", file, err)
	}
	if _, err := b.store.OpenRevision(asOf(t, owner), kept.ID); !errors.Is(err, docgen.ErrNotReviseable) {
		t.Fatalf("a kept file was opened for revision: %v", err)
	}
	written, err := b.store.Write(asOf(t, owner), docgen.Input{Text: "# 纪要\n\n- 一"}, Conversation{})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	b.clock = b.clock.Add(retention + time.Minute)
	if expired, err := b.store.Expire(t.Context()); err != nil || expired != 2 {
		t.Fatalf("expired %d, want the two unsaved documents, %v", expired, err)
	}
	if _, err := b.store.OpenAgain(asOf(t, owner), kept.ID); !errors.Is(err, ErrNotAgain) {
		t.Fatalf("a kept file was registered to be made again: %v", err)
	}
	row, err := b.store.OpenAgain(asOf(t, owner), written.ID)
	if err != nil || row.ParentID != written.ID {
		t.Fatalf("OpenAgain: %+v, %v", row, err)
	}
	if err := b.store.Run(asOf(t, owner), row.ID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	again, err := b.store.Get(asOf(t, owner), row.ID)
	if err != nil || again.Filename != written.Filename || again.Status != entity.GeneratedDocumentStatusReady || again.ParentID != written.ID {
		t.Fatalf("made again: %+v, %v", again, err)
	}
	if b.models.writer.asks != 0 {
		t.Fatalf("a model was asked %d times", b.models.writer.asks)
	}
}

// A document whose generation failed is generated again in place: a new
// version that names the failed one as its parent, from what was asked the
// first time. A document that is still there is not.
func TestAFailedDocumentIsGeneratedAgainInPlace(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{"改不了。", "还是改不了。", "第三次也不行。", deckAnswer(t)}}, nil)
	_, err := b.store.Generate(asOf(t, owner), ask, Conversation{SessionID: "session-1"})
	if !errors.Is(err, docgen.ErrRedo) {
		t.Fatalf("Generate: %v", err)
	}
	rows, total, err := b.store.List(asOf(t, owner), "session-1", 1, 10)
	if err != nil || total != 1 || rows[0].Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("the register: %+v of %d, %v", rows, total, err)
	}
	failed := rows[0]
	if _, err := b.store.OpenAgain(asOf(t, mate), failed.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate generated it again: %v", err)
	}
	row, err := b.store.OpenAgain(asOf(t, owner), failed.ID)
	if err != nil || row.ParentID != failed.ID || row.Status != entity.GeneratedDocumentStatusPending || row.Kind != "slides" || row.SessionID != "session-1" || row.Request != ask.Text {
		t.Fatalf("OpenAgain of a failed document: %+v, %v", row, err)
	}
	if err := b.store.Run(asOf(t, owner), row.ID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	again, err := b.store.Get(asOf(t, owner), row.ID)
	if err != nil || again.ParentID != failed.ID || again.Status != entity.GeneratedDocumentStatusReady || again.Kind != "slides" {
		t.Fatalf("generated again: %+v, %v", again, err)
	}
	if kept, err := b.store.Get(asOf(t, owner), failed.ID); err != nil || kept.Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("the failed version was changed: %+v, %v", kept, err)
	}
	if done := b.events.operations(); !slices.Contains(done, "document.generate "+row.ID) {
		t.Fatalf("generating it again is not on the record: %v", done)
	}
	// A document that is there is revised, not generated again.
	if _, err := b.store.OpenAgain(asOf(t, owner), again.ID); !errors.Is(err, ErrNotExpired) {
		t.Fatalf("a finished document was generated again: %v", err)
	}
}

// A message's export is a document like the others: it is registered as what
// it is, is among the user's documents, expires unless it is saved, is
// cleaned up then, and is made again from its text.
func TestAMessageExportIsADocumentWithItsOwnLife(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	exported, err := b.store.Export(asOf(t, owner), "# 周报\n\n- 完成试点\n- 下周推广", docgen.FormatMarkdown, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if exported.Kind != KindMessageExport || exported.Status != entity.GeneratedDocumentStatusReady || exported.Path != "text" || exported.Format != "markdown" ||
		exported.Filename != "周报.md" || exported.DownloadURL != DownloadURL(exported.ID) || exported.SessionID != "session-1" || exported.ExpiresAt.IsZero() || exported.Expired || exported.Saved {
		t.Fatalf("the export: %+v", exported)
	}
	if b.models.writer.asks != 0 {
		t.Fatalf("a model was asked %d times for an export", b.models.writer.asks)
	}
	// Exported as a Word file, the text is laid out as a document; the
	// register still says it is a message's export.
	laid, err := b.store.Export(asOf(t, owner), "## 第一节\n\n正文一", docgen.FormatDOCX, Conversation{SessionID: "session-1"})
	if err != nil || laid.Kind != KindMessageExport || laid.Path != "markdown" || laid.Format != "docx" {
		t.Fatalf("an export as Word: %+v, %v", laid, err)
	}
	if markup, _ := b.service.RequestsFor("/v1/sanitize")[0].JSON(t)["html"].(string); !strings.Contains(markup, `data-kind="document"`) {
		t.Fatalf("what was laid out: %s", markup)
	}
	// It is among the user's documents, told apart by its kind.
	mine, total, err := b.store.List(asOf(t, owner), "", 1, 10)
	if err != nil || total != 2 || mine[0].Kind != KindMessageExport || mine[1].Kind != KindMessageExport {
		t.Fatalf("the list: %+v of %d, %v", mine, total, err)
	}
	if done := strings.Join(b.events.operations(), "; "); !strings.Contains(done, "document.export "+exported.ID) {
		t.Fatalf("the export is not on the record: %s", done)
	}
	// One is saved to the user's files; from then on it is kept for good.
	if _, err := b.store.MarkSaved(asOf(t, owner), exported.ID, "file:1"); err != nil {
		t.Fatalf("MarkSaved: %v", err)
	}
	b.clock = b.clock.Add(retention + time.Minute)
	if count, err := b.store.Expire(t.Context()); err != nil || count != 1 {
		t.Fatalf("expired %d, want the one unsaved export, %v", count, err)
	}
	gone, err := b.store.Get(asOf(t, owner), laid.ID)
	if err != nil || !gone.Expired || gone.Kind != KindMessageExport || gone.DownloadURL != "" || len(gone.Pages) != 0 {
		t.Fatalf("the expired export: %+v, %v", gone, err)
	}
	if _, err := b.store.Page(asOf(t, owner), laid.ID, 1); !errors.Is(err, docgen.ErrExpired) {
		t.Fatalf("an expired export's page: %v", err)
	}
	if keys := b.keys(t); len(keys) != 1 || keys[0] != exported.ID+"/file.md" {
		t.Fatalf("what is left: the saved export's file, %v", keys)
	}
	if kept, err := b.store.Get(asOf(t, owner), exported.ID); err != nil || kept.Expired || !kept.Saved {
		t.Fatalf("a saved export expired: %+v, %v", kept, err)
	}
	if done := strings.Join(b.events.operations(), "; "); !strings.Contains(done, "document.save "+exported.ID) || !strings.Contains(done, "document.cleanup ") {
		t.Fatalf("saving and the cleanup are not on the record: %s", done)
	}
	// The expired export is made again from its text, and no model writes it.
	row, err := b.store.OpenAgain(asOf(t, owner), laid.ID)
	if err != nil || row.ParentID != laid.ID || row.Kind != KindMessageExport {
		t.Fatalf("OpenAgain: %+v, %v", row, err)
	}
	if err := b.store.Run(asOf(t, owner), row.ID); err != nil {
		t.Fatalf("Run: %v", err)
	}
	again, err := b.store.Get(asOf(t, owner), row.ID)
	if err != nil || again.Kind != KindMessageExport || again.Filename != laid.Filename || again.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("made again: %+v, %v", again, err)
	}
	if b.models.writer.asks != 0 {
		t.Fatalf("a model was asked %d times", b.models.writer.asks)
	}
	// Nothing to export is nothing to keep, and nobody's export is nobody's.
	if _, err := b.store.Export(asOf(t, owner), " ", docgen.FormatMarkdown, Conversation{}); !errors.Is(err, docgen.ErrEmpty) {
		t.Fatalf("a blank export: %v", err)
	}
	if _, err := b.store.Export(t.Context(), "正文", docgen.FormatTXT, Conversation{}); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("nobody's export: %v", err)
	}
}

// A page the document service could not take a picture of keeps its place in
// the document and is not offered as one.
func TestAPageWithoutAPictureIsNotOfferedAsOne(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	pages := clientsvctest.Pages(3)
	pages[1].File = nil
	b.service.Unhealthy(clientsvctest.HealthOf(clientsvc.KindSlides, pages), pages)
	view, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(view.Pages) != 2 || view.Pages[0].Index != 1 || view.Pages[1].Index != 3 {
		t.Fatalf("pages %+v", view.Pages)
	}
	if _, err := b.store.Page(asOf(t, owner), view.ID, 2); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("the page without a picture: %v", err)
	}
	// What is kept is the file and the two pages that have a picture.
	if keys := b.keys(t); len(keys) != 3 {
		t.Fatalf("kept %v", keys)
	}
}

// The files of the given documents are removed, and no others': it is what
// removing a user or a team calls with the documents whose rows go.
func TestTheFilesOfGivenDocumentsAreRemovedAndNoOthers(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t), deckAnswer(t)}}, nil)
	first, err := b.store.Generate(asOf(t, owner), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.Generate(asOf(t, admin), ask, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	// Each document keeps its file and the image of three pages.
	if keys := b.keys(t); len(keys) != 8 {
		t.Fatalf("kept %v", keys)
	}
	if err := RemoveOf(t.Context(), b.objects, team, []Kept{{ID: first.ID, Format: "pptx", Pages: 3}}); err != nil {
		t.Fatalf("RemoveOf: %v", err)
	}
	keys := b.keys(t)
	if len(keys) != 4 {
		t.Fatalf("what is left: %v", keys)
	}
	for _, key := range keys {
		if !strings.HasPrefix(key, second.ID+"/") {
			t.Fatalf("another document's file was removed: %s", key)
		}
	}
	// Nothing is listed: a file that is not there is no error, and nothing is
	// removed when no storage is there or no document is named.
	if err := RemoveOf(t.Context(), b.objects, "no-such-team", []Kept{{ID: first.ID, Format: "pptx", Pages: 3}}); err != nil {
		t.Fatalf("RemoveOf of a team with no bucket: %v", err)
	}
	if err := RemoveOf(t.Context(), nil, team, []Kept{{ID: second.ID, Format: "pptx", Pages: 3}}); err != nil {
		t.Fatalf("RemoveOf with no storage: %v", err)
	}
	if err := RemoveOf(t.Context(), b.objects, team, nil); err != nil {
		t.Fatalf("RemoveOf of nothing: %v", err)
	}
	if keys := b.keys(t); len(keys) != 4 {
		t.Fatalf("what is left after nothing was asked: %v", keys)
	}
}

// A name is made fit for a file from what was asked or from the document's
// own title.
func TestAFileNameIsMadeFit(t *testing.T) {
	cases := []struct {
		request docgen.Request
		content *docgen.Content
		want    string
	}{
		{docgen.Request{Text: "写一份总结", Filename: "季度:总结?.docx"}, &docgen.Content{Format: docgen.FormatDOCX}, "季度_总结_.docx"},
		{docgen.Request{Text: "写一份总结"}, &docgen.Content{Format: docgen.FormatDOCX, Document: &docgen.Document{Title: "试点总结"}}, "试点总结.docx"},
		// A deck is named by its cover, else by its own title, else by its first
		// slide that has one.
		{docgen.Request{Text: "写一份总结"}, &docgen.Content{Format: docgen.FormatPPTX, Deck: &docgen.Deck{Title: "全公司推广建议", Slides: []docgen.Slide{{Title: "背景", Bullets: []string{"一"}}, {Layout: docgen.LayoutCover, Title: "推广方案"}}}}, "推广方案.pptx"},
		{docgen.Request{Text: "写一份总结"}, &docgen.Content{Format: docgen.FormatPPTX, Deck: &docgen.Deck{Title: "全公司推广建议", Slides: []docgen.Slide{{Title: "背景", Bullets: []string{"一"}}}}}, "全公司推广建议.pptx"},
		// A page set is named by its cover, by what the cover says of itself or
		// by its heading; with no cover, the pages name chapters or slides, and
		// the ask names the file.
		{docgen.Request{Text: "做一份关于知识库试点的汇报 PPT，10 页左右"}, &docgen.Content{Format: docgen.FormatPPTXImages, Pages: []docgen.Page{{Cover: true, Title: " 知识库试点汇报 "}, {Title: "背景", HTML: "<h2>背景</h2>"}}}, "知识库试点汇报.pptx"},
		{docgen.Request{Text: "做一份关于知识库试点的汇报 PPT，10 页左右"}, &docgen.Content{Format: docgen.FormatPPTX, Pages: []docgen.Page{{Cover: true, HTML: "<h1>知识库<span>试点</span> &amp; 汇报</h1>"}, {HTML: "<h2>背景</h2>"}}}, "知识库试点 & 汇报.pptx"},
		{docgen.Request{Text: "写一份试点文档\n第二行不进文件名"}, &docgen.Content{Format: docgen.FormatDOCX, Pages: []docgen.Page{{Title: "背景", HTML: "<h2>背景</h2>"}, {Title: "下一步", HTML: "<p>正文</p>"}}}, "写一份试点文档.docx"},
		{docgen.Request{Text: "第一行是标题\n第二行不是"}, &docgen.Content{Format: docgen.FormatMarkdown, Path: docgen.PathText}, "第一行是标题.md"},
		{docgen.Request{Text: "## 第一节\n\n正文"}, &docgen.Content{Format: docgen.FormatPPTX, Path: docgen.PathMarkdown}, "第一节.pptx"},
		{docgen.Request{Text: "**要点**\n\n正文"}, &docgen.Content{Format: docgen.FormatMarkdown, Path: docgen.PathText}, "要点.md"},
		{docgen.Request{Text: strings.Repeat("长", 100)}, &docgen.Content{Format: docgen.FormatPDF, Path: docgen.PathMarkdown}, strings.Repeat("长", 80) + ".pdf"},
	}
	for _, c := range cases {
		if got := Filename(c.request, &docgen.Result{Content: c.content}); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	if got := baseName(""); got != "文档" {
		t.Errorf("a blank name: %q", got)
	}
}

// 复核工单 P0-1.3: an ambiguous amount revision lands as a clarify record
// with the original still ready and still the revision target; answering
// the question with a paragraph makes the new version from the original.
func TestAnAmbiguousRevisionAsksAndTheAnswerPointsAtTheDraft(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{`{"title":"预算","blocks":[{"type":"p","text":"备用金100万元"},{"type":"p","text":"预算100万元"}]}`}}, nil)
	first, err := b.store.Generate(asOf(t, owner), docgen.Request{Text: "写一份预算", Format: docgen.FormatDOCX}, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	asked, err := b.store.Revise(asOf(t, owner), first.ID, "把100万元改成120万元")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if asked.Status != entity.GeneratedDocumentStatusClarify || asked.ParentID != first.ID || asked.Question == nil || asked.Question.Why == "" || asked.DownloadURL != "" || len(asked.Changes) != 0 {
		t.Fatalf("the ambiguous revision: %+v", asked)
	}
	if again, err := b.store.Get(asOf(t, owner), first.ID); err != nil || again.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the original: %+v, %v", again, err)
	}
	done, err := b.store.Revise(asOf(t, owner), first.ID, "把第二段的100万元改成120万元")
	if err != nil {
		t.Fatalf("Revise again: %v", err)
	}
	if done.ID == first.ID || done.ParentID != first.ID || done.Status != entity.GeneratedDocumentStatusReady || len(done.Changes) != 1 || done.Changes[0].What != "100万元 → 120万元" {
		t.Fatalf("the disambiguated revision: %+v", done)
	}
	if b.models.writer.asks != 1 {
		t.Fatalf("the model was asked %d times", b.models.writer.asks)
	}
}
