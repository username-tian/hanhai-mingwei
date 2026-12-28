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
	"fmt"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"

	"gorm.io/gorm"
)

// legacyTeamResource is one dataset or canvas that still relies on the old
// permission = "team" flag and has no publication record yet.
type legacyTeamResource struct {
	ID       string
	TenantID string
	OwnerID  string
}

// backfillResourceSharing moves the resources that predate the sharing model
// onto it. A resource that used the old team flag is recorded as published to
// its team, so every member who used to see it still does. No grant is written:
// a published resource is frozen for everyone but its creator, which is the
// rule the sharing model applies to a release, old or new.
//
// The step is idempotent and cheap once done: it selects only resources that
// still lack a publication record, and it runs at every startup because the
// tables it writes are created by AutoMigrate rather than by a versioned step.
func backfillResourceSharing(ctx context.Context, db *gorm.DB) error {
	// A row without a tenant belongs to its owner's tenant, as the permission
	// facts loader concludes. user_canvas has no created_by column.
	tenant := "COALESCE(NULLIF(TRIM(tenant_id), ''), NULLIF(TRIM(user_id), ''))"
	sources := []struct {
		kind   permission.ResourceKind
		table  string
		tenant string
		owner  string
	}{
		{permission.ResourceKindDataset, "knowledgebase", tenant, "COALESCE(NULLIF(TRIM(created_by), ''), NULLIF(TRIM(user_id), ''))"},
		{permission.ResourceKindCanvas, "user_canvas", tenant, "NULLIF(TRIM(user_id), '')"},
	}
	for _, source := range sources {
		if err := backfillSharingKind(ctx, db, source.kind, source.table, source.tenant, source.owner); err != nil {
			return err
		}
	}
	return nil
}

func backfillSharingKind(ctx context.Context, db *gorm.DB, kind permission.ResourceKind, table, tenantExpr, ownerExpr string) error {
	kindValue := string(kind)
	var rows []legacyTeamResource
	err := db.WithContext(ctx).Raw("SELECT t.id AS id, "+tenantExpr+" AS tenant_id, "+ownerExpr+" AS owner_id FROM "+table+" t "+
		"WHERE t.permission = ? AND t.id NOT IN (SELECT p.resource_id FROM resource_publication p WHERE p.resource_kind = ?)",
		string(entity.TenantPermissionTeam), kindValue).
		Scan(&rows).Error
	if err != nil {
		return fmt.Errorf("list %s resources pending sharing backfill: %w", table, err)
	}
	for _, row := range rows {
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			publication := &entity.ResourcePublication{
				ID:           modelMigrationNewID(),
				ResourceKind: kindValue,
				ResourceID:   row.ID,
				TenantID:     row.TenantID,
				Status:       entity.PublicationPublishedTeam,
				Scope:        entity.PublicationScopeTeam,
				AppliedBy:    row.OwnerID,
				ApprovedBy:   row.OwnerID,
			}
			return tx.Where("resource_kind = ? AND resource_id = ?", kindValue, row.ID).FirstOrCreate(publication).Error
		})
		if err != nil {
			return fmt.Errorf("backfill sharing for %s %s: %w", table, row.ID, err)
		}
	}
	return nil
}
