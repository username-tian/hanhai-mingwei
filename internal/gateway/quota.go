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
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/modelconfig"
)

// What a quota limits, and for whom.
const (
	quotaScopeTeam = "team"
	quotaScopeUser = "user"
	metricTokens   = "tokens"
	metricCalls    = "calls"
)

// CheckQuota reports whether caller may still use target: every quota that
// covers the call has room left in its current period. A period is a calendar
// day or month on the server's calendar, and a quota is used up once the used
// amount has reached the limit.
//
// The check reads the count that Record writes, so a call is counted only
// once it is over. Two calls that pass the check together can overshoot a
// limit by what they use. That overshoot is bounded by how many calls run at
// once and is accepted, in exchange for never counting a call that was
// refused.
func (s *Service) CheckQuota(ctx context.Context, caller modelconfig.Caller, target *modelconfig.Target) error {
	if target == nil {
		return ErrModelNotFound
	}
	quotas, err := s.matchingQuotas(ctx, caller, target)
	if err != nil {
		return unavailable("read the quotas: %w", err)
	}
	now := s.now()
	for i := range quotas {
		quota := &quotas[i]
		from := s.quotaStart(quota.Period, now)
		used, err := s.spentIn(ctx, quota, from, s.quotaEnd(quota.Period, from))
		if err != nil {
			return unavailable("read the usage of the %s quota: %w", quota.Period, err)
		}
		// Used up as soon as the limit is reached: the next call would be the
		// one past it.
		if quota.MaxTokens > 0 && used.TotalTokens >= quota.MaxTokens {
			return quotaExceeded(newQuotaExceeded(quota, metricTokens, used.TotalTokens))
		}
		if quota.MaxCalls > 0 && used.Calls >= quota.MaxCalls {
			return quotaExceeded(newQuotaExceeded(quota, metricCalls, used.Calls))
		}
	}
	return nil
}

// matchingQuotas lists the quotas that cover a call: for each of team, user
// and model, the quota names the call's own or leaves it open.
func (s *Service) matchingQuotas(ctx context.Context, caller modelconfig.Caller, target *modelconfig.Target) ([]entity.ModelQuota, error) {
	team, user, model := scope(caller, target)
	var quotas []entity.ModelQuota
	err := s.db.WithContext(ctx).
		Where("(tenant_id = '' OR tenant_id = ?) AND (user_id = '' OR user_id = ?) AND (model_id = '' OR model_id = ?)", team, user, model).
		// A period the gateway cannot count never applies.
		Where("period IN ?", []string{entity.QuotaPeriodDay, entity.QuotaPeriodMonth}).
		Order("tenant_id, user_id, model_id, period").
		Find(&quotas).Error
	return quotas, err
}

// quotaStart is the moment the current period began on the gateway's calendar:
// local midnight for a day, the first midnight of the month for a month.
func (s *Service) quotaStart(period string, now time.Time) time.Time {
	loc := s.location()
	local := now.In(loc)
	if period == entity.QuotaPeriodMonth {
		return time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc)
	}
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
}

// quotaEnd is the moment the period that began at from ends: the next local
// midnight, or the first midnight of the next month.
func (s *Service) quotaEnd(period string, from time.Time) time.Time {
	local := from.In(s.location())
	if period == entity.QuotaPeriodMonth {
		return time.Date(local.Year(), local.Month()+1, 1, 0, 0, 0, 0, local.Location())
	}
	return time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, local.Location())
}

// QuotaWindow is the span a quota is counted over on the gateway's calendar:
// the current period of its kind, from the moment it began up to the moment it
// ends. What the quota counts falls in [From, To).
type QuotaWindow struct {
	From time.Time
	To   time.Time
}

// QuotaWindows returns the window each quota is counted over at now, in the
// order the quotas are given: the windows CheckQuota holds a call's usage
// against. A day runs from one local midnight to the next and a month from its
// first midnight to the next month's first, on the gateway's calendar.
//
// A quota whose period the gateway cannot count never applies, so its window
// is the zero time at both ends.
func (s *Service) QuotaWindows(quotas []entity.ModelQuota, now time.Time) []QuotaWindow {
	windows := make([]QuotaWindow, len(quotas))
	for i, quota := range quotas {
		switch quota.Period {
		case entity.QuotaPeriodDay, entity.QuotaPeriodMonth:
			from := s.quotaStart(quota.Period, now)
			windows[i] = QuotaWindow{From: from, To: s.quotaEnd(quota.Period, from)}
		}
	}
	return windows
}

// QuotaUsage is what one quota has used in its current period, and the window
// that period is.
type QuotaUsage struct {
	QuotaWindow
	// Tokens and Calls are what the quota's scope spent in the window, counted
	// as CheckQuota counts a call: the reading of a task's result is no call.
	Tokens int64
	Calls  int64
}

