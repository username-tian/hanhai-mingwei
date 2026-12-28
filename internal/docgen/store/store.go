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

// Package store keeps generated documents: the register of them, their files
// and pages, who may open them, how long they are kept, and what was done
// with them.
//
// A document is registered before it is generated, so that a generation that
// fails leaves a row saying why. A document a user message asked for is made
// once for the message: asked for again, the document the message has is
// answered. Its file and the image of each of its pages
// are kept in the tenant's bucket under the document's id, apart from every
// uploaded file. An unsaved document is kept for the retention and is then
// expired: its file and content are deleted and its row stays, with what was
// asked for, so that it can be generated again. A saved document is never
// expired.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/progress"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
)

// Route is where generated documents are served, and how long things are kept.
const (
	// Prefix is where generated documents are served, under the API's /api/v1.
	Prefix = "/generated-documents"
	// Route is the full API path the documents are served under.
	Route = "/api/v1" + Prefix
	// DefaultBudget is how long a generation that a caller waits for may take
	// before it stops revising itself and delivers what it has.
	DefaultBudget = 150 * time.Second
	// mostNameRunes is how long a file's name may be.
	mostNameRunes = 80
	// mostBatch is how many expired rows are read at once.
	mostBatch = 500
	// mostSaidRunes is how much of a text a register keeps.
	mostSaidRunes = 500
	// staleAfter is how long a document that wrote no heartbeat may be pending
	// or running before its generation is taken to have been interrupted: one
	// made by a version that kept none, or one that was never started. No
	// generation runs for a tenth of it.
	staleAfter = time.Hour
	// beatEvery is how often a making writes its heartbeat, and beatStale how
	// long none may be missing before the maker is taken for gone.
	beatEvery = 10 * time.Second
	beatStale = time.Minute
	// saveStale is how long the saving of a document may take before it is
	// taken to have been stopped with its process, and is given back.
	saveStale = 5 * time.Minute
	// saveWrite is how long a saving has to put its file where it is kept. It
	// is stopped after that, long before its claim is given back as stopped:
	// where the file is kept, one file is put under one name, so a saving that
	// no longer holds the document may not still be writing where the saving
	// that took its place writes.
	saveWrite = 2 * time.Minute
)

// interrupted is why a generation that a stop of the service cut off failed.
const interrupted = "the generation was interrupted before it finished: generate the document again"

// What can go wrong with a kept document.
var (
	// ErrFailed is a document whose generation failed. The row says why.
	ErrFailed = errors.New("the document could not be generated")
	// ErrNotExpired is a document that is neither expired nor failed, asked to
	// be generated again.
	ErrNotExpired = errors.New("this document has not expired and did not fail: revise it instead of generating it again")
	// ErrNotAgain is a document that cannot be generated again: a file that
	// was kept as it was.
	ErrNotAgain = errors.New("this document was a file kept as it was, and cannot be generated again: make it again from its source")
	// ErrBusy is a document that was already started, started again.
	ErrBusy = errors.New("the document was already started")
	// ErrCutOff is a making that is no longer its maker's by the time it would
	// finish its document: the document was marked interrupted, or was made
	// again in its place, while the making went on. The document is left as it
	// stands, and what the making put for it is taken back.
	ErrCutOff = errors.New("the document was interrupted, or made again, while it was being made: nothing of this making was kept")
	// ErrSaveStalled is a saving that did not put the file where it is kept in
	// the time a saving has. It was stopped there: the document is not saved,
	// and is saved again.
	ErrSaveStalled = errors.New("the saving did not finish in time: the document is not saved, save it again")
	// ErrNoStorage is no object storage to keep a file in.
	ErrNoStorage = errors.New("the file storage is not available")
	// ErrUnknownTag is a quick tag picked that the document was not offered
	// with.
	ErrUnknownTag = errors.New("this tag was not offered for the document")
)

// Bucket is the bucket a tenant's generated documents are kept in.
func Bucket(tenantID string) string {
	return tenantID + "-documents"
}

// FileKey is where a document's file is kept, with its format's extension.
func FileKey(id string, format docgen.Format) string {
	return id + "/file" + format.Extension()
}

// pageKey is where the image of a document's page is kept. page is 1-based.
func pageKey(id string, page int) string {
	return id + "/page-" + strconv.Itoa(page) + ".png"
}

// DownloadURL is where a document's file is downloaded from.
func DownloadURL(id string) string {
	return Route + "/" + id + "/download"
}

// PageURL is where the image of a document's page is read from.
func PageURL(id string, page int) string {
	return Route + "/" + id + "/pages/" + strconv.Itoa(page)
}

// VersionsURL is where a document's versions are read from.
func VersionsURL(id string) string {
	return Route + "/" + id + "/versions"
}

// Store keeps generated documents.
type Store struct {
	// objects is the object storage the files and the pages are kept in. It
	// is asked for each time: it may not be there yet when the store is made.
	objects func() storage.Storage
	dao     *dao.GeneratedDocumentDAO
	// service lays out and renders, and models opens the chat models. Nil is
	// the document service's client and the model gateway.
	service docgen.Service
	models  docgen.ModelSource
	// retention is how long an unsaved document is kept.
	retention time.Duration
	// beatEvery is how often a making writes its heartbeat; zero is the store's own.
	beatEvery time.Duration
	// saveWrite is how long a saving has to put its file where it is kept;
	// zero is the store's own.
	saveWrite time.Duration
	// budget is how long a generation a caller waits for may take.
	budget            time.Duration
	now               func() time.Time
	sourcePermissions permission.ResourceChecker
	teamDesigns       bool
}

// New is a store that keeps an unsaved document for retention.
func New(retention time.Duration) *Store {
	return &Store{
		objects:   func() storage.Storage { return storage.GetStorageFactory().GetStorage() },
		dao:       dao.NewGeneratedDocumentDAO(),
		retention: retention,
		budget:    DefaultBudget,
		now:       time.Now,
	}
}

// WithService is the store with documents laid out and rendered by service,
// in place of the document service the process was configured to use.
func (s *Store) WithService(service docgen.Service) *Store {
	s.service = service
	return s
}

// WithModels is the store with documents written by models, in place of the
// model gateway.
func (s *Store) WithModels(models docgen.ModelSource) *Store {
	s.models = models
	return s
}

// WithObjects is the store keeping files in objects, in place of the process's
// object storage.
func (s *Store) WithObjects(objects func() storage.Storage) *Store {
	s.objects = objects
	return s
}

// Generator is the pipeline as this store runs it: over the document service,
// the models the caller may use, and the design memory.
func (s *Store) Generator() *docgen.Generator {
	service, models := s.service, s.models
	if service == nil {
		service = clientsvc.Default()
	}
	if models == nil {
		models = docgen.Gateway{Vision: visionModels}
	}
	return &docgen.Generator{Service: service, Models: models, Memory: &designMemory{dao: dao.NewGeneratedDesignMemoryDAO()}, Budget: s.budget}
}

// Conversation names the conversation a document belongs to: an agent
// session and its canvas. Both are empty outside a conversation.
type Conversation struct {
	SessionID string
	CanvasID  string
	// MessageID is the user message that asked for the document. A message
	// asks for one document of a format in a delivery: asked for it again,
	// the document it already has is answered and nothing is made twice. A
	// message named by nobody asks for a document each time.
	MessageID string
	// Variant names one of several deliveries of a format that the same
	// message asked for at once, as three designs of one deck. Empty is the
	// message's one delivery of the format; a name of its own is a document
	// of its own.
	Variant string
	// Delivery names what a canvas node delivers when the node itself tells
	// its deliveries apart: by its own id, the variant it was given and what
	// the document is made of. It is taken as it is, where Variant is kept as
	// the words of it.
	Delivery string
	// Request is the key a client named its request with, as a client that may
	// have to send it again does. For a request no message asked for it does
	// the part of the message: sent again with the same key, the document the
	// first sending asked for is answered and nothing is made twice.
	Request string
	// SourceDocumentIDs are provided only by trusted server-side callers.
	SourceDocumentIDs []string
	// askedIn is the user message that asked for the document's first version,
	// where a version is registered that no message asked for: the page finds
	// the document under that turn again by it. It is the store's own, and
	// makes the version no task of that message.
	askedIn string
}

