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

package sharing

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/publicteam"

	"gorm.io/gorm"
)

func userExists(ctx context.Context, db *gorm.DB, userID string) (bool, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.User{}).Where("id = ?", userID).Count(&count).Error
	return count > 0, err
}

func tenantExists(ctx context.Context, db *gorm.DB, tenantID string) (bool, error) {
	var count int64
	err := db.WithContext(ctx).Model(&entity.Tenant{}).Where("id = ?", tenantID).Count(&count).Error
	return count > 0, err
}

// compact drops empty and duplicate ids.
func compact(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func operationsOf(access permission.Access) []string {
	operations := make([]string, 0, len(access.Operations))
	for _, operation := range access.Operations {
		operations = append(operations, string(operation))
	}
	return operations
}

// view converts stored records to their API form and fills in the names of
// everyone who acted or receives access.
func (s *Service) view(ctx context.Context, publications []entity.ResourcePublication, grants []entity.ResourceGrant) (map[string]PublicationView, map[string]GrantView, error) {
	userIDs := make([]string, 0, 2*len(publications)+2*len(grants))
	tenantIDs := make([]string, 0, len(grants))
	for _, publication := range publications {
		userIDs = append(userIDs, publication.AppliedBy, publication.ApprovedBy)
	}
	for _, grant := range grants {
		userIDs = append(userIDs, grant.GrantedBy)
		if grant.GranteeType == entity.GranteeTypeUser {
			userIDs = append(userIDs, grant.GranteeID)
		} else {
			tenantIDs = append(tenantIDs, grant.GranteeID)
		}
	}
	users, err := s.userNames(ctx, compact(userIDs))
	if err != nil {
		return nil, nil, err
	}
	tenants, err := s.tenantNames(ctx, compact(tenantIDs))
	if err != nil {
		return nil, nil, err
	}
	byPublication := make(map[string]PublicationView, len(publications))
	for _, publication := range publications {
		byPublication[publication.ID] = PublicationView{
			ID: publication.ID, ResourceKind: publication.ResourceKind, ResourceID: publication.ResourceID,
			TenantID: publication.TenantID, Status: publication.Status, Scope: publication.Scope,
			AppliedBy: publication.AppliedBy, AppliedByName: users[publication.AppliedBy],
			ApprovedBy: publication.ApprovedBy, ApprovedByName: users[publication.ApprovedBy],
			Comment: publication.Comment, ReviewComment: publication.ReviewComment, UpdateDate: publication.UpdateDate,
		}
	}
	byGrant := make(map[string]GrantView, len(grants))
	for _, grant := range grants {
		name := tenants[grant.GranteeID]
		if grant.GranteeType == entity.GranteeTypeUser {
			name = users[grant.GranteeID]
		}
		byGrant[grant.ID] = GrantView{
			GranteeType: grant.GranteeType, GranteeID: grant.GranteeID, GranteeName: name,
			Permission: grant.Permission, GrantedBy: grant.GrantedBy, GrantedByName: users[grant.GrantedBy],
			UpdateDate: grant.UpdateDate,
		}
	}
	return byPublication, byGrant, nil
}

// Review reports the publication and the grants of one resource. Any user who
// can reach the resource may read it; grants are listed to managers only.
func (s *Service) Review(ctx context.Context, kind, id string) (*Review, error) {
	parsed, err := parseKind(kind)
	if err != nil {
		return nil, err
	}
	r, err := s.load(ctx, parsed, id)
	if err != nil {
		return nil, err
	}
	publication, err := s.publicationFor(ctx, r.ref)
	if err != nil {
		return nil, err
	}
	publications := []entity.ResourcePublication{}
	if publication != nil {
		publications = append(publications, *publication)
	}
	var grants []entity.ResourceGrant
	if r.manager {
		if err := s.db.WithContext(ctx).
			Where("resource_kind = ? AND resource_id = ?", string(parsed), r.ref.ID).
			Order("create_time ASC").Find(&grants).Error; err != nil {
			return nil, err
		}
	}
	publicationViews, grantViews, err := s.view(ctx, publications, grants)
	if err != nil {
		return nil, err
	}
	// 工单 F01: 每条具名授权是否可移交由后端判定（负责人 + 非在审 + activeEditor）。
	canTransfer := s.canTransferHeads(ctx, r, publication, grants)
	review := &Review{
		Kind: string(parsed), ID: r.ref.ID, Title: r.title, TenantID: r.tenantID, LegacyTeam: r.legacyTeam,
		Grants: []GrantView{}, Manager: r.manager,
		MyAccess: MyAccess{Source: string(r.access.Source), Operations: operationsOf(r.access)},
	}
	if publication != nil {
		view := publicationViews[publication.ID]
		review.Publication = &view
	}
	for _, grant := range grants {
		view := grantViews[grant.ID]
		view.CanTransfer = canTransfer[grant.GranteeID]
		review.Grants = append(review.Grants, view)
	}
	return review, nil
}

// Each submission has its own ID. A stale approval must never decide a
// replacement application, even if both have the same pending status.
func changePublication(tx *gorm.DB, p *entity.ResourcePublication, previousID, before string) error {
	result := tx.Model(&entity.ResourcePublication{}).
		Where("id = ? AND status = ?", previousID, before).
		Updates(map[string]any{
			"id": p.ID, "status": p.Status, "scope": p.Scope, "applied_by": p.AppliedBy,
			"approved_by": p.ApprovedBy, "comment": p.Comment, "review_comment": p.ReviewComment,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNothingToReview
	}
	return tx.Where("id = ?", p.ID).Take(p).Error
}

func publicAudience(p *entity.ResourcePublication) bool {
	return p.Scope == entity.PublicationScopePublic ||
		(p.Scope == entity.PublicationScopeTeam && p.TenantID == publicteam.TeamID)
}

// Apply files a publication application for a resource. Only the creator
// applies, and a resource that is already published or under review has to be
// withdrawn first. An application to the public team is reviewed by that
// team's owner or an administrator.
func (s *Service) Apply(ctx context.Context, kind, id, scope, comment string) (*PublicationView, error) {
	return datasetWrite(ctx, s, kind, id, func(locked *Service) (*PublicationView, error) {
		return locked.apply(ctx, kind, id, scope, comment)
	})
}

func (s *Service) apply(ctx context.Context, kind, id, scope, comment string) (*PublicationView, error) {
	parsed, err := parseKind(kind)
	if err != nil {
		return nil, err
	}
	if scope != entity.PublicationScopeTeam && scope != entity.PublicationScopeGlobal && scope != entity.PublicationScopePublic {
		return nil, fmt.Errorf("%w: unknown scope %q", ErrInvalidInput, scope)
	}
	comment, err = clipComment(comment)
	if err != nil {
		return nil, err
	}
	r, err := s.load(ctx, parsed, id)
	if err != nil {
		return nil, err
	}
	if r.access.Source != permission.AccessSourceOwner {
		return nil, ErrNotApplicant
	}
	publication, err := s.publicationFor(ctx, r.ref)
	if err != nil {
		return nil, err
	}
	if publication != nil && released(publication.Status) {
		return nil, ErrAlreadyReleased
	}
	// Older clients may still submit global. No new release can target all
	// signed-in users, or skip review through the public team's own scope.
	if scope == entity.PublicationScopeGlobal || r.tenantID == publicteam.TeamID {
		scope = entity.PublicationScopePublic
	}
	if scope == entity.PublicationScopePublic {
		teamID, err := s.publicTeam(ctx)
		if err != nil {
			return nil, err
		}
		if teamID == "" {
			return nil, ErrNoPublicTeam
		}
		var reviewers int64
		err = s.db.WithContext(ctx).Model(&entity.UserTenant{}).
			Joins("JOIN user u ON u.id = user_tenant.user_id AND u.is_active = ?", "1").
			Where("user_tenant.tenant_id = ? AND user_tenant.status = ? AND user_tenant.user_id <> ? AND user_tenant.role IN ?",
				teamID, string(entity.StatusValid), permission.UserIDFromContext(ctx), []string{string(permission.RoleAdmin), string(permission.RoleOwner)}).
			Count(&reviewers).Error
		if err != nil {
			return nil, err
		}
		if reviewers == 0 {
			return nil, ErrNoReviewer
		}
	}
	if publication == nil && r.legacyTeam && scope == entity.PublicationScopeTeam {
		return nil, ErrLegacyTeam
	}
	previousID := ""
	if publication != nil {
		previousID = publication.ID
		publication.ID = common.GenerateUUID()
	}
	if publication == nil {
		publication = &entity.ResourcePublication{
			ID: common.GenerateUUID(), ResourceKind: string(parsed), ResourceID: r.ref.ID, TenantID: r.tenantID,
		}
	}
	before := publication.Status
	applicant := permission.UserIDFromContext(ctx)
	publication.Status = entity.PublicationPendingTeam
	if scope == entity.PublicationScopePublic {
		publication.Status = entity.PublicationPendingPublic
	}
	publication.Scope = scope
	publication.AppliedBy = applicant
	publication.ApprovedBy = ""
	publication.Comment = comment
	publication.ReviewComment = ""
	// Only a non-public team's owner may publish directly to that team.
	if publication.Status == entity.PublicationPendingTeam && s.checker().CheckTenant(ctx, publication.TenantID, permission.TenantOwner) == nil {
		publication.Status = entity.PublicationPublishedTeam
		publication.ApprovedBy = applicant
	}
	db := s.db.WithContext(ctx)
	if previousID == "" {
		err = db.Create(publication).Error
	} else {
		err = changePublication(db, publication, previousID, before)
	}
	if err != nil {
		return nil, err
	}
	recordChange(ctx, "publication.apply", string(parsed), r.ref.ID, map[string]any{
		"scope": scope, "comment": comment, "status": publication.Status, "before": before,
	})
	return s.publicationView(ctx, publication)
}

// Withdraw takes a pending or live publication back to private. Only the
// creator withdraws. The team the resource belongs to loses any tenant grant
// with it: a private resource is not shared with its own team. A publication
// to the public team takes back the use it gave that team.
func (s *Service) Withdraw(ctx context.Context, kind, id string) (*PublicationView, error) {
	return datasetWrite(ctx, s, kind, id, func(locked *Service) (*PublicationView, error) {
		return locked.withdraw(ctx, kind, id)
	})
}

func (s *Service) withdraw(ctx context.Context, kind, id string) (*PublicationView, error) {
	parsed, err := parseKind(kind)
	if err != nil {
		return nil, err
	}
	r, err := s.load(ctx, parsed, id)
	if err != nil {
		return nil, err
	}
	if r.access.Source != permission.AccessSourceOwner {
		return nil, ErrNotApplicant
	}
	publication, err := s.publicationFor(ctx, r.ref)
	if err != nil {
		return nil, err
	}
	if publication == nil || !released(publication.Status) {
		return nil, ErrNotReleased
	}
	unshared := []string{r.tenantID}
	if publication.Scope == entity.PublicationScopePublic {
		publicTeam, err := s.publicTeam(ctx)
		if err != nil {
			return nil, err
		}
		unshared = append(unshared, publicTeam)
	}
	before := publication.Status
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		publication.Status = entity.PublicationPrivate
		publication.ApprovedBy = ""
		publication.ReviewComment = ""
		if err := changePublication(tx, publication, publication.ID, before); err != nil {
			return err
		}
		return tx.Where("resource_kind = ? AND resource_id = ? AND grantee_type = ? AND grantee_id IN ?",
			string(parsed), r.ref.ID, entity.GranteeTypeTenant, compact(unshared)).
			Delete(&entity.ResourceGrant{}).Error
	})
	if err != nil {
		return nil, err
	}
	recordChange(ctx, "publication.withdraw", string(parsed), r.ref.ID, map[string]any{
		"scope": publication.Scope, "before": before, "after": publication.Status,
	})
	return s.publicationView(ctx, publication)
}

