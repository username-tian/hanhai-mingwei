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

//go:build e2e

// A document made by what really makes one: the document service where it
// listens, and the chat models reached through the model gateway. A document
// is generated, previewed, downloaded, revised and saved. The register and
// the object storage are the test's own: what is real here is what lays a
// document out, renders it and writes it.
//
// The test is skipped unless the services are named:
//
//	HANHAI_MINGWEI_DOCUMENT_SERVICE_URL, HANHAI_MINGWEI_DOCUMENT_SERVICE_TOKEN
//	    the document service, as the server is told of it
//	HANHAI_MINGWEI_GATEWAY_URL, HANHAI_MINGWEI_GATEWAY_TOKEN
//	    the model gateway, as the server is told of it
//	HANHAI_MINGWEI_E2E_USER_ID, HANHAI_MINGWEI_E2E_TENANT_ID
//	    who asks: a user of a team that has a chat model. The team is the user
//	    when not named.
//	HANHAI_MINGWEI_E2E_CHAT_MODEL, HANHAI_MINGWEI_E2E_VISION_MODEL
//	    optional references of the chat model that writes and of one that
//	    reads images. Unnamed, the team's default chat model writes and no
//	    model looks at the pages.

package store_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service/file"
	"hanhai-mingwei/internal/storage"
)

// record is what the audit was asked to record.
type record struct {
	mu     sync.Mutex
	events []audit.Event
}

func (l *record) write(event audit.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

func (l *record) operations() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var done []string
	for _, event := range l.events {
		done = append(done, event.Operation)
	}
	return done
}

