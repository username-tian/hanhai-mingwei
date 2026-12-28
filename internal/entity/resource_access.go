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

package entity

import "fmt"

// Access levels a grant can carry. They are hierarchical: edit implies use,
// use implies view.
const (
	GrantPermissionView = "view"
	GrantPermissionUse  = "use"
	GrantPermissionEdit = "edit"
	// A named, membership-bound dataset editor. Legacy edit grants do not opt in.
	GrantPermissionCollaborate = "collaborate"
)

// Grant subject types.
const (
	GranteeTypeUser   = "user"
	GranteeTypeTenant = "tenant"
)

// Publication states of a resource. A resource with a record in "private" is
// explicitly unshared; a resource with no record at all predates the sharing
// model and is still described by the legacy team flag on its own row.
const (
	PublicationPrivate         = "private"
	PublicationPendingTeam     = "pending_team"
	PublicationPendingGlobal   = "pending_global"
	PublicationPendingPublic   = "pending_public"
	PublicationPublishedTeam   = "published_team"
	PublicationPublishedGlobal = "published_global"
	PublicationPublishedPublic = "published_public"
	PublicationRejected        = "rejected"
)

// Publication scopes a resource can be released to. The team scope is the
// resource's own team and the global one everyone; the public scope is the
// public team, the one the administrator maintains for everyone, whose owner
// and admins review what is submitted to it.
const (
	PublicationScopeTeam   = "team"
	PublicationScopeGlobal = "global"
	PublicationScopePublic = "public"
)

// ResourceGrant gives one subject (a user or a whole tenant) an access level
// on one resource. It is the single source of truth for sharing: the
// resource rows carry no visibility of their own.
type ResourceGrant struct {
	ID           string `gorm:"column:id;size:32;not null;primaryKey" json:"id"`
	ResourceKind string `gorm:"column:resource_kind;size:32;not null;uniqueIndex:idx_resource_grant" json:"resource_kind"`
	ResourceID   string `gorm:"column:resource_id;size:64;not null;uniqueIndex:idx_resource_grant" json:"resource_id"`
	GranteeType  string `gorm:"column:grantee_type;size:16;not null;uniqueIndex:idx_resource_grant" json:"grantee_type"`
	GranteeID    string `gorm:"column:grantee_id;size:64;not null;uniqueIndex:idx_resource_grant" json:"grantee_id"`
	Permission   string `gorm:"column:permission;size:16;not null" json:"permission"`
	GrantedBy    string `gorm:"column:granted_by;size:32;not null" json:"granted_by"`
	BaseModel
}

// TableName specify table name
func (ResourceGrant) TableName() string {
	return "resource_grant"
}

// ResourcePublication records where a resource has been released to and where
// its approval stands. The approval flow only moves Status forward.
type ResourcePublication struct {
	ID            string `gorm:"column:id;size:32;not null;primaryKey" json:"id"`
	ResourceKind  string `gorm:"column:resource_kind;size:32;not null;uniqueIndex:idx_resource_publication" json:"resource_kind"`
	ResourceID    string `gorm:"column:resource_id;size:64;not null;uniqueIndex:idx_resource_publication" json:"resource_id"`
	TenantID      string `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	Status        string `gorm:"column:status;size:32;not null;index" json:"status"`
	Scope         string `gorm:"column:scope;size:16;not null;default:''" json:"scope"`
	AppliedBy     string `gorm:"column:applied_by;size:32;not null" json:"applied_by"`
	ApprovedBy    string `gorm:"column:approved_by;size:32;not null;default:''" json:"approved_by"`
	Comment       string `gorm:"column:comment;size:255;not null;default:''" json:"comment"`
	ReviewComment string `gorm:"column:review_comment;size:255;not null;default:''" json:"review_comment"`
	BaseModel
}

// TableName specify table name
func (ResourcePublication) TableName() string {
	return "resource_publication"
}

// TenantModuleAccess is the role matrix of one team: which team roles may use
// which product module. A module absent from Rules is open to every role, and
// the team owner is never restricted. The menu and the API gate read the same
// record.
type TenantModuleAccess struct {
	TenantID string `gorm:"column:tenant_id;size:32;not null;primaryKey" json:"tenant_id"`
	Rules    string `gorm:"column:rules;type:text;not null" json:"rules"`
	BaseModel
}

// TableName specify table name
func (TenantModuleAccess) TableName() string {
	return "tenant_module_access"
}

// ValidGrantPermission reports whether level is one of the three grant levels.
func ValidGrantPermission(level string) bool {
	return level == GrantPermissionView || level == GrantPermissionUse || level == GrantPermissionEdit
}

// GrantPermissionAtLeast reports whether granted is level or higher.
func GrantPermissionAtLeast(granted, level string) bool {
	rank := func(l string) int {
		switch l {
		case GrantPermissionEdit:
			return 3
		case GrantPermissionUse:
			return 2
		case GrantPermissionView:
			return 1
		}
		return 0
	}
	return rank(granted) >= rank(level) && rank(level) > 0
}

// PublicationScope returns the scope a status belongs to, or an error for an
// unknown status.
func PublicationScope(status string) (string, error) {
	switch status {
	case PublicationPendingTeam, PublicationPublishedTeam:
		return PublicationScopeTeam, nil
	case PublicationPendingGlobal, PublicationPublishedGlobal:
		return PublicationScopeGlobal, nil
	case PublicationPendingPublic, PublicationPublishedPublic:
		return PublicationScopePublic, nil
	}
	return "", fmt.Errorf("unknown publication status %q", status)
}

// PublicationPending reports whether status is waiting for approval.
func PublicationPending(status string) bool {
	return status == PublicationPendingTeam || status == PublicationPendingGlobal || status == PublicationPendingPublic
}

// PublicationLive reports whether status makes the resource visible to its scope.
func PublicationLive(status string) bool {
	return status == PublicationPublishedTeam || status == PublicationPublishedGlobal || status == PublicationPublishedPublic
}
