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

// The generated documents: what the pipeline makes of a request. A client
// starts one and is answered with its id at once, because a model writes it
// and that takes minutes; it reads the document back until the status is
// finished, and then downloads it, looks at its pages, has it revised, or
// saves it to its own files or a dataset.

package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	docgenstore "hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/service"
	"hanhai-mingwei/internal/service/document"
	"hanhai-mingwei/internal/service/file"
	"hanhai-mingwei/internal/utility"
)

// GeneratedDocumentHandler serves the documents the pipeline makes.
type GeneratedDocumentHandler struct {
	documents *docgenstore.Store
	files     *file.FileService
	links     documentLinker
	chats     generatedDocumentChatReader
}

// documentLinker is how a file is made a document of a dataset.
type documentLinker interface {
	LinkToDatasets(ctx context.Context, req *document.LinkToDatasetsRequest, mode string) error
}

// NewGeneratedDocumentHandler create the generated documents handler. links
// is what links a saved file to datasets; nil saves to the caller's files
// only.
func NewGeneratedDocumentHandler(documents *docgenstore.Store, files *file.FileService, links documentLinker) *GeneratedDocumentHandler {
	return &GeneratedDocumentHandler{documents: documents, files: files, links: links}
}

// RegisterGeneratedDocumentRoutes wires the generated document endpoints onto
// the API's v1 group.
func RegisterGeneratedDocumentRoutes(v1 *gin.RouterGroup, h *GeneratedDocumentHandler) {
	if v1 == nil || h == nil {
		return
	}
	group := v1.Group(docgenstore.Prefix)
	group.POST("", h.Start)
	group.POST("/from-chat", h.StartChatWord)
	group.GET("", h.List)
	group.GET("/:id", h.Get)
	group.GET("/:id/versions", h.Versions)
	group.POST("/:id/revise", h.Revise)
	group.POST("/:id/regenerate", h.Regenerate)
	group.POST("/:id/save", h.Save)
	group.GET("/:id/download", h.Download)
	group.GET("/:id/pages/:page", h.Page)
}

// startRequest is what a client sends to have a document made. request is
// what is asked for in the user's words; material is what it is made of.
type startRequest struct {
	RequestKey string `json:"request_key,omitempty"`
	Request    string `json:"request"`
	Material   string `json:"material,omitempty"`
	Format     string `json:"format,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Path       string `json:"path,omitempty"`
	Style      string `json:"style,omitempty"`
	Filename   string `json:"filename,omitempty"`
	Thinking   bool   `json:"thinking,omitempty"`
	Model      string `json:"model,omitempty"`
	Cover      *bool  `json:"cover,omitempty"`
	TOC        *bool  `json:"toc,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	CanvasID   string `json:"canvas_id,omitempty"`
}

// Start makes a document of a request. The document is registered and the
// client is answered with it at once, pending; it is made in the background
// and read back with Get until its status is ready or failed.
// @Summary Start generating a document
// @Tags generated-documents
// @Accept json
// @Param request body startRequest true "What to make the document of"
// @Success 200 {object} docgenstore.View
// @Router /api/v1/generated-documents [post]
func (h *GeneratedDocumentHandler) Start(c *gin.Context) {
	var req startRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeBadRequest, "the body is not a document request: "+err.Error())
		return
	}
	ctx := c.Request.Context()
	conversation := namedBy(req.RequestKey)
	conversation.SessionID, conversation.CanvasID = req.SessionID, req.CanvasID
	row, fresh, err := h.documents.Register(ctx, docgen.Request{
		Text: req.Request, Material: req.Material, Format: docgen.Format(req.Format), Kind: docgen.Kind(req.Kind), Path: docgen.Path(req.Path),
		Style: req.Style, Filename: req.Filename, Thinking: req.Thinking, Model: req.Model, Cover: req.Cover, TOC: req.TOC,
	}, conversation)
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	if fresh {
		h.inBackground(ctx, row.ID, h.documents.Run)
	}
	h.answer(c, row.ID)
}

// List is the caller's documents, newest first, and only those of one
// conversation when session_id is given.
// @Summary List my generated documents
// @Tags generated-documents
// @Param session_id query string false "Only the documents of this conversation"
// @Param page query int false "Page number, from 1"
// @Param page_size query int false "Documents per page, 30 by default and 100 at most"
// @Success 200 {object} docgenstore.View
// @Router /api/v1/generated-documents [get]
func (h *GeneratedDocumentHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	views, total, err := h.documents.List(c.Request.Context(), strings.TrimSpace(c.Query("session_id")), page, pageSize)
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	common.RespondSuccessList(c, views, "success", total)
}

