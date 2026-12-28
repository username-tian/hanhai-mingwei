//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package permission

import (
	"context"
	"sync"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/publicteam"

	"gorm.io/gorm"
)

var sharingTablesPresent sync.Map

// sharingFacts are the grant rows and the publication record of one resource.
type sharingFacts struct {
	grants      []Grant
	publication *Publication
}

// sharingTablesPresent remembers per database handle whether the sharing
// tables exist. The server creates them at startup; a database that has not
// created them yet (a test fixture that migrates only its own tables) simply
// has no sharing relationships, which denies rather than grants access.
func (s *databaseSource) sharingTablesPresent() bool {
	if cached, ok := sharingTablesPresent.Load(s.db); ok {
		return cached.(bool)
	}
	present := s.db.Migrator().HasTable(&entity.ResourceGrant{}) && s.db.Migrator().HasTable(&entity.ResourcePublication{})
	sharingTablesPresent.Store(s.db, present)
	return present
}

func (s *databaseSource) loadSharing(ctx context.Context, refs []ResourceRef) (map[ResourceRef]sharingFacts, error) {
	facts := make(map[ResourceRef]sharingFacts)
	if !s.sharingTablesPresent() {
		return facts, nil
	}
	idsByKind := make(map[ResourceKind][]string)
	for _, ref := range uniqueRefs(refs) {
		if IsSharingKind(ref.Kind) {
			idsByKind[ref.Kind] = append(idsByKind[ref.Kind], ref.ID)
			facts[ref] = sharingFacts{}
		}
	}
	if len(facts) == 0 {
		return facts, nil
	}
	for kind, ids := range idsByKind {
		var grants []entity.ResourceGrant
		if err := s.db.WithContext(ctx).
			Where("resource_kind = ? AND resource_id IN ?", string(kind), ids).
			Order("create_time ASC").
			Find(&grants).Error; err != nil {
			return nil, err
		}
		for _, grant := range grants {
			ref := ResourceRef{Kind: kind, ID: grant.ResourceID}
			fact := facts[ref]
			fact.grants = append(fact.grants, Grant{GranteeType: grant.GranteeType, GranteeID: grant.GranteeID, Permission: grant.Permission})
			facts[ref] = fact
		}
		var publications []entity.ResourcePublication
		if err := s.db.WithContext(ctx).
			Where("resource_kind = ? AND resource_id IN ?", string(kind), ids).
			Find(&publications).Error; err != nil {
			return nil, err
		}
		for _, publication := range publications {
			ref := ResourceRef{Kind: kind, ID: publication.ResourceID}
			fact := facts[ref]
			fact.publication = &Publication{Status: publication.Status, Scope: publication.Scope}
			facts[ref] = fact
		}
	}
	return facts, nil
}

// applyDatasetSharingScope adds the dataset list predicate to query. It is the
// SQL form of resolveGrantedAccess, in the same order, plus one legacy clause:
// a dataset that still relies on the old team flag (it has no publication
// record) stays visible to its team exactly as before. The startup backfill
// gives every such dataset a publication record, after which the legacy
// clause no longer matches anything.
func applyDatasetSharingScope(ctx context.Context, source *databaseSource, userID string, query *gorm.DB) *gorm.DB {
	valid := string(entity.StatusValid)
	memberRoles := []string{string(RoleOwner), string(RoleAdmin), string(RoleNormal)}
	owner := "(TRIM(knowledgebase.user_id) = ? OR (NULLIF(TRIM(knowledgebase.user_id), '') IS NULL AND TRIM(knowledgebase.created_by) = ?))"
	member := func() *gorm.DB {
		return source.db.WithContext(ctx).Model(&entity.UserTenant{}).Select("1").
			Where("user_tenant.tenant_id = knowledgebase.tenant_id AND user_tenant.user_id = ? AND user_tenant.status = ? AND user_tenant.role IN ?", userID, valid, memberRoles)
	}
	if !source.sharingTablesPresent() {
		return query.
			Where("knowledgebase.status = ?", valid).
			Where("("+owner+" OR (knowledgebase.permission = ? AND EXISTS (?)))", userID, userID, string(entity.TenantPermissionTeam), member())
	}

	db := func() *gorm.DB { return source.db.WithContext(ctx) }
	adminRoles := []string{string(RoleOwner), string(RoleAdmin)}
	kind := string(ResourceKindDataset)

	admin := db().Model(&entity.UserTenant{}).Select("1").
		Where("user_tenant.tenant_id = knowledgebase.tenant_id AND user_tenant.user_id = ? AND user_tenant.status = ? AND user_tenant.role IN ?", userID, valid, adminRoles)
	userGrant := db().Raw("SELECT 1 FROM resource_grant WHERE resource_grant.resource_kind = ? AND resource_grant.resource_id = knowledgebase.id AND resource_grant.grantee_type = ? AND resource_grant.grantee_id = ? AND (resource_grant.permission <> ? OR EXISTS (?))",
		kind, entity.GranteeTypeUser, userID, entity.GrantPermissionCollaborate, member())
	tenantGrant := db().Raw("SELECT 1 FROM resource_grant g JOIN user_tenant ut ON ut.tenant_id = g.grantee_id AND ut.user_id = ? AND ut.status = ? AND ut.role IN ? WHERE g.resource_kind = ? AND g.resource_id = knowledgebase.id AND g.grantee_type = ?",
		userID, valid, memberRoles, kind, entity.GranteeTypeTenant)
	published := db().Raw("SELECT 1 FROM resource_publication p WHERE p.resource_kind = ? AND p.resource_id = knowledgebase.id AND (p.status = ? OR (p.status = ? AND EXISTS (SELECT 1 FROM user_tenant ut WHERE ut.tenant_id = knowledgebase.tenant_id AND ut.user_id = ? AND ut.status = ? AND ut.role IN ?)))",
		kind, entity.PublicationPublishedGlobal, entity.PublicationPublishedTeam, userID, valid, memberRoles)
	legacyTeam := "knowledgebase.permission = ? AND NOT EXISTS (SELECT 1 FROM resource_publication p WHERE p.resource_kind = '" + kind + "' AND p.resource_id = knowledgebase.id) AND EXISTS (?)"

	// Match resolveGrantedAccess for source-team and public-team reviews.
	managed := db().Raw("SELECT 1 FROM resource_publication p WHERE p.resource_kind = ? AND p.resource_id = knowledgebase.id AND p.status IN ?",
		kind, []string{entity.PublicationPendingTeam, entity.PublicationPublishedTeam, entity.PublicationPendingGlobal, entity.PublicationPublishedGlobal})
	reviewer := db().Raw("SELECT 1 FROM resource_publication p JOIN user_tenant ut ON ut.tenant_id = ? AND ut.user_id = ? AND ut.status = ? AND ut.role IN ? WHERE p.resource_kind = ? AND p.resource_id = knowledgebase.id AND p.status = ?",
		publicteam.TeamID, userID, valid, adminRoles, kind, entity.PublicationPendingPublic)

	return query.
		Where("knowledgebase.status = ?", valid).
		Where("("+owner+" OR (EXISTS (?) AND EXISTS (?)) OR EXISTS (?) OR EXISTS (?) OR EXISTS (?) OR EXISTS (?) OR ("+legacyTeam+"))",
			userID, userID, admin, managed, reviewer, userGrant, tenantGrant, published, string(entity.TenantPermissionTeam), member())
}