// released reports whether a publication is pending or live.
func released(status string) bool {
	return entity.PublicationPending(status) || entity.PublicationLive(status)
}

// Decide approves or rejects a pending application. A team publication is
// decided by an administrator or the owner of the resource's team, a global
// one by its owner, one to the public team by that team's owner or an
// administrator; nobody decides their own application. An approval to the
// public team gives the team the use of the resource at once, and never the
// right to change it.
func (s *Service) Decide(ctx context.Context, publicationID string, approve bool, comment string) (*Publication, error) {
	comment, err := clipComment(comment)
	if err != nil {
		return nil, err
	}
	var publication entity.ResourcePublication
	if err := s.db.WithContext(ctx).Where("id = ?", strings.TrimSpace(publicationID)).Take(&publication).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNothingToReview
		}
		return nil, err
	}
	kind, err := parseKind(publication.ResourceKind)
	if err != nil {
		return nil, err
	}
	// Asked first: an application that was decided or withdrawn is nobody's to
	// decide. Loading the resource before it answered a withdrawn one with
	// "permission denied", since a withdrawn resource is private again.
	if !entity.PublicationPending(publication.Status) {
		return nil, ErrNothingToReview
	}
	if _, err := s.load(ctx, kind, publication.ResourceID); err != nil {
		return nil, err
	}
	// The applicant is told the rule they ran into; mayDecide would fold them
	// in with everyone else who is no reviewer.
	if permission.UserIDFromContext(ctx) == publication.AppliedBy {
		return nil, ErrSelfApproval
	}
	if !s.mayDecide(ctx, publication) {
		return nil, ErrNotApprover
	}
	before := publication.Status
	switch {
	case !approve:
		publication.Status = entity.PublicationRejected
	case publication.Scope == entity.PublicationScopeGlobal:
		return nil, ErrLegacyApproval
	case publicAudience(&publication):
		publication.Scope = entity.PublicationScopePublic
		publication.Status = entity.PublicationPublishedPublic
	default:
		publication.Status = entity.PublicationPublishedTeam
	}
	publication.ApprovedBy = permission.UserIDFromContext(ctx)
	publication.ReviewComment = comment
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := changePublication(tx, &publication, publication.ID, before); err != nil {
			return err
		}
		if publication.Status != entity.PublicationPublishedPublic {
			return nil
		}
		return shareForUse(ctx, tx, &publication)
	})
	if err != nil {
		return nil, err
	}
	recordChange(ctx, "publication.decide", publication.ResourceKind, publication.ResourceID, map[string]any{
		"approve": approve, "scope": publication.Scope, "comment": comment, "applicant": publication.AppliedBy,
		"before": before, "after": publication.Status,
	})
	return s.publication(ctx, publication)
}

