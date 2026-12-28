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
	"math"
	"slices"
	"strings"
	"time"
)

// The groupings of a usage report. Each sums the usage over one value: a day
// of the gateway's calendar, a team, a user, a model, a provider or a model
// type.
const (
	GroupByDay      = "day"
	GroupByTeam     = "team"
	GroupByUser     = "user"
	GroupByModel    = "model"
	GroupByProvider = "provider"
	GroupByType     = "type"
)

// UsageGroupings lists every grouping of a usage report, the default first.
var UsageGroupings = [...]string{GroupByDay, GroupByTeam, GroupByUser, GroupByModel, GroupByProvider, GroupByType}

// A report covers a bounded window of days. The usage is summed per hour, so
// a report is as long as the days it names, and a day has to be a day of one
// calendar to mean anything: a whole history is read one window at a time.
const (
	// DefaultUsageReportDays is how many days a report covers when it names
	// no first day: the last thirty, the last day included.
	DefaultUsageReportDays = 30
	// MaxUsageReportDays is the most days one report covers.
	MaxUsageReportDays = 366
)

// ErrInvalidUsageReport reports a usage report that cannot be answered: a
// grouping that does not exist, or a window of days that is empty or too long.
var ErrInvalidUsageReport = errors.New("gateway: invalid usage report")

// UsageReportQuery is an administrator's question about the usage: which
// calls, over which days, summed by what. A team, a user or a model left empty
// matches every one.
type UsageReportQuery struct {
	TenantID string
	UserID   string
	ModelID  string
	// From is the first day counted and To the last, on the gateway's
	// calendar. Of each only the date is read. To left at its zero value is
	// the day of the call; From left at its zero value is the day
	// DefaultUsageReportDays before To.
	From, To time.Time
	// GroupBy is one of UsageGroupings. Empty is the first of them.
	GroupBy string
}

// UsageGroup is the usage summed over one value of a report's grouping. The
// field of that grouping is set and the others are left out; a model brings
// its name and its provider, and a user the team they were calling in.
type UsageGroup struct {
	// Day is the first moment of the day on the gateway's calendar.
	Day          *time.Time `json:"day,omitempty"`
	TenantID     string     `json:"tenant_id,omitempty"`
	UserID       string     `json:"user_id,omitempty"`
	ModelID      string     `json:"model_id,omitempty"`
	ModelName    string     `json:"model_name,omitempty"`
	ProviderName string     `json:"provider_name,omitempty"`
	ModelType    string     `json:"model_type,omitempty"`
	UsageTotals
}

// UsageReport answers a UsageReportQuery. Rows holds one UsageGroup per value
// of the grouping, in ascending order of it, and Total is the sum over them
// all.
type UsageReport struct {
	GroupBy string       `json:"group_by"`
	From    time.Time    `json:"from"`
	To      time.Time    `json:"to"`
	Rows    []UsageGroup `json:"rows"`
	Total   UsageTotals  `json:"total"`
}

// usageGroupRow is one group as the store returns it: the columns of every
// grouping, of which a query selects those of one.
type usageGroupRow struct {
	Hour         *time.Time
	TenantID     *string
	UserID       *string
	ModelID      *string
	ModelType    *string
	ModelName    string
	ProviderName string
	UsageTotals
}

// UsageReport sums the usage a query selects, by its grouping. The usage is
// read the way the quota reads it, so the two agree: over the same days of
// the same calendar, and with a day put together from the hours it is made of.
func (s *Service) UsageReport(ctx context.Context, query UsageReportQuery) (UsageReport, error) {
	groupBy := strings.ToLower(strings.TrimSpace(query.GroupBy))
	if groupBy == "" {
		groupBy = UsageGroupings[0]
	}
	if !slices.Contains(UsageGroupings[:], groupBy) {
		return UsageReport{}, fmt.Errorf("%w: group_by must be one of %s, not %q", ErrInvalidUsageReport, strings.Join(UsageGroupings[:], ", "), query.GroupBy)
	}
	from, to, err := s.reportWindow(query.From, query.To)
	if err != nil {
		return UsageReport{}, err
	}
	filter := UsageFilter{
		TenantID: query.TenantID, UserID: query.UserID, ModelID: query.ModelID,
		From: from, To: to.AddDate(0, 0, 1),
	}
	report := UsageReport{GroupBy: groupBy, From: from, To: to, Rows: []UsageGroup{}}
	if groupBy == GroupByDay {
		if err := s.usageByDay(ctx, filter, &report); err != nil {
			return UsageReport{}, err
		}
	} else if err := s.usageByColumn(ctx, filter, groupBy, &report); err != nil {
		return UsageReport{}, err
	}
	if report.Total, err = s.UsageTotal(ctx, filter); err != nil {
		return UsageReport{}, err
	}
	return report, nil
}

