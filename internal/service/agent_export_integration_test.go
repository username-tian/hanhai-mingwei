//go:build integration

package service

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/storage"
)

// A Message node exports a file without a writer. Exercise the real renderer,
// persisted conversation, keyed replay and download with isolated storage.
func TestAgentMessageExportSurvivesHistoryAndRetry(t *testing.T) {
	url, token := os.Getenv("DOCUMENT_SERVICE_E2E_URL"), os.Getenv("DOCUMENT_SERVICE_E2E_TOKEN")
	if url == "" || token == "" {
		t.Skip("requires an isolated document service")
	}
	factory := storage.GetStorageFactory()
	old := factory.GetStorage()
	factory.SetStorage(storage.NewMemoryStorage())
	t.Cleanup(func() { factory.SetStorage(old) })
	docs := store.Default().WithService(clientsvc.New(clientsvc.Options{BaseURL: url, Token: token}))
	t.Cleanup(func() { docs.WithService(nil) })

	for _, format := range []string{"docx", "pdf"} {
		t.Run(format, func(t *testing.T) {
			dsl := keyedAnswer("Message")
			node := dsl["components"].(map[string]any)["message_0"].(map[string]any)
			node["obj"].(map[string]any)["params"].(map[string]any)["output_format"] = format
			b := newTurnBench(t, "canvas-key", "user-1", dsl)
			if err := b.db.AutoMigrate(&entity.GeneratedDocument{}, &entity.GeneratedDesignMemory{}, &entity.TenantDocumentDesign{}); err != nil {
				t.Fatal(err)
			}
			ask := func() sending {
				return b.send(b.as("user-1"), "canvas-key", "session-key", "合成资料：项目计划", "export-request-01")
			}
			first := ask()
			output, _ := first.finished()["outputs"].(map[string]any)
			file, _ := output["attachment"].(map[string]any)
			id, _ := file["doc_id"].(string)
			if first.failed() || !first.ran() || id == "" {
				t.Fatalf("missing initial %s export: %v %v", format, first.err, kindsOf(first.events))
			}
			_, data, err := docs.File(b.as("user-1"), id)
			if err != nil || len(data) == 0 || (format == "docx" && !bytes.HasPrefix(data, []byte("PK"))) || (format == "pdf" && !bytes.HasPrefix(data, []byte("%PDF-"))) {
				t.Fatalf("invalid file: %d bytes %v", len(data), err)
			}
			t.Logf("initial download %s %d bytes", format, len(data))
			history := b.history("session-key")
			if len(history) != 2 {
				t.Fatalf("unexpected message count: %d", len(history))
			}
			kept, _ := history[1]["attachment"].(map[string]any)
			if kept["doc_id"] != id || kept["filename"] != file["filename"] {
				t.Error("export missing from reloaded answer")
			}
			b.svc = NewAgentService()
			retry := ask()
			if retry.failed() || retry.ran() || len(b.history("session-key")) != 2 {
				t.Fatal("retry did not replay the saved turn")
			}
			replayed, _ := retry.finished()["outputs"].(map[string]any)
			offered, _ := replayed["attachment"].(map[string]any)
			if offered["doc_id"] != id {
				t.Error("workflow replay lost export")
			}
			found := false
			for _, event := range retry.events {
				if event.Type == "message_end" {
					var body struct {
						Attachment map[string]any `json:"attachment"`
					}
					found = json.Unmarshal([]byte(event.Data), &body) == nil && body.Attachment["doc_id"] == id
				}
			}
			if !found {
				t.Error("message_end replay lost export")
			}
			if _, again, err := docs.File(b.as("user-1"), id); err != nil || !bytes.Equal(again, data) {
				t.Fatalf("download changed after replay: %v", err)
			}
			if _, other, err := docs.File(b.as("user-2"), id); err == nil || len(other) != 0 {
				t.Fatal("another user could download the private export")
			}
		})
	}
}