// shareForUse gives the public team the use of an approved publication. The
// level is "use" whatever an earlier grant said, and the grant stays with the
// publication: withdrawing the publication takes it back.
func shareForUse(ctx context.Context, tx *gorm.DB, publication *entity.ResourcePublication) error {
	exists, err := publicteam.Exists(ctx, tx)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNoPublicTeam
	}
	var grant entity.ResourceGrant
	err = tx.Where("resource_kind = ? AND resource_id = ? AND grantee_type = ? AND grantee_id = ?",
		publication.ResourceKind, publication.ResourceID, entity.GranteeTypeTenant, publicteam.TeamID).
		Take(&grant).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		grant = entity.ResourceGrant{
			ID: common.GenerateUUID(), ResourceKind: publication.ResourceKind, ResourceID: publication.ResourceID,
			GranteeType: entity.GranteeTypeTenant, GranteeID: publicteam.TeamID,
		}
	case err != nil:
		return err
	}
	grant.Permission = entity.GrantPermissionUse
	grant.GrantedBy = permission.UserIDFromContext(ctx)
	return tx.Save(&grant).Error
}

// mayDecide reports whether the caller decides this application. An
// administrator decides a team publication, the owner alone a global one, and
// the owner or an administrator of the public team what was submitted to it.
func (s *Service) mayDecide(ctx context.Context, publication entity.ResourcePublication) bool {
	userID := permission.UserIDFromContext(ctx)
	if userID == "" || userID == publication.AppliedBy {
		return false
	}
	teamID, requirement := publication.TenantID, permission.TenantAdmin
	switch publication.Scope {
	case entity.PublicationScopeGlobal:
		requirement = permission.TenantOwner
	case entity.PublicationScopePublic:
		teamID, _ = s.publicTeam(ctx)
	}
	return s.checker().CheckTenant(ctx, teamID, requirement) == nil
}

