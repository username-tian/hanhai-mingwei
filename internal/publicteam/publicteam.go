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

// Package publicteam names the public team: the one the administrator
// maintains for everyone. Every user is its member, so what the administrator
// configures there (the default models, the knowledge bases shared with all)
// is usable by all without configuring anything themselves.
package publicteam

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

const (
	// TeamID is the public team's identity. It never changes: not with the
	// account that administers it, not with a restart. What names it (a
	// membership, a grant, a default model) stays where it was put.
	TeamID = "public-team"
	// Name is what the public team is called where a team is listed by its name.
	Name = "Public Team"
	// RoleMember is the role a user holds in the public team: an ordinary
	// member, who uses what is shared there and administers nothing.
	RoleMember = "normal"
	// mostPerInsert bounds the rows of one INSERT when everyone is taken in.
	mostPerInsert = 200
)

// Exists says whether the public team is there. There is none until the server
// has had its administrator.
func Exists(ctx context.Context, db *gorm.DB) (bool, error) {
	if db == nil {
		return false, nil
	}
	var count int64
	err := db.WithContext(ctx).Model(&entity.Tenant{}).Where("id = ?", TeamID).Count(&count).Error
	return count > 0, err
}

// Ensure keeps the public team as it must be: made where there is none, with
// the administrator for its owner where it has none, and with every user in
// it. Accounts that existed before it are taken in when it is made, and
// whoever has no membership in it is taken in afterwards; who left it stays
// out.
func Ensure(ctx context.Context, db *gorm.DB, administratorID string) error {
	if db == nil {
		return nil
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&entity.Tenant{}).Where("id = ?", TeamID).Count(&count).Error; err != nil {
			return err
		}
		// Servers that start at the same time each find no team and each make
		// it: the first one's stands, and the others change nothing.
		if count == 0 {
			name, status := Name, "1"
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&entity.Tenant{ID: TeamID, Name: &name, Status: &status}).Error; err != nil {
				return fmt.Errorf("create the public team: %w", err)
			}
		}
		if err := own(ctx, tx, administratorID); err != nil {
			return err
		}
		return joinEveryone(ctx, tx)
	})
}

// own sees the team has an owner: where it has none, the administrator is made
// its owner, whatever membership they held in it.
func own(ctx context.Context, db *gorm.DB, administratorID string) error {
	if administratorID == "" {
		return nil
	}
	var owners int64
	if err := db.Model(&entity.UserTenant{}).
		Where("tenant_id = ? AND role = ? AND status = ?", TeamID, "owner", entity.TenantMembershipStatusJoined).
		Count(&owners).Error; err != nil {
		return err
	}
	if owners > 0 {
		return nil
	}
	joined := entity.TenantMembershipStatusJoined
	var membership entity.UserTenant
	err := db.Where("user_id = ? AND tenant_id = ?", administratorID, TeamID).Take(&membership).Error
	switch {
	case err == nil:
		return db.Model(&entity.UserTenant{}).Where("id = ?", membership.ID).
			Updates(map[string]interface{}{"role": "owner", "status": joined}).Error
	case errors.Is(err, gorm.ErrRecordNotFound):
		return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&entity.UserTenant{
			ID: common.GenerateToken(), UserID: administratorID, TenantID: TeamID,
			InvitedBy: administratorID, Role: "owner", Status: &joined,
		}).Error
	}
	return err
}

// joinEveryone makes every user who has a workspace a member of the public
// team. Who is in it already, however they left it, is left as they are.
func joinEveryone(ctx context.Context, db *gorm.DB) error {
	var userIDs []string
	// A user's own team is the membership whose team is the user themself.
	if err := db.Model(&entity.UserTenant{}).
		Where("role = ? AND user_id = tenant_id AND status = ?", "owner", entity.TenantMembershipStatusJoined).
		Distinct().Pluck("user_id", &userIDs).Error; err != nil {
		return err
	}
	var members []string
	if err := db.Model(&entity.UserTenant{}).Where("tenant_id = ?", TeamID).Pluck("user_id", &members).Error; err != nil {
		return err
	}
	in := make(map[string]bool, len(members))
	for _, userID := range members {
		in[userID] = true
	}
	joined := entity.TenantMembershipStatusJoined
	var rows []entity.UserTenant
	for _, userID := range userIDs {
		if userID != "" && !in[userID] {
			rows = append(rows, entity.UserTenant{
				ID: common.GenerateToken(), UserID: userID, TenantID: TeamID, InvitedBy: TeamID,
				Role: RoleMember, Status: &joined,
			})
		}
	}
	for len(rows) > 0 {
		batch := rows[:min(len(rows), mostPerInsert)]
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&batch).Error; err != nil {
			return fmt.Errorf("join users to the public team: %w", err)
		}
		rows = rows[len(batch):]
	}
	return nil
}

// JoinPublic makes the user a member of the public team, where there is one.
// Every user creation calls it: a new user enters the system already a member,
// with no invitation to wait for and nothing to accept.
func JoinPublic(ctx context.Context, db *gorm.DB, userID string) error {
	exists, err := Exists(ctx, db)
	if err != nil || !exists {
		return err
	}
	return Join(ctx, db, userID, TeamID)
}

// Joined reports whether the user is an active member of the team.
func Joined(ctx context.Context, db *gorm.DB, userID, teamID string) (bool, error) {
	if db == nil || userID == "" || teamID == "" {
		return false, nil
	}
	var count int64
	if err := db.WithContext(ctx).Model(&entity.UserTenant{}).
		Where("user_id = ? AND tenant_id = ? AND status = ?", userID, teamID, entity.TenantMembershipStatusJoined).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// Join makes the user an ordinary member of the team at once: no invitation
// and nothing to accept. A membership left, removed or declined earlier is
// taken up again; the owner of the team is left as they are.
func Join(ctx context.Context, db *gorm.DB, userID, teamID string) error {
	if db == nil || userID == "" || teamID == "" || userID == teamID {
		return nil
	}
	var membership entity.UserTenant
	err := db.WithContext(ctx).Where("user_id = ? AND tenant_id = ?", userID, teamID).Take(&membership).Error
	switch {
	case err == nil:
		if tenantMembershipStatus(membership.Status) == entity.TenantMembershipStatusJoined {
			return nil
		}
		if membership.Role == "owner" {
			return nil
		}
		return db.WithContext(ctx).Model(&entity.UserTenant{}).Where("id = ?", membership.ID).
			Updates(map[string]interface{}{"role": RoleMember, "status": entity.TenantMembershipStatusJoined}).Error
	case errors.Is(err, gorm.ErrRecordNotFound):
		joined := entity.TenantMembershipStatusJoined
		return db.WithContext(ctx).Create(&entity.UserTenant{
			ID: common.GenerateToken(), UserID: userID, TenantID: teamID,
			InvitedBy: teamID, Role: RoleMember, Status: &joined,
		}).Error
	default:
		return err
	}
}

func tenantMembershipStatus(status *string) string {
	if status == nil {
		return ""
	}
	return *status
}
