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

package file

import (
	"strings"
	"testing"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
	"hanhai-mingwei/internal/utility"
)

// Bytes the service itself made are stored as a file of the caller's file
// space the way an upload is: at the root when no folder is named, under the
// folder that is named, and next to a file of the same name under a name of
// their own. A folder the caller may not write in is refused before anything
// is stored.
func TestUploadBytesStoresAFileTheServiceMade(t *testing.T) {
	db := setupFolderTestDB(t)
	if err := db.Create(&entity.File{ID: "root-1", ParentID: "root-1", TenantID: "tenant-1", Name: "/", Type: FileTypeFolder}).Error; err != nil {
		t.Fatalf("seed root folder: %v", err)
	}
	folder := &entity.File{ID: "folder-1", ParentID: "root-1", TenantID: "tenant-1", CreatedBy: "tenant-1", Name: "generated", Type: FileTypeFolder}
	if err := db.Create(folder).Error; err != nil {
		t.Fatalf("seed folder: %v", err)
	}
	foreign := &entity.File{ID: "foreign-folder", ParentID: "foreign-root", TenantID: "user-2", Name: "private", Type: FileTypeFolder}
	if err := db.Create(foreign).Error; err != nil {
		t.Fatalf("seed foreign folder: %v", err)
	}

	store := &fakeStorage{}
	factory := storage.GetStorageFactory()
	original := factory.GetStorage()
	factory.SetStorage(store)
	t.Cleanup(func() { factory.SetStorage(original) })

	ctx := fileTestContext(t, "tenant-1", "tenant-1")
	service := testFileService()

	kept, err := service.UploadBytes(ctx, "", "总结.pptx", []byte("the file"))
	if err != nil {
		t.Fatalf("UploadBytes: %v", err)
	}
	id, _ := kept["id"].(string)
	stored, err := dao.NewFileDAO().GetByID(t.Context(), db, id)
	if err != nil {
		t.Fatalf("the file was not registered: %v", err)
	}
	if stored.ParentID != "root-1" || stored.TenantID != "tenant-1" || stored.UserID != "tenant-1" || stored.Name != "总结.pptx" || stored.Size != 8 || stored.Type != string(utility.FilenameType("总结.pptx")) {
		t.Fatalf("the file: %+v", stored)
	}
	if store.lastBucket != "root-1" || store.lastFnm == "" || string(store.blob) != "the file" {
		t.Fatalf("what was stored: bucket %q, name %q, %q", store.lastBucket, store.lastFnm, store.blob)
	}

	if stored.Location == nil || *stored.Location != store.lastFnm || !strings.HasPrefix(store.lastFnm, id+"-") || !strings.HasSuffix(store.lastFnm, ".pptx") {
		t.Fatalf("object must belong to the inserted file: %q", store.lastFnm)
	}

	// A file of the same name in the same folder is told apart, and a named
	// folder is used when one is given.
	again, err := service.UploadBytes(ctx, "", "总结.pptx", []byte("the file"))
	if err != nil {
		t.Fatalf("UploadBytes again: %v", err)
	}
	if store.lastFnm == *stored.Location {
		t.Fatal("two uploads share an object")
	}
	if name, _ := again["name"].(string); name == "总结.pptx" || !strings.Contains(name, "总结") {
		t.Fatalf("the second file of the root: %v", again)
	}
	if kept, err := service.UploadBytes(ctx, "folder-1", "总结.pptx", []byte("the file")); err != nil || store.lastBucket != "folder-1" {
		t.Fatalf("UploadBytes to a folder: %v, %v", kept, err)
	}

	if _, err := service.UploadBytes(ctx, foreign.ID, "总结.pptx", []byte("the file")); err == nil || !strings.Contains(err.Error(), permission.ErrResourceNotFound.Error()) {
		t.Fatalf("a folder of another team was written: %v", err)
	}
	if _, err := service.UploadBytes(permission.WithIdentity(t.Context(), "", "tenant-1"), "", "总结.pptx", []byte("x")); err == nil || !strings.Contains(err.Error(), permission.ErrUnauthenticated.Error()) {
		t.Fatalf("a caller with no name stored a file: %v", err)
	}
}
