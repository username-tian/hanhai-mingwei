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

// Package sharing manages who reaches a resource: explicit grants, and the
// apply-approve-withdraw cycle of a publication. It never decides access
// itself; every answer to "may this user do this" stays in internal/permission.
package sharing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"

	"gorm.io/gorm"
)

// Rules a write can violate. The handler maps each to an HTTP code.
var (
	// These messages are shown to the user as they are, so they are written
	// for the reader: an administrator who cannot approve their own
	// application was told a paragraph on who may approve, and not that.
	ErrNotManager      = errors.New("只有创建人或团队负责人可以管理共享设置")
	ErrNotApplicant    = errors.New("只有创建人可以申请发布")
	ErrNotApprover     = errors.New("您不是这个团队的负责人（或相应权限的管理员），不能审批这条申请")
	ErrSelfApproval    = errors.New("不能审批自己提交的申请，请交给团队负责人或管理员审批")
	ErrAlreadyReleased = errors.New("这个资源已发布或正在审核中，请先撤回再重新申请")
	ErrNotReleased     = errors.New("这个资源目前没有发布或审核中的申请")
	ErrNothingToReview = errors.New("这条申请已经处理过或已被撤回")
	ErrLegacyTeam      = errors.New("这个资源已经对本团队可见")
	ErrOwnTeamGrant    = errors.New("本团队的成员可以通过“发布到团队”来使用，不需要单独授权")
	ErrSelfGrant       = errors.New("不能给自己授权")
	ErrUnknownGrantee  = errors.New("指定的成员或团队不存在")
	ErrInvalidInput    = errors.New("共享请求有误，请检查后重试")
)

// Rules a publication to the public team can violate. The handler maps each to
// an HTTP code.
var (
	ErrNoPublicTeam     = errors.New("尚未配置公共团队，请联系管理员")
	ErrNoReviewer       = errors.New("公共团队缺少其他审核人，请先添加另一位管理员")
	ErrLegacyApproval   = errors.New("旧全局申请不能直接通过，请退回后重新申请全员使用")
	ErrFrozenGrant      = errors.New("请单独选择本团队的在职成员作为知识库协作者")
	ErrTransfer         = errors.New("请先结束审核，并确认接手人仍是本团队已授权的协作者")
	ErrPublicTeamGrant  = errors.New("share with the public team by submitting the resource for publication; its administrator reviews it")
	ErrPublicationGrant = errors.New("the access a publication to the public team gives is taken back by withdrawing the publication")
)

// Service is the sharing service.
type Service struct {
	db *gorm.DB
}

// NewService creates the service. A nil db selects the metadata database.
func NewService(db *gorm.DB) *Service {
	if db == nil {
		db = dao.DB
	}
	return &Service{db: db}
}

// PublicationView is a publication record with the names of who acted on it.
type PublicationView struct {
	ID             string     `json:"id"`
	ResourceKind   string     `json:"resource_kind"`
	ResourceID     string     `json:"resource_id"`
	TenantID       string     `json:"tenant_id"`
	Status         string     `json:"status"`
	Scope          string     `json:"scope"`
	AppliedBy      string     `json:"applied_by"`
	AppliedByName  string     `json:"applied_by_name"`
	ApprovedBy     string     `json:"approved_by"`
	ApprovedByName string     `json:"approved_by_name"`
	Comment        string     `json:"comment"`
	ReviewComment  string     `json:"review_comment"`
	UpdateDate     *time.Time `json:"update_date"`
}

// GrantView is one grant with the name of who receives it.
type GrantView struct {
	GranteeType   string     `json:"grantee_type"`
	GranteeID     string     `json:"grantee_id"`
	GranteeName   string     `json:"grantee_name"`
	Permission    string     `json:"permission"`
	GrantedBy     string     `json:"granted_by"`
	GrantedByName string     `json:"granted_by_name"`
	UpdateDate    *time.Time `json:"update_date"`
	// 工单 F01: 由后端按当前负责人、在审状态、有效成员与授权等级计算，
	// 前端不再用搜索名单的有无决定移交按钮。
	CanTransfer bool `json:"can_transfer"`
}

// MyAccess explains why the caller reaches the resource.
type MyAccess struct {
	Source     string   `json:"source"`
	Operations []string `json:"operations"`
}

// Review is the access review of one resource: the team it belongs to, its
// publication, its grants, and the caller's own standing. Grants are listed to
// managers only.
type Review struct {
	Kind        string           `json:"kind"`
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	TenantID    string           `json:"tenant_id"`
	LegacyTeam  bool             `json:"legacy_team"`
	Publication *PublicationView `json:"publication"`
	Grants      []GrantView      `json:"grants"`
	Manager     bool             `json:"manager"`
	MyAccess    MyAccess         `json:"my_access"`
}

