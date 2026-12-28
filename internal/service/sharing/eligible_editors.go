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

package sharing

// 工单 F01: 普通成员（知识库负责人但非团队管理员）无法从团队管理名单接口
// 拿到候选协作者。这里提供资源维度的受限查询：只有当前知识库的有效负责人
// 可以查，名单只含所属团队的有效在职成员（满足 activeEditor 资格），按昵称
// 或邮箱模糊匹配，限量返回。前端不再下载完整团队管理名单。

import (
	"context"
	"strings"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// eligibleEditorsLimit bounds one page of the lookup.
const eligibleEditorsLimit = 20

// EligibleEditor is one candidate collaborator/transfer target. Contact is a
// masked email so a pick list never carries the full address.
type EligibleEditor struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
	Contact     string `json:"contact,omitempty"`
}

// maskEmail keeps the local part's first two runes and the domain, masking
// the rest, so重名成员仍可凭邮箱尾缀区分而不暴露完整地址.
func maskEmail(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		return "***"
	}
	local, domain := email[:at], email[at:]
	keep := 2
	if len(local) < keep {
		keep = len(local)
	}
	return local[:keep] + "***" + domain
}

// EligibleEditors lists the resource's team members who may become
// collaborators or take over ownership: valid membership, an enabled account,
// activeEditor eligibility, the caller excluded. q filters by nickname or
// email substring. Only the resource's effective owner may call.
func (s *Service) EligibleEditors(ctx context.Context, kind, id, q string, limit int) ([]EligibleEditor, error) {
	parsed, err := parseKind(kind)
	if err != nil {
		return nil, err
	}
	if parsed != permission.ResourceKindDataset {
		// 工单 F01: 本轮只开放知识库分支，应用等其他资源维持原入口。
		return nil, ErrInvalidInput
	}
	r, err := s.load(ctx, parsed, id)
	if err != nil {
		return nil, err
	}
	if r.access.Source != permission.AccessSourceOwner {
		return nil, ErrNotManager
	}
	if limit <= 0 || limit > eligibleEditorsLimit {
		limit = eligibleEditorsLimit
	}
	q = strings.TrimSpace(q)

	var rows []struct {
		ID       string
		Email    string
		Nickname string
	}
	query := s.db.WithContext(ctx).
		Table("user_tenant AS ut").
		Select("u.id AS id, u.email AS email, u.nickname AS nickname").
		Joins("JOIN user u ON u.id = ut.user_id AND u.is_active = ?", "1").
		Where("ut.tenant_id = ? AND ut.status = ? AND ut.role IN ?",
			r.tenantID, string(entity.StatusValid),
			[]string{string(permission.RoleNormal), string(permission.RoleAdmin), string(permission.RoleOwner)}).
		Where("ut.user_id <> ?", permission.UserIDFromContext(ctx))
	if q != "" {
		query = query.Where("u.nickname LIKE ? OR u.email LIKE ?", "%"+q+"%", "%"+q+"%")
	}
	err = query.Order("u.nickname ASC, u.id ASC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}

	out := make([]EligibleEditor, 0, len(rows))
	for _, row := range rows {
		name := strings.TrimSpace(row.Nickname)
		masked := maskEmail(row.Email)
		if name == "" {
			// 工单 P1-1: 空昵称时用脱敏邮箱作显示名，不暴露完整地址。
			name = masked
		}
		out = append(out, EligibleEditor{
			UserID:      row.ID,
			DisplayName: name,
			Contact:     masked,
		})
	}
	return out, nil
}

// canTransferHeads computes, for the caller who owns the resource, which user
// grants name a member who may take ownership right now: no publication under
// review, and the grantee passes activeEditor. Anything else (a plain view
// grant, a team grant, a pending review) is not a transfer target.
func (s *Service) canTransferHeads(ctx context.Context, r *resource, publication *entity.ResourcePublication, grants []entity.ResourceGrant) map[string]bool {
	out := make(map[string]bool, len(grants))
	if r == nil || r.access.Source != permission.AccessSourceOwner {
		return out
	}
	if publication != nil && entity.PublicationPending(publication.Status) {
		// 在审（含驳回前重提窗口）禁止移交：按钮与后端都关。
		return out
	}
	for _, grant := range grants {
		if grant.GranteeType != entity.GranteeTypeUser {
			continue
		}
		// 工单 P1-1: 只有协作编辑（collaborate）授权才能移交负责人——
		// use/view 授权的使用者不标记 can_transfer。
		if grant.Permission != entity.GrantPermissionCollaborate {
			out[grant.GranteeID] = false
			continue
		}
		if _, done := out[grant.GranteeID]; done {
			continue
		}
		out[grant.GranteeID] = s.activeEditor(ctx, r.tenantID, grant.GranteeID) == nil
	}
	return out
}