// publicTeam is the team the administrator maintains for everyone, or ""
// where there is none.
func (s *Service) publicTeam(ctx context.Context) (string, error) {
	exists, err := publicteam.Exists(ctx, s.db)
	switch {
	case err != nil || !exists:
		return "", err
	}
	return publicteam.TeamID, nil
}

// releasedToPublic reports whether the resource has a publication to the
// public team that is pending or live.
func (s *Service) releasedToPublic(ctx context.Context, ref permission.ResourceRef) (bool, error) {
	publication, err := s.publicationFor(ctx, ref)
	if err != nil || publication == nil {
		return false, err
	}
	return publication.Scope == entity.PublicationScopePublic && released(publication.Status), nil
}

// refusePublicTeamGrant is why a grant cannot name the public team by hand:
// nothing for any other team, ErrPublicationGrant while a publication to the
// public team is pending or live, and ErrPublicTeamGrant otherwise.
func (s *Service) refusePublicTeamGrant(ctx context.Context, ref permission.ResourceRef, teamID string) error {
	publicTeam, err := s.publicTeam(ctx)
	if err != nil || teamID != publicTeam {
		return err
	}
	released, err := s.releasedToPublic(ctx, ref)
	if err != nil {
		return err
	}
	if released {
		return ErrPublicationGrant
	}
	return ErrPublicTeamGrant
}

