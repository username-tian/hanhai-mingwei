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
	"encoding/json"
	"errors"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
)

// What the pipeline is given from the register: what the user rejected
// before, and which models the user may ask to read a page.

// mostRejections is how many of a user's rejections are kept and told to the
// model: the latest.
const mostRejections = 10

// designMemory is the design memory as the pipeline reads and writes it. It
// is docgen.Memory over the register.
type designMemory struct {
	dao *dao.GeneratedDesignMemoryDAO
}

var _ docgen.Memory = (*designMemory)(nil)

// Rejected lists what the user rejected, oldest first, and names the memory.
func (m *designMemory) Rejected(ctx context.Context, userID string) (string, []docgen.Rejection, error) {
	_, tenantID := identity(ctx)
	if userID == "" {
		return "", nil, nil
	}
	row, err := m.dao.GetForUser(ctx, dao.DB, tenantID, userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	rejected, err := readRejections(row.Rejected)
	if err != nil {
		return "", nil, err
	}
	return row.ID, rejected, nil
}

// Reject records that the user rejected a direction. The same direction
// turned down for the same reason is not kept twice.
func (m *designMemory) Reject(ctx context.Context, userID string, rejection docgen.Rejection) error {
	_, tenantID := identity(ctx)
	if userID == "" {
		return nil
	}
	row, err := m.dao.GetForUser(ctx, dao.DB, tenantID, userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row = &entity.GeneratedDesignMemory{ID: common.GenerateToken(), TenantID: tenantID, UserID: userID}
	} else if err != nil {
		return err
	}
	kept, err := readRejections(row.Rejected)
	if err != nil {
		return err
	}
	fresh := make([]docgen.Rejection, 0, len(kept)+1)
	for _, have := range kept {
		if have.Direction != rejection.Direction || have.Reason != rejection.Reason {
			fresh = append(fresh, have)
		}
	}
	fresh = append(fresh, rejection)
	if len(fresh) > mostRejections {
		fresh = fresh[len(fresh)-mostRejections:]
	}
	row.Rejected = nil
	if encoded, err := json.Marshal(fresh); err == nil {
		text := string(encoded)
		row.Rejected = &text
	}
	return m.dao.Save(ctx, dao.DB, row)
}

func readRejections(kept *string) ([]docgen.Rejection, error) {
	if kept == nil || *kept == "" {
		return nil, nil
	}
	var rejected []docgen.Rejection
	if err := json.Unmarshal([]byte(*kept), &rejected); err != nil {
		return nil, err
	}
	return rejected, nil
}

// visionModels lists, by reference, the team's chat models the caller may
// use. Which of them reads images is the model gateway's to say: it is asked
// of each, in this order, by the pipeline's critic.
func visionModels(ctx context.Context) ([]string, error) {
	userID, tenantID := identity(ctx)
	if userID == "" || tenantID == "" {
		return nil, nil
	}
	allowed := dao.NewModelAllowedUserDAO()
	models, err := dao.NewTenantModelDAO().ListByTenantIDAndModelType(ctx, dao.DB, tenantID, int(entity.ModelTypeChat), func(query *gorm.DB) *gorm.DB {
		return allowed.VisibleTo(userID, query)
	})
	if err != nil {
		return nil, err
	}
	references := make([]string, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, model := range models {
		if model == nil || model.ID == "" || seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		references = append(references, model.ID)
	}
	return references, nil
}