// reportWindow is the first and the last day of a report on the gateway's
// calendar. To is the day asked for or today; From is the day asked for or the
// one DefaultUsageReportDays before To.
func (s *Service) reportWindow(from, to time.Time) (time.Time, time.Time, error) {
	loc := s.location()
	if to.IsZero() {
		to = s.dayOf(s.now())
	} else {
		to = time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, loc)
	}
	if from.IsZero() {
		from = to.AddDate(0, 0, -(DefaultUsageReportDays - 1))
	} else {
		from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc)
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: from (%s) is after to (%s)", ErrInvalidUsageReport, from.Format(time.DateOnly), to.Format(time.DateOnly))
	}
	// A day of a calendar with summer time is 23 or 25 hours long, so the
	// count leaves room for an hour at either end.
	if math.Ceil(to.Sub(from).Hours()/24)+1 > MaxUsageReportDays {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: a report covers at most %d days", ErrInvalidUsageReport, MaxUsageReportDays)
	}
	return from, to, nil
}

// usageByDay sums the usage per hour, which is what the store holds, and puts
// the hours of a day of the gateway's calendar together. No date function of
// the store is needed, so the day is the gateway's on every store.
func (s *Service) usageByDay(ctx context.Context, filter UsageFilter, report *UsageReport) error {
	var hours []usageGroupRow
	if err := s.usageQuery(ctx, filter).
		Select("hour, " + usageSums).Group("hour").Order("hour").Scan(&hours).Error; err != nil {
		return err
	}
	for _, hour := range hours {
		// Hour values are stored as UTC instants, so the bounds are sent in
		// UTC too; the day is read off the gateway's calendar. The hours come
		// in order, so the hours of one day follow one another.
		day := s.dayOf(*hour.Hour)
		if last := len(report.Rows) - 1; last < 0 || !report.Rows[last].Day.Equal(day) {
			report.Rows = append(report.Rows, UsageGroup{Day: &day})
		}
		report.Rows[len(report.Rows)-1].add(hour.UsageTotals)
	}
	return nil
}

// usageByColumn sums the usage by a stored column. The grouping names a
// column of the usage, never a value a caller sends.
func (s *Service) usageByColumn(ctx context.Context, filter UsageFilter, groupBy string, report *UsageReport) error {
	var rows []usageGroupRow
	query := s.usageQuery(ctx, filter)
	switch groupBy {
	case GroupByTeam:
		query = query.Select("tenant_id, " + usageSums).Group("tenant_id").Order("tenant_id")
	case GroupByUser:
		query = query.Select("tenant_id, user_id, " + usageSums).Group("tenant_id, user_id").Order("tenant_id, user_id")
	case GroupByModel:
		// A model that was renamed has two names in the store; the latest one
		// is the greatest.
		query = query.Select("model_id, MAX(model_name) AS model_name, MAX(provider_name) AS provider_name, " + usageSums).
			Group("model_id").Order("model_id")
	case GroupByProvider:
		query = query.Select("provider_name, " + usageSums).Group("provider_name").Order("provider_name")
	case GroupByType:
		query = query.Select("model_type, " + usageSums).Group("model_type").Order("model_type")
	}
	if err := query.Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		group := UsageGroup{UsageTotals: row.UsageTotals}
		switch groupBy {
		case GroupByTeam:
			group.TenantID = *row.TenantID
		case GroupByUser:
			group.TenantID, group.UserID = *row.TenantID, *row.UserID
		case GroupByModel:
			group.ModelID, group.ModelName, group.ProviderName = *row.ModelID, row.ModelName, row.ProviderName
		case GroupByProvider:
			group.ProviderName = row.ProviderName
		case GroupByType:
			group.ModelType = *row.ModelType
		}
		report.Rows = append(report.Rows, group)
	}
	return nil
}