// SetGrant gives a user, or a whole team other than the resource's own, an
// access level on the resource. Granting again replaces the level. The public
// team is never granted by hand: a publication to it decides its access.
func (s *Service) SetGrant(ctx context.Context, kind, id, granteeType, granteeID, level string) (*Review, error) {
	return datasetWrite(ctx, s, kind, id, func(locked *Service) (*Review, error) {
		return locked.setGrant(ctx, kind, id, granteeType, granteeID, level)
	})
}

func (s *Service) setGrant(ctx context.Context, kind, id, granteeType, granteeID, level string) (*Review, error) {
	parsed, err := parseKind(kind)
	if err != nil {
		return nil, err
	}
	granteeID = strings.TrimSpace(granteeID)
	collaboration := parsed == permission.ResourceKindDataset && granteeType == entity.GranteeTypeUser && level == entity.GrantPermissionCollaborate
	if (!entity.ValidGrantPermission(level) && !collaboration) || granteeID == "" {
		return nil, fmt.Errorf("%w: permission must be view, use or edit", ErrInvalidInput)
	}
	r, err := s.load(ctx, parsed, id)
	if err != nil {
		return nil, err
	}
	if !r.manager {
		return nil, ErrNotManager
	}
	if collaboration {
		if err := s.activeEditor(ctx, r.tenantID, granteeID); err != nil {
			return nil, err
		}
	}
	if parsed == permission.ResourceKindDataset && level == entity.GrantPermissionEdit {
		return nil, ErrFrozenGrant
	}
	switch granteeType {
	case entity.GranteeTypeUser:
		if granteeID == permission.UserIDFromContext(ctx) {
			return nil, ErrSelfGrant
		}
		if exists, err := userExists(ctx, s.db, granteeID); err != nil || !exists {
			return nil, firstError(err, ErrUnknownGrantee)
		}
	case entity.GranteeTypeTenant:
		if granteeID == r.tenantID {
			return nil, ErrOwnTeamGrant
		}
		if exists, err := tenantExists(ctx, s.db, granteeID); err != nil || !exists {
			return nil, firstError(err, ErrUnknownGrantee)
		}
		if err := s.refusePublicTeamGrant(ctx, r.ref, granteeID); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%w: grantee type must be user or tenant", ErrInvalidInput)
	}

	var grant entity.ResourceGrant
	err = s.db.WithContext(ctx).
		Where("resource_kind = ? AND resource_id = ? AND grantee_type = ? AND grantee_id = ?",
			string(parsed), r.ref.ID, granteeType, granteeID).
		Take(&grant).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		grant = entity.ResourceGrant{
			ID: common.GenerateUUID(), ResourceKind: string(parsed), ResourceID: r.ref.ID,
			GranteeType: granteeType, GranteeID: granteeID,
		}
	case err != nil:
		return nil, err
	}
	previous := grant.Permission
	grant.Permission = level
	grant.GrantedBy = permission.UserIDFromContext(ctx)
	if err := s.db.WithContext(ctx).Save(&grant).Error; err != nil {
		return nil, err
	}
	recordChange(ctx, "grant.set", string(parsed), r.ref.ID, map[string]any{
		"grantee_type": granteeType, "grantee_id": granteeID, "before": previous, "after": level,
	})
	return s.Review(ctx, kind, id)
}

