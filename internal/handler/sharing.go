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

package handler

import (
	"errors"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/service/sharing"
)

// SharingHandler exposes grants, publication applications and their review.
type SharingHandler struct {
	service *sharing.Service
}

// NewSharingHandler create sharing handler
func NewSharingHandler(service *sharing.Service) *SharingHandler {
	return &SharingHandler{service: service}
}

// respondSharingError maps service rule violations to their HTTP code.
func respondSharingError(c *gin.Context, err error) {
	if respondPermissionErrorIf(c, err, false) {
		return
	}
	switch {
	case errors.Is(err, sharing.ErrNotManager),
		errors.Is(err, sharing.ErrNotApplicant),
		errors.Is(err, sharing.ErrNotApprover),
		errors.Is(err, sharing.ErrSelfApproval),
		errors.Is(err, sharing.ErrOwnTeamGrant),
		errors.Is(err, sharing.ErrPublicTeamGrant),
		errors.Is(err, sharing.ErrPublicationGrant),
		errors.Is(err, sharing.ErrSelfGrant):
		common.RespondError(c, common.CodeForbidden, err.Error())
	case errors.Is(err, sharing.ErrAlreadyReleased),
		errors.Is(err, sharing.ErrNotReleased),
		errors.Is(err, sharing.ErrNoPublicTeam),
		errors.Is(err, sharing.ErrNoReviewer),
		errors.Is(err, sharing.ErrLegacyApproval),
		errors.Is(err, sharing.ErrFrozenGrant),
		errors.Is(err, sharing.ErrTransfer),
		errors.Is(err, sharing.ErrNothingToReview),
		errors.Is(err, sharing.ErrLegacyTeam):
		common.RespondError(c, common.CodeConflict, err.Error())
	case errors.Is(err, sharing.ErrUnknownGrantee), errors.Is(err, gorm.ErrRecordNotFound):
		common.RespondError(c, common.CodeNotFound, err.Error())
	case errors.Is(err, sharing.ErrInvalidInput):
		common.RespondError(c, common.CodeBadRequest, err.Error())
	default:
		common.RespondError(c, common.CodeServerError, err.Error())
	}
}

func (h *SharingHandler) resourceRef(c *gin.Context) (kind, id string) {
	return c.Param("kind"), c.Param("resource_id")
}

// Review reports who reaches a resource and why the caller does.
// @Summary Review resource sharing
// @Tags sharing
// @Param kind path string true "Resource kind: dataset, canvas, chat, search_app"
// @Param resource_id path string true "Resource ID"
// @Router /api/v1/sharing/resources/{kind}/{resource_id} [get]
func (h *SharingHandler) Review(c *gin.Context) {
	kind, id := h.resourceRef(c)
	review, err := h.service.Review(c.Request.Context(), kind, id)
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, review, "success")
}

// The sharing service of the frontend speaks to an axios client whose calls
// carry the payload under "data" — a wrapper kept from an earlier client.
// The API itself takes the payload at the top level. The bind helpers below
// accept both shapes: the fields of the wrapper fill in the ones the top
// level leaves empty.

type sharingApplyBody struct {
	Scope   string `json:"scope"`
	Comment string `json:"comment"`
	Data    *struct {
		Scope   string `json:"scope"`
		Comment string `json:"comment"`
	} `json:"data"`
}

func bindSharingApply(c *gin.Context) (scope, comment string, ok bool) {
	var req sharingApplyBody
	if err := c.ShouldBindJSON(&req); err != nil {
		return "", "", false
	}
	if req.Data != nil {
		if req.Scope == "" {
			req.Scope = req.Data.Scope
		}
		if req.Comment == "" {
			req.Comment = req.Data.Comment
		}
	}
	return req.Scope, req.Comment, true
}

type sharingReviewBody struct {
	Approve *bool  `json:"approve"`
	Comment string `json:"comment"`
	Data    *struct {
		Approve *bool  `json:"approve"`
		Comment string `json:"comment"`
	} `json:"data"`
}

func bindSharingReview(c *gin.Context) (approve bool, comment string, ok bool) {
	var req sharingReviewBody
	if err := c.ShouldBindJSON(&req); err != nil {
		return false, "", false
	}
	// An explicit false rejects: the wrapper's word counts only where the
	// top level is silent.
	switch {
	case req.Approve != nil:
		approve = *req.Approve
	case req.Data != nil && req.Data.Approve != nil:
		approve = *req.Data.Approve
	}
	if req.Comment != "" {
		comment = req.Comment
	} else if req.Data != nil {
		comment = req.Data.Comment
	}
	return approve, comment, true
}

