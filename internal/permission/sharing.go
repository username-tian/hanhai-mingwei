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
	"errors"
	"slices"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/publicteam"
)

// This file is the single decision entry for resources governed by grants and
// publications. Every "can this user do this to that resource" question for
// those kinds is answered here, in this fixed order:
//
//	creator → tenant administrator → direct user grant → tenant grant →
//	published scope → denied
//
// Review freezes the submitted content. Only the dataset creator maintains
// team and public datasets, including their documents and legacy grants.
//
// List filtering compiles the same order into SQL (applyDatasetSharingScope),
// so a resource can never be visible in a list yet rejected when opened.

// grantLevelOperations maps an access level to the operations it allows. The
// caller intersects the result with what the resource kind supports.
func grantLevelOperations(level string) []Operation {
	switch level {
	case entity.GrantPermissionEdit, entity.GrantPermissionCollaborate:
		return []Operation{OperationRead, OperationUse, OperationRun, OperationCreate, OperationUpdate, OperationDeleteContent}
	case entity.GrantPermissionUse:
		return []Operation{OperationRead, OperationUse, OperationRun}
	case entity.GrantPermissionView:
		return []Operation{OperationRead}
	}
	return nil
}

// publicationOperations is what a released resource grants its audience:
// members of the audience can read and use it, never change it.
func publicationOperations() []Operation {
	return []Operation{OperationRead, OperationUse, OperationRun}
}

func datasetContent(resource Resource) bool {
	return resource.Ref.Kind == ResourceKindDataset || resource.Ref.Kind == ResourceKindDocument
}

// The creator may maintain an approved dataset. Historical global releases
// retain their original freeze until withdrawn.
func publicationLocksContent(resource Resource) bool {
	p := resource.Publication
	if p == nil {
		return false
	}
	if entity.PublicationPending(p.Status) {
		return true
	}
	if datasetContent(resource) && p.Status == entity.PublicationPublishedTeam {
		return false
	}
	return entity.PublicationLive(p.Status) && p.Status != entity.PublicationPublishedPublic
}

// releasedResourceOperations is what the creator keeps on a frozen resource:
// reading, using, and managing its sharing (withdraw, re-apply).
func releasedResourceOperations(resource Resource) []Operation {
	return intersectOperations(resource.OwnerOperations, []Operation{OperationRead, OperationUse, OperationRun, OperationShare})
}

// tenantAdministratorOperations is what a tenant owner or admin can do to a
// resource of their tenant. Deleting the resource and re-sharing it stay with
// the creator and with explicit grants.
func tenantAdministratorOperations(owner []Operation) []Operation {
	return intersectOperations(owner, []Operation{OperationRead, OperationUse, OperationRun, OperationCreate, OperationUpdate, OperationDeleteContent})
}

func intersectOperations(candidates, allowed []Operation) []Operation {
	out := make([]Operation, 0, len(candidates))
	for _, operation := range candidates {
		if slices.Contains(allowed, operation) && !slices.Contains(out, operation) {
			out = append(out, operation)
		}
	}
	return out
}

// bestGrantLevel returns the highest level the user holds on the resource
// through direct grants and through grants to tenants they belong to.
func (e *evaluation) bestGrantLevel(ctx context.Context, userID string, resource Resource) (string, error) {
	rank := func(level string) int {
		switch level {
		case entity.GrantPermissionCollaborate:
			return 4
		case entity.GrantPermissionEdit:
			return 3
		case entity.GrantPermissionUse:
			return 2
		case entity.GrantPermissionView:
			return 1
		}
		return 0
	}
	best := ""
	for _, grant := range resource.Grants {
		if grant.Permission == entity.GrantPermissionCollaborate {
			if !datasetContent(resource) || grant.GranteeType != entity.GranteeTypeUser || grant.GranteeID != userID {
				continue
			}
			if err := e.checkTenantForUser(ctx, userID, resource.TenantID, TenantMember); err != nil {
				if errors.Is(err, ErrMembershipNotFound) {
					continue
				}
				return "", err
			}
		}
		switch grant.GranteeType {
		case entity.GranteeTypeUser:
			if grant.GranteeID != userID {
				continue
			}
		case entity.GranteeTypeTenant:
			if err := e.checkTenantForUser(ctx, userID, grant.GranteeID, TenantMember); err != nil {
				if errors.Is(err, ErrMembershipNotFound) {
					continue
				}
				return "", err
			}
		default:
			continue
		}
		if rank(grant.Permission) > rank(best) {
			best = grant.Permission
		}
	}
	return best, nil
}