// options is what else a document was generated with, kept in the register
// so that the document can be revised and generated again.
type options struct {
	DefaultDesign *docgen.Design `json:"default_design,omitempty"`
	// Made is how the content came: by a model from what was asked (empty),
	// from text a caller already had, or as a file kept as it was.
	Made                string   `json:"made,omitempty"`
	Material            string   `json:"material,omitempty"`
	Thinking            bool     `json:"thinking,omitempty"`
	Model               string   `json:"model,omitempty"`
	Cover               *bool    `json:"cover,omitempty"`
	TOC                 *bool    `json:"toc,omitempty"`
	SourceDocumentIDs   []string `json:"source_document_ids,omitempty"`
	VerifiedSourceNames []string `json:"verified_source_names,omitempty"`
	// MessageID and Variant say which delivery of which user message the
	// document is, when a message asked for it.
	MessageID string `json:"message_id,omitempty"`
	Variant   string `json:"variant,omitempty"`
	// Change is what the user said against the document when a user message
	// asked for the revision, as the words of it. It tells the same change
	// asked again in the message from another change on the version.
	Change string `json:"change,omitempty"`
	// Step says the revision is a step on a version its user message made
	// before it, and not the message's first revision of a document.
	Step bool `json:"step,omitempty"`
	// UserText is what the user asked for in the user's own words, where the
	// caller had them apart from what it made of them; the request is what it
	// made of them. A revision and a remake are the same document again, and
	// keep the words of the first version. What the user said against a
	// version is that revision's own feedback, and never these.
	UserText string `json:"user_text,omitempty"`
	// AskedIn is the user message that asked for the document's first version,
	// kept with a version that no message asked for: it is where the document
	// belongs in the conversation, told of where the version is of no message,
	// and it makes the version no task of that message.
	AskedIn string `json:"asked_in,omitempty"`
	// RequestKey is the key a client named the request that asked for the
	// document with, when no message asked for it.
	RequestKey string `json:"request_key,omitempty"`
}

// How a document's content came.
const (
	// writtenByModel is a document a model wrote from what was asked.
	writtenByModel = ""
	// writtenFromText is a document made of text a caller already had.
	writtenFromText = "text"
	// messageExport is the file a message of a conversation was exported as.
	messageExport = "export"
	// keptFile is a file kept as it was, as a filled template.
	keptFile = "file"
)

// KindMessageExport is the kind a message's export is registered as: it tells
// it apart from a deck and a text document in the register, while what the
// file holds is the text's own business.
const KindMessageExport = "message_export"

// outcome is what the user is told about a finished document, kept in the
// register.
type outcome struct {
	Checkup  docgen.Checkup    `json:"checkup"`
	Pages    []docgen.PageSize `json:"pages"`
	Changes  []docgen.Change   `json:"changes,omitempty"`
	Tags     []docgen.Tag      `json:"tags,omitempty"`
	Question *docgen.EitherOr  `json:"question,omitempty"`
	Critique *docgen.Critique  `json:"critique,omitempty"`
	Notes    []string          `json:"notes,omitempty"`
	Rounds   int               `json:"rounds,omitempty"`
}

// Page is the image of one page of a document.
type Page struct {
	Index  int    `json:"index"`
	URL    string `json:"url"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// View is a kept document as it is told to a caller.
type View struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Format   string `json:"format,omitempty"`
	Path     string `json:"path,omitempty"`
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type,omitempty"`
	Model    string `json:"model,omitempty"`
	Request  string `json:"request"`
	ParentID string `json:"parent_id,omitempty"`
	// FamilyID is the first version of the document's family, the document
	// itself for a first version. A revision and a remake are of the family
	// of the document they were made of; a document asked for again is a
	// family of its own.
	FamilyID  string    `json:"family_id,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
	CanvasID  string    `json:"canvas_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// MessageID is the user message the document is the task of, where one
	// asked for it: a page that comes back finds the document of a turn of the
	// conversation by it. A version no message asked for, as one a route was
	// asked for with a key or with no key at all, is told of under the message
	// that asked for the document's first version: it is where the document
	// belongs, and the version is no task of that message.
	MessageID string `json:"message_id,omitempty"`
	// Stage is the step the document's making is in, and the one it stopped in
	// when it failed. It is empty for a document in no step: one waiting to be
	// made, one finished, one that asks which way to go, and one made before
	// steps were kept.
	Stage string `json:"stage,omitempty"`
	// StageAt is when that step was entered.
	StageAt *time.Time `json:"stage_at,omitempty"`
	// Steps are the steps the making entered so far, oldest first: each as it
	// really began, and none for a step that did not.
	Steps []progress.Step `json:"steps,omitempty"`
	// HeartbeatAt is when the maker last said it was there, told only while the
	// document is pending or running. It is absent for a document made by a
	// version that kept no heartbeat, of which only an hour says.
	HeartbeatAt *time.Time `json:"heartbeat_at,omitempty"`
	// Interrupted says a failed document failed because its making was cut off,
	// and not for anything the document was asked: nothing finishes it, and it
	// is made again from what was asked for it.
	Interrupted bool `json:"interrupted,omitempty"`
	// DesignMemoryID is the design memory the model was told of when the
	// document was written, if the user had one.
	DesignMemoryID string `json:"design_memory_id,omitempty"`
	// ExpiresAt is when the file goes, unless the document is saved.
	ExpiresAt time.Time `json:"expires_at"`
	// Expired says the file is gone: a card shows that it expired.
	Expired bool `json:"expired"`
	// Saved says the file was saved elsewhere, and is kept for good.
	Saved     bool            `json:"saved"`
	SavedAt   *time.Time      `json:"saved_at,omitempty"`
	SavedTo   string          `json:"saved_to,omitempty"`
	ExpiredAt *time.Time      `json:"expired_at,omitempty"`
	Pages     []Page          `json:"pages,omitempty"`
	Health    *docgen.Checkup `json:"health,omitempty"`
	// Issues say in words what is wrong with the pages, if anything.
	Issues   []string         `json:"issues,omitempty"`
	Changes  []docgen.Change  `json:"changes,omitempty"`
	Tags     []docgen.Tag     `json:"tags,omitempty"`
	Question *docgen.EitherOr `json:"question,omitempty"`
	Notes    []string         `json:"notes,omitempty"`
	Rounds   int              `json:"rounds,omitempty"`
	// DownloadURL is the file; PreviewURL is the first page's image.
	DownloadURL string `json:"download_url,omitempty"`
	PreviewURL  string `json:"preview_url,omitempty"`
}

// Register is Open that also says whether the row is this call's to make:
// false for the document the same user message, or the same request a client
// named with a key, already asked for. That one is answered as it stands and
// is not run again.
func (s *Store) Register(ctx context.Context, request docgen.Request, conversation Conversation) (*entity.GeneratedDocument, bool, error) {
	return s.register(ctx, request, conversation, writtenByModel)
}

// Open registers a document to be generated and leaves it pending. What
// cannot be generated is refused here, before any model is asked. A document
// the same user message already asked for is answered as it stands: it is
// read with Get, not run.
func (s *Store) Open(ctx context.Context, request docgen.Request, conversation Conversation) (*entity.GeneratedDocument, error) {
	row, _, err := s.Register(ctx, request, conversation)
	return row, err
}