// RevokeGrant removes one grant.
func (s *Service) RevokeGrant(ctx context.Context, kind, id, granteeType, granteeID string) (*Review, error) {
	return datasetWrite(ctx, s, kind, id, func(locked *Service) (*Review, error) {
		return locked.revokeGrant(ctx, kind, id, granteeType, granteeID)
	})
}

func (s *Service) revokeGrant(ctx context.Context, kind, id, granteeType, granteeID string) (*Review, error) {
	parsed, err := parseKind(kind)
	if err != nil {
		return nil, err
	}
	r, err := s.load(ctx, parsed, id)
	if err != nil {
		return nil, err
	}
	if !r.manager {
		return nil, ErrNotManager
	}
	granteeType, granteeID = strings.TrimSpace(granteeType), strings.TrimSpace(granteeID)
	if granteeType == entity.GranteeTypeTenant {
		// The grant an approved publication gave the public team goes only when
		// the publication is withdrawn.
		publicTeam, err := s.publicTeam(ctx)
		if err != nil {
			return nil, err
		}
		if granteeID == publicTeam {
			released, err := s.releasedToPublic(ctx, r.ref)
			if err != nil {
				return nil, err
			}
			if released {
				return nil, ErrPublicationGrant
			}
		}
	}
	var revoked entity.ResourceGrant
	if err := s.db.WithContext(ctx).
		Where("resource_kind = ? AND resource_id = ? AND grantee_type = ? AND grantee_id = ?",
			string(parsed), r.ref.ID, granteeType, granteeID).
		Take(&revoked).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Delete(&revoked).Error; err != nil {
		return nil, err
	}
	recordChange(ctx, "grant.revoke", string(parsed), r.ref.ID, map[string]any{
		"grantee_type": granteeType, "grantee_id": granteeID, "before": revoked.Permission,
	})
	return s.Review(ctx, kind, id)
}

