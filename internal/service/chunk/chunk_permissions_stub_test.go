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

package chunk

import (
	"testing"

	"hanhai-mingwei/internal/entity"

	"gorm.io/gorm"
)

// 工单 GLM复核-1223 P0-2: 社区版没有企业授权表，空操作不代表已授权。
// 需要写权限的用例改为真实的具名协作授权（文档随库继承写权）。
func grantChunkDocumentPermission(t *testing.T, db *gorm.DB, _, grantee, documentID string, _ int32) {
	grantChunkDocumentReadWrite(t, db, "", grantee, documentID)
}

func grantChunkDocumentReadWrite(t *testing.T, db *gorm.DB, _, grantee, documentID string) {
	t.Helper()
	if err := db.AutoMigrate(&entity.ResourceGrant{}, &entity.ResourcePublication{}); err != nil {
		t.Fatalf("migrate sharing tables: %v", err)
	}
	var doc entity.Document
	if err := db.Where("id = ?", documentID).Take(&doc).Error; err != nil {
		t.Fatalf("find chunk test document %s: %v", documentID, err)
	}
	if err := db.Create(&entity.ResourceGrant{
		ID: "grant-chunk-doc-" + grantee + "-" + documentID, ResourceKind: "dataset", ResourceID: doc.KbID,
		GranteeType: entity.GranteeTypeUser, GranteeID: grantee,
		Permission: entity.GrantPermissionCollaborate, GrantedBy: "owner",
	}).Error; err != nil {
		t.Fatalf("insert chunk test collaborate grant: %v", err)
	}
}

func grantChunkTeamDocumentPermissions(t *testing.T, db *gorm.DB, tenantID, userID string) {
	t.Helper()
	if userID == "" || userID == tenantID {
		return
	}
	if err := db.AutoMigrate(&entity.ResourceGrant{}, &entity.ResourcePublication{}); err != nil {
		t.Fatalf("migrate sharing tables: %v", err)
	}
	var kbs []entity.Knowledgebase
	if err := db.Where("tenant_id = ?", tenantID).Find(&kbs).Error; err != nil {
		t.Fatalf("list chunk test datasets: %v", err)
	}
	for _, kb := range kbs {
		// 一个用例可能多次进入上下文：授权幂等（存在即跳过）。
		grantID := "grant-chunk-" + userID + "-" + kb.ID
		var existing entity.ResourceGrant
		if err := db.Where("id = ?", grantID).Take(&existing).Error; err == nil {
			continue
		}
		if err := db.Create(&entity.ResourceGrant{
			ID: grantID, ResourceKind: "dataset", ResourceID: kb.ID,
			GranteeType: entity.GranteeTypeUser, GranteeID: userID,
			Permission: entity.GrantPermissionCollaborate, GrantedBy: tenantID,
		}).Error; err != nil {
			t.Fatalf("insert chunk test grant on %s: %v", kb.ID, err)
		}
	}
}