// QuotaUsages says of every quota how much of it its scope has used in the
// period the quota is in, in the order the quotas are given: what CheckQuota
// would hold the quota's limits against at this moment. A quota takes the
// usage of its team, of its user and of its model, each of which it may leave
// open to every one.
//
// The usage is read once for the whole list, from the earliest window's start.
// A window is whole days of the gateway's calendar and so is every row the
// usage is summed by, so a row lies in a window as a whole or not at all. A
// quota whose period the gateway cannot count has used nothing.
func (s *Service) QuotaUsages(ctx context.Context, quotas []entity.ModelQuota) ([]QuotaUsage, error) {
	windows := s.QuotaWindows(quotas, s.now())
	usages := make([]QuotaUsage, len(quotas))
	var since time.Time
	for i, window := range windows {
		usages[i].QuotaWindow = window
		if !window.From.IsZero() && (since.IsZero() || window.From.Before(since)) {
			since = window.From
		}
	}
	if since.IsZero() {
		return usages, nil
	}
	rows, err := s.Usage(ctx, UsageFilter{From: since})
	if err != nil {
		return nil, err
	}
	for i, quota := range quotas {
		for _, row := range rows {
			if quotaHolds(quota, row) && !row.Day.Before(windows[i].From) && row.Day.Before(windows[i].To) {
				usages[i].Tokens += row.TotalTokens
				usages[i].Calls += row.Calls
			}
		}
	}
	return usages, nil
}

// quotaHolds reports whether a usage row lies in a quota's scope: for each of
// team, user and model, the quota names the row's own or leaves it open. It is
// the rule the usage is selected by when a quota is checked.
func quotaHolds(quota entity.ModelQuota, row UsageRow) bool {
	team, user, model := strings.TrimSpace(quota.TenantID), strings.TrimSpace(quota.UserID), strings.TrimSpace(quota.ModelID)
	return (team == "" || team == row.TenantID) &&
		(user == "" || user == row.UserID) &&
		(model == "" || model == row.ModelID)
}

func newQuotaExceeded(quota *entity.ModelQuota, metric string, used int64) QuotaExceeded {
	limit := quota.MaxTokens
	if metric == metricCalls {
		limit = quota.MaxCalls
	}
	scope := quotaScopeTeam
	if quota.UserID != "" {
		scope = quotaScopeUser
	}
	return QuotaExceeded{
		Scope:    scope,
		TenantID: quota.TenantID,
		UserID:   quota.UserID,
		ModelID:  quota.ModelID,
		Period:   quota.Period,
		Metric:   metric,
		Limit:    limit,
		Used:     used,
	}
}

// Quotas lists every quota, by team, user, model and period.
func (s *Service) Quotas(ctx context.Context) ([]entity.ModelQuota, error) {
	var quotas []entity.ModelQuota
	err := s.db.WithContext(ctx).Order("tenant_id, user_id, model_id, period").Find(&quotas).Error
	return quotas, err
}

// SetQuota stores a quota and replaces the one already on its scope, the
// team, user, model and period it names. A quota has to limit something: one
// that limits nothing is not stored, and a quota that should stop applying is
// deleted.
func (s *Service) SetQuota(ctx context.Context, quota *entity.ModelQuota) error {
	if err := ValidateQuota(quota); err != nil {
		return err
	}
	if quota.ID == "" {
		quota.ID = common.GenerateToken()
	}
	now := s.now()
	stamp := now.Truncate(time.Second)
	millis := now.UnixMilli()
	quota.CreateTime, quota.CreateDate, quota.UpdateTime, quota.UpdateDate = &millis, &stamp, &millis, &stamp
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "user_id"}, {Name: "model_id"}, {Name: "period"}},
		DoUpdates: clause.AssignmentColumns([]string{"max_tokens", "max_calls", "update_time", "update_date"}),
	}).Create(quota).Error
}

// ErrInvalidQuota reports a quota that would not limit what it names: an
// unknown period, a negative limit, or no limit at all.
var ErrInvalidQuota = errors.New("gateway: invalid model quota")

// ValidateQuota checks a quota before it is stored. The period has to be one
// the gateway counts, day or month. The scope is free: a quota may hold a
// team, one user of it, or everybody, and one model or every model. A limit
// is zero or more, and zero means unlimited, so at least one of the two has to
// be more than zero.
func ValidateQuota(quota *entity.ModelQuota) error {
	if quota == nil {
		return fmt.Errorf("%w: a quota is required", ErrInvalidQuota)
	}
	if quota.Period != entity.QuotaPeriodDay && quota.Period != entity.QuotaPeriodMonth {
		return fmt.Errorf("%w: period must be %q or %q, not %q", ErrInvalidQuota, entity.QuotaPeriodDay, entity.QuotaPeriodMonth, quota.Period)
	}
	if quota.MaxTokens < 0 || quota.MaxCalls < 0 {
		return fmt.Errorf("%w: limits cannot be negative; zero means unlimited", ErrInvalidQuota)
	}
	if quota.MaxTokens == 0 && quota.MaxCalls == 0 {
		return fmt.Errorf("%w: at least one of max_tokens and max_calls must be greater than zero", ErrInvalidQuota)
	}
	quota.TenantID = strings.TrimSpace(quota.TenantID)
	quota.UserID = strings.TrimSpace(quota.UserID)
	quota.ModelID = strings.TrimSpace(quota.ModelID)
	return nil
}

// DeleteQuota removes the quota with the given id.
func (s *Service) DeleteQuota(ctx context.Context, id string) error {
	deleted := s.db.WithContext(ctx).Where("id = ?", strings.TrimSpace(id)).Delete(&entity.ModelQuota{})
	if deleted.Error != nil {
		return deleted.Error
	}
	if deleted.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
