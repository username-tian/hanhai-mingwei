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

import "time"

// ModelUsage is the running total of one hour: how often a user of a team
// called one model, with what token counts and with what outcome. One row
// exists per team, user, model, model type, hour and outcome, and every call
// adds to its row.
type ModelUsage struct {
	ID       string `gorm:"column:id;primaryKey;size:32" json:"id"`
	TenantID string `gorm:"column:tenant_id;size:32;not null;default:'';uniqueIndex:idx_model_usage_hourly,priority:1" json:"tenant_id"`
	UserID   string `gorm:"column:user_id;size:32;not null;default:'';uniqueIndex:idx_model_usage_hourly,priority:2" json:"user_id"`
	ModelID  string `gorm:"column:model_id;size:32;not null;default:'';uniqueIndex:idx_model_usage_hourly,priority:3" json:"model_id"`
	// ModelName and ProviderName describe the model on rows whose model has
	// no saved id, such as a built-in one, and keep the row readable on its own.
	ModelName    string `gorm:"column:model_name;size:256;not null;default:''" json:"model_name"`
	ProviderName string `gorm:"column:provider_name;size:128;not null;default:''" json:"provider_name"`
	ModelType    string `gorm:"column:model_type;size:32;not null;default:'';uniqueIndex:idx_model_usage_hourly,priority:4" json:"model_type"`
	// Hour is the start of the hour the calls fell in on the server's
	// calendar, stored as a UTC instant. Quota days and months are cut on that
	// calendar too, so every row lies wholly inside one day and one month of it.
	Hour      time.Time `gorm:"column:hour;not null;uniqueIndex:idx_model_usage_hourly,priority:5" json:"hour"`
	Succeeded bool      `gorm:"column:succeeded;not null;default:false;uniqueIndex:idx_model_usage_hourly,priority:6" json:"succeeded"`

	Calls            int64 `gorm:"column:calls;not null;default:0" json:"calls"`
	PromptTokens     int64 `gorm:"column:prompt_tokens;not null;default:0" json:"prompt_tokens"`
	CompletionTokens int64 `gorm:"column:completion_tokens;not null;default:0" json:"completion_tokens"`
	TotalTokens      int64 `gorm:"column:total_tokens;not null;default:0" json:"total_tokens"`
	// ElapsedMS is the summed wall-clock time of the calls.
	ElapsedMS int64 `gorm:"column:elapsed_ms;not null;default:0" json:"elapsed_ms"`
	BaseModel
}

// TableName specify table name
func (ModelUsage) TableName() string {
	return "model_usage"
}