// attachSharing loads the sharing facts for the governed resources and folds
// them into the Resource values in place.
//
//   - A resource with a publication record is VisibilityGranted: the grant
//     table and the publication record fully describe its audience, and the
//     legacy team flag on its row no longer matters.
//   - A private resource that carries grants is VisibilityGranted too, with
//     an implicit private publication, so those grants take effect.
//   - A resource without any record keeps the visibility its row implies.
//
// Documents inherit everything from their dataset.
func (s *databaseSource) attachSharing(ctx context.Context, resources []Resource, datasetIDByDocument map[string]string) error {
	targets := make([]ResourceRef, 0, len(resources))
	for _, resource := range resources {
		if IsSharingKind(resource.Ref.Kind) {
			targets = append(targets, resource.Ref)
		}
		if resource.Ref.Kind == ResourceKindDocument {
			if datasetID := datasetIDByDocument[resource.Ref.ID]; datasetID != "" {
				targets = append(targets, ResourceRef{Kind: ResourceKindDataset, ID: datasetID})
			}
		}
	}
	facts, err := s.loadSharing(ctx, targets)
	if err != nil {
		return err
	}
	datasets := make(map[string]Resource)
	for i := range resources {
		resource := &resources[i]
		if !IsSharingKind(resource.Ref.Kind) {
			continue
		}
		fact := facts[resource.Ref]
		resource.Grants = fact.grants
		switch {
		case fact.publication != nil:
			resource.Publication = fact.publication
			resource.Visibility = VisibilityGranted
		case len(fact.grants) > 0 && resource.Ref.Kind == ResourceKindDataset && resource.Visibility == VisibilityTenant:
			resource.Publication = &Publication{Status: entity.PublicationPublishedTeam, Scope: entity.PublicationScopeTeam}
			resource.Visibility = VisibilityGranted
		case len(fact.grants) > 0 && resource.Visibility == VisibilityPrivate:
			resource.Publication = &Publication{Status: entity.PublicationPrivate}
			resource.Visibility = VisibilityGranted
		}
		if resource.Ref.Kind == ResourceKindDataset {
			datasets[resource.Ref.ID] = *resource
		}
	}
	for i := range resources {
		resource := &resources[i]
		if resource.Ref.Kind != ResourceKindDocument {
			continue
		}
		dataset, ok := datasets[datasetIDByDocument[resource.Ref.ID]]
		if !ok || dataset.Visibility != VisibilityGranted {
			continue
		}
		// Earlier uploads may name a former editor. Maintenance follows the
		// dataset, while CreatedBy still identifies the uploader.
		resource.OwnerUserID = dataset.OwnerUserID
		resource.Visibility = VisibilityGranted
		resource.Grants = dataset.Grants
		resource.Publication = dataset.Publication
	}
	return nil
}
