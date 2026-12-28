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

package gateway

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

func (s *Service) addUsage(ctx context.Context, row entity.ModelUsage) error {
	return s.usageUpsert(ctx, &row).Create(&row).Error
}

// usageUpsert is the statement that adds one call to the row of its hour,
// creating the row when this is the first call of that hour.
//
// The increments are part of the write, so two calls recorded at the same
// moment both count. The added amounts travel as parameters, which is the one
// spelling MySQL, PostgreSQL and SQLite all read the same way: VALUES(col) is
// MySQL's and excluded.col is PostgreSQL's.
func (s *Service) usageUpsert(ctx context.Context, row *entity.ModelUsage) *gorm.DB {
	now := s.now()
	stamp := now.Truncate(time.Second)
	millis := now.UnixMilli()
	row.ID = common.GenerateToken()
	row.CreateTime, row.CreateDate, row.UpdateTime, row.UpdateDate = &millis, &stamp, &millis, &stamp
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "tenant_id"}, {Name: "user_id"}, {Name: "model_id"},
			{Name: "model_type"}, {Name: "hour"}, {Name: "succeeded"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"calls":             gorm.Expr("calls + ?", row.Calls),
			"prompt_tokens":     gorm.Expr("prompt_tokens + ?", row.PromptTokens),
			"completion_tokens": gorm.Expr("completion_tokens + ?", row.CompletionTokens),
			"total_tokens":      gorm.Expr("total_tokens + ?", row.TotalTokens),
			"elapsed_ms":        gorm.Expr("elapsed_ms + ?", row.ElapsedMS),
			"update_time":       millis,
			"update_date":       stamp,
		}),
	})
}

// relayPollUsage is the name a poll of a relay is kept under in the usage: the
// reading of the result of a task a relay gave the provider. A poll is one
// request to the provider, so it has a row and is counted in it, as a poll. It
// is no call, and is summed as none: the request that gave the provider the
// task was the call.
const relayPollUsage = "relay_poll"

// usageSums sums the usage rows it is selected over, and counts a call where
// it is a call: what the row of a poll holds is summed as polls. COALESCE
// keeps an empty selection at zero instead of NULL.
const usageSums = "COALESCE(SUM(CASE WHEN model_type = '" + relayPollUsage + "' THEN 0 ELSE calls END), 0) AS calls, " +
	"COALESCE(SUM(CASE WHEN succeeded AND model_type <> '" + relayPollUsage + "' THEN calls ELSE 0 END), 0) AS succeeded_calls, " +
	"COALESCE(SUM(CASE WHEN model_type = '" + relayPollUsage + "' THEN calls ELSE 0 END), 0) AS polls, " +
	"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, " +
	"COALESCE(SUM(completion_tokens), 0) AS completion_tokens, " +
	"COALESCE(SUM(total_tokens), 0) AS total_tokens, " +
	"COALESCE(SUM(elapsed_ms), 0) AS elapsed_ms"