// Publication is one publication record as the approver or the applicant
// sees it, with the title of the resource it is about.
type Publication struct {
	PublicationView
	ResourceTitle string `json:"resource_title"`
}

// resource is what the service knows about one governed resource.
type resource struct {
	ref        permission.ResourceRef
	tenantID   string
	title      string
	legacyTeam bool
	access     permission.Access
	manager    bool
}

func (s *Service) checker() *permission.Checker {
	return permission.NewDatabaseChecker(s.db)
}

// parseKind validates the resource kind of a request.
func parseKind(kind string) (permission.ResourceKind, error) {
	parsed := permission.ResourceKind(strings.TrimSpace(kind))
	if !permission.IsSharingKind(parsed) {
		return "", fmt.Errorf("%w: unsupported resource kind %q", ErrInvalidInput, kind)
	}
	return parsed, nil
}

// load resolves the caller's standing on the resource. A resource the caller
// cannot reach is reported by the permission package, as missing or denied.
func (s *Service) load(ctx context.Context, kind permission.ResourceKind, id string) (*resource, error) {
	if strings.TrimSpace(id) == "" {
		return nil, ErrInvalidInput
	}
	ref := permission.ResourceRef{Kind: kind, ID: strings.TrimSpace(id)}
	access, err := s.checker().ResolveAccess(ctx, ref)
	if err != nil {
		return nil, err
	}
	r := &resource{ref: ref, tenantID: access.TenantID, access: access}
	var row struct {
		Title      string
		Permission string
	}
	if err := s.db.WithContext(ctx).Model(resourceModel(kind)).
		Select(resourceTitleColumn(kind)+" AS title, "+resourcePermissionColumn(kind)+" AS permission").
		Where("id = ?", ref.ID).Take(&row).Error; err != nil {
		return nil, err
	}
	r.title = row.Title
	r.legacyTeam = row.Permission == string(entity.TenantPermissionTeam)
	r.manager = access.Source == permission.AccessSourceOwner
	if kind != permission.ResourceKindDataset && !r.manager && access.Source == permission.AccessSourceTenantAdmin {
		pub, err := s.publicationFor(ctx, ref)
		if err != nil {
			return nil, err
		}
		r.manager = pub == nil || (released(pub.Status) && pub.Scope == entity.PublicationScopeTeam && !publicAudience(pub))
	}
	return r, nil
}

// resourceModel, resourceTitleColumn and resourcePermissionColumn name the
// table each governed kind lives in and the columns the service reads from it.
func resourceModel(kind permission.ResourceKind) interface{} {
	switch kind {
	case permission.ResourceKindDataset:
		return &entity.Knowledgebase{}
	case permission.ResourceKindCanvas:
		return &entity.UserCanvas{}
	case permission.ResourceKindChat:
		return &entity.Chat{}
	default:
		return &entity.Search{}
	}
}

func resourceTitleColumn(kind permission.ResourceKind) string {
	switch kind {
	case permission.ResourceKindDataset, permission.ResourceKindSearchApp:
		return "name"
	case permission.ResourceKindCanvas:
		return "COALESCE(title, '')"
	default:
		return "COALESCE(name, '')"
	}
}

// resourcePermissionColumn is the legacy team flag. Only datasets and
// canvases ever carried one.
func resourcePermissionColumn(kind permission.ResourceKind) string {
	if kind == permission.ResourceKindDataset || kind == permission.ResourceKindCanvas {
		return "permission"
	}
	return "''"
}

func (s *Service) publicationFor(ctx context.Context, ref permission.ResourceRef) (*entity.ResourcePublication, error) {
	var publication entity.ResourcePublication
	err := s.db.WithContext(ctx).
		Where("resource_kind = ? AND resource_id = ?", string(ref.Kind), ref.ID).
		Take(&publication).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &publication, nil
}

func (s *Service) userNames(ctx context.Context, ids []string) (map[string]string, error) {
	names := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}
	var rows []struct {
		ID       string
		Nickname string
	}
	if err := s.db.WithContext(ctx).Model(&entity.User{}).Select("id, nickname").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		names[row.ID] = row.Nickname
	}
	return names, nil
}

func (s *Service) tenantNames(ctx context.Context, ids []string) (map[string]string, error) {
	names := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}
	var rows []struct {
		ID   string
		Name string
	}
	if err := s.db.WithContext(ctx).Model(&entity.Tenant{}).Select("id, name").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}