func bindSharingGrant(c *gin.Context) (permission string, ok bool) {
	var req struct {
		Permission string `json:"permission"`
		Data       *struct {
			Permission string `json:"permission"`
		} `json:"data"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		return "", false
	}
	if req.Data != nil && req.Permission == "" {
		req.Permission = req.Data.Permission
	}
	return req.Permission, true
}

// SetGrant gives a user or a team an access level on a resource.
// @Summary Grant access to a resource
// @Tags sharing
// @Param kind path string true "Resource kind"
// @Param resource_id path string true "Resource ID"
// @Param grantee_type path string true "user or tenant"
// @Param grantee_id path string true "User or team ID"
// @Router /api/v1/sharing/resources/{kind}/{resource_id}/grants/{grantee_type}/{grantee_id} [put]
func (h *SharingHandler) SetGrant(c *gin.Context) {
	permission, ok := bindSharingGrant(c)
	if !ok || permission == "" {
		common.RespondError(c, common.CodeBadRequest, "permission is required")
		return
	}
	kind, id := h.resourceRef(c)
	review, err := h.service.SetGrant(c.Request.Context(), kind, id, c.Param("grantee_type"), c.Param("grantee_id"), permission)
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, review, "success")
}

// TransferDataset hands one dataset to a named collaborator, never the team.
// EligibleEditors lists the team members who may become collaborators or
// take ownership of one dataset. 工单 F01: 负责人无须团队管理权限即可查询，
// 名单由服务端按所属团队与 activeEditor 资格过滤。
// @Summary List eligible editors of a dataset
// @Tags sharing
// @Param kind path string true "Resource kind (dataset only)"
// @Param resource_id path string true "Resource ID"
// @Param q query string false "Filter by nickname or email substring"
// @Router /api/v1/sharing/resources/{kind}/{resource_id}/eligible-editors [get]
func (h *SharingHandler) EligibleEditors(c *gin.Context) {
	kind, id := h.resourceRef(c)
	q := c.Query("q")
	editors, err := h.service.EligibleEditors(c.Request.Context(), kind, id, q, 0)
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, gin.H{"items": editors}, "success")
}

func (h *SharingHandler) TransferDataset(c *gin.Context) {
	kind, id := h.resourceRef(c)
	if err := h.service.TransferDataset(c.Request.Context(), kind, id, c.Param("user_id")); err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, true, "success")
}

// RevokeGrant removes one grant.
// @Summary Revoke access to a resource
// @Tags sharing
// @Param kind path string true "Resource kind"
// @Param resource_id path string true "Resource ID"
// @Param grantee_type path string true "user or tenant"
// @Param grantee_id path string true "User or team ID"
// @Router /api/v1/sharing/resources/{kind}/{resource_id}/grants/{grantee_type}/{grantee_id} [delete]
func (h *SharingHandler) RevokeGrant(c *gin.Context) {
	kind, id := h.resourceRef(c)
	review, err := h.service.RevokeGrant(c.Request.Context(), kind, id, c.Param("grantee_type"), c.Param("grantee_id"))
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, review, "success")
}

// Apply files a publication application.
// @Summary Apply to publish a resource
// @Tags sharing
// @Param kind path string true "Resource kind"
// @Param resource_id path string true "Resource ID"
// @Router /api/v1/sharing/resources/{kind}/{resource_id}/publication [post]
func (h *SharingHandler) Apply(c *gin.Context) {
	scope, comment, ok := bindSharingApply(c)
	if !ok {
		common.RespondError(c, common.CodeBadRequest, "scope is required")
		return
	}
	kind, id := h.resourceRef(c)
	publication, err := h.service.Apply(c.Request.Context(), kind, id, scope, comment)
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, publication, "success")
}

// Withdraw takes a publication back to private.
// @Summary Withdraw a publication
// @Tags sharing
// @Param kind path string true "Resource kind"
// @Param resource_id path string true "Resource ID"
// @Router /api/v1/sharing/resources/{kind}/{resource_id}/publication [delete]
func (h *SharingHandler) Withdraw(c *gin.Context) {
	kind, id := h.resourceRef(c)
	publication, err := h.service.Withdraw(c.Request.Context(), kind, id)
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, publication, "success")
}

// Decide approves or rejects a pending application.
// @Summary Approve or reject a publication application
// @Tags sharing
// @Param application_id path string true "Publication ID"
// @Router /api/v1/sharing/applications/{application_id}/review [post]
func (h *SharingHandler) Decide(c *gin.Context) {
	approve, comment, ok := bindSharingReview(c)
	if !ok {
		common.RespondError(c, common.CodeBadRequest, "approve is required")
		return
	}
	publication, err := h.service.Decide(c.Request.Context(), c.Param("application_id"), approve, comment)
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, publication, "success")
}

// Pending lists the applications waiting for the caller's decision.
// @Summary List pending publication applications
// @Tags sharing
// @Param scope query string false "team, global or public"
// @Router /api/v1/sharing/applications [get]
func (h *SharingHandler) Pending(c *gin.Context) {
	items, err := h.service.Pending(c.Request.Context(), c.Query("scope"))
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, gin.H{"items": items, "total": len(items)}, "success")
}

// Mine lists the caller's own applications.
// @Summary List my publication applications
// @Tags sharing
// @Router /api/v1/sharing/my-applications [get]
func (h *SharingHandler) Mine(c *gin.Context) {
	items, err := h.service.Mine(c.Request.Context())
	if err != nil {
		respondSharingError(c, err)
		return
	}
	common.RespondSuccess(c, gin.H{"items": items, "total": len(items)}, "success")
}