// UsageTotals is what a set of calls added up to.
type UsageTotals struct {
	Calls          int64 `json:"calls"`
	SucceededCalls int64 `json:"succeeded_calls"`
	// Polls is how many times the result of a task a relay gave a provider was
	// read. A poll is one request to the provider and no call: it is counted
	// here, and in nothing else.
	Polls            int64 `json:"polls"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	ElapsedMS        int64 `json:"elapsed_ms"`
}

func (t *UsageTotals) add(other UsageTotals) {
	t.Calls += other.Calls
	t.SucceededCalls += other.SucceededCalls
	t.Polls += other.Polls
	t.PromptTokens += other.PromptTokens
	t.CompletionTokens += other.CompletionTokens
	t.TotalTokens += other.TotalTokens
	t.ElapsedMS += other.ElapsedMS
}

// UsageFilter selects the usage to sum up. A field left empty matches every
// team, user or model.
type UsageFilter struct {
	TenantID string
	UserID   string
	ModelID  string
	// From is the first moment counted and To the moment the count stops
	// before. Zero leaves that end open. Usage is summed per hour, so a bound
	// inside an hour leaves that hour's row out.
	From time.Time
	To   time.Time
}

// UsageRow is the usage of one day on the server's calendar, in one team, by
// one user, on one model.
type UsageRow struct {
	Day          time.Time `json:"day"`
	TenantID     string    `json:"tenant_id"`
	UserID       string    `json:"user_id"`
	ModelID      string    `json:"model_id"`
	ModelName    string    `json:"model_name"`
	ProviderName string    `json:"provider_name"`
	UsageTotals
}

// usageQuery is every usage row the filter selects.
func (s *Service) usageQuery(ctx context.Context, filter UsageFilter) *gorm.DB {
	query := s.db.WithContext(ctx).Model(&entity.ModelUsage{})
	if tenant := strings.TrimSpace(filter.TenantID); tenant != "" {
		query = query.Where("tenant_id = ?", tenant)
	}
	if user := strings.TrimSpace(filter.UserID); user != "" {
		query = query.Where("user_id = ?", user)
	}
	if model := strings.TrimSpace(filter.ModelID); model != "" {
		query = query.Where("model_id = ?", model)
	}
	// Hour values are stored as UTC instants, so the bounds are sent in UTC too.
	if !filter.From.IsZero() {
		query = query.Where("hour >= ?", filter.From.UTC())
	}
	if !filter.To.IsZero() {
		query = query.Where("hour < ?", filter.To.UTC())
	}
	return query
}

// usageHour is one group of the sums Usage reads from the store: the usage
// of one hour, team, user and model, over both outcomes.
type usageHour struct {
	Hour             time.Time
	TenantID         string
	UserID           string
	ModelID          string
	ModelName        string
	ProviderName     string
	Calls            int64
	SucceededCalls   int64
	Polls            int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	ElapsedMS        int64
}

// usageHourly is the read behind Usage: the usage of one hour, team, user and
// model, summed.
//
// Usage is already summed per hour, so grouping by what is stored needs no
// date function and reads the same on every database; the day is put together
// from the hour by Usage.
func (s *Service) usageHourly(ctx context.Context, filter UsageFilter) *gorm.DB {
	return s.usageQuery(ctx, filter).
		Select("hour, tenant_id, user_id, model_id, MAX(model_name) AS model_name, MAX(provider_name) AS provider_name, " + usageSums).
		Group("hour, tenant_id, user_id, model_id")
}

// Usage sums the usage the filter selects, per day on the server's calendar,
// team, user and model. The rows come back in that order. UsageTotal is the
// sum over the whole filter, independent of how the rows are paged.
func (s *Service) Usage(ctx context.Context, filter UsageFilter) ([]UsageRow, error) {
	var hours []usageHour
	err := s.usageHourly(ctx, filter).Scan(&hours).Error
	if err != nil {
		return nil, err
	}

	type key struct {
		day                 time.Time
		tenant, user, model string
	}
	rows := make(map[key]*UsageRow, len(hours))
	for _, hour := range hours {
		// The rows were keyed by the hours of this calendar, so a day of it
		// is whole rows.
		day := s.dayOf(hour.Hour)
		k := key{day, hour.TenantID, hour.UserID, hour.ModelID}
		row, ok := rows[k]
		if !ok {
			row = &UsageRow{
				Day: k.day, TenantID: hour.TenantID, UserID: hour.UserID, ModelID: hour.ModelID,
				ModelName: hour.ModelName, ProviderName: hour.ProviderName,
			}
			rows[k] = row
		}
		row.add(UsageTotals{
			Calls: hour.Calls, SucceededCalls: hour.SucceededCalls, Polls: hour.Polls,
			PromptTokens: hour.PromptTokens, CompletionTokens: hour.CompletionTokens,
			TotalTokens: hour.TotalTokens, ElapsedMS: hour.ElapsedMS,
		})
	}
	result := make([]UsageRow, 0, len(rows))
	for _, row := range rows {
		result = append(result, *row)
	}
	slices.SortFunc(result, func(a, b UsageRow) int {
		return cmp.Or(
			a.Day.Compare(b.Day),
			cmp.Compare(a.TenantID, b.TenantID),
			cmp.Compare(a.UserID, b.UserID),
			cmp.Compare(a.ModelID, b.ModelID),
		)
	})
	return result, nil
}

// UsageTotal sums the usage the filter selects, over every day, team, user
// and model.
func (s *Service) UsageTotal(ctx context.Context, filter UsageFilter) (UsageTotals, error) {
	var totals UsageTotals
	err := s.usageQuery(ctx, filter).Select(usageSums).Scan(&totals).Error
	return totals, err
}

// spentIn sums the usage a quota counts: its scope, over one period.
func (s *Service) spentIn(ctx context.Context, quota *entity.ModelQuota, from, until time.Time) (UsageTotals, error) {
	return s.UsageTotal(ctx, UsageFilter{
		TenantID: quota.TenantID, UserID: quota.UserID, ModelID: quota.ModelID,
		From: from, To: until,
	})
}
