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

package store

import (
	"context"
	"errors"
	"slices"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// mostVersions is how many versions of one document are read: no document is
// revised and made again this many times.
const mostVersions = 100

// Versions is a document's versions as they are kept: the first of them, and
// every version made of one of them, by a revision or a remake, oldest first.
// Each is opened the way the document asked for is, so one the caller may not
// open is not theirs to find here. A page that was reloaded, or a user who
// signed in again, has nothing but the id of the document it showed, and the
// versions are found from it.
func (s *Store) Versions(ctx context.Context, id string) ([]*View, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	// Version history is private to its creator.
	if row.UserID != permission.UserIDFromContext(ctx) {
		return nil, docgen.ErrForbidden
	}
	// The first version names none before it.
	first := row
	for steps := 0; first.ParentID != "" && steps < mostVersions; steps++ {
		parent, err := s.dao.GetByID(ctx, dao.DB, first.ParentID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			break
		}
		if err != nil {
			return nil, err
		}
		// A version is the same user's, in the same team, as the one it was
		// made of; anything else is not of this document.
		if parent.TenantID != row.TenantID || parent.UserID != row.UserID || s.checkSourceAccess(ctx, parent) != nil {
			break
		}
		first = parent
	}
	// Every version under the first, each after the one it was made of.
	family := []*entity.GeneratedDocument{first}
	for parents := []string{first.ID}; len(parents) > 0 && len(family) < mostVersions; {
		children, err := s.dao.ListChildren(ctx, dao.DB, row.TenantID, parents)
		if err != nil {
			return nil, err
		}
		parents = nil
		for _, child := range s.filterScopedDocuments(ctx, children) {
			if child.UserID != row.UserID || len(family) >= mostVersions {
				continue
			}
			family = append(family, child)
			parents = append(parents, child.ID)
		}
	}
	// Oldest first, as the versions were made. Two made in the same moment
	// stay each after the one it was made of.
	slices.SortStableFunc(family, func(a, b *entity.GeneratedDocument) int {
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	views := make([]*View, 0, len(family))
	for _, member := range family {
		if member.ID == row.ID {
			views = append(views, s.view(row))
			continue
		}
		opened, err := s.load(ctx, member.ID)
		if errors.Is(err, docgen.ErrNotFound) || errors.Is(err, docgen.ErrForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		views = append(views, s.view(opened))
	}
	for _, view := range views {
		view.FamilyID = first.ID
		if view.ID == first.ID {
			view.ParentID = ""
		}
	}
	return views, nil
}
