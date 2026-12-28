//go:build integration

package store

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"testing"

	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/permission"
)

// Exercise the real render, persist, retry, preview and download boundaries,
// starting with supplied content. SQLite and object storage are in memory.
func TestRenderedFileRoundTrip(t *testing.T) {
	url, token := os.Getenv("DOCUMENT_SERVICE_E2E_URL"), os.Getenv("DOCUMENT_SERVICE_E2E_TOKEN")
	if url == "" || token == "" {
		t.Skip("requires an isolated document service")
	}
	b := opened(t, clientsvc.New(clientsvc.Options{BaseURL: url, Token: token}), nil)
	ctx := asOf(t, mate)
	turn := Conversation{SessionID: "test-session", MessageID: "first-turn"}
	for _, format := range []docgen.Format{docgen.FormatPPTX, docgen.FormatDOCX, docgen.FormatPDF} {
		in := docgen.Input{Text: "# 试点回顾\n\n本次仅供测试。\n\n- 核对原文\n- 确认范围", Format: format}
		first, err := b.store.Write(ctx, in, turn)
		if err != nil {
			t.Fatalf("write %s: %v", format, err)
		}
		retry, err := b.store.Write(ctx, in, turn)
		if err != nil || retry.ID != first.ID {
			t.Fatalf("retry %s: %v", format, err)
		}
		row, file, err := b.store.File(asOf(t, mate), first.ID)
		if err != nil || len(file) == 0 || int64(len(file)) != int64(row.Size) {
			t.Fatalf("read %s: %v", format, err)
		}
		if format == docgen.FormatPDF {
			if !bytes.HasPrefix(file, []byte("%PDF-")) {
				t.Fatal("invalid PDF")
			}
		} else if _, err := zip.NewReader(bytes.NewReader(file), int64(len(file))); err != nil {
			t.Fatal(err)
		}
		image, err := b.store.Page(ctx, first.ID, 1)
		if err != nil || !bytes.HasPrefix(image, []byte("\x89PNG")) {
			t.Fatalf("preview %s: %v", format, err)
		}
		for _, other := range []string{owner, admin} {
			if _, body, err := b.store.File(asOf(t, other), first.ID); !errors.Is(err, docgen.ErrForbidden) || len(body) != 0 {
				t.Fatalf("private download (%s): %v", other, err)
			}
			if _, err := b.store.Page(asOf(t, other), first.ID, 1); !errors.Is(err, docgen.ErrForbidden) {
				t.Fatalf("private preview (%s): %v", other, err)
			}
		}
		if _, err := b.store.Get(permission.WithIdentity(t.Context(), mate, "team-b"), first.ID); !errors.Is(err, docgen.ErrNotFound) {
			t.Fatalf("switched workspace read %v", err)
		}
		if format == docgen.FormatPPTX {
			second, err := b.store.ReviseIn(ctx, first.ID, "再生成一份，换浅色科技风", Conversation{SessionID: turn.SessionID, MessageID: "style-turn"})
			if err != nil || second.ID == first.ID || second.ParentID != first.ID || second.FamilyID != first.ID {
				t.Fatalf("restyle lineage: %v", err)
			}
			_, original, err := b.store.File(ctx, first.ID)
			if err != nil || !bytes.Equal(original, file) {
				t.Fatal("original changed")
			}
			if _, revised, err := b.store.File(ctx, second.ID); err != nil || len(revised) == 0 || bytes.Equal(revised, file) {
				t.Fatalf("no revision: %v", err)
			}
		}
		t.Logf("%s: %d bytes, preview %d bytes", format, len(file), len(image))
	}
	history, total, err := b.store.List(asOf(t, mate), turn.SessionID, 1, 10)
	if err != nil || total != 4 || len(history) != 4 {
		t.Fatalf("files in history %d, %v", total, err)
	}
	for _, row := range history {
		if _, data, err := b.store.File(asOf(t, mate), row.ID); err != nil || len(data) == 0 {
			t.Fatalf("history file: %v", err)
		}
	}
}