func TestADocumentIsMadeByTheDocumentServiceAndTheModels(t *testing.T) {
	serviceURL, serviceToken := os.Getenv("HANHAI_MINGWEI_DOCUMENT_SERVICE_URL"), os.Getenv("HANHAI_MINGWEI_DOCUMENT_SERVICE_TOKEN")
	gatewayURL, gatewayToken := os.Getenv("HANHAI_MINGWEI_GATEWAY_URL"), os.Getenv("HANHAI_MINGWEI_GATEWAY_TOKEN")
	if serviceURL == "" || gatewayURL == "" {
		t.Skip("the document service and the model gateway are not both named; see the test's comment")
	}
	userID := os.Getenv("HANHAI_MINGWEI_E2E_USER_ID")
	if userID == "" {
		t.Skip("HANHAI_MINGWEI_E2E_USER_ID names who asks; see the test's comment")
	}
	tenantID := os.Getenv("HANHAI_MINGWEI_E2E_TENANT_ID")
	if tenantID == "" {
		tenantID = userID
	}
	chatModel, visionModel := os.Getenv("HANHAI_MINGWEI_E2E_CHAT_MODEL"), os.Getenv("HANHAI_MINGWEI_E2E_VISION_MODEL")

	clientsvc.Configure(serviceURL, serviceToken)
	t.Cleanup(clientsvc.Reset)
	client.Configure(gatewayURL, gatewayToken)
	t.Cleanup(client.Reset)

	// The register, the audit and the object storage of the test.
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
	previousDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previousDB })
	events := &record{}
	previousRecord := audit.Record
	audit.Record = events.write
	t.Cleanup(func() { audit.Record = previousRecord })
	objects := storage.NewMemoryStorage()
	factory := storage.GetStorageFactory()
	previousStorage := factory.GetStorage()
	factory.SetStorage(objects)
	t.Cleanup(func() { factory.SetStorage(previousStorage) })

	documents := store.New(24 * time.Hour).
		WithService(clientsvc.Default()).
		WithModels(docgen.Gateway{Vision: func(context.Context) ([]string, error) {
			if visionModel == "" {
				return nil, nil
			}
			return []string{visionModel}, nil
		}}).
		WithObjects(func() storage.Storage { return objects })
	ctx, cancel := context.WithTimeout(permission.WithIdentity(t.Context(), userID, tenantID), 15*time.Minute)
	defer cancel()

	// The service is reached before a model is asked: unreachable, nothing
	// below would say why.
	probe, probeCancel := context.WithTimeout(ctx, 30*time.Second)
	if _, err := clientsvc.Default().Health(probe); err != nil {
		probeCancel()
		t.Fatalf("the document service is not reached at %s: %v", serviceURL, err)
	}
	probeCancel()

	made, err := documents.Generate(ctx, docgen.Request{
		Text:   "请做一份 5 页的汇报 PPT，主题是“企业知识库三个月试点总结”，面向管理层：背景与目标、做了什么、得到的效果、遇到的问题、下一步计划。",
		Format: docgen.FormatPPTX, Model: chatModel, Style: "商务",
	}, store.Conversation{SessionID: "e2e-session", CanvasID: "e2e-canvas"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if made.Status != entity.GeneratedDocumentStatusReady || len(made.Pages) < 2 || !strings.HasSuffix(made.Filename, ".pptx") || made.Size == 0 {
		t.Fatalf("the document: %+v", made)
	}
	t.Logf("generated %s: %d pages, model %q, %d self-revision rounds, issues %v, notes %v, tags %v",
		made.Filename, len(made.Pages), made.Model, made.Rounds, made.Issues, made.Notes, made.Tags)

	// Preview: the image of a page is what a browser shows.
	first, err := documents.Page(ctx, made.ID, 1)
	if err != nil || len(first) == 0 {
		t.Fatalf("the first page: %d bytes, %v", len(first), err)
	}
	if !bytes.HasPrefix(first, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("the first page is not a PNG image: %x", first[:min(8, len(first))])
	}
	last, err := documents.Page(ctx, made.ID, len(made.Pages))
	if err != nil || !bytes.HasPrefix(last, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("the last page: %d bytes, %v", len(last), err)
	}

	// Download: the file is what the service rendered.
	row, content, err := documents.File(ctx, made.ID)
	if err != nil || row.ID != made.ID || int64(len(content)) != made.Size {
		t.Fatalf("the file: %d bytes, %v", len(content), err)
	}
	if !bytes.HasPrefix(content, []byte("PK")) {
		t.Fatalf("the presentation is not an Office file: %x", content[:min(4, len(content))])
	}

	// Revision: what the user says against the last version is written by the
	// model again, and told of with what changed.
	revised, err := documents.Revise(ctx, made.ID, "文字太多，每页精简到三个要点以内。")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if revised.ParentID != made.ID || revised.Status != entity.GeneratedDocumentStatusReady || len(revised.Changes) == 0 || revised.ID == made.ID {
		t.Fatalf("the revision: %+v", revised)
	}
	t.Logf("revised %s: %d pages, changes %v, issues %v", revised.Filename, len(revised.Pages), revised.Changes, revised.Issues)

	// 转存: the revision's file is copied to the caller's files through the
	// upload, and the document is kept for good.
	_, revisedContent, err := documents.File(ctx, revised.ID)
	if err != nil {
		t.Fatalf("the revision's file: %v", err)
	}
	saved, err := file.NewFileService(nil).UploadBytes(ctx, "", revised.Filename, revisedContent)
	if err != nil {
		t.Fatalf("save the file: %v", err)
	}
	fileID, _ := saved["id"].(string)
	if fileID == "" || saved["name"] != revised.Filename {
		t.Fatalf("the saved file: %v", saved)
	}
	var copied int64
	if err := db.Model(&entity.File{}).Where("id = ? AND tenant_id = ?", fileID, tenantID).Count(&copied).Error; err != nil || copied != 1 {
		t.Fatalf("the copy is not the caller's: %d, %v", copied, err)
	}
	kept, err := documents.MarkSaved(ctx, revised.ID, "file:"+fileID)
	if err != nil || !kept.Saved || kept.SavedTo != "file:"+fileID {
		t.Fatalf("MarkSaved: %+v, %v", kept, err)
	}
	// What was saved does not expire with the first version.
	if expired, err := documents.Expire(ctx); err != nil || expired != 0 {
		t.Fatalf("expired %d documents before their retention was over, %v", expired, err)
	}

	done := strings.Join(events.operations(), ";")
	for _, want := range []string{"document.generate", "document.preview", "document.download", "document.revise", "document.save"} {
		if !strings.Contains(done, want) {
			t.Fatalf("%s is not on the record: %s", want, done)
		}
	}
}
