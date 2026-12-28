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

package dao

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

// TestBackfillResourceSharing verifies that a resource relying on the legacy
// team flag is recorded as published to its team, that no grant is written,
// that private resources are left alone, and that a second run changes nothing.
func TestBackfillResourceSharing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.Exec("CREATE TABLE knowledgebase (id TEXT PRIMARY KEY, tenant_id TEXT, user_id TEXT, created_by TEXT, permission TEXT)").Error; err != nil {
		t.Fatalf("create knowledgebase: %v", err)
	}
	if err := db.Exec("CREATE TABLE user_canvas (id TEXT PRIMARY KEY, tenant_id TEXT, user_id TEXT, permission TEXT)").Error; err != nil {
		t.Fatalf("create user_canvas: %v", err)
	}
	for _, row := range []map[string]interface{}{
		{"id": "kb-team", "tenant_id": "tenant-1", "user_id": "owner-1", "created_by": "", "permission": "team"},
		{"id": "kb-me", "tenant_id": "tenant-1", "user_id": "owner-1", "created_by": "", "permission": "me"},
	} {
		if err := db.Model(&entity.Knowledgebase{}).Create(row).Error; err != nil {
			t.Fatalf("insert legacy dataset: %v", err)
		}
	}
	for _, row := range []map[string]interface{}{
		{"id": "canvas-team", "tenant_id": "tenant-1", "user_id": "owner-1", "permission": "team"},
		{"id": "canvas-me", "tenant_id": "tenant-1", "user_id": "owner-1", "permission": "me"},
	} {
		if err := db.Model(&entity.UserCanvas{}).Create(row).Error; err != nil {
			t.Fatalf("insert legacy canvas: %v", err)
		}
	}
	if err := db.AutoMigrate(&entity.ResourceGrant{}, &entity.ResourcePublication{}); err != nil {
		t.Fatalf("create sharing tables: %v", err)
	}

	for run := 1; run <= 2; run++ {
		if err := backfillResourceSharing(context.Background(), db); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}

	type publicationKey struct{ Kind, ID, Tenant, Status, By string }
	var publications []entity.ResourcePublication
	if err := db.Order("resource_kind, resource_id").Find(&publications).Error; err != nil {
		t.Fatalf("read publications: %v", err)
	}
	got := make([]publicationKey, 0, len(publications))
	for _, publication := range publications {
		got = append(got, publicationKey{publication.ResourceKind, publication.ResourceID, publication.TenantID, publication.Status, publication.AppliedBy})
	}
	want := []publicationKey{
		{"canvas", "canvas-team", "tenant-1", entity.PublicationPublishedTeam, "owner-1"},
		{"dataset", "kb-team", "tenant-1", entity.PublicationPublishedTeam, "owner-1"},
	}
	if len(got) != len(want) {
		t.Fatalf("publications = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("publications[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	var grants int64
	if err := db.Model(&entity.ResourceGrant{}).Count(&grants).Error; err != nil {
		t.Fatalf("count grants: %v", err)
	}
	if grants != 0 {
		t.Fatalf("grants = %d, want none: a published resource is frozen for everyone but its creator", grants)
	}
}
