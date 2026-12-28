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

package dao

import (
	"context"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

// ModelAllowedUserDAO is the data access object for the allow lists of models.
type ModelAllowedUserDAO struct{}

// NewModelAllowedUserDAO create the allow list DAO.
func NewModelAllowedUserDAO() *ModelAllowedUserDAO {
	return &ModelAllowedUserDAO{}
}

// UserIDsByModelIDs lists, per model id, the users allowed to use the model, in
// a stable order. A model with no allow list is absent from the result.
//
// A list that cannot be read is reported as that, never as "no restriction":
// a store without the model_allowed_user table is one that was not migrated,
// and reading it as a store where every model is everyone's would open every
// restricted model.
func (dao *ModelAllowedUserDAO) UserIDsByModelIDs(ctx context.Context, db *gorm.DB, modelIDs []string) (map[string][]string, error) {
	lists := make(map[string][]string, len(modelIDs))
	if len(modelIDs) == 0 {
		return lists, nil
	}
	var rows []entity.ModelAllowedUser
	err := db.WithContext(ctx).Where("model_id IN ?", modelIDs).Order("model_id, user_id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		lists[row.ModelID] = append(lists[row.ModelID], row.UserID)
	}
	return lists, nil
}

// VisibleTo narrows a query over tenant_model to the models userID may be
// offered: those with no allow list, and those whose list has the user on it.
// It is the rule the model gateway holds a call to, read ahead of the call.
//
// A list that cannot be read fails the query: it is never taken for no
// restriction.
func (dao *ModelAllowedUserDAO) VisibleTo(userID string, query *gorm.DB) *gorm.DB {
	return query.Where(`(NOT EXISTS (SELECT 1 FROM model_allowed_user allowed WHERE allowed.model_id = tenant_model.id)
		OR EXISTS (SELECT 1 FROM model_allowed_user allowed WHERE allowed.model_id = tenant_model.id AND allowed.user_id = ?))`, userID)
}

// ReplaceForModel makes users the whole allow list of one model: the rows the
// model has go, and one row is written per user. users must hold no blank and
// no duplicate. db may be a transaction, which is what keeps a model's other
// changes and its allow list together.
func (dao *ModelAllowedUserDAO) ReplaceForModel(ctx context.Context, db *gorm.DB, modelID string, users []string) error {
	if err := db.WithContext(ctx).Where("model_id = ?", modelID).Delete(&entity.ModelAllowedUser{}).Error; err != nil {
		return err
	}
	if len(users) == 0 {
		return nil
	}
	rows := make([]entity.ModelAllowedUser, 0, len(users))
	for _, user := range users {
		rows = append(rows, entity.ModelAllowedUser{ID: common.GenerateToken(), ModelID: modelID, UserID: user})
	}
	return db.WithContext(ctx).Create(&rows).Error
}

// DeleteByModelIDs removes the allow lists of the models. A list that cannot
// be removed is reported, so a model is never deleted behind a list that
// restricts it.
func (dao *ModelAllowedUserDAO) DeleteByModelIDs(ctx context.Context, db *gorm.DB, modelIDs []string) error {
	if len(modelIDs) == 0 {
		return nil
	}
	return db.WithContext(ctx).Where("model_id IN ?", modelIDs).Delete(&entity.ModelAllowedUser{}).Error
}