// register is Open for a document whose content came by made. It also says
// whether the row is this call's to make: false for the document the same
// user message already asked for.
func (s *Store) register(ctx context.Context, request docgen.Request, conversation Conversation, made string) (*entity.GeneratedDocument, bool, error) {
	userID, tenantID := identity(ctx)
	if userID == "" {
		return nil, false, permission.ErrUnauthenticated
	}
	if err := docgen.Check(request); err != nil {
		return nil, false, err
	}
	outline, err := docgen.OutlineOf(request)
	if err != nil {
		return nil, false, err
	}
	kind := string(outline.Kind)
	if made == messageExport {
		kind = KindMessageExport
	}
	design, err := s.designFor(ctx, conversation, request, made, outline.Format)
	if err != nil {
		return nil, false, err
	}
	kept, _ := json.Marshal(options{DefaultDesign: design, Made: made, Material: request.Material, UserText: request.UserText, Thinking: request.Thinking, Model: request.Model, Cover: request.Cover, TOC: request.TOC, SourceDocumentIDs: conversation.SourceDocumentIDs, VerifiedSourceNames: request.VerifiedSourceNames, MessageID: strings.TrimSpace(conversation.MessageID), Variant: variantOf(conversation.Variant), RequestKey: common.NormalizeRequestKey(conversation.Request), AskedIn: conversation.askedIn})
	keptText := string(kept)
	now := s.now()
	row := &entity.GeneratedDocument{
		ID:        common.GenerateToken(),
		TenantID:  tenantID,
		UserID:    userID,
		SessionID: conversation.SessionID,
		CanvasID:  conversation.CanvasID,
		Request:   request.Text,
		Kind:      kind,
		Format:    string(outline.Format),
		Filename:  named(request.Filename),
		Style:     request.Style,
		Status:    entity.GeneratedDocumentStatusPending,
		Model:     request.Model,
		Path:      string(outline.Path),
		CreatedAt: now,
		ExpiresAt: now.Add(s.retention),
		Options:   &keptText,
	}
	return s.claim(ctx, row, conversation, task{subject: string(outline.Format), variant: delivery(made, request.Text, conversation)})
}

// Generate makes a document of a request and keeps it. The caller waits for
// it: this is the tool's and a canvas node's way in. Asked for again by the
// same user message, it is the document that message already has.
func (s *Store) Generate(ctx context.Context, request docgen.Request, conversation Conversation) (*View, error) {
	row, fresh, err := s.register(ctx, request, conversation, writtenByModel)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return s.awaited(ctx, row.ID)
	}
	if err := s.Run(ctx, row.ID); err != nil {
		return nil, err
	}
	return s.Get(ctx, row.ID)
}

// Run generates a pending document. A caller that does not wait starts it in
// a goroutine of its own and reads the row's status.
func (s *Store) Run(ctx context.Context, id string) error {
	row, err := s.dao.GetByID(ctx, dao.DB, id)
	if err != nil {
		return err
	}
	if row.Status != entity.GeneratedDocumentStatusPending {
		return ErrBusy
	}
	request := requestOf(row)
	// A document made of text a caller already had, a message's export among
	// them, is made again of that text; any other is written again by a model.
	produce := func(ctx context.Context) (*docgen.Result, error) {
		return s.Generator().Generate(ctx, request)
	}
	if made := optionsOf(row).Made; made == writtenFromText || made == messageExport {
		produce = func(ctx context.Context) (*docgen.Result, error) {
			return s.Generator().Write(ctx, docgen.Input{Text: request.Text, Format: request.Format, Kind: request.Kind, Request: request.UserText, DefaultDesign: request.DefaultDesign})
		}
	}
	return s.make(ctx, row, request, "generate", func(result *docgen.Result) map[string]any {
		return map[string]any{
			"format": result.Content.Format, "path": result.Content.Path, "model": result.Model,
			"pages": len(result.Pages), "rounds": result.Rounds, "problems": result.Checkup.Problems(),
		}
	}, produce)
}

// Write keeps a document made of text a caller already had: a draft laid out
// as pages. No model writes anything. What the user asked for in the user's
// own words, where the caller has them, is kept with the document apart from
// the text, as what it was asked for; the text is what the document is, and
// what it is made again of.
func (s *Store) Write(ctx context.Context, in docgen.Input, conversation Conversation) (*View, error) {
	// The text says itself what it is; nothing is read for a format in it.
	spec, err := docgen.Prepare(docgen.Input{Text: in.Text, Shape: docgen.ShapeText, Format: in.Format, Kind: in.Kind, Request: in.Request})
	if err != nil {
		return nil, err
	}
	row, fresh, err := s.register(ctx, docgen.Request{Text: in.Text, UserText: in.Request, Format: spec.Format, Kind: spec.Kind}, conversation, writtenFromText)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return s.awaited(ctx, row.ID)
	}
	request := requestOf(row)
	if err := s.make(ctx, row, request, "generate", func(result *docgen.Result) map[string]any {
		return map[string]any{"format": result.Content.Format, "path": result.Content.Path, "pages": len(result.Pages)}
	}, func(ctx context.Context) (*docgen.Result, error) {
		in.DefaultDesign = request.DefaultDesign
		return s.Generator().Write(ctx, in)
	}); err != nil {
		return nil, err
	}
	return s.Get(ctx, row.ID)
}

// Export keeps a message of a conversation as a file of the format, as the
// message's own export offers it. No model writes anything. It is a document
// like the others in every other way: it is among the user's documents, is
// kept for the retention unless it is saved, shows that it expired, and is
// cleaned up then.
func (s *Store) Export(ctx context.Context, text string, format docgen.Format, conversation Conversation) (*View, error) {
	// The text says itself what it is; nothing is read for a format in it.
	spec, err := docgen.Prepare(docgen.Input{Text: text, Shape: docgen.ShapeText, Format: format})
	if err != nil {
		return nil, err
	}
	row, fresh, err := s.register(ctx, docgen.Request{Text: text, Format: spec.Format}, conversation, messageExport)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return s.awaited(ctx, row.ID)
	}
	told := func(result *docgen.Result) map[string]any {
		return map[string]any{"format": result.Content.Format, "path": result.Content.Path, "pages": len(result.Pages)}
	}
	if err := s.make(ctx, row, requestOf(row), "export", told, func(ctx context.Context) (*docgen.Result, error) {
		return s.Generator().Write(ctx, docgen.Input{Text: text, Format: format, DefaultDesign: optionsOf(row).DefaultDesign})
	}); err != nil {
		return nil, err
	}
	return s.Get(ctx, row.ID)
}