// Pending lists the applications waiting for the caller's decision. An
// administrator decides team publications, an owner decides those and global
// ones, the owner or an administrator of the public team decides what was
// submitted to it, and nobody is shown their own.
func (s *Service) Pending(ctx context.Context, scope string) ([]Publication, error) {
	switch scope {
	case "", entity.PublicationScopeTeam, entity.PublicationScopeGlobal, entity.PublicationScopePublic:
	default:
		return nil, fmt.Errorf("%w: unknown scope %q", ErrInvalidInput, scope)
	}
	var publications []entity.ResourcePublication
	if scope != entity.PublicationScopePublic {
		decided, err := s.pendingInTeams(ctx, scope)
		if err != nil {
			return nil, err
		}
		publications = decided
	}
	if scope == "" || scope == entity.PublicationScopePublic {
		toPublic, err := s.pendingInPublicTeam(ctx)
		if err != nil {
			return nil, err
		}
		publications = append(publications, toPublic...)
	}
	// Newest first, across both inboxes.
	sort.SliceStable(publications, func(i, j int) bool {
		return updateTimeOf(publications[i]) > updateTimeOf(publications[j])
	})
	return s.publications(ctx, publications)
}

// pendingInTeams lists what waits for the caller's decision in the teams of
// the resources: team publications for an owner or an administrator, global
// ones for an owner.
func (s *Service) pendingInTeams(ctx context.Context, scope string) ([]entity.ResourcePublication, error) {
	userID := permission.UserIDFromContext(ctx)
	const table = "resource_publication"
	decides := "((" + table + ".status = ? AND ut.role IN (?, ?)) OR (" + table + ".status = ? AND ut.role = ?))"
	args := []interface{}{
		entity.PublicationPendingTeam, string(permission.RoleAdmin), string(permission.RoleOwner),
		entity.PublicationPendingGlobal, string(permission.RoleOwner),
	}
	switch scope {
	case entity.PublicationScopeTeam:
		decides = table + ".status = ? AND ut.role IN (?, ?)"
		args = args[:3]
	case entity.PublicationScopeGlobal:
		decides = table + ".status = ? AND ut.role = ?"
		args = []interface{}{entity.PublicationPendingGlobal, string(permission.RoleOwner)}
	}
	var publications []entity.ResourcePublication
	err := s.db.WithContext(ctx).Model(&entity.ResourcePublication{}).
		Joins("JOIN user_tenant ut ON ut.tenant_id = "+table+".tenant_id AND ut.user_id = ? AND ut.status = ?", userID, string(entity.StatusValid)).
		Where(decides, args...).
		Where(table+".applied_by <> ?", userID).
		Order(table + ".update_time DESC").
		Find(&publications).Error
	return publications, err
}

// pendingInPublicTeam lists what was submitted to the public team and waits for
// the caller's decision: nothing to someone who neither owns nor administers
// that team.
func (s *Service) pendingInPublicTeam(ctx context.Context) ([]entity.ResourcePublication, error) {
	publicTeam, err := s.publicTeam(ctx)
	if err != nil || publicTeam == "" {
		return nil, err
	}
	userID := permission.UserIDFromContext(ctx)
	admin, err := permission.TeamAdmin(ctx, s.db, userID, publicTeam)
	if err != nil || !admin {
		return nil, err
	}
	var publications []entity.ResourcePublication
	err = s.db.WithContext(ctx).Model(&entity.ResourcePublication{}).
		Where("status = ? AND applied_by <> ?", entity.PublicationPendingPublic, userID).
		Order("update_time DESC").
		Find(&publications).Error
	return publications, err
}

func updateTimeOf(publication entity.ResourcePublication) int64 {
	if publication.UpdateTime == nil {
		return 0
	}
	return *publication.UpdateTime
}

// Mine lists the caller's own applications.
func (s *Service) Mine(ctx context.Context) ([]Publication, error) {
	var publications []entity.ResourcePublication
	if err := s.db.WithContext(ctx).Model(&entity.ResourcePublication{}).
		Where("applied_by = ?", permission.UserIDFromContext(ctx)).
		Order("update_time DESC").Find(&publications).Error; err != nil {
		return nil, err
	}
	return s.publications(ctx, publications)
}

