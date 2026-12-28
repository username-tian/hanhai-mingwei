//go:build !ee

package service

import (
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// A template group is changed by whoever made it, which in a team is one
// member and not another. A group of the user's own tenant is theirs whoever
// made it, as groups older than the maker's name on the row are.
func authorizeCompilationTemplateGroupOwner(userID string, group *entity.CompilationTemplateGroup) error {
	if group == nil {
		return permission.ErrResourceNotFound
	}
	if group.UserID == userID || group.TenantID == userID {
		return nil
	}
	return permission.ErrPermissionDenied
}