// Keep keeps a file that is already made as a document: one a caller filled
// in itself, as an uploaded template whose fields a model wrote. Nothing is
// laid out and no model writes it, so it has no pages to look at, is not
// revised, and is not made again once it expired.
func (s *Store) Keep(ctx context.Context, request docgen.Request, file []byte, format docgen.Format, conversation Conversation) (*View, error) {
	userID, tenantID := identity(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	if len(file) == 0 {
		return nil, docgen.ErrEmpty
	}
	if format != docgen.FormatDOCX && format != docgen.FormatXLSX {
		return nil, &docgen.UnsupportedFormatError{Format: string(format)}
	}
	kept, _ := json.Marshal(options{Made: keptFile, MessageID: strings.TrimSpace(conversation.MessageID), Variant: variantOf(conversation.Variant)})
	keptText := string(kept)
	now := s.now()
	row := &entity.GeneratedDocument{
		ID: common.GenerateToken(), TenantID: tenantID, UserID: userID,
		SessionID: conversation.SessionID, CanvasID: conversation.CanvasID, Request: request.Text,
		Kind: string(docgen.KindDocument), Format: string(format), Filename: named(request.Filename), Style: request.Style,
		Status: entity.GeneratedDocumentStatusPending, Path: string(docgen.PathText),
		CreatedAt: now, ExpiresAt: now.Add(s.retention), Options: &keptText,
	}
	row, fresh, err := s.claim(ctx, row, conversation, task{subject: string(format), variant: delivery(keptFile, "", conversation)})
	if err != nil {
		return nil, err
	}
	if !fresh {
		return s.awaited(ctx, row.ID)
	}
	if err := s.make(ctx, row, request, "generate", func(result *docgen.Result) map[string]any {
		return map[string]any{"format": result.Content.Format, "path": docgen.PathText, "file": true}
	}, func(context.Context) (*docgen.Result, error) {
		return &docgen.Result{
			Content: &docgen.Content{Path: docgen.PathText, Kind: docgen.KindDocument, Format: format},
			File:    file, Checkup: docgen.Checkup{OK: true},
		}, nil
	}); err != nil {
		return nil, err
	}
	return s.Get(ctx, row.ID)
}

// make runs a registered document's production to the end: the row is marked
// running, the document is made and kept, and a failure is registered with
// why. operation is what is recorded of it, with what told says of the result.
func (s *Store) make(ctx context.Context, row *entity.GeneratedDocument, request docgen.Request, operation string, told func(*docgen.Result) map[string]any, produce func(context.Context) (*docgen.Result, error)) error {
	userID, tenantID := identity(ctx)
	if userID == "" || row.UserID != userID || row.TenantID != tenantID {
		return docgen.ErrForbidden
	}
	// The register is written come what may: a caller that goes away while the
	// document is made must not leave it running for good.
	register := context.WithoutCancel(ctx)
	started, err := s.dao.Start(register, dao.DB, row.ID, s.now())
	if err != nil {
		return err
	}
	// Only whoever moves a pending document to running makes it: a second
	// consumer of the document finds it started and stops here.
	if !started {
		return ErrBusy
	}
	// The maker says it is there until the row is settled, be the document
	// kept or its failure registered.
	stop := s.heartbeating(register, row.ID)
	defer stop()
	if err := s.checkSourceAccess(ctx, row); err != nil {
		s.fail(register, row, operation, err)
		return err
	}
	// The register keeps the steps the pipeline tells of as each begins, and
	// tells of none that it was not told of.
	steps := &telling{store: s, id: row.ID}
	result, err := produce(progress.WithTeller(ctx, steps.enter))
	// Access may have changed during inference or rendering. Do not publish
	// content or a clarification based on a source that has been withdrawn.
	if err == nil {
		err = s.checkSourceAccess(ctx, row)
	}
	if err == nil && result == nil {
		err = errors.New("文档服务未返回结果，请重试")
	}
	if err == nil && row.ParentID != "" && result != nil && result.Question != nil {
		// This record is a prompt only. The original stays the revision target.
		// The version is the maker's to ask with only while it is still its making.
		asked, wrote := s.dao.UpdateIfMaking(register, dao.DB, row.ID, map[string]any{
			"status": entity.GeneratedDocumentStatusClarify,
			"result": encoded(outcome{Question: result.Question}),
		})
		switch {
		case wrote != nil:
			err = wrote
		case !asked:
			err = ErrCutOff
		}
	} else if err == nil {
		// Putting the file and its pages where they are kept is the register's
		// own step, told once the pipeline made the file.
		steps.enter(register, progress.Saving)
		err = s.keep(register, row, request, result)
	}
	if err != nil {
		s.fail(register, row, operation, err)
		return err
	}
	s.record(register, operation, row, told(result))
	return nil
}

// Revise makes a new version of a document from what the user said against
// it, and keeps it as a document of its own that names the first as its
// parent. The caller waits for it. A document is revised each time this is
// asked for: a caller that names the user message asks with ReviseIn.
func (s *Store) Revise(ctx context.Context, id string, feedback string) (*View, error) {
	row, err := s.OpenRevision(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.RunRevision(ctx, row.ID, feedback); err != nil {
		return nil, err
	}
	return s.Get(ctx, row.ID)
}

// RegisterRevision is OpenRevision for a revision asked for by a request a
// client named with a key. It also says whether the row is this call's to
// make: false for the version the key already asked for, which is answered as
// it stands, pending, ready or having asked which way to go. One that failed
// is made again, of the document revised, as its next version.
func (s *Store) RegisterRevision(ctx context.Context, id, feedback string, conversation Conversation) (*entity.GeneratedDocument, bool, error) {
	if messageID := taskMessage(conversation); messageID != "" {
		return s.openRevisionIn(ctx, id, feedback, messageID, conversation)
	}
	previous, err := s.revisable(ctx, id)
	if err != nil {
		return nil, false, err
	}
	return s.registerRevision(ctx, previous, Conversation{}, nil)
}

// OpenRevision registers the new version a revision makes of a finished
// document, the way the first version was registered, and leaves it pending.
// What cannot be revised is refused here, before any model is asked.
func (s *Store) OpenRevision(ctx context.Context, id string) (*entity.GeneratedDocument, error) {
	row, _, err := s.RegisterRevision(ctx, id, "", Conversation{})
	return row, err
}

// revisable is the finished document a revision starts from. What cannot be
// revised is refused here, before any model is asked.
func (s *Store) revisable(ctx context.Context, id string) (*entity.GeneratedDocument, error) {
	previous, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if previous.UserID != permission.UserIDFromContext(ctx) {
		return nil, docgen.ErrForbidden
	}
	if err := finished(previous); err != nil {
		return nil, err
	}
	content, err := contentOf(previous)
	if err != nil {
		return nil, err
	}
	if err := docgen.CheckRevision(content); err != nil {
		return nil, err
	}
	return previous, nil
}

// askedOf is the user message that asked for the document's first version, as
// the kept options of one of its versions say of it: where the version is told
// under that message already, that one, and else the message that asked for
// the version, which is then the first version's own.
func askedOf(kept options) string {
	if kept.AskedIn != "" {
		return kept.AskedIn
	}
	return kept.MessageID
}

// registerRevision stores the new version a revision makes of a finished
// document and leaves it pending. For a revision that is a user message's
// task (place is not nil) it also says whether the row is this call's to make,
// and keeps with the version what the message asked for.
func (s *Store) registerRevision(ctx context.Context, previous *entity.GeneratedDocument, conversation Conversation, place *task) (*entity.GeneratedDocument, bool, error) {
	// A revision is the same document again: it keeps the first version's
	// name, what was asked for and the conversation it belongs to.
	stored := previous.Options
	kept := optionsOf(previous)
	// The turn that asked for the document's first version is kept with the
	// version, for a page to find the document under it again.
	if kept.AskedIn = askedOf(kept); kept.AskedIn != "" {
		text := encoded(kept)
		stored = &text
	}
	if place != nil {
		kept.MessageID, kept.Variant, kept.Change, kept.Step = strings.TrimSpace(conversation.MessageID), variantOf(conversation.Variant), place.change, place.step
		kept.RequestKey = common.NormalizeRequestKey(conversation.Request)
		text := encoded(kept)
		stored = &text
	} else if kept.MessageID != "" || kept.Variant != "" || kept.Change != "" || kept.Step || kept.RequestKey != "" {
		// No message asked for the revision: it is not the delivery of the
		// message the version before it was.
		kept.MessageID, kept.Variant, kept.Change, kept.Step, kept.RequestKey = "", "", "", false, ""
		text := encoded(kept)
		stored = &text
	}
	now := s.now()
	row := &entity.GeneratedDocument{
		ID: common.GenerateToken(), TenantID: previous.TenantID, UserID: previous.UserID,
		SessionID: previous.SessionID, CanvasID: previous.CanvasID, Request: previous.Request,
		Kind: previous.Kind, Format: previous.Format, Filename: baseName(previous.Filename),
		Style: previous.Style, DesignMemoryID: previous.DesignMemoryID, Status: entity.GeneratedDocumentStatusPending,
		ParentID: previous.ID, Model: previous.Model, Path: previous.Path,
		CreatedAt: now, ExpiresAt: now.Add(s.retention), Options: stored,
	}
	if place == nil {
		if err := s.dao.Create(ctx, dao.DB, row); err != nil {
			return nil, false, fmt.Errorf("register the revision: %w", err)
		}
		return row, true, nil
	}
	return s.claim(ctx, row, conversation, *place)
}

// RunRevision makes a registered revision to the end from what the user said
// against the document's last version. When the model asks which way to go
// instead, the version is kept with the question and nothing new in it.
func (s *Store) RunRevision(ctx context.Context, id string, feedback string) error {
	row, err := s.dao.GetByID(ctx, dao.DB, id)
	if err != nil {
		return err
	}
	if row.Status != entity.GeneratedDocumentStatusPending || row.ParentID == "" {
		return ErrBusy
	}
	request := requestOf(row)
	return s.make(ctx, row, request, "revise", func(result *docgen.Result) map[string]any {
		return map[string]any{
			"parent_id": row.ParentID, "changes": len(result.Changes),
			"rounds": result.Rounds, "question": result.Question != nil,
		}
	}, func(ctx context.Context) (*docgen.Result, error) {
		// Only the successful claimant may read the original or settle the
		// revision. Losing access or an unreadable parent must end the job.
		previous, err := s.load(ctx, row.ParentID)
		if err != nil {
			return nil, err
		}
		if err := finished(previous); err != nil {
			return nil, err
		}
		prior, err := s.prior(ctx, previous)
		if err != nil {
			return nil, err
		}
		return s.Generator().Revise(ctx, prior, request, feedback)
	})
}

// Get is a document the caller may open.
func (s *Store) Get(ctx context.Context, id string) (*View, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	views, err := s.viewsOf(ctx, []*entity.GeneratedDocument{row})
	if err != nil {
		return nil, err
	}
	return views[0], nil
}

// List is the caller's documents, newest first, optionally only those of one
// conversation. It also returns how many there are.
func (s *Store) List(ctx context.Context, sessionID string, page, pageSize int) ([]*View, int64, error) {
	userID, tenantID := identity(ctx)
	if userID == "" {
		return nil, 0, permission.ErrUnauthenticated
	}
	rows, total, err := s.dao.ListVisibleByUser(ctx, dao.DB, tenantID, userID, sessionID, page, pageSize, s.filterScopedDocuments)
	if err != nil {
		return nil, 0, err
	}
	// Recheck the returned rows at disclosure time. Sources can change
	// while the preceding scan is walking a long history.
	visible := s.filterScopedDocuments(ctx, rows)
	views, err := s.viewsOf(ctx, visible)
	if err != nil {
		return nil, 0, err
	}
	return views, total - int64(len(rows)-len(visible)), nil
}

// File is a document's file for the caller to download. The download is
// recorded.
func (s *Store) File(ctx context.Context, id string) (*entity.GeneratedDocument, []byte, error) {
	row, file, err := s.fileOf(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	s.record(ctx, "download", row, map[string]any{"size": len(file)})
	return row, file, nil
}

// Ready is a finished document and its file, for the caller who made it and
// does something else with it than download it: saving it elsewhere.
func (s *Store) Ready(ctx context.Context, id string) (*entity.GeneratedDocument, []byte, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if row.UserID != permission.UserIDFromContext(ctx) {
		return nil, nil, docgen.ErrForbidden
	}
	return s.fileOf(ctx, id)
}

// fileOf is a finished document and its file.
func (s *Store) fileOf(ctx context.Context, id string) (*entity.GeneratedDocument, []byte, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if err := finished(row); err != nil {
		return nil, nil, err
	}
	file, err := s.storage().Get(ctx, Bucket(row.TenantID), FileKey(row.ID, docgen.Format(row.Format)))
	if err != nil {
		return nil, nil, fmt.Errorf("read the file of the document: %w", err)
	}
	return row, file, nil
}

// Feedback is what is told to the model when a document is revised: the
// words of each quick tag the user picked, which are the document's own, and
// what else the user said. A tag the document was not offered is refused.
func (s *Store) Feedback(ctx context.Context, id string, tags []string, said string) (string, error) {
	if len(tags) == 0 {
		return strings.TrimSpace(said), nil
	}
	row, err := s.load(ctx, id)
	if err != nil {
		return "", err
	}
	told, err := outcomeOfRow(row)
	if err != nil {
		return "", fmt.Errorf("what the document was told about itself could not be read back: %w", err)
	}
	words := make([]string, 0, len(tags)+1)
	for _, label := range tags {
		found := ""
		for _, tag := range told.Tags {
			if tag.Label == label {
				found = tag.Feedback
				break
			}
		}
		if found == "" {
			return "", fmt.Errorf("%w: %q", ErrUnknownTag, label)
		}
		words = append(words, found)
	}
	if said = strings.TrimSpace(said); said != "" {
		words = append(words, said)
	}
	return strings.Join(words, "\n"), nil
}

// Page is the image of one page of a finished document. The preview is
// recorded.
func (s *Store) Page(ctx context.Context, id string, page int) ([]byte, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := finished(row); err != nil {
		return nil, err
	}
	if page < 1 || page > len(pagesOf(row)) || pagesOf(row)[page-1].Width == 0 {
		return nil, docgen.ErrNotFound
	}
	image, err := s.storage().Get(ctx, Bucket(row.TenantID), pageKey(row.ID, page))
	if err != nil {
		return nil, fmt.Errorf("read page %d of the document: %w", page, err)
	}
	s.record(ctx, "preview", row, map[string]any{"page": page})
	return image, nil
}

// Save keeps a finished document for good by saving its file elsewhere. keep
// puts the file where it is kept and says where, as "file:<id>" for a folder of
// the personal file space or "dataset:<id>" for a dataset, and takes back what
// it put when it fails. One saving of a document goes on at a time, and the
// register settles which: of the calls that arrive together the first claims
// the document and the others are answered before they put anything anywhere,
// so no second copy is ever made. A saving that does not happen leaves the
// document one that was never saved. While the saving goes on the document is
// told of as not saved yet, and is not expired. A saving has a while to put
// the file where it is kept: one that does not finish in it is stopped there
// and answered ErrSaveStalled, and the document is left one that was never
// saved. What keep is given to put the file with ends when the saving must
// stop, and what it began and did not finish is not finished after it.
func (s *Store) Save(ctx context.Context, id string, keep func(context.Context) (string, error)) (*View, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.UserID != permission.UserIDFromContext(ctx) {
		return nil, docgen.ErrForbidden
	}
	if err := finished(row); err != nil {
		return nil, err
	}
	if row.SavedAt != nil {
		return nil, taken(row)
	}
	// The register is written come what may: a caller that goes away while the
	// file is put where it is kept must not leave the document told of as saved.
	register := context.WithoutCancel(ctx)
	saving := dao.SavingTo + common.GenerateToken()
	claimed, err := s.dao.ClaimSave(register, dao.DB, id, saving, s.now())
	if err != nil {
		return nil, fmt.Errorf("say that the document's saving began: %w", err)
	}
	if !claimed {
		// Another call claimed the document first, or it stopped being finished.
		return nil, s.takenOf(register, id)
	}
	// A saving has so long to put the file where it is kept, and is stopped
	// there: long before its claim is given back as stopped it is no longer
	// writing, so it never writes where the saving that takes its place writes.
	write, stop := context.WithTimeout(ctx, s.writeTime())
	defer stop()
	to, err := keep(write)
	if err != nil {
		s.releaseSave(register, id, saving)
		if write.Err() != nil && ctx.Err() == nil {
			return nil, ErrSaveStalled
		}
		return nil, err
	}
	saved, err := s.dao.FinishSave(register, dao.DB, id, saving, to, s.now())
	if err != nil {
		return nil, fmt.Errorf("register the saved document: %w", err)
	}
	if !saved {
		// Its place was taken by a saving that began after this one was given
		// back, or the document was saved meanwhile.
		return nil, s.takenOf(register, id)
	}
	s.record(register, "save", row, map[string]any{"saved": true})
	return s.Get(ctx, id)
}

// writeTime is how long a saving has to put its file where it is kept.
func (s *Store) writeTime() time.Duration {
	if s.saveWrite > 0 {
		return s.saveWrite
	}
	return saveWrite
}

// takenOf is what a call that would save a document is answered once the
// register finds it is not its saving that goes on: why the document stopped
// being finished, or that it is another's just then.
func (s *Store) takenOf(ctx context.Context, id string) error {
	row, err := s.dao.GetByID(ctx, dao.DB, id)
	if err != nil {
		return err
	}
	if err := finished(row); err != nil {
		return err
	}
	return taken(row)
}

// taken is why a document that is not a call's to save just then is so: one
// whose saving goes on, or was only given back, was already started, and one
// saved already was already saved.
func taken(row *entity.GeneratedDocument) error {
	if !dao.Saving(row.SavedTo) && row.SavedAt != nil {
		return docgen.ErrAlreadySaved
	}
	return ErrBusy
}

// releaseSave gives back the document whose saving began with saving and did
// not happen, whatever became of the call that began it.
func (s *Store) releaseSave(ctx context.Context, id, saving string) {
	if _, err := s.dao.ReleaseSave(context.WithoutCancel(ctx), dao.DB, id, saving); err != nil {
		common.Warn("Generated documents: giving back a document whose saving did not happen", zap.String("document", id), zap.Error(err))
	}
}

// MarkSaved is Save for a document whose file the caller put where it is kept
// itself: to says where, "file:<id>" for the personal file space,
// "dataset:<id>" for a dataset. The document is kept for good from then on,
// and is saved once.
func (s *Store) MarkSaved(ctx context.Context, id string, to string) (*View, error) {
	return s.Save(ctx, id, func(context.Context) (string, error) { return to, nil })
}

// RegisterAgain is OpenAgain for a request a client named with a key. It also
// says whether the row is this call's to make: false for the remake the key
// already asked for, which is answered as it stands. One that failed is made
// again, as its next version.
func (s *Store) RegisterAgain(ctx context.Context, id string, conversation Conversation) (*entity.GeneratedDocument, bool, error) {
	old, err := s.load(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if old.Status != entity.GeneratedDocumentStatusExpired && old.Status != entity.GeneratedDocumentStatusFailed {
		return nil, false, ErrNotExpired
	}
	kept := optionsOf(old)
	if kept.Made == keptFile {
		return nil, false, ErrNotAgain
	}
	if len(kept.SourceDocumentIDs) > 0 && old.UserID != permission.UserIDFromContext(ctx) {
		return nil, false, docgen.ErrForbidden
	}
	request, made := requestOf(old), kept.Made
	if made == writtenFromText || made == messageExport {
		// The text says again what it is; no path is imposed on it.
		request.Path = ""
	}
	// The remake is the making of this document again, which is what tells it
	// apart from what else the request asked for.
	conversation.SessionID, conversation.CanvasID = old.SessionID, old.CanvasID
	conversation.SourceDocumentIDs, conversation.Delivery = kept.SourceDocumentIDs, "again of "+old.ID
	// A page finds the remake under the turn that asked for the document.
	conversation.askedIn = askedOf(kept)
	row, fresh, err := s.register(ctx, request, conversation, made)
	if err != nil || !fresh {
		return row, fresh, err
	}
	if err := s.dao.Update(ctx, dao.DB, row.ID, map[string]any{"parent_id": old.ID}); err != nil {
		return nil, false, err
	}
	row.ParentID = old.ID
	return row, true, nil
}

// OpenAgain registers an expired or a failed document to be made again, from
// what was asked for it the first time, as a document of its own that names
// the first as its parent. Run makes it.
func (s *Store) OpenAgain(ctx context.Context, id string) (*entity.GeneratedDocument, error) {
	row, _, err := s.RegisterAgain(ctx, id, Conversation{})
	return row, err
}

// RegisterAnother registers another document of what a user message asked for,
// asked for again on purpose: a version of the document the message has, that
// names it as its parent and is made from what the first version was asked
// for. again is the key the client named that asking with: sent again with the
// same key, the version the asking has is answered as it stands, pending,
// ready, or having asked which way to go, and nothing is made twice; a key of
// its own asks for another version. One that failed is made again, as the
// version after the one that failed. The message must have the document
// already: where it has none, this is refused, for the first is asked for as
// any document is. It also says whether the row is this call's to make.
func (s *Store) RegisterAnother(ctx context.Context, request docgen.Request, conversation Conversation, again string) (*entity.GeneratedDocument, bool, error) {
	userID, tenantID := identity(ctx)
	if userID == "" {
		return nil, false, permission.ErrUnauthenticated
	}
	if err := docgen.Check(request); err != nil {
		return nil, false, err
	}
	outline, err := docgen.OutlineOf(request)
	if err != nil {
		return nil, false, err
	}
	// The document the message has of the format, as its asking left it.
	had, err := s.dao.GetByTaskKey(ctx, dao.DB, taskKey(tenantID, userID, conversation, string(outline.Format), delivery(writtenByModel, request.Text, conversation)))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, docgen.ErrNotFound
	}
	if err != nil {
		return nil, false, err
	}
	asking := conversation
	asking.Delivery, asking.Request = AnotherWordDelivery(again), again
	row, fresh, err := s.register(ctx, request, asking, writtenByModel)
	if err != nil || !fresh || row.ParentID != "" {
		return row, fresh, err
	}
	// The asking's first version is the one after the document the message had.
	if err := s.dao.Update(ctx, dao.DB, row.ID, map[string]any{"parent_id": had.ID}); err != nil {
		return nil, false, err
	}
	row.ParentID = had.ID
	return row, true, nil
}

// Expire is the cleanup pass: every unsaved document whose retention is over
// has its file and pages deleted and its content wiped, and its row marked
// expired. It returns how many were expired. A document still marked pending
// or running whose making was cut off, its maker gone silent or an hour gone
// with no heartbeat at all, is marked failed first, with why. A saving that
// began and was not finished in time is given back first, and the document is
// one that was never saved.
func (s *Store) Expire(ctx context.Context) (int, error) {
	now := s.now()
	if err := s.interruptStalled(ctx, now.Add(-staleAfter), now.Add(-beatStale)); err != nil {
		return 0, err
	}
	if _, err := s.dao.ReleaseStaleSaves(ctx, dao.DB, now.Add(-saveStale)); err != nil {
		return 0, fmt.Errorf("give back the savings that did not finish: %w", err)
	}
	count := 0
	byTeam := map[string][]Kept{}
	for {
		batch, err := s.dao.ListExpired(ctx, dao.DB, now, mostBatch)
		if err != nil {
			return count, err
		}
		for _, row := range batch {
			// Where the files are is read before the row is wiped.
			kept, hasFiles := KeptOf(row)
			done, err := s.dao.ExpireIfUnsaved(ctx, dao.DB, row.ID, now)
			if err != nil {
				return count, err
			}
			// A document saved since the batch was read is left alone.
			if !done {
				continue
			}
			count++
			if hasFiles {
				byTeam[row.TenantID] = append(byTeam[row.TenantID], kept)
			}
		}
		if len(batch) < mostBatch {
			break
		}
	}
	if count == 0 {
		return 0, nil
	}
	expired := make([]keptByTeam, 0, len(byTeam))
	for tenantID, kept := range byTeam {
		expired = append(expired, keptByTeam{TenantID: tenantID, Kept: kept})
	}
	failed := s.removeExpired(ctx, expired)
	s.record(ctx, "cleanup", nil, map[string]any{"expired": count, "files_failed": failed})
	return count, nil
}

// interruptStalled marks failed every document still pending or running whose
// making was cut off, with why: nothing will finish it.
func (s *Store) interruptStalled(ctx context.Context, staleBefore, beatBefore time.Time) error {
	if _, err := s.dao.FailStalled(ctx, dao.DB, staleBefore, beatBefore, interrupted); err != nil {
		return fmt.Errorf("mark the interrupted generations: %w", err)
	}
	return nil
}

// Kept says where a finished document's files are: the format of its file and
// how many pages were kept with it.
type Kept struct {
	ID     string
	Format docgen.Format
	Pages  int
}

// KeptOf is where a document's files are. It is false for a document that
// never had any: one that did not finish.
func KeptOf(row *entity.GeneratedDocument) (Kept, bool) {
	if row.Status != entity.GeneratedDocumentStatusReady {
		return Kept{}, false
	}
	pages := 0
	if told, err := outcomeOfRow(row); err == nil {
		pages = len(told.Pages)
	}
	return Kept{ID: row.ID, Format: docgen.Format(row.Format), Pages: pages}, true
}

// RemoveOf deletes the files of documents from a team's bucket: the file and
// the image of each page, each by its name. Nothing is listed, so it also
// works where a team's bucket cannot be listed on its own. A file that is not
// there is no error. It is what the cleanup and the removal of a user call.
func RemoveOf(ctx context.Context, objects storage.Storage, tenantID string, kept []Kept) error {
	if objects == nil {
		return nil
	}
	bucket := Bucket(tenantID)
	for _, document := range kept {
		keys := []string{FileKey(document.ID, document.Format)}
		for page := 1; page <= document.Pages; page++ {
			keys = append(keys, pageKey(document.ID, page))
		}
		for _, key := range keys {
			if err := objects.Remove(ctx, bucket, key); err != nil && !storage.IsNotFound(err) {
				return fmt.Errorf("delete %s: %w", key, err)
			}
		}
	}
	return nil
}

// removeOf deletes the files of documents of a team.
func (s *Store) removeOf(ctx context.Context, tenantID string, kept []Kept) error {
	return RemoveOf(ctx, s.storage(), tenantID, kept)
}

// keptByTeam is the files of the documents of one team.
type keptByTeam struct {
	TenantID string
	Kept     []Kept
}

// removeExpired deletes the files of the expired documents, and returns how
// many documents it could not free. The rows are already marked, so what it
// cannot delete is logged, not retried; a document that had no file has none
// to delete.
func (s *Store) removeExpired(ctx context.Context, expired []keptByTeam) int {
	failed := 0
	for _, team := range expired {
		if err := s.removeOf(ctx, team.TenantID, team.Kept); err != nil {
			common.Warn("Generated documents: deleting the files of expired documents", zap.String("bucket", Bucket(team.TenantID)), zap.Error(err))
			failed += len(team.Kept)
		}
	}
	return failed
}

// keep puts a finished document's file and pages in the tenant's bucket and
// completes its row. What it put is taken back when the row cannot be written,
// and when the document is no longer the maker's to finish.
func (s *Store) keep(ctx context.Context, row *entity.GeneratedDocument, request docgen.Request, result *docgen.Result) error {
	if result.Content == nil {
		return errors.New("没有可保存的文档内容，请重试")
	}
	if err := result.Checkup.DeliveryError(); err != nil {
		return err
	}
	// What was made is kept whole, or taken back: a caller going away in the
	// middle must not leave half of it.
	ctx = context.WithoutCancel(ctx)
	objects := s.storage()
	if objects == nil {
		return ErrNoStorage
	}
	bucket, key := Bucket(row.TenantID), FileKey(row.ID, result.Content.Format)
	// 工单 P0-4 t9A5: 空文件在保存前拒绝——一个零字节的"成品"从不是真的。
	if len(result.File) == 0 {
		return fmt.Errorf("the produced file is empty; refusing to register it")
	}
	if err := objects.Put(ctx, bucket, key, result.File); err != nil {
		return fmt.Errorf("keep the file: %w", err)
	}
	// 保存后回读验证：大小与内容一致才算落袋；不一致时只清本次对象，
	// 文档行不动（保持原稿可用），错误交给调用方标记失败。
	if readBack, err := objects.Get(ctx, bucket, key); err != nil {
		_ = s.removeOf(ctx, row.TenantID, []Kept{{ID: row.ID, Format: result.Content.Format, Pages: len(result.Pages)}})
		return fmt.Errorf("read back the kept file: %w", err)
	} else if !bytes.Equal(readBack, result.File) {
		_ = s.removeOf(ctx, row.TenantID, []Kept{{ID: row.ID, Format: result.Content.Format, Pages: len(result.Pages)}})
		return fmt.Errorf("the kept file differs from the generated file (%d vs %d bytes)", len(readBack), len(result.File))
	}
	// A page the document service could not take a picture of has none: its
	// place is kept by the pages after it.
	for i, page := range result.Pages {
		if len(page) == 0 {
			continue
		}
		if err := objects.Put(ctx, bucket, pageKey(row.ID, i+1), page); err != nil {
			_ = s.removeOf(ctx, row.TenantID, []Kept{{ID: row.ID, Format: result.Content.Format, Pages: len(result.Pages)}})
			return fmt.Errorf("keep page %d: %w", i+1, err)
		}
	}
	if made := optionsOf(row).Made; made == writtenFromText || made == messageExport {
		// A document made of text a caller already had is named after the text,
		// and not after what was asked for it.
		request.UserText = ""
	}
	content, _ := json.Marshal(result.Content)
	updates := map[string]any{
		"status":           entity.GeneratedDocumentStatusReady,
		"format":           string(result.Content.Format),
		"path":             string(result.Content.Path),
		"filename":         Filename(request, result),
		"size":             len(result.File),
		"content":          string(content),
		"result":           encoded(outcomeOf(result)),
		"model":            result.Model,
		"design_memory_id": result.MemoryID,
		"error":            "",
	}
	// A message's export stays what it was registered as; what the file holds
	// is the text's own business.
	if optionsOf(row).Made != messageExport {
		updates["kind"] = string(result.Content.Kind)
	}
	// The document is made public only while its making is still the maker's:
	// one that was marked interrupted, or made again in its place meanwhile, is
	// left as it stands.
	published, err := s.dao.UpdateIfMaking(ctx, dao.DB, row.ID, updates)
	if err != nil {
		_ = s.removeOf(ctx, row.TenantID, []Kept{{ID: row.ID, Format: result.Content.Format, Pages: len(result.Pages)}})
		return fmt.Errorf("register the finished document: %w", err)
	}
	if !published {
		// Only what this making put under the document's own name moments ago
		// is taken back: the file and the pages of a document that was never
		// public. Nothing of any other document is named.
		_ = s.removeOf(ctx, row.TenantID, []Kept{{ID: row.ID, Format: result.Content.Format, Pages: len(result.Pages)}})
		return ErrCutOff
	}
	return nil
}

// fail marks a document failed, with why, and records that operation failed. A
// document that is no longer pending or running is left as it stands: it was
// interrupted, or finished, while the making went on.
func (s *Store) fail(ctx context.Context, row *entity.GeneratedDocument, operation string, cause error) {
	ctx = context.WithoutCancel(ctx)
	if _, err := s.dao.UpdateIfMaking(ctx, dao.DB, row.ID, map[string]any{
		"status": entity.GeneratedDocumentStatusFailed, "error": said(cause.Error()),
	}); err != nil {
		common.Warn("Generated documents: marking a failed generation", zap.String("document", row.ID), zap.Error(err))
	}
	s.record(ctx, operation, row, map[string]any{"failed": true})
}

// Generated files and previews belong to the creator within the active team.
func (s *Store) load(ctx context.Context, id string) (*entity.GeneratedDocument, error) {
	row, err := s.dao.GetByID(ctx, dao.DB, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, docgen.ErrNotFound
		}
		return nil, err
	}
	userID, tenantID := identity(ctx)
	if userID == "" {
		return nil, permission.ErrUnauthenticated
	}
	if tenantID != row.TenantID {
		return nil, docgen.ErrNotFound
	}
	if row.UserID != userID {
		return nil, docgen.ErrForbidden
	}
	if err := s.checkSourceAccess(ctx, row); err != nil {
		return nil, err
	}
	return s.settled(ctx, row)
}

// finished refuses a document that has no file to give: one still being made,
// one that failed, or one that expired.
func finished(row *entity.GeneratedDocument) error {
	switch row.Status {
	case entity.GeneratedDocumentStatusReady:
		return nil
	case entity.GeneratedDocumentStatusExpired:
		return docgen.ErrExpired
	case entity.GeneratedDocumentStatusFailed:
		return fmt.Errorf("%w: %s", ErrFailed, row.Error)
	}
	return docgen.ErrNotReady
}

// prior is a kept document as the pipeline revises it: its content, what the
// health check found in it, and its pages for a vision model to look at.
func (s *Store) prior(ctx context.Context, row *entity.GeneratedDocument) (*docgen.Result, error) {
	content, err := contentOf(row)
	if err != nil {
		return nil, err
	}
	prior := &docgen.Result{Content: content, MemoryID: row.DesignMemoryID, Model: row.Model}
	if told, err := outcomeOfRow(row); err == nil {
		prior.Checkup, prior.Sizes = told.Checkup, told.Pages
	}
	if content.Path == docgen.PathText {
		return prior, nil
	}
	for i := range prior.Sizes {
		// A page without a picture has no size; it is not shown to a model.
		if prior.Sizes[i].Width == 0 {
			continue
		}
		image, err := s.storage().Get(ctx, Bucket(row.TenantID), pageKey(row.ID, i+1))
		if err != nil {
			break
		}
		prior.Pages = append(prior.Pages, image)
	}
	return prior, nil
}

// contentOf is the structured content a kept document was rendered from.
func contentOf(row *entity.GeneratedDocument) (*docgen.Content, error) {
	content := &docgen.Content{}
	if row.Content != nil {
		if err := json.Unmarshal([]byte(*row.Content), content); err != nil {
			return nil, fmt.Errorf("the document's content could not be read back: %w", err)
		}
	}
	return content, nil
}

// view is a row as it is told to a caller. A document whose saving goes on is
// told of as not saved yet: where its file is being put is said when it is put.
func (s *Store) view(row *entity.GeneratedDocument) *View {
	saving := dao.Saving(row.SavedTo)
	savedAt, savedTo := row.SavedAt, row.SavedTo
	if saving {
		savedAt, savedTo = nil, ""
	}
	// A version no message asked for is told of under the message that asked
	// for the document's first version.
	asked := optionsOf(row)
	if asked.MessageID == "" {
		asked.MessageID = asked.AskedIn
	}
	view := &View{
		ID: row.ID, Status: row.Status, Error: row.Error, Kind: row.Kind, Format: row.Format, Path: row.Path,
		Filename: row.Filename, Size: row.Size, Model: row.Model, Request: row.Request, ParentID: row.ParentID,
		SessionID: row.SessionID, CanvasID: row.CanvasID, DesignMemoryID: row.DesignMemoryID,
		MessageID: asked.MessageID, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt,
		Expired: row.Status == entity.GeneratedDocumentStatusExpired, Saved: savedAt != nil,
		SavedAt: savedAt, SavedTo: savedTo, ExpiredAt: row.ExpiredAt,
	}
	if format := docgen.Format(row.Format); format != "" {
		view.MimeType = format.MIMEType()
	}
	// A document being made is in the step it entered last, and one that failed
	// stopped in it; one that is finished, or that waits for an answer, is in none.
	view.Steps = stepsOf(row)
	switch row.Status {
	case entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning, entity.GeneratedDocumentStatusFailed:
		if n := len(view.Steps); n > 0 {
			at := view.Steps[n-1].At
			view.Stage, view.StageAt = string(view.Steps[n-1].Stage), &at
		}
	}
	// The maker's last word is told only while there is a making; whether a
	// failure was a making cut off is told apart from any other.
	if row.Status == entity.GeneratedDocumentStatusPending || row.Status == entity.GeneratedDocumentStatusRunning {
		view.HeartbeatAt = row.BeatAt
	}
	view.Interrupted = row.Status == entity.GeneratedDocumentStatusFailed && row.Error == interrupted
	if told, err := outcomeOfRow(row); err == nil {
		health := told.Checkup
		view.Health, view.Issues = &health, health.Said()
		view.Changes, view.Tags, view.Question, view.Notes, view.Rounds = told.Changes, told.Tags, told.Question, told.Notes, told.Rounds
		for i, size := range told.Pages {
			// A page the document service could not take a picture of is not
			// offered as one.
			if size.Width == 0 {
				continue
			}
			view.Pages = append(view.Pages, Page{Index: i + 1, URL: PageURL(row.ID, i+1), Width: size.Width, Height: size.Height})
		}
	}
	if row.Status == entity.GeneratedDocumentStatusReady {
		view.DownloadURL = DownloadURL(row.ID)
		if len(view.Pages) > 0 {
			view.PreviewURL = view.Pages[0].URL
		}
	}
	return view
}

// record writes an audit event of what was done with a document.
func (s *Store) record(ctx context.Context, operation string, row *entity.GeneratedDocument, detail any) {
	event := audit.Event{
		Category: audit.CategoryDocument, Operation: "document." + operation,
		UserID: permission.UserIDFromContext(ctx), TenantID: permission.TenantIDFromContext(ctx),
		ResourceKind: "generated_document", Detail: audit.DetailOf(detail),
	}
	if row != nil {
		event.ResourceID, event.UserID, event.TenantID = row.ID, row.UserID, row.TenantID
	}
	audit.Record(event)
}

func (s *Store) storage() storage.Storage {
	if s.objects == nil {
		return nil
	}
	return s.objects()
}

// identity is who is asking. A caller with no team is of their own team.
func identity(ctx context.Context) (userID, tenantID string) {
	userID = permission.UserIDFromContext(ctx)
	tenantID = permission.TenantIDFromContext(ctx)
	if tenantID == "" {
		tenantID = userID
	}
	return userID, tenantID
}

// requestOf is what a document was asked for, as the pipeline takes it.
func requestOf(row *entity.GeneratedDocument) docgen.Request {
	kept := optionsOf(row)
	kind := docgen.Kind(row.Kind)
	if kind == KindMessageExport {
		// The file says what it holds; no page kind is imposed on it.
		kind = ""
	}
	return docgen.Request{
		Text: row.Request, Material: kept.Material, Format: docgen.Format(row.Format), Kind: kind,
		Path: docgen.Path(row.Path), Style: row.Style, Thinking: kept.Thinking, Model: kept.Model, Cover: kept.Cover, TOC: kept.TOC,
		// The user's words of the first version, where the caller had them
		// apart from its reading of them; a later version keeps them.
		UserText: kept.UserText, DefaultDesign: kept.DefaultDesign,
		// The name a first version was asked for, or that a later version keeps.
		Filename: row.Filename, VerifiedSourceNames: kept.VerifiedSourceNames,
	}
}

// optionsOf is what else a document was made with.
func optionsOf(row *entity.GeneratedDocument) options {
	var kept options
	if row.Options != nil {
		_ = json.Unmarshal([]byte(*row.Options), &kept)
	}
	return kept
}

// named is the name a document was asked for, as a file name may hold it. It
// is empty when none was asked for: the document is then named after itself.
func named(name string) string {
	if strings.TrimSpace(name) == "" {
		return ""
	}
	return baseName(name)
}

// outcomeOf is what a finished document is told about.
func outcomeOf(result *docgen.Result) outcome {
	return outcome{
		Checkup: result.Checkup, Pages: result.Sizes, Changes: result.Changes, Tags: result.Tags,
		Question: result.Question, Critique: result.Critique, Notes: result.Notes, Rounds: result.Rounds,
	}
}

// outcomeOfRow is what a kept document was told about itself.
func outcomeOfRow(row *entity.GeneratedDocument) (outcome, error) {
	var told outcome
	if row.Result == nil {
		return told, gorm.ErrRecordNotFound
	}
	return told, json.Unmarshal([]byte(*row.Result), &told)
}

// pagesOf is the size of each of a kept document's pages.
func pagesOf(row *entity.GeneratedDocument) []docgen.PageSize {
	told, err := outcomeOfRow(row)
	if err != nil {
		return nil
	}
	return told.Pages
}

func encoded(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

// extensions are the ends of a name that are a file's format, taken off
// before the document's own is added.
var extensions = []string{".docx", ".pptx", ".pdf", ".md", ".markdown", ".html", ".htm", ".txt", ".xlsx"}

// Filename is the name a document's file is given: the one asked for, else
// the document's own title, else the first words of what the user asked for,
// in the user's own words where the caller kept them and else as the caller
// made of them, with the format's extension.
func Filename(request docgen.Request, result *docgen.Result) string {
	name := request.Filename
	if name == "" && result != nil && result.Content != nil {
		name = result.Content.Title()
	}
	if name == "" {
		name = strings.TrimSpace(request.UserText)
		if name == "" {
			name = request.Text
		}
		if name == "" {
			name = request.Material
		}
	}
	if first, _, found := strings.Cut(name, "\n"); found {
		name = first
	}
	// What was asked for is often a heading, or has emphasis around it.
	name = strings.TrimSpace(strings.TrimLeft(name, "#"))
	name = strings.NewReplacer("*", "", "`", "").Replace(name)
	name = baseName(name)
	if result != nil && result.Content != nil {
		name += result.Content.Format.Extension()
	}
	return name
}

// baseName is a name for a file with what no file name may hold taken out,
// and without a format's extension: the document's own is added after.
func baseName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	lower := strings.ToLower(name)
	for _, extension := range extensions {
		if trimmed, found := strings.CutSuffix(lower, extension); found && trimmed != "" && !strings.Contains(trimmed, ".") {
			name = name[:len(trimmed)]
			break
		}
	}
	name = strings.Join(strings.Fields(name), " ")
	if runes := []rune(name); len(runes) > mostNameRunes {
		name = string(runes[:mostNameRunes])
	}
	if name == "" {
		name = "文档"
	}
	return name
}

// said is a text as it may be kept in a register: cut short.
func said(text string) string {
	if runes := []rune(text); len(runes) > mostSaidRunes {
		return string(runes[:mostSaidRunes]) + "…"
	}
	return text
}