// resolveGrantedAccess is the one place that decides access for a resource
// governed by grants and publications.
func (e *evaluation) resolveGrantedAccess(ctx context.Context, userID string, resource Resource) (Access, error) {
	// A review or a grant is not a transfer of dataset ownership. Source
	// admins do not acquire personal datasets or public-team membership.
	p := resource.Publication
	active := p != nil && (entity.PublicationPending(p.Status) || entity.PublicationLive(p.Status))
	teamReview := active && p.Status != entity.PublicationPendingPublic && p.Status != entity.PublicationPublishedPublic
	// Explicit editors retain content access after team approval, even if
	// their team role also allows them to review submissions.
	if datasetContent(resource) && !publicationLocksContent(resource) {
		level, err := e.bestGrantLevel(ctx, userID, resource)
		if err != nil {
			return Access{}, err
		}
		if level == entity.GrantPermissionCollaborate {
			return resourceAccessWithOperations(resource, AccessSourceGrant, intersectOperations(grantLevelOperations(level), resource.OwnerOperations)), nil
		}
	}
	if !datasetContent(resource) || teamReview {
		membership, err := e.getMembership(ctx, userID, resource.TenantID)
		if err != nil && !errors.Is(err, ErrMembershipNotFound) {
			return Access{}, err
		}
		if membership != nil && (membership.Role == RoleOwner || membership.Role == RoleAdmin) {
			operations := tenantAdministratorOperations(resource.OwnerOperations)
			if active {
				operations = intersectOperations(operations, publicationOperations())
			}
			return resourceAccessWithOperations(resource, AccessSourceTenantAdmin, operations), nil
		}
	}

	// 2. Explicit grants. A grant carries the operations of its level; the
	// audience limits of a live publication apply only while a publication is
	// actually live or pending — a plain grant on a private resource is the
	// full level, or "已合法授权仍不能写" would be unsatisfiable
	// (工单 GLM复核-1223 P0-2).
	level, err := e.bestGrantLevel(ctx, userID, resource)
	if err != nil {
		return Access{}, err
	}
	if level != "" {
		operations := intersectOperations(grantLevelOperations(level), resource.OwnerOperations)
		if active {
			operations = intersectOperations(operations, publicationOperations())
		}
		return resourceAccessWithOperations(resource, AccessSourceGrant, operations), nil
	}

	// 3. Publication to the public team under review: its owner and admins
	// read the resource to judge it. Once approved, the team is reached
	// through the grant the approval made, like any other team.
	if resource.Publication != nil && resource.Publication.Status == entity.PublicationPendingPublic {
		reviewer, err := e.publicTeamReviewer(ctx, userID)
		if err != nil {
			return Access{}, err
		}
		if reviewer {
			return resourceAccessWithOperations(resource, AccessSourcePublication, intersectOperations(publicationOperations(), resource.OwnerOperations)), nil
		}
	}

	// 4. Published scope.
	if resource.Publication != nil && entity.PublicationLive(resource.Publication.Status) {
		switch resource.Publication.Status {
		case entity.PublicationPublishedTeam:
			if err := e.checkTenantForUser(ctx, userID, resource.TenantID, TenantMember); err != nil {
				if errors.Is(err, ErrMembershipNotFound) {
					return Access{}, ErrPermissionDenied
				}
				return Access{}, err
			}
		case entity.PublicationPublishedGlobal:
			// Visible to every signed-in user; an identity is already required
			// to reach this point.
		default:
			// The public team is reached through its grant alone.
			return Access{}, ErrPermissionDenied
		}
		return resourceAccessWithOperations(resource, AccessSourcePublication, intersectOperations(publicationOperations(), resource.OwnerOperations)), nil
	}
	return Access{}, ErrPermissionDenied
}

// publicTeamReviewer reports whether the user owns or administers the public
// team, and so reviews what is submitted to it.
func (e *evaluation) publicTeamReviewer(ctx context.Context, userID string) (bool, error) {
	store, ok := e.source.(*databaseSource)
	if !ok || store == nil || store.db == nil {
		return false, nil
	}
	if err := e.checkTenantForUser(ctx, userID, publicteam.TeamID, TenantAdmin); err != nil {
		if errors.Is(err, ErrMembershipNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
