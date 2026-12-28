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

//go:build !ee

package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/service/dataset"
)

func TestUploadDocumentsHandler_AllowsTeamMember(t *testing.T) {
	// 工单 GLM复核-1223 P0-2: 上传正例不再依赖管理员角色（新模型下管理
	// 员不能凭角色写他人的库），改为普通成员 + 对数据集的具名协作授权。
	db := setupUploadHandlerDB(t, "normal")
	if err := db.Model(&entity.Knowledgebase{}).
		Where("id = ?", strings.ReplaceAll(uploadTestDatasetID, "-", "")).
		Update("created_by", "owner-1").Error; err != nil {
		t.Fatalf("make dataset owned by tenant owner: %v", err)
	}
	if err := db.AutoMigrate(&entity.ResourceGrant{}, &entity.ResourcePublication{}); err != nil {
		t.Fatalf("migrate sharing tables: %v", err)
	}
	if err := db.Create(&entity.ResourceGrant{
		ID:           "grant-user-1-upload",
		ResourceKind: "dataset",
		ResourceID:   strings.ReplaceAll(uploadTestDatasetID, "-", ""),
		GranteeType:  entity.GranteeTypeUser,
		GranteeID:    "user-1",
		Permission:   entity.GrantPermissionCollaborate,
		GrantedBy:    "owner-1",
	}).Error; err != nil {
		t.Fatalf("insert collaborate grant: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{{
			"id": "doc-1", "kb_id": "ds-1", "parser_id": "naive", "chunk_num": int64(0), "token_num": int64(0), "name": "a.txt",
		}},
	}
	h := &DocumentHandler{
		documentService: fake,
		datasetService:  dataset.NewDatasetService(),
	}

	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", nil, "a.txt", []byte("abc"))
	h.UploadDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("expected successful team upload, got %v", resp)
	}
	if fake.uploadLocalKB == nil {
		t.Fatal("service should receive the dataset for an allowed team upload")
	}
}
