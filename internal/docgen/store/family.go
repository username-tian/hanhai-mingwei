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

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
)

// viewsOf is the rows of one team as they are told to a caller, each with the
// first version of its document named.
func (s *Store) viewsOf(ctx context.Context, rows []*entity.GeneratedDocument) ([]*View, error) {
	// A making that was cut off is told of as it now stands, and not as still
	// being made.
	standing := make([]*entity.GeneratedDocument, 0, len(rows))
	for _, row := range rows {
		now, err := s.settled(ctx, row)
		if err != nil {
			return nil, err
		}
		standing = append(standing, now)
	}
	rows = standing
	first, err := s.firstVersions(ctx, rows)
	if err != nil {
		return nil, err
	}
	views := make([]*View, 0, len(rows))
	for _, row := range rows {
		view := s.view(row)
		view.FamilyID = first[row.ID]
		if view.FamilyID == view.ID {
			view.ParentID = ""
		}
		views = append(views, view)
	}
	return views, nil
}

// firstVersions is the first version of each row's document, by the row's
// id. A first version is its own. A version's family goes up through the
// documents it was made of, as far as those are the same user's in the same
// team: above that, or where a document made before it is gone, the row is
// taken for a first version, as Versions takes it. The versions above are
// read from the register and not off the rows given, so a family is named
// the same whichever page of a list its rows are on.
func (s *Store) firstVersions(ctx context.Context, rows []*entity.GeneratedDocument) (map[string]string, error) {
	first := make(map[string]string, len(rows))
	if len(rows) == 0 {
		return first, nil
	}
	// climbing is, by the id of a row whose first version is not found yet,
	// the highest version of it that is known.
	climbing := make(map[string]*entity.GeneratedDocument)
	makers := make(map[string]string)
	for _, row := range rows {
		if row.ParentID == "" {
			first[row.ID] = row.ID
			continue
		}
		climbing[row.ID], makers[row.ID] = row, row.UserID
	}
	for steps := 0; len(climbing) > 0 && steps < mostVersions; steps++ {
		ids := make([]string, 0, len(climbing))
		for _, top := range climbing {
			ids = append(ids, top.ParentID)
		}
		made, err := s.dao.ListByIDs(ctx, dao.DB, rows[0].TenantID, ids)
		if err != nil {
			return nil, err
		}
		above := make(map[string]*entity.GeneratedDocument, len(made))
		for _, row := range s.filterScopedDocuments(ctx, made) {
			above[row.ID] = row
		}
		next := make(map[string]*entity.GeneratedDocument)
		for id, top := range climbing {
			parent, found := above[top.ParentID]
			switch {
			case !found || parent.UserID != makers[id]:
				// Nothing above this one is of the document.
				first[id] = top.ID
			case parent.ParentID == "":
				first[id] = parent.ID
			default:
				next[id] = parent
			}
		}
		climbing = next
	}
	for id := range climbing {
		first[id] = id
	}
	return first, nil
}