// Get is a document: its status while it is being made, and with it the
// download, the pages, what is wrong with it, what was changed, the quick
// tags and a question the model asks instead of a revision.
// @Summary Get a generated document
// @Tags generated-documents
// @Param id path string true "Document id"
// @Success 200 {object} docgenstore.View
// @Router /api/v1/generated-documents/{id} [get]
func (h *GeneratedDocumentHandler) Get(c *gin.Context) {
	h.answer(c, c.Param("id"))
}

// Versions is a document's versions: the first of them and each one made of
// them by a revision or a remake, oldest first. A page that was reloaded, or a
// user who signed in again, finds the versions of the document it shows from
// its id alone.
// @Summary List the versions of a generated document
// @Tags generated-documents
// @Param id path string true "Document id"
// @Success 200 {object} docgenstore.View
// @Router /api/v1/generated-documents/{id}/versions [get]
func (h *GeneratedDocumentHandler) Versions(c *gin.Context) {
	views, err := h.documents.Versions(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	common.RespondSuccessList(c, views, "success", int64(len(views)))
}

// reviseRequest is what the user says against a document's last version:
// their own words, or the labels of quick tags it was offered with, or both.
// Nothing said is the user finding it not good without saying what. request_key
// names the revision for a client that may have to send it again: sent again
// with the same key, the revision the first sending asked for is answered and
// nothing is made twice. Optional; a client that sends none is answered as
// before.
type reviseRequest struct {
	Feedback   string   `json:"feedback,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	RequestKey string   `json:"request_key,omitempty"`
}

// Regenerate makes an expired or a failed document again from what was asked
// for it the first time, as a new version that names it as its parent. A
// document that is neither is revised instead. request_key names the request
// for a client that may have to send it again, as reviseRequest's does; the
// body may be left out.
type regenerateRequest struct {
	RequestKey string `json:"request_key,omitempty"`
}

// Revise makes a new version of a document from what the user said against
// it. The version is registered and answered at once, pending, and made in
// the background like a first document. A revision a client names with a key
// is one version however many times the client sends it.
// @Summary Revise a generated document
// @Tags generated-documents
// @Accept json
// @Param id path string true "Document id"
// @Param request body reviseRequest true "What is wrong with the document"
// @Success 200 {object} docgenstore.View
// @Router /api/v1/generated-documents/{id}/revise [post]
func (h *GeneratedDocumentHandler) Revise(c *gin.Context) {
	var req reviseRequest
	if !bindOptional(c, &req) {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	feedback, err := h.documents.Feedback(ctx, id, req.Tags, req.Feedback)
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	row, fresh, err := h.documents.RegisterRevision(ctx, id, feedback, namedBy(req.RequestKey))
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	if fresh {
		h.inBackground(ctx, row.ID, func(ctx context.Context, id string) error { return h.documents.RunRevision(ctx, id, feedback) })
	}
	h.answer(c, row.ID)
}

// Regenerate makes an expired or a failed document again from what was asked
// for it the first time, as a new version that names it as its parent. A
// document that is neither is revised instead. A request a client names with
// a key is made once however many times the client sends it.
// @Summary Generate an expired or failed document again
// @Tags generated-documents
// @Accept json
// @Param id path string true "Document id"
// @Param request body regenerateRequest false "The key the client names the request with"
// @Success 200 {object} docgenstore.View
// @Router /api/v1/generated-documents/{id}/regenerate [post]
func (h *GeneratedDocumentHandler) Regenerate(c *gin.Context) {
	var req regenerateRequest
	if !bindOptional(c, &req) {
		return
	}
	ctx := c.Request.Context()
	row, fresh, err := h.documents.RegisterAgain(ctx, c.Param("id"), namedBy(req.RequestKey))
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	if fresh {
		h.inBackground(ctx, row.ID, h.documents.Run)
	}
	h.answer(c, row.ID)
}

// namedBy is the conversation of a request a client named with a key: the key
// does the part of the user message for a document no message asked for. A
// client that sends none, or sends another kind of name, is answered as
// before.
func namedBy(raw string) docgenstore.Conversation {
	return docgenstore.Conversation{Request: service.AgentRequestKey(raw)}
}

// saveRequest is where a document is saved to: a folder of the caller's file
// space, the root of it when no folder is named, and datasets the file is
// made a document of.
type saveRequest struct {
	FolderID   string   `json:"folder_id,omitempty"`
	DatasetIDs []string `json:"dataset_ids,omitempty"`
}

// Save copies a finished document's file to the caller's files and, when
// datasets are named, makes it a document of each of them, as an upload is.
// A dataset the caller may not edit is refused. From then on the document is
// kept for good. A document is saved once whatever may be asked at once: of
// the requests that arrive together the one the register answers first puts
// the copy where it is kept, and the others are refused before they put
// anything anywhere. A saving that does not finish in time is stopped and
// answered as one to ask for again: the document is not saved.
// @Summary Save a generated document to my files or a dataset
// @Tags generated-documents
// @Accept json
// @Param id path string true "Document id"
// @Success 200 {object} object
// @Router /api/v1/generated-documents/{id}/save [post]
func (h *GeneratedDocumentHandler) Save(c *gin.Context) {
	var req saveRequest
	if !bindOptional(c, &req) {
		return
	}
	if len(req.DatasetIDs) > 0 && h.links == nil {
		common.RespondError(c, common.CodeBadRequest, "datasets cannot be linked here: save the document to your files")
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	var kept map[string]interface{}
	var put error
	view, err := h.documents.Save(ctx, id, func(ctx context.Context) (string, error) {
		row, content, err := h.documents.Ready(ctx, id)
		if err != nil {
			return "", err
		}
		kept, err = h.files.UploadBytes(ctx, req.FolderID, row.Filename, content)
		if err != nil {
			put = err
			return "", err
		}
		fileID, _ := kept["id"].(string)
		if len(req.DatasetIDs) == 0 {
			return "file:" + fileID, nil
		}
		if err := h.links.LinkToDatasets(ctx, &document.LinkToDatasetsRequest{FileIDs: []string{fileID}, KbIDs: req.DatasetIDs}, "add"); err != nil {
			// The copy is taken back: nothing is left of a save that did not happen.
			_ = h.files.DeleteFiles(context.WithoutCancel(ctx), []string{fileID})
			put = err
			return "", err
		}
		return "dataset:" + strings.Join(req.DatasetIDs, ","), nil
	})
	if err != nil && errors.Is(err, docgenstore.ErrSaveStalled) {
		// The saving was stopped before it finished: what stopped is not wrong
		// with what the caller asked, and the document is to be saved again.
		respondDocumentError(c, err)
		return
	}
	if put != nil {
		respondSaveError(c, put)
		return
	}
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	common.RespondSuccess(c, gin.H{"document": view, "file": kept, "dataset_ids": req.DatasetIDs}, "success")
}

// Download is a document's file.
// @Summary Download a generated document
// @Tags generated-documents
// @Param id path string true "Document id"
// @Router /api/v1/generated-documents/{id}/download [get]
func (h *GeneratedDocumentHandler) Download(c *gin.Context) {
	h.ServeAttachment(c, c.Param("id"), false)
}

// Page is the image of one page of a finished document, 1-based.
// @Summary Preview a page of a generated document
// @Tags generated-documents
// @Param id path string true "Document id"
// @Param page path int true "Page number, from 1"
// @Router /api/v1/generated-documents/{id}/pages/{page} [get]
func (h *GeneratedDocumentHandler) Page(c *gin.Context) {
	page, err := strconv.Atoi(c.Param("page"))
	if err != nil {
		respondDocumentError(c, docgen.ErrNotFound)
		return
	}
	image, err := h.documents.Page(c.Request.Context(), c.Param("id"), page)
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	// A page of a document is never rewritten: a revision is a document of
	// its own.
	c.Header("Cache-Control", "private, max-age=86400")
	c.Data(http.StatusOK, "image/png", image)
}

// ServeAttachment answers an attachment route asked for a generated document:
// its file, as a download or to be shown in the page. The download card of a
// conversation asks the attachment routes with the document's id. It says
// whether the id is a generated document at all; one that is not is an
// attachment of another kind, for the caller to serve.
func (h *GeneratedDocumentHandler) ServeAttachment(c *gin.Context, id string, inline bool) bool {
	row, content, err := h.documents.File(c.Request.Context(), id)
	if errors.Is(err, docgen.ErrNotFound) {
		return false
	}
	if err != nil {
		respondDocumentError(c, err)
		return true
	}
	h.sendFile(c, row, content, inline)
	return true
}

// sendFile writes a document's file under its own name and type.
func (h *GeneratedDocumentHandler) sendFile(c *gin.Context, row *entity.GeneratedDocument, content []byte, inline bool) {
	format := docgen.Format(row.Format)
	name := row.Filename
	if name == "" {
		name = "document" + format.Extension()
	}
	if inline {
		utility.SetPreviewFileResponseHeaders(c.Writer.Header(), format.MIMEType(), format.Extension(), name)
	} else {
		utility.SetDownloadFileResponseHeaders(c.Writer.Header(), format.MIMEType(), format.Extension(), name)
	}
	c.Data(http.StatusOK, format.MIMEType(), content)
}

// inBackground makes a registered document. The making goes on though the
// client closes the connection: what was asked for is made, and read back.
func (h *GeneratedDocumentHandler) inBackground(ctx context.Context, id string, produce func(context.Context, string) error) {
	go func() {
		if err := produce(context.WithoutCancel(ctx), id); err != nil {
			common.Warn("A generated document was not made", zap.String("document", id), zap.Error(err))
		}
	}()
}

// answer is a document as it stands.
func (h *GeneratedDocumentHandler) answer(c *gin.Context, id string) {
	view, err := h.documents.Get(c.Request.Context(), id)
	if err != nil {
		respondDocumentError(c, err)
		return
	}
	common.RespondSuccess(c, view, "success")
}

// bindOptional reads the JSON body of a request whose body may be left out: a
// revision the user said nothing with, a save to the caller's own files.
func bindOptional(c *gin.Context, request any) bool {
	if err := c.ShouldBindJSON(request); err != nil && !errors.Is(err, io.EOF) {
		common.RespondError(c, common.CodeBadRequest, "the body is not a JSON object: "+err.Error())
		return false
	}
	return true
}

// respondSaveError maps what can go wrong while a document's file is saved:
// a folder or a dataset that is not there or may not be written in.
func respondSaveError(c *gin.Context, err error) {
	if respondPermissionErrorIf(c, err, false) {
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.RespondError(c, common.CodeNotFound, err.Error())
		return
	}
	common.RespondError(c, common.CodeBadRequest, err.Error())
}

// respondDocumentError maps what can go wrong with a generated document to
// its code.
func respondDocumentError(c *gin.Context, err error) {
	if respondPermissionErrorIf(c, err, false) {
		return
	}
	var unsupported *docgen.UnsupportedFormatError
	var refused *clientsvc.Error
	switch {
	case errors.As(err, &unsupported), errors.Is(err, docgen.ErrEmpty), errors.Is(err, docgenstore.ErrUnknownTag), errors.Is(err, docgenstore.ErrDesignUnavailable):
		common.RespondError(c, common.CodeBadRequest, err.Error())
	case errors.Is(err, docgen.ErrNotFound):
		common.RespondError(c, common.CodeNotFound, err.Error())
	case errors.Is(err, docgen.ErrForbidden):
		common.RespondError(c, common.CodeForbidden, err.Error())
	case errors.Is(err, docgen.ErrExpired), errors.Is(err, docgen.ErrNotReady), errors.Is(err, docgen.ErrAlreadySaved),
		errors.Is(err, docgen.ErrNotReviseable), errors.Is(err, docgenstore.ErrBusy), errors.Is(err, docgenstore.ErrNotExpired):
		common.RespondError(c, common.CodeConflict, err.Error())
	case errors.Is(err, docgen.ErrTooLong), errors.Is(err, docgenstore.ErrFailed), errors.Is(err, docgenstore.ErrNoStorage):
		common.RespondError(c, common.CodeServerError, err.Error())
	case errors.As(err, &refused) && refused.Status >= 500:
		common.RespondError(c, common.CodeServiceUnavailable, err.Error())
	case errors.As(err, &refused):
		// What the service refused is wrong with the content it was given.
		common.RespondError(c, common.CodeBadRequest, err.Error())
	case errors.Is(err, docgenstore.ErrSaveStalled), errors.Is(err, clientsvc.ErrUnavailable):
		common.RespondError(c, common.CodeServiceUnavailable, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		common.RespondError(c, common.CodeNotFound, err.Error())
	default:
		jsonInternalError(c, err)
	}
}
