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

// Quota periods. Usage is summed over the calendar day or the calendar month,
// on the server's calendar.
const (
	QuotaPeriodDay   = "day"
	QuotaPeriodMonth = "month"
)

// ModelQuota limits what a team, one user of it, or everyone may spend on one
// model or on every model, over a calendar day or month on the server's
// calendar. An empty TenantID matches every team, an empty UserID the whole
// team and an empty ModelID every model; a zero limit is unlimited.
type ModelQuota struct {
	ID        string `gorm:"column:id;primaryKey;size:32" json:"id"`
	TenantID  string `gorm:"column:tenant_id;size:32;not null;default:'';uniqueIndex:idx_model_quota_scope,priority:1" json:"tenant_id"`
	UserID    string `gorm:"column:user_id;size:32;not null;default:'';uniqueIndex:idx_model_quota_scope,priority:2" json:"user_id"`
	ModelID   string `gorm:"column:model_id;size:32;not null;default:'';uniqueIndex:idx_model_quota_scope,priority:3" json:"model_id"`
	Period    string `gorm:"column:period;size:8;not null;uniqueIndex:idx_model_quota_scope,priority:4" json:"period"`
	MaxTokens int64  `gorm:"column:max_tokens;not null;default:0" json:"max_tokens"`
	MaxCalls  int64  `gorm:"column:max_calls;not null;default:0" json:"max_calls"`
	BaseModel
}

// TableName specify table name
func (ModelQuota) TableName() string {
	return "model_quota"
}