func (s *Service) publicationView(ctx context.Context, publication *entity.ResourcePublication) (*PublicationView, error) {
	views, _, err := s.view(ctx, []entity.ResourcePublication{*publication}, nil)
	if err != nil {
		return nil, err
	}
	view := views[publication.ID]
	return &view, nil
}

// publication and publications attach the resource titles and actor names.
func (s *Service) publication(ctx context.Context, record entity.ResourcePublication) (*Publication, error) {
	items, err := s.publications(ctx, []entity.ResourcePublication{record})
	if err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (s *Service) publications(ctx context.Context, records []entity.ResourcePublication) ([]Publication, error) {
	if records == nil {
		records = []entity.ResourcePublication{}
	}
	titles, err := s.titlesFor(ctx, records)
	if err != nil {
		return nil, err
	}
	views, _, err := s.view(ctx, records, nil)
	if err != nil {
		return nil, err
	}
	items := make([]Publication, 0, len(records))
	for _, record := range records {
		items = append(items, Publication{PublicationView: views[record.ID], ResourceTitle: titles[record.ResourceKind+"/"+record.ResourceID]})
	}
	return items, nil
}

// titlesFor loads the titles of the resources the publications are about.
func (s *Service) titlesFor(ctx context.Context, records []entity.ResourcePublication) (map[string]string, error) {
	titles := make(map[string]string, len(records))
	idsByKind := make(map[permission.ResourceKind][]string)
	for _, record := range records {
		kind := permission.ResourceKind(record.ResourceKind)
		if permission.IsSharingKind(kind) {
			idsByKind[kind] = append(idsByKind[kind], record.ResourceID)
		}
	}
	for kind, ids := range idsByKind {
		var rows []struct {
			ID    string
			Title string
		}
		query := s.db.WithContext(ctx).Model(resourceModel(kind)).
			Select("id, " + resourceTitleColumn(kind) + " AS title")
		if err := query.Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			titles[string(kind)+"/"+row.ID] = row.Title
		}
	}
	return titles, nil
}

// PublicationStatuses returns the publication status of every listed resource
// that has a publication record. A database without the publication table
// (a test fixture) reports no records.
func PublicationStatuses(ctx context.Context, db *gorm.DB, kind permission.ResourceKind, ids []string) (map[string]string, error) {
	statuses := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return statuses, nil
	}
	if !db.Migrator().HasTable(&entity.ResourcePublication{}) {
		return statuses, nil
	}
	var rows []struct {
		ResourceID string
		Status     string
	}
	if err := db.WithContext(ctx).Model(&entity.ResourcePublication{}).
		Select("resource_id, status").
		Where("resource_kind = ? AND resource_id IN ?", string(kind), ids).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		statuses[row.ResourceID] = row.Status
	}
	return statuses, nil
}

// AudienceOf is the visibility a publication gives its resource, in the
// me / team terms the resource rows use. A resource that is not published is
// private as far as its publication goes, and so is one published to the
// public team: that team reaches it through its grant.
func AudienceOf(status string) string {
	switch status {
	case entity.PublicationPublishedTeam, entity.PublicationPublishedGlobal:
		return string(entity.TenantPermissionTeam)
	}
	return string(entity.TenantPermissionMe)
}

func firstError(err error, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

// recordChange writes an authorization event: what changed, on which resource,
// the state before and after, and who did it.
func recordChange(ctx context.Context, operation, kind, id string, detail map[string]any) {
	audit.Record(audit.Event{
		Category:     audit.CategoryAuthorization,
		Operation:    operation,
		UserID:       permission.UserIDFromContext(ctx),
		TenantID:     permission.TenantIDFromContext(ctx),
		ResourceKind: kind,
		ResourceID:   id,
		Detail:       audit.DetailOf(detail),
	})
}

// clipComment trims a free-text note and bounds it to its column.
func clipComment(comment string) (string, error) {
	comment = strings.TrimSpace(comment)
	if len(comment) > 255 {
		return "", fmt.Errorf("%w: comment is limited to 255 bytes", ErrInvalidInput)
	}
	return comment, nil
}
