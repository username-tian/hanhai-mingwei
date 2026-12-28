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

package entity

import "time"

// What a generated document is doing. One is created pending, runs, and ends
// ready or failed; the cleanup pass marks an unsaved one expired once its
// retention is over.
const (
	GeneratedDocumentStatusPending = "pending"
	GeneratedDocumentStatusRunning = "running"
	GeneratedDocumentStatusReady   = "ready"
	GeneratedDocumentStatusClarify = "clarify"
	GeneratedDocumentStatusFailed  = "failed"
	GeneratedDocumentStatusExpired = "expired"
)

// GeneratedDocument is one document the system generated for a user. The row
// is the register of the file: who asked for it, what was asked, where the
// file and its page previews are, and whether it is still kept.
//
// A generated file is kept for a configurable number of days unless the user
// saves it elsewhere. The cleanup pass deletes the file and the content data
// of an expired, unsaved document and marks the row expired; the row itself
// stays, with the request it was made from, so the document can be generated
// again. A saved document (saved_at set) is never cleaned up.
type GeneratedDocument struct {
	ID       string `gorm:"column:id;primaryKey;size:32" json:"id"`
	TenantID string `gorm:"column:tenant_id;size:32;not null;index:idx_generated_document_owner,priority:1" json:"tenant_id"`
	UserID   string `gorm:"column:user_id;size:32;not null;index:idx_generated_document_owner,priority:2" json:"user_id"`
	// SessionID and CanvasID name the conversation the document belongs to:
	// an agent session and its canvas. Both are empty outside a conversation.
	SessionID string `gorm:"column:session_id;size:64;not null;default:''" json:"session_id"`
	CanvasID  string `gorm:"column:canvas_id;size:64;not null;default:''" json:"canvas_id"`
	// Request is what the user asked for. It is kept after expiry, because it
	// is what the document is generated again from.
	Request string `gorm:"column:request;type:text;not null" json:"request"`
	// Kind is "slides" or "document"; Format is docx, pptx, pdf or a text
	// format written out as it is: markdown, html, txt.
	Kind     string `gorm:"column:kind;size:16;not null" json:"kind"`
	Format   string `gorm:"column:format;size:16;not null" json:"format"`
	Filename string `gorm:"column:filename;size:255;not null" json:"filename"`
	Size     int64  `gorm:"column:size;not null;default:0" json:"size"`
	// Content is the structured content the document was rendered from, as
	// JSON. It is what a revision starts from, and it is deleted on expiry.
	Content *string `gorm:"column:content;type:longtext" json:"-"`
	// Style is the style the document was rendered in.
	Style          string `gorm:"column:style;size:32;not null;default:''" json:"style"`
	DesignMemoryID string `gorm:"column:design_memory_id;size:32;not null;default:''" json:"design_memory_id"`
	Status         string `gorm:"column:status;size:16;not null" json:"status"`
	// Error says why a generation failed. A text column carries no default:
	// MySQL refuses one, and every write names the value.
	Error string `gorm:"column:error;type:text;not null" json:"error,omitempty"`
	// Result is what the user is told about the finished document: the health
	// issues, the page previews, the changes made and the suggested tags, as
	// JSON. It is deleted on expiry with the content.
	Result *string `gorm:"column:result;type:longtext" json:"-"`
	// Options is what else the document was generated with, as JSON: the
	// material, the thinking switch, the model and the cover and table of
	// contents choices. It stays after expiry: it is what the user asked, and
	// the document is generated again from it with the request.
	Options *string `gorm:"column:options;type:longtext" json:"-"`
	// Steps is what the document's making really entered, in order, as JSON:
	// each step with the moment it began. Nothing is written for a step that
	// did not begin. It is NULL for a document made before steps were kept and
	// for one that is waiting to be made.
	Steps *string `gorm:"column:steps;type:text" json:"-"`
	// BeatAt is when the maker of the document last said it was there, while
	// the document is being made. A maker that says nothing for a while is
	// taken for gone and the document for interrupted. It is NULL for a document
	// that was not started and for one made by a version that kept no
	// heartbeat: of that only an hour since it was registered says.
	BeatAt *time.Time `gorm:"column:beat_at" json:"-"`
	// ParentID is the document this one revised or regenerated; empty for a
	// first version.
	ParentID string `gorm:"column:parent_id;size:32;not null;default:''" json:"parent_id"`
	// TaskKey is the document's identity as a user message's task: the team,
	// the user, the conversation, the message, the format and the delivery,
	// hashed. A message asks for one document of a format in a delivery,
	// however many times the model calls for it. It is NULL for every other
	// document: a revision, a remake, a document no message asked for, every
	// document made before the key was kept, and one that gave the task up
	// because it failed or expired. NULL keys never clash, so the index is
	// unique per task.
	TaskKey *string `gorm:"column:task_key;size:64;uniqueIndex:idx_generated_document_task" json:"-"`
	Model   string  `gorm:"column:model;size:128;not null;default:''" json:"model"`
	// Path is how the content was made: "template", "free" or "markdown".
	Path      string    `gorm:"column:path;size:16;not null;default:''" json:"path"`
	CreatedAt time.Time `gorm:"column:created_at;not null" json:"created_at"`
	// ExpiresAt is when the cleanup pass may delete the file of an unsaved
	// document.
	ExpiresAt time.Time `gorm:"column:expires_at;not null;index:idx_generated_document_expiry" json:"expires_at"`
	// SavedAt is when the user saved the file elsewhere (转存), and SavedTo
	// where: "file:<id>" for the personal file space, "dataset:<id>" for a
	// dataset. While the saving goes on SavedTo says that it began and names
	// it, until where the file was put is written over it; a saving that began
	// and was not finished in time is given back, and the document is one that
	// was never saved again.
	SavedAt   *time.Time `gorm:"column:saved_at" json:"saved_at,omitempty"`
	SavedTo   string     `gorm:"column:saved_to;size:128;not null;default:''" json:"saved_to"`
	ExpiredAt *time.Time `gorm:"column:expired_at" json:"expired_at,omitempty"`
	BaseModel
}

// TableName specify table name
func (GeneratedDocument) TableName() string {
	return "generated_document"
}

// GeneratedDesignMemory is one user's design memory: the directions the user
// rejected and why. It is written when the user turns a document down, and
// read into the prompts of the user's later generations, so the same rejected
// direction is not proposed again. Rejected is a JSON array of
// {direction, reason, at}.
type GeneratedDesignMemory struct {
	ID       string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	TenantID string  `gorm:"column:tenant_id;size:32;not null;uniqueIndex:idx_generated_design_memory_user,priority:1" json:"tenant_id"`
	UserID   string  `gorm:"column:user_id;size:32;not null;uniqueIndex:idx_generated_design_memory_user,priority:2" json:"user_id"`
	Rejected *string `gorm:"column:rejected;type:longtext" json:"-"`
	BaseModel
}

// TableName specify table name
func (GeneratedDesignMemory) TableName() string {
	return "generated_design_memory"
}

// TenantDocumentDesign is a team's default presentation, never a document,
// prompt, uploaded font or external asset.
type TenantDocumentDesign struct {
	TenantID string `gorm:"column:tenant_id;primaryKey;size:32" json:"tenant_id"`
	Theme    string `gorm:"column:theme;size:12" json:"theme"`
	Fonts    string `gorm:"column:fonts;size:12" json:"fonts"`
	Primary  string `gorm:"column:primary_color;size:7" json:"primary"`
	Accent   string `gorm:"column:accent_color;size:7" json:"accent"`
}

func (TenantDocumentDesign) TableName() string { return "tenant_document_design" }
