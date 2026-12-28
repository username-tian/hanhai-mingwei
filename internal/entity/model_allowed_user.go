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

package entity

// ModelAllowedUser is one user on a model's allow list. A model with no row
// here may be used by everyone.
type ModelAllowedUser struct {
	ID      string `gorm:"column:id;primaryKey;size:32" json:"id"`
	ModelID string `gorm:"column:model_id;size:32;not null;uniqueIndex:idx_model_allowed_user,priority:1" json:"model_id"`
	UserID  string `gorm:"column:user_id;size:32;not null;uniqueIndex:idx_model_allowed_user,priority:2" json:"user_id"`
	BaseModel
}

// TableName specify table name
func (ModelAllowedUser) TableName() string {
	return "model_allowed_user"
}
