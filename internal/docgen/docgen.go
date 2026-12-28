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

// Package docgen generates documents.
//
// Content, layout and rendering are kept apart. The content is written by a
// model, or handed over by a caller; the layout is decided by the document
// service unless the model named one; the rendering is the document service's.
// What a model writes is read as unreliable input: every answer passes through
// the tolerance layer first (Prepare in prepare.go), which repairs what can be
// repaired and refuses what cannot, so that no document is ever made from a
// half-read answer without saying so.
package docgen

import (
	"errors"
	"fmt"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// Kind is what a document is: a page set of slides, or a text document.
type Kind string

// The two kinds of document.
const (
	KindSlides   Kind = "slides"
	KindDocument Kind = "document"
)

// Format is the file a document is delivered as.
type Format string

// The formats a document is delivered in. The first four are rendered by the
// document service: an editable PowerPoint, a PowerPoint of page pictures,
// Word and PDF. The next three are the text itself written to a file; template
// names an uploaded Word or Excel template that is filled. A spreadsheet is an
// uploaded template filled and kept as it is, or tables written to a file
// here.
const (
	FormatDOCX       Format = "docx"
	FormatPPTX       Format = "pptx"
	FormatPPTXImages Format = "pptx-images"
	FormatPDF        Format = "pdf"
	FormatMarkdown   Format = "markdown"
	FormatHTML       Format = "html"
	FormatTXT        Format = "txt"
	FormatTemplate   Format = "template"
	FormatXLSX       Format = "xlsx"
)

// Path is how a document's content came by its layout.
type Path string

// The paths. On the template path the model delivers structured content and
// the document service lays it out; on the free path the model wrote each
// page's HTML itself, in the document service's design system; the markdown
// path writes text a caller already had up as pages without a model; the text
// path keeps what a caller delivered as it is, a text written to a file or a
// file kept whole; the sheet path is a spreadsheet, whose tables are written
// to its file without the document service.
const (
	PathTemplate Path = "template"
	PathFree     Path = "free"
	PathMarkdown Path = "markdown"
	PathText     Path = "text"
	PathSheet    Path = "sheet"
)

// ErrServiceUnavailable is the document service not being there. It is
// clientsvc.ErrUnavailable.
var ErrServiceUnavailable = clientsvc.ErrUnavailable

// What a generation, a revision or an access to a generated document can
// fail with.
var (
	// ErrNotFound is a document that does not exist, or that the caller may
	// not know about.
	ErrNotFound = errors.New("generated document not found")
	// ErrForbidden is a document the caller may see exists, but may not open.
	ErrForbidden = errors.New("not allowed to open this generated document")
	// ErrExpired is a document whose file was deleted after its retention.
	ErrExpired = errors.New("this generated document expired; generate it again")
	// ErrAlreadySaved is a document that was already saved elsewhere.
	ErrAlreadySaved = errors.New("this generated document was already saved")
	// ErrUnavailable is no document to revise or save yet.
	ErrNotReady = errors.New("this generated document is not finished")
	// ErrRedo is a model answer that cannot be used as it is. The model is
	// asked again.
	ErrRedo = errors.New("the model's answer cannot be used")
	// ErrTruncated is a model answer that was cut off before it was complete.
	// It is never repaired: the model is asked again.
	ErrTruncated = errors.New("the model's answer is truncated")
)

// UnsupportedFormatError is a format that was asked for by name and that
// cannot be made. Format is what was asked for.
type UnsupportedFormatError struct {
	Format string
}

func (e *UnsupportedFormatError) Error() string {
	return fmt.Sprintf("%q cannot be generated: documents are made as Word (docx), PowerPoint (pptx, or pptx-images for a deck of page pictures), PDF or Excel (xlsx), or written out as Markdown, HTML or plain text", e.Format)
}

// RedoError says why a model's answer cannot be used. Reason is told to the
// model when it is asked again.
type RedoError struct {
	Reason    string
	Truncated bool
}

func (e *RedoError) Error() string {
	return e.Reason
}

// Unwrap makes a cut-off answer match ErrTruncated and any other unusable one
// ErrRedo.
func (e *RedoError) Unwrap() error {
	if e.Truncated {
		return ErrTruncated
	}
	return ErrRedo
}

// redo is an answer that cannot be used, and trunc is one that was cut off.
func redo(reason string) error  { return &RedoError{Reason: reason} }
func trunc(reason string) error { return &RedoError{Reason: reason, Truncated: true} }

// refusedByLayout is an answer the document service would not lay out. The
// model is asked for the document again, and the writing is told again before
// it is: the layout that refused the answer was told after its writing. What
// the model is told of it is the refusal's own words.
type refusedByLayout struct{ error }

// Unwrap is the answer's own fault, which has the model asked again.
func (e refusedByLayout) Unwrap() error { return e.error }

// Change is one thing a revision changed, and why.
type Change struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

// EitherOr is the one question a revision asks instead of guessing: two
// directions, and why it cannot decide.
type EitherOr struct {
	A   string `json:"a"`
	B   string `json:"b"`
	Why string `json:"why,omitempty"`
}

// Critique is what a vision model said of a rendered document.
type Critique struct {
	Direction string          `json:"direction,omitempty"`
	Issues    []CritiqueIssue `json:"issues"`
}

// CritiqueIssue is one problem a vision model saw on one page.
type CritiqueIssue struct {
	Page    int    `json:"page"`
	Problem string `json:"problem"`
	Fix     string `json:"fix,omitempty"`
}
