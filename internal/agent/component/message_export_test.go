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
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/docgen"
	docgenstore "hanhai-mingwei/internal/docgen/store"
)

// A Message with a file format selected surfaces outputs["attachment"] with
// {doc_id, format, file_name}: the front-end's download button reads those.
// The file is a generated document with a document's life, registered as a
// message's export: it is among the user's documents, expires unless it is
// saved, and the attachment says how it stands. This is behind the "download
// file type selected but no download button" report.
func TestMessage_ExportAttachment(t *testing.T) {
	b := openDocuments(t)
	c, err := New(componentNameMessage, map[string]any{
		"text":          "# Report\n\nHello **world**",
		"output_format": "md",
	})
	if err != nil {
		t.Fatalf("New(Message): %v", err)
	}
	ctx, _ := documentsContext(t)

	out, err := c.Invoke(ctx, nil, map[string]any{"stream": false})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	attachment, ok := out["attachment"].(map[string]any)
	if !ok {
		t.Fatalf("attachment = %#v, want a descriptor map (download button depends on it)", out["attachment"])
	}
	docID, _ := attachment["doc_id"].(string)
	if docID == "" {
		t.Fatalf("attachment doc_id empty: %#v", attachment)
	}
	if attachment["format"] != "markdown" {
		t.Errorf("format = %v, want markdown (md is normalized)", attachment["format"])
	}
	// The file is named after the message's own title.
	if attachment["file_name"] != "Report.md" || attachment["download_url"] != docgenstore.DownloadURL(docID) {
		t.Errorf("attachment = %#v, want the document's name and download", attachment)
	}
	// What tells the document card how the export stands.
	if attachment["status"] != "ready" || attachment["saved"] != false || attachment["expired"] != false {
		t.Errorf("attachment = %#v, want a document that is ready, unsaved and not expired", attachment)
	}
	expires, ok := attachment["expires_at"].(time.Time)
	if !ok || !expires.After(time.Now()) {
		t.Errorf("attachment expires_at = %#v, want when the export goes unless it is saved", attachment["expires_at"])
	}
	blob, err := b.objects.Get(ctx, docgenstore.Bucket("tenant-1"), docgenstore.FileKey(docID, docgen.FormatMarkdown))
	if err != nil {
		t.Fatalf("stored blob missing: %v", err)
	}
	if !strings.Contains(string(blob), "Hello **world**") {
		t.Errorf("stored blob = %q, want the exported markdown content", string(blob))
	}
	// It is a document of the user's, told apart as a message's export, and it
	// is saved like any other.
	view, err := b.store.Get(ctx, docID)
	if err != nil || view.Kind != docgenstore.KindMessageExport || view.Status != "ready" || !view.ExpiresAt.Equal(expires) || view.SessionID != "session-1" {
		t.Fatalf("the export as a document: %+v, %v", view, err)
	}
	mine, total, err := b.store.List(ctx, "", 1, 10)
	if err != nil || total != 1 || mine[0].ID != docID || mine[0].Kind != docgenstore.KindMessageExport {
		t.Fatalf("my documents: %+v of %d, %v", mine, total, err)
	}
	if _, err := b.store.OpenRevision(ctx, docID); err == nil {
		t.Fatalf("a message's export as a text file was opened for revision")
	}
	saved, err := b.store.MarkSaved(ctx, docID, "file:1")
	if err != nil || !saved.Saved {
		t.Fatalf("MarkSaved: %+v, %v", saved, err)
	}
	if done := strings.Join(b.events.operations(), "; "); !strings.Contains(done, "document.export "+docID) || !strings.Contains(done, "document.save "+docID) {
		t.Fatalf("the export and saving it are not on the record: %s", done)
	}
}

// A message exported as HTML is the page its Markdown renders to, not the
// Markdown with an .html name: headings and emphasis survive as real HTML.
func TestMessage_ExportAttachmentHTML(t *testing.T) {
	b := openDocuments(t)
	c, err := New(componentNameMessage, map[string]any{
		"text":          "# Report\n\nHello **world**",
		"output_format": "html",
	})
	if err != nil {
		t.Fatalf("New(Message): %v", err)
	}
	ctx, _ := documentsContext(t)

	out, err := c.Invoke(ctx, nil, map[string]any{"stream": false})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	attachment, ok := out["attachment"].(map[string]any)
	if !ok {
		t.Fatalf("attachment = %#v, want a descriptor map", out["attachment"])
	}
	docID, _ := attachment["doc_id"].(string)
	if attachment["format"] != "html" || docID == "" {
		t.Fatalf("attachment = %#v", attachment)
	}
	blob, err := b.objects.Get(ctx, docgenstore.Bucket("tenant-1"), docgenstore.FileKey(docID, docgen.FormatHTML))
	if err != nil {
		t.Fatalf("stored blob missing: %v", err)
	}
	html := string(blob)
	if !strings.HasPrefix(html, "<!doctype html>") || strings.Contains(html, "<?xml") {
		t.Errorf("exported blob does not start as an HTML document: %q", html[:min(len(html), 120)])
	}
	for _, want := range []string{"<h1>Report</h1>", "<strong>world</strong>", "<title>Report</title>"} {
		if !strings.Contains(html, want) {
			t.Errorf("exported html = %q, want it to contain %q", html, want)
		}
	}
	for _, banned := range []string{"&lt;h1&gt;", "# Report"} {
		if strings.Contains(html, banned) {
			t.Errorf("exported html = %q, must not contain escaped or literal markdown %q", html, banned)
		}
	}
}

// A spreadsheet is not a file a message is exported to: nothing is fabricated
// for it, and the message itself is not broken.
func TestMessage_NoExportForASpreadsheet(t *testing.T) {
	b := openDocuments(t)
	c, err := New(componentNameMessage, map[string]any{
		"text":          "| K | V |\n|---|---|\n| a | 1 |",
		"output_format": "xlsx",
	})
	if err != nil {
		t.Fatalf("New(Message): %v", err)
	}
	ctx, _ := documentsContext(t)

	out, err := c.Invoke(ctx, nil, map[string]any{"stream": false})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if _, ok := out["attachment"]; ok {
		t.Errorf("attachment = %#v, want absent: no spreadsheet is made", out["attachment"])
	}
	if mine, total, err := b.store.List(ctx, "", 1, 10); err != nil || total != 0 || len(mine) != 0 {
		t.Errorf("%d documents were kept of a spreadsheet export, %v", total, err)
	}
}

// TestMessage_NoExportWithoutFileFormat ensures plain/markdown text
// rendering formats do not fabricate attachments.
func TestMessage_NoExportWithoutFileFormat(t *testing.T) {
	c, err := New(componentNameMessage, map[string]any{
		"text": "plain hello",
	})
	if err != nil {
		t.Fatalf("New(Message): %v", err)
	}
	state := canvas.NewCanvasState("run-1", "task-1")
	ctx := withStateForTest(t.Context(), state)

	out, err := c.Invoke(ctx, nil, map[string]any{"stream": false})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if _, ok := out["attachment"]; ok {
		t.Errorf("attachment = %#v, want absent for plain rendering", out["attachment"])
	}
}
