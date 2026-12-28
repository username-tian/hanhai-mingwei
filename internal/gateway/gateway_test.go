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
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

const (
	teamID  = "team-1"
	ownerID = "owner-1"
	adminID = "admin-1"
)

// The calendars the tests count on. Fixed zones need no zone database.
var (
	beijing = time.FixedZone("UTC+8", 8*3600)
	delhi   = time.FixedZone("UTC+5:30", 5*3600+30*60)
	newYork = time.FixedZone("UTC-5", -5*3600)
)

// localTime is the moment a wall-clock reading names on a calendar.
func localTime(loc *time.Location, year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, loc)
}

// clock is the gateway's clock, moved by hand.
type clock struct{ at time.Time }

func at(hour, minute int) time.Time {
	return time.Date(2026, time.December, 11, hour, minute, 0, 0, time.UTC)
}

// decemberDay is midnight of a day in December 2026, in UTC.
func decemberDay(day int) time.Time {
	return time.Date(2026, time.December, day, 0, 0, 0, 0, time.UTC)
}

// newTestService gives a gateway over team-1, with an owner, an admin and two
// ordinary members. Its clock reads 10:30 UTC on 11 December 2026 and its
// calendar is UTC's. A test of another calendar sets svc.loc.
func newTestService(t *testing.T) (*Service, *clock) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("acquire sql.DB: %v", err)
	}
	// An in-memory SQLite database is a separate database per connection; one
	// pinned connection keeps every query on the migrated schema.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.ModelQuota{}, &entity.ModelUsage{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	joined := entity.TenantMembershipStatusJoined
	for _, row := range []*entity.UserTenant{
		{ID: "ut-owner", UserID: ownerID, TenantID: teamID, Role: string(permission.RoleOwner), Status: &joined},
		{ID: "ut-admin", UserID: adminID, TenantID: teamID, Role: string(permission.RoleAdmin), Status: &joined},
		{ID: "ut-member-1", UserID: "member-1", TenantID: teamID, Role: string(permission.RoleNormal), Status: &joined},
		{ID: "ut-member-2", UserID: "member-2", TenantID: teamID, Role: string(permission.RoleNormal), Status: &joined},
		{ID: "ut-team-2", UserID: "owner-2", TenantID: "team-2", Role: string(permission.RoleOwner), Status: &joined},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %s: %v", row.ID, err)
		}
	}
	svc := New(db)
	clk := &clock{at: at(10, 30)}
	svc.now = func() time.Time { return clk.at }
	svc.loc = time.UTC
	return svc, clk
}

func member(userID string) modelconfig.Caller {
	return modelconfig.Caller{UserID: userID, TenantID: teamID}
}

func model(id string) *modelconfig.Target {
	return &modelconfig.Target{
		ModelID: id, ModelName: "glm-test", ProviderName: "ZHIPU-AI", TenantID: teamID,
		ModelType: entity.ModelTypeChat,
		Capabilities: modelconfig.Capabilities{
			Thinking: modelconfig.Thinking{Supported: true},
		},
	}
}

// chatTarget is model-1 behind an allow list when one is given.
func chatTarget(allow ...string) *modelconfig.Target {
	target := model("model-1")
	target.AllowUsers = allow
	return target
}

func spentTokens(total int) common.ModelUsage {
	return common.ModelUsage{InputTokens: total, TotalTokens: total}
}

// recordRequest records a call made at when that asked request of the model.
func recordRequest(t *testing.T, svc *Service, clk *clock, when time.Time, caller modelconfig.Caller, target *modelconfig.Target, request Request, usage common.ModelUsage, elapsed time.Duration, succeeded bool) {
	t.Helper()
	clk.at = when
	if err := svc.Record(t.Context(), caller, target, request, usage, elapsed, succeeded); err != nil {
		t.Fatalf("Record: %v", err)
	}
}

// record records a call made at when that asked nothing of the model beyond
// using it.
func record(t *testing.T, svc *Service, clk *clock, when time.Time, caller modelconfig.Caller, target *modelconfig.Target, usage common.ModelUsage, elapsed time.Duration, succeeded bool) {
	t.Helper()
	recordRequest(t, svc, clk, when, caller, target, Request{}, usage, elapsed, succeeded)
}

// usageRows reads the usage, an hour's successful rows before its failed ones.
func usageRows(t *testing.T, svc *Service) []entity.ModelUsage {
	t.Helper()
	var rows []entity.ModelUsage
	if err := svc.db.Order("hour, user_id, model_id, succeeded DESC").Find(&rows).Error; err != nil {
		t.Fatalf("read usage: %v", err)
	}
	return rows
}

// captureAudit collects the audit events recorded during a test.
func captureAudit(t *testing.T) *[]audit.Event {
	t.Helper()
	events := &[]audit.Event{}
	original := audit.Record
	audit.Record = func(event audit.Event) { *events = append(*events, event) }
	t.Cleanup(func() { audit.Record = original })
	return events
}

func detailOf(t *testing.T, event audit.Event) map[string]any {
	t.Helper()
	var detail map[string]any
	if err := json.Unmarshal(event.Detail, &detail); err != nil {
		t.Fatalf("decode the audit detail %s: %v", event.Detail, err)
	}
	return detail
}

func TestAuthorize(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := t.Context()
	listed := chatTarget("member-1")
	personal := model(ownerID)
	personal.AllowUsers = []string{"someone-else"}

	for _, tc := range []struct {
		name    string
		caller  modelconfig.Caller
		target  *modelconfig.Target
		want    error
		wantMsg string
	}{
		{name: "no allow list is everyone's", caller: modelconfig.Caller{UserID: "stranger", TenantID: teamID}, target: chatTarget()},
		{name: "listed user", caller: member("member-1"), target: listed},
		{
			name: "unlisted member is refused", caller: member("member-9"), target: listed,
			want: ErrModelNotAllowed, wantMsg: `user member-9 is not on the allow list of model "glm-test"`,
		},
		{name: "the team's owner is not held by the list", caller: member(ownerID), target: listed},
		{name: "the team's admin is not held by the list", caller: member(adminID), target: listed},
		{
			name: "the owner of another team is held by the list", caller: modelconfig.Caller{UserID: "owner-2", TenantID: teamID},
			target: listed, want: ErrModelNotAllowed,
		},
		{name: "a personal team is its user's own", caller: modelconfig.Caller{UserID: ownerID, TenantID: ownerID}, target: personal},
		{name: "a service caller was authorized to its resource already", caller: modelconfig.Caller{TenantID: teamID}, target: listed},
		{name: "no model", caller: member("member-1"), target: nil, want: ErrModelNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.Authorize(ctx, tc.caller, tc.target)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Authorize: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("Authorize: error = %v, want %v", err, tc.want)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("Authorize: error = %q, want it to say %q", err, tc.wantMsg)
			}
		})
	}
}

func TestAuthorizeFailsClosedWhenTheMembershipCannotBeRead(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.db.Migrator().DropTable(&entity.UserTenant{}); err != nil {
		t.Fatalf("drop the memberships: %v", err)
	}
	err := svc.Authorize(t.Context(), member("member-9"), chatTarget("member-1"))
	if !errors.Is(err, ErrGatewayUnavailable) || errors.Is(err, ErrModelNotAllowed) {
		t.Fatalf("Authorize: error = %v, want ErrGatewayUnavailable", err)
	}
}

func TestQuotaRefusalIsExactAndCarriesTheDetail(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := t.Context()
	caller, target := member("member-1"), chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxTokens: 100}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}

	record(t, svc, clk, at(9, 0), caller, target, spentTokens(60), time.Second, true)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota below the limit: %v", err)
	}
	// The limit is used up as soon as it is reached: the next call would be
	// the one past it.
	record(t, svc, clk, at(9, 5), caller, target, spentTokens(40), time.Second, true)
	err := svc.CheckQuota(ctx, caller, target)
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("CheckQuota at the limit: error = %v, want ErrQuotaExceeded", err)
	}
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != CodeQuotaExceeded || refusal.Reason != ErrQuotaExceeded.Reason {
		t.Fatalf("refusal = %+v, want a quota refusal that reads like the sentinel", err)
	}
	want := QuotaExceeded{
		Scope: "team", TenantID: teamID, Period: "day", Metric: "tokens", Limit: 100, Used: 100,
	}
	if !reflect.DeepEqual(*refusal.Quota, want) {
		t.Fatalf("quota detail = %+v, want %+v", *refusal.Quota, want)
	}
	for _, part := range []string{"the day tokens quota for team team-1 on every model is exceeded", "100 of 100 tokens used"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("refusal %q does not say %q", err, part)
		}
	}
}

func TestCheckQuotaDayWindow(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := t.Context()
	caller, target := member("member-1"), chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxTokens: 100}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	// Yesterday's usage is outside the calendar day.
	record(t, svc, clk, time.Date(2026, time.December, 10, 23, 30, 0, 0, time.UTC), caller, target, spentTokens(80), time.Second, true)
	record(t, svc, clk, at(0, 10), caller, target, spentTokens(20), time.Second, true)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota with 20 of today's 100 used: %v", err)
	}
	record(t, svc, clk, at(8, 0), caller, target, spentTokens(80), time.Second, true)
	if err := svc.CheckQuota(ctx, caller, target); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("CheckQuota with 100 of today's 100 used: error = %v, want ErrQuotaExceeded", err)
	}
}

func TestCheckQuotaMonthWindow(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := t.Context()
	caller, target := member("member-1"), chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodMonth, MaxTokens: 100}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	// The last hour of November is outside the calendar month.
	record(t, svc, clk, time.Date(2026, time.November, 30, 23, 30, 0, 0, time.UTC), caller, target, spentTokens(60), time.Second, true)
	record(t, svc, clk, time.Date(2026, time.December, 1, 0, 30, 0, 0, time.UTC), caller, target, spentTokens(50), time.Second, true)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota with 50 of the month's 100 used: %v", err)
	}
	record(t, svc, clk, at(9, 0), caller, target, spentTokens(50), time.Second, true)
	err := svc.CheckQuota(ctx, caller, target)
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("CheckQuota with 100 of the month's 100 used: error = %v, want ErrQuotaExceeded", err)
	}
	var refusal *Error
	if errors.As(err, &refusal) && !reflect.DeepEqual(*refusal.Quota, QuotaExceeded{
		Scope: "team", TenantID: teamID, Period: "month", Metric: "tokens", Limit: 100, Used: 100,
	}) {
		t.Fatalf("quota detail = %+v, want the month period with 100 used", *refusal.Quota)
	}
}

func TestQuotaWindowsFollowTheServerCalendar(t *testing.T) {
	// A day runs from one local midnight to the next, and a month from its
	// first midnight to the next month's first, on whatever calendar the
	// server keeps. The bounds are instants, so they are the same moment
	// wherever they are read.
	for _, tc := range []struct {
		name string
		loc  *time.Location
		now  time.Time
		// day and month are the first moment of the period now falls in and
		// the first moment after it.
		day, month [2]time.Time
	}{
		{
			name: "an evening east of UTC", loc: beijing,
			now:   localTime(beijing, 2026, time.December, 11, 23, 30),
			day:   [2]time.Time{localTime(beijing, 2026, time.December, 11, 0, 0), localTime(beijing, 2026, time.December, 12, 0, 0)},
			month: [2]time.Time{localTime(beijing, 2026, time.December, 1, 0, 0), localTime(beijing, 2027, time.January, 1, 0, 0)},
		},
		{
			name: "the last night of a month west of UTC", loc: newYork,
			now:   localTime(newYork, 2026, time.December, 31, 23, 30),
			day:   [2]time.Time{localTime(newYork, 2026, time.December, 31, 0, 0), localTime(newYork, 2027, time.January, 1, 0, 0)},
			month: [2]time.Time{localTime(newYork, 2026, time.December, 1, 0, 0), localTime(newYork, 2027, time.January, 1, 0, 0)},
		},
		{
			name: "the first morning of a year east of UTC", loc: beijing,
			now:   localTime(beijing, 2027, time.January, 1, 0, 30),
			day:   [2]time.Time{localTime(beijing, 2027, time.January, 1, 0, 0), localTime(beijing, 2027, time.January, 2, 0, 0)},
			month: [2]time.Time{localTime(beijing, 2027, time.January, 1, 0, 0), localTime(beijing, 2027, time.February, 1, 0, 0)},
		},
		{
			name: "the last day of a month that is not a leap year", loc: delhi,
			now:   localTime(delhi, 2027, time.February, 28, 12, 0),
			day:   [2]time.Time{localTime(delhi, 2027, time.February, 28, 0, 0), localTime(delhi, 2027, time.March, 1, 0, 0)},
			month: [2]time.Time{localTime(delhi, 2027, time.February, 1, 0, 0), localTime(delhi, 2027, time.March, 1, 0, 0)},
		},
		{
			name: "a leap day", loc: delhi,
			now:   localTime(delhi, 2028, time.February, 29, 12, 0),
			day:   [2]time.Time{localTime(delhi, 2028, time.February, 29, 0, 0), localTime(delhi, 2028, time.March, 1, 0, 0)},
			month: [2]time.Time{localTime(delhi, 2028, time.February, 1, 0, 0), localTime(delhi, 2028, time.March, 1, 0, 0)},
		},
		{
			name: "the last day of a year on UTC", loc: time.UTC,
			now:   localTime(time.UTC, 2026, time.December, 31, 12, 0),
			day:   [2]time.Time{localTime(time.UTC, 2026, time.December, 31, 0, 0), localTime(time.UTC, 2027, time.January, 1, 0, 0)},
			month: [2]time.Time{localTime(time.UTC, 2026, time.December, 1, 0, 0), localTime(time.UTC, 2027, time.January, 1, 0, 0)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newTestService(t)
			svc.loc = tc.loc
			for period, want := range map[string][2]time.Time{entity.QuotaPeriodDay: tc.day, entity.QuotaPeriodMonth: tc.month} {
				from := svc.quotaStart(period, tc.now)
				if !from.Equal(want[0]) {
					t.Errorf("the %s begins at %s, want %s", period, from, want[0])
				}
				if until := svc.quotaEnd(period, from); !until.Equal(want[1]) {
					t.Errorf("the %s ends at %s, want %s", period, until, want[1])
				}
			}
		})
	}
}

func TestCheckQuotaCountsTheDayOnTheServerCalendar(t *testing.T) {
	// The server keeps the calendar of UTC+8. A call at 23:30 counts for that
	// day and one at 00:30 the next morning for the next, although a UTC clock
	// gives both calls the same date.
	svc, clk := newTestService(t)
	svc.loc = beijing
	ctx := t.Context()
	caller, target := member("member-1"), chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxTokens: 100}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}

	record(t, svc, clk, localTime(beijing, 2026, time.December, 11, 23, 30), caller, target, spentTokens(80), time.Second, true)
	clk.at = localTime(beijing, 2026, time.December, 11, 23, 50)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota at 23:50 with 80 of the day's 100 used: %v", err)
	}
	// Ten minutes later it is the next day: the quota starts over.
	clk.at = localTime(beijing, 2026, time.December, 12, 0, 10)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota at 00:10 with nothing used on the new day: %v, want room", err)
	}
	record(t, svc, clk, localTime(beijing, 2026, time.December, 12, 0, 30), caller, target, spentTokens(20), time.Second, true)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota with 20 of the new day's 100 used: %v, want room", err)
	}
	record(t, svc, clk, localTime(beijing, 2026, time.December, 12, 12, 0), caller, target, spentTokens(80), time.Second, true)
	err := svc.CheckQuota(ctx, caller, target)
	var refusal *Error
	if !errors.Is(err, ErrQuotaExceeded) || !errors.As(err, &refusal) || refusal.Quota == nil || refusal.Quota.Used != 100 {
		t.Fatalf("CheckQuota with 100 of the new day's 100 used: error = %v, want the refusal with 100 used", err)
	}
}

func TestCheckQuotaCountsTheMonthOnTheServerCalendar(t *testing.T) {
	for _, tc := range []struct {
		name string
		loc  *time.Location
		// lastNight is the last night of December and firstMorning the first
		// morning of January, on the server's calendar.
		lastNight, firstMorning time.Time
	}{
		{
			name: "east of UTC, where the year starts before it does on UTC", loc: beijing,
			lastNight: localTime(beijing, 2026, time.December, 31, 23, 30), firstMorning: localTime(beijing, 2027, time.January, 1, 0, 30),
		},
		{
			name: "west of UTC, where the old year ends after it does on UTC", loc: newYork,
			lastNight: localTime(newYork, 2026, time.December, 31, 23, 30), firstMorning: localTime(newYork, 2027, time.January, 1, 0, 30),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, clk := newTestService(t)
			svc.loc = tc.loc
			ctx := t.Context()
			caller, target := member("member-1"), chatTarget()
			if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodMonth, MaxTokens: 100}); err != nil {
				t.Fatalf("SetQuota: %v", err)
			}

			record(t, svc, clk, tc.lastNight, caller, target, spentTokens(80), time.Second, true)
			// The new month's quota does not carry December's usage over.
			clk.at = tc.firstMorning
			if err := svc.CheckQuota(ctx, caller, target); err != nil {
				t.Fatalf("CheckQuota on the first morning with nothing used of the month: %v, want room", err)
			}
			record(t, svc, clk, tc.firstMorning, caller, target, spentTokens(20), time.Second, true)
			clk.at = tc.firstMorning.Add(10 * time.Minute)
			if err := svc.CheckQuota(ctx, caller, target); err != nil {
				t.Fatalf("CheckQuota with 20 of the month's 100 used: %v, want room", err)
			}
			// The month's last night is still the month, wherever its instant
			// falls on a UTC calendar.
			lastNight := localTime(tc.loc, 2027, time.January, 31, 23, 30)
			record(t, svc, clk, lastNight, caller, target, spentTokens(80), time.Second, true)
			clk.at = lastNight.Add(29 * time.Minute)
			err := svc.CheckQuota(ctx, caller, target)
			var refusal *Error
			if !errors.Is(err, ErrQuotaExceeded) || !errors.As(err, &refusal) || refusal.Quota == nil || refusal.Quota.Used != 100 {
				t.Fatalf("CheckQuota at the end of the month: error = %v, want the refusal with 100 used", err)
			}

			// Each call is summed under its own month of the calendar.
			newYear, afterJanuary := localTime(tc.loc, 2027, time.January, 1, 0, 0), localTime(tc.loc, 2027, time.February, 1, 0, 0)
			for _, month := range []struct {
				name   string
				filter UsageFilter
				tokens int64
			}{
				{name: "December", filter: UsageFilter{To: newYear}, tokens: 80},
				{name: "January", filter: UsageFilter{From: newYear, To: afterJanuary}, tokens: 100},
				{name: "February", filter: UsageFilter{From: afterJanuary}, tokens: 0},
			} {
				total, err := svc.UsageTotal(ctx, month.filter)
				if err != nil || total.TotalTokens != month.tokens {
					t.Errorf("the usage of %s = (%+v, %v), want %d tokens", month.name, total, err, month.tokens)
				}
			}
		})
	}
}

func TestRecordKeysTheUsageByTheLocalHour(t *testing.T) {
	// A usage row is keyed by the start of the hour the call fell in on the
	// server's calendar. The days of that calendar start on its hour, so they
	// are whole rows. On a calendar offset by half an hour the hours are not
	// UTC's: two calls of one UTC hour fall in two days.
	svc, clk := newTestService(t)
	svc.loc = delhi
	ctx := t.Context()
	caller, target := member("member-1"), chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxTokens: 100}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}

	// 18:15 and 18:45 in UTC, both on 11 December for UTC.
	late, early := localTime(delhi, 2026, time.December, 11, 23, 45), localTime(delhi, 2026, time.December, 12, 0, 15)
	record(t, svc, clk, late, caller, target, spentTokens(80), time.Second, true)
	record(t, svc, clk, early, caller, target, spentTokens(30), time.Second, true)

	rows := usageRows(t, svc)
	want := []time.Time{localTime(delhi, 2026, time.December, 11, 23, 0).UTC(), localTime(delhi, 2026, time.December, 12, 0, 0).UTC()}
	if len(rows) != len(want) {
		t.Fatalf("usage rows = %d, want one per hour of the calendar: %+v", len(rows), rows)
	}
	for i, hour := range want {
		if !rows[i].Hour.Equal(hour) {
			t.Errorf("row %d is keyed by %s, want the start of its hour on the calendar, %s", i, rows[i].Hour, hour)
		}
	}
	if rows[0].TotalTokens != 80 || rows[1].TotalTokens != 30 {
		t.Errorf("the calls were summed as %d and %d tokens, want 80 and 30", rows[0].TotalTokens, rows[1].TotalTokens)
	}

	// The day is cut between the two rows.
	clk.at = late.Add(14 * time.Minute)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota at 23:59 with 80 of the day's 100 used: %v", err)
	}
	clk.at = early.Add(5 * time.Minute)
	if err := svc.CheckQuota(ctx, caller, target); err != nil {
		t.Fatalf("CheckQuota at 00:20 with 30 of the new day's 100 used: %v, want room", err)
	}
}

func TestCheckQuotaCallLimit(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := t.Context()
	caller, target := member("member-1"), chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, UserID: "member-1", ModelID: "model-1", Period: entity.QuotaPeriodDay, MaxCalls: 3}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	for i := range 3 {
		if err := svc.CheckQuota(ctx, caller, target); err != nil {
			t.Fatalf("CheckQuota before call %d: %v", i+1, err)
		}
		// A large token count does not matter: only calls are limited.
		record(t, svc, clk, at(9, i), caller, target, spentTokens(1000), time.Second, true)
	}
	err := svc.CheckQuota(ctx, caller, target)
	if !errors.Is(err, ErrQuotaExceeded) || !strings.Contains(err.Error(), "3 of 3 calls used") {
		t.Fatalf("CheckQuota after 3 calls: error = %v, want the calls refusal", err)
	}
	var refusal *Error
	if !errors.As(err, &refusal) || !reflect.DeepEqual(*refusal.Quota, QuotaExceeded{
		Scope: "user", TenantID: teamID, UserID: "member-1", ModelID: "model-1", Period: "day", Metric: "calls", Limit: 3, Used: 3,
	}) {
		t.Fatalf("quota detail = %+v", refusal.Quota)
	}
}

func TestCheckQuotaCountsCallsOnBothOutcomes(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := t.Context()
	caller, target := member("member-1"), chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxCalls: 2}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	// A failed call reached the provider and is spent like a successful one.
	record(t, svc, clk, at(9, 0), caller, target, spentTokens(10), time.Second, true)
	record(t, svc, clk, at(9, 1), caller, target, spentTokens(10), time.Second, false)
	if err := svc.CheckQuota(ctx, caller, target); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("CheckQuota after a success and a failure: error = %v, want ErrQuotaExceeded", err)
	}
}

// modelCall is a call the wildcard test records or checks: who makes it and
// on which model.
type modelCall struct {
	caller modelconfig.Caller
	model  string
}

func TestCheckQuotaMatchesWildcards(t *testing.T) {
	ctx := t.Context()
	team2 := modelconfig.Caller{UserID: "owner-2", TenantID: "team-2"}
	// The caller has no team, so its usage counts for the team that owns the model.
	service := modelconfig.Caller{}

	for _, tc := range []struct {
		name    string
		quota   entity.ModelQuota
		spent   []modelCall
		check   modelCall
		refused bool
	}{
		{
			name:    "a team quota holds every member and model",
			quota:   entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxCalls: 2},
			spent:   []modelCall{{member("member-1"), "model-1"}, {member("member-2"), "model-2"}},
			check:   modelCall{member("member-1"), "model-1"},
			refused: true,
		},
		{
			name:  "a team quota leaves other teams alone",
			quota: entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent: []modelCall{{member("member-1"), "model-1"}},
			check: modelCall{team2, "model-1"},
		},
		{
			name:    "a user quota follows the user across teams and models",
			quota:   entity.ModelQuota{UserID: "member-1", Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent:   []modelCall{{member("member-1"), "model-1"}},
			check:   modelCall{modelconfig.Caller{UserID: "member-1", TenantID: "team-2"}, "model-2"},
			refused: true,
		},
		{
			name:  "a user quota holds only that user",
			quota: entity.ModelQuota{TenantID: teamID, UserID: "member-1", Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent: []modelCall{{member("member-1"), "model-1"}},
			check: modelCall{member("member-2"), "model-1"},
		},
		{
			name:    "a model quota holds every team",
			quota:   entity.ModelQuota{ModelID: "model-1", Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent:   []modelCall{{member("member-1"), "model-1"}},
			check:   modelCall{team2, "model-1"},
			refused: true,
		},
		{
			name:  "a model quota leaves other models alone",
			quota: entity.ModelQuota{ModelID: "model-1", Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent: []modelCall{{member("member-1"), "model-1"}},
			check: modelCall{member("member-1"), "model-2"},
		},
		{
			name:  "a quota on another model does not apply",
			quota: entity.ModelQuota{TenantID: teamID, ModelID: "model-9", Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent: []modelCall{{member("member-1"), "model-1"}},
			check: modelCall{member("member-1"), "model-1"},
		},
		{
			name:  "an unlimited quota never refuses",
			quota: entity.ModelQuota{Period: entity.QuotaPeriodDay},
			spent: []modelCall{{member("member-1"), "model-1"}},
			check: modelCall{member("member-1"), "model-1"},
		},
		{
			name:  "a user quota does not hold a service caller",
			quota: entity.ModelQuota{TenantID: teamID, UserID: "member-1", Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent: []modelCall{{member("member-1"), "model-1"}},
			check: modelCall{service, "model-1"},
		},
		{
			name:    "a team quota holds a service caller, counted for the model's team",
			quota:   entity.ModelQuota{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxCalls: 1},
			spent:   []modelCall{{service, "model-1"}},
			check:   modelCall{service, "model-1"},
			refused: true,
		},
		{
			name:  "a period the gateway cannot count never applies",
			quota: entity.ModelQuota{TenantID: teamID, Period: "week", MaxCalls: 1},
			spent: []modelCall{{member("member-1"), "model-1"}},
			check: modelCall{member("member-1"), "model-1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, clk := newTestService(t)
			// SetQuota refuses a period the gateway cannot count and a quota
			// that limits nothing, so those are written by hand.
			if stored := (tc.quota.MaxTokens > 0 || tc.quota.MaxCalls > 0) &&
				(tc.quota.Period == entity.QuotaPeriodDay || tc.quota.Period == entity.QuotaPeriodMonth); stored {
				if err := svc.SetQuota(ctx, &tc.quota); err != nil {
					t.Fatalf("SetQuota: %v", err)
				}
			} else {
				stray := tc.quota
				stray.ID = "quota-unstored"
				if err := svc.db.Create(&stray).Error; err != nil {
					t.Fatalf("write the unstored quota: %v", err)
				}
			}
			for i, call := range tc.spent {
				record(t, svc, clk, at(8, i), call.caller, model(call.model), spentTokens(5), time.Second, true)
			}
			err := svc.CheckQuota(ctx, tc.check.caller, model(tc.check.model))
			if tc.refused && !errors.Is(err, ErrQuotaExceeded) {
				t.Fatalf("CheckQuota: error = %v, want ErrQuotaExceeded", err)
			}
			if !tc.refused && err != nil {
				t.Fatalf("CheckQuota: %v", err)
			}
		})
	}
}

func TestCheckQuotaNeedsTheFacts(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.CheckQuota(t.Context(), member("member-1"), nil); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("CheckQuota without a model: error = %v, want ErrModelNotFound", err)
	}
	if err := svc.db.Migrator().DropTable(&entity.ModelQuota{}); err != nil {
		t.Fatalf("drop the quotas: %v", err)
	}
	// A quota that cannot be read is not a quota that was passed.
	if err := svc.CheckQuota(t.Context(), member("member-1"), chatTarget()); !errors.Is(err, ErrGatewayUnavailable) {
		t.Fatalf("CheckQuota without the quota table: error = %v, want ErrGatewayUnavailable", err)
	}
}

func TestRecordAddsToTheRowOfItsHour(t *testing.T) {
	svc, clk := newTestService(t)
	caller, target := member("member-1"), chatTarget()

	record(t, svc, clk, at(10, 59), caller, target, common.ModelUsage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12}, 1500*time.Millisecond, true)
	record(t, svc, clk, at(10, 59), caller, target, spentTokens(3), 500*time.Millisecond, true)

	rows := usageRows(t, svc)
	if len(rows) != 1 {
		t.Fatalf("usage rows = %d after two calls in one hour, want 1", len(rows))
	}
	row := rows[0]
	if row.Calls != 2 || row.PromptTokens != 13 || row.CompletionTokens != 2 || row.TotalTokens != 15 || row.ElapsedMS != 2000 || !row.Succeeded {
		t.Errorf("usage row = %+v, want 2 calls and the summed tokens and time", row)
	}
	if !row.Hour.UTC().Equal(at(10, 0)) {
		t.Errorf("hour = %s, want the UTC hour 10:00", row.Hour.UTC())
	}
	if row.TenantID != teamID || row.UserID != "member-1" || row.ModelID != "model-1" || row.ModelName != "glm-test" || row.ProviderName != "ZHIPU-AI" || row.ModelType != "chat" {
		t.Errorf("usage row identity = %s/%s/%s/%s/%s/%s", row.TenantID, row.UserID, row.ModelID, row.ModelName, row.ProviderName, row.ModelType)
	}

	// A failed call has its own row, and so does the next hour.
	record(t, svc, clk, at(10, 59), caller, target, spentTokens(7), time.Second, false)
	record(t, svc, clk, at(11, 0), caller, target, spentTokens(1), time.Second, true)
	if rows := usageRows(t, svc); len(rows) != 3 {
		t.Fatalf("usage rows = %d, want one per outcome and hour", len(rows))
	} else if rows[1].Succeeded || rows[1].Calls != 1 {
		t.Errorf("failed row = %+v", rows[1])
	}

	// The calendar is UTC's here, so the hour is too, whatever zone the
	// clock's reading was taken in: 18:30 at +08:00 is 10:30 UTC.
	record(t, svc, clk, time.Date(2026, time.December, 11, 18, 30, 0, 0, beijing), caller, target, spentTokens(1), time.Second, true)
	if rows := usageRows(t, svc); rows[0].Calls != 3 {
		t.Errorf("calls in the 10:00 UTC row = %d, want 3", rows[0].Calls)
	}
}

func TestRecordCountsTheHalvesWhenNoTotalIsReported(t *testing.T) {
	svc, clk := newTestService(t)
	record(t, svc, clk, at(10, 0), member("member-1"), chatTarget(), common.ModelUsage{InputTokens: 30, OutputTokens: 4}, time.Second, true)
	if rows := usageRows(t, svc); rows[0].TotalTokens != 34 {
		t.Fatalf("total tokens = %d, want the 34 the two halves add up to", rows[0].TotalTokens)
	}
}

func TestRecordWritesAnAuditEvent(t *testing.T) {
	events := captureAudit(t)
	svc, clk := newTestService(t)
	caller := member("member-1")

	// A request that switched deep thinking on is recorded as having asked
	// for it. What the model can do is the model's fact, kept apart.
	on, off := true, false
	recordRequest(t, svc, clk, at(10, 0), caller, chatTarget(), Request{Thinking: &on},
		common.ModelUsage{InputTokens: 11, OutputTokens: 4, TotalTokens: 15}, 2500*time.Millisecond, true)
	// A request that said nothing about thinking leaves it out.
	recordRequest(t, svc, clk, at(10, 1), caller, chatTarget(), Request{}, spentTokens(5), time.Second, true)

	// A service caller is recorded under the team that owns the model, and a
	// failed call carries its error. A model that cannot think deeply can
	// still be asked for it.
	quiet := model("model-1")
	quiet.TenantID, quiet.Capabilities.Thinking.Supported = "team-2", false
	recordRequest(t, svc, clk, at(10, 5), modelconfig.Caller{}, quiet, Request{Thinking: &off},
		common.ModelUsage{InputTokens: 3, TotalTokens: 3, ErrorMessage: "provider said no"}, time.Second, false)

	// A call of another kind names that kind and says nothing about thinking
	// either way.
	embed := model("model-emb")
	embed.ModelType = entity.ModelTypeEmbedding
	recordRequest(t, svc, clk, at(10, 6), caller, embed, Request{Thinking: &on}, spentTokens(9), time.Second, true)

	if len(*events) != 4 {
		t.Fatalf("audit events = %d, want one per recorded call", len(*events))
	}
	success := (*events)[0]
	if success.Category != audit.CategoryModel || success.Operation != "model.chat" || success.UserID != "member-1" || success.TenantID != teamID {
		t.Errorf("event = %s/%s/%s/%s, want a chat call of member-1 in team-1", success.Category, success.Operation, success.UserID, success.TenantID)
	}
	if success.ResourceKind != "model" || success.ResourceID != "model-1" || success.DurationMS != 2500 || success.Error != "" {
		t.Errorf("resource/duration/error = %s/%s/%d/%q", success.ResourceKind, success.ResourceID, success.DurationMS, success.Error)
	}
	if detail := detailOf(t, success); !reflect.DeepEqual(detail, map[string]any{
		"model_name": "glm-test", "provider_name": "ZHIPU-AI", "model_type": "chat",
		"prompt_tokens": float64(11), "completion_tokens": float64(4), "total_tokens": float64(15),
		"elapsed_ms": float64(2500), "succeeded": true, "thinking": true, "thinking_supported": true,
	}) {
		t.Errorf("detail = %#v", detail)
	}

	unasked := detailOf(t, (*events)[1])
	if _, asked := unasked["thinking"]; asked {
		t.Errorf("a request that said nothing about thinking was recorded with thinking = %#v", unasked["thinking"])
	}
	if unasked["thinking_supported"] != true {
		t.Errorf("the model's own fact went missing: %#v", unasked)
	}

	failure := (*events)[2]
	if failure.UserID != "" || failure.TenantID != "team-2" || failure.Operation != "model.chat" || failure.Error != "model_call_failed" {
		t.Errorf("failed event = %s/%s/%s/%q", failure.UserID, failure.TenantID, failure.Operation, failure.Error)
	}
	if detail := detailOf(t, failure); detail["succeeded"] != false || detail["error"] != "model_call_failed" ||
		detail["thinking"] != false || detail["thinking_supported"] != false {
		t.Errorf("failed detail = %#v, want the thinking request recorded as off on a model without it", detail)
	}

	embedded := (*events)[3]
	if embedded.Operation != "model.embed" || embedded.ResourceID != "model-emb" {
		t.Errorf("embedding event = %s/%s", embedded.Operation, embedded.ResourceID)
	}
	detail := detailOf(t, embedded)
	for _, flag := range []string{"thinking", "thinking_supported"} {
		if _, there := detail[flag]; there {
			t.Errorf("embedding detail = %s, want no %s flag", embedded.Detail, flag)
		}
	}
}

func TestCallRunsTheWholeFlow(t *testing.T) {
	events := captureAudit(t)
	svc, clk := newTestService(t)
	ctx := t.Context()
	calls := 0
	invoke := func(context.Context) (common.ModelUsage, error) {
		calls++
		clk.at = clk.at.Add(2 * time.Second)
		return spentTokens(7), nil
	}

	// A caller who may not use the model never reaches it.
	if err := svc.Call(ctx, member("member-9"), chatTarget("member-1"), KindChat, Request{}, invoke); !errors.Is(err, ErrModelNotAllowed) {
		t.Fatalf("Call by an unlisted user: error = %v, want ErrModelNotAllowed", err)
	}
	if calls != 0 || len(usageRows(t, svc)) != 0 || len(*events) != 0 {
		t.Fatalf("a refused call reached the model or left a trace: calls %d, rows %d, events %d", calls, len(usageRows(t, svc)), len(*events))
	}

	target := chatTarget()
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, UserID: "member-1", Period: entity.QuotaPeriodDay, MaxCalls: 2}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	if err := svc.Call(ctx, member("member-1"), target, KindChat, Request{}, invoke); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if rows := usageRows(t, svc); rows[0].Calls != 1 || rows[0].TotalTokens != 7 || rows[0].ElapsedMS != 2000 || !rows[0].Succeeded {
		t.Fatalf("usage row = %+v, want the successful call", rows[0])
	}

	// A failing call is recorded as failed, and the caller gets its own error back.
	boom := errors.New("provider said no")
	err := svc.Call(ctx, member("member-1"), target, KindChat, Request{}, func(context.Context) (common.ModelUsage, error) {
		return common.ModelUsage{InputTokens: 3, TotalTokens: 3}, boom
	})
	if !errors.Is(err, boom) || errors.Is(err, ErrModelNotAllowed) || errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("Call error = %v, want the call's own error alone", err)
	}
	if rows := usageRows(t, svc); len(rows) != 2 || rows[1].Succeeded || rows[1].TotalTokens != 3 {
		t.Fatalf("usage rows = %+v, want a successful and a failed one", rows)
	}
	if last := (*events)[len(*events)-1]; last.Error != "model_call_failed" || detailOf(t, last)["succeeded"] != false {
		t.Fatalf("last event = %+v / %s, want the failed call", last, last.Detail)
	}

	// Both calls count against the call quota, successful or not.
	if err := svc.Call(ctx, member("member-1"), target, KindChat, Request{}, invoke); !errors.Is(err, ErrQuotaExceeded) || calls != 1 {
		t.Fatalf("Call past the quota: error = %v with %d calls made, want ErrQuotaExceeded and still 1", err, calls)
	}
}

func TestCallKeepsItsOutcomeWhenTheCountCannotBeWritten(t *testing.T) {
	svc, _ := newTestService(t)
	if err := svc.db.Migrator().DropTable(&entity.ModelUsage{}); err != nil {
		t.Fatalf("drop the usage: %v", err)
	}
	calls := 0
	err := svc.Call(t.Context(), member("member-1"), chatTarget(), KindChat, Request{}, func(context.Context) (common.ModelUsage, error) {
		calls++
		return spentTokens(1), nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("Call = (%v, %d calls), want the call's own outcome kept", err, calls)
	}
}

func TestUsageAggregatesByDayTeamUserAndModel(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := t.Context()
	onDay1 := func(hour, minute int) time.Time {
		return time.Date(2026, time.December, 10, hour, minute, 0, 0, time.UTC)
	}
	record(t, svc, clk, onDay1(9, 0), member("member-1"), model("model-1"), spentTokens(10), time.Second, true)
	record(t, svc, clk, onDay1(9, 30), member("member-1"), model("model-1"), spentTokens(3), 2*time.Second, false)
	record(t, svc, clk, onDay1(10, 0), member("member-1"), model("model-2"), spentTokens(20), time.Second, true)
	record(t, svc, clk, onDay1(23, 0), member("member-2"), model("model-1"), spentTokens(30), time.Second, true)
	record(t, svc, clk, at(0, 0), member("member-1"), model("model-1"), spentTokens(40), time.Second, true)
	record(t, svc, clk, at(5, 0), modelconfig.Caller{UserID: "owner-2", TenantID: "team-2"}, model("model-1"), spentTokens(50), time.Second, true)

	row := func(day int, tenant, user, modelID string, totals UsageTotals) UsageRow {
		return UsageRow{
			Day: decemberDay(day), TenantID: tenant, UserID: user, ModelID: modelID, ModelName: "glm-test", ProviderName: "ZHIPU-AI",
			UsageTotals: totals,
		}
	}
	want := []UsageRow{
		row(10, teamID, "member-1", "model-1", UsageTotals{Calls: 2, SucceededCalls: 1, PromptTokens: 13, TotalTokens: 13, ElapsedMS: 3000}),
		row(10, teamID, "member-1", "model-2", UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 20, TotalTokens: 20, ElapsedMS: 1000}),
		row(10, teamID, "member-2", "model-1", UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 30, TotalTokens: 30, ElapsedMS: 1000}),
		row(11, teamID, "member-1", "model-1", UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 40, TotalTokens: 40, ElapsedMS: 1000}),
		row(11, "team-2", "owner-2", "model-1", UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 50, TotalTokens: 50, ElapsedMS: 1000}),
	}
	rows, err := svc.Usage(ctx, UsageFilter{})
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("Usage rows =\n%+v\nwant\n%+v", rows, want)
	}

	total, err := svc.UsageTotal(ctx, UsageFilter{})
	if err != nil || total != (UsageTotals{Calls: 6, SucceededCalls: 5, PromptTokens: 153, TotalTokens: 153, ElapsedMS: 7000}) {
		t.Fatalf("UsageTotal = (%+v, %v)", total, err)
	}

	for _, tc := range []struct {
		name   string
		filter UsageFilter
		want   []UsageRow
	}{
		{name: "team", filter: UsageFilter{TenantID: "team-2"}, want: want[4:]},
		{name: "user", filter: UsageFilter{UserID: "member-2"}, want: want[2:3]},
		{name: "model", filter: UsageFilter{ModelID: "model-2"}, want: want[1:2]},
		{name: "from", filter: UsageFilter{From: decemberDay(11)}, want: want[3:]},
		{name: "to", filter: UsageFilter{To: decemberDay(11)}, want: want[:3]},
		{name: "one hour", filter: UsageFilter{From: onDay1(9, 0), To: onDay1(10, 0)}, want: want[:1]},
		{name: "nothing", filter: UsageFilter{ModelID: "model-9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := svc.Usage(ctx, tc.filter)
			if err != nil {
				t.Fatalf("Usage: %v", err)
			}
			if len(rows) != len(tc.want) {
				t.Fatalf("Usage rows = %+v, want %d rows", rows, len(tc.want))
			}
			var wantTotal UsageTotals
			for i := range rows {
				if rows[i] != tc.want[i] {
					t.Errorf("row %d = %+v, want %+v", i, rows[i], tc.want[i])
				}
				wantTotal.add(tc.want[i].UsageTotals)
			}
			if total, err := svc.UsageTotal(ctx, tc.filter); err != nil || total != wantTotal {
				t.Errorf("UsageTotal = (%+v, %v), want %+v", total, err, wantTotal)
			}
		})
	}
}

func TestUsageGroupsByTheServerCalendar(t *testing.T) {
	// A day of the report is a day of the server's calendar. On UTC+8 two
	// calls of one UTC date can fall on two of its days.
	svc, clk := newTestService(t)
	svc.loc = beijing
	ctx := t.Context()
	caller, target := member("member-1"), model("model-1")
	record(t, svc, clk, localTime(beijing, 2026, time.December, 11, 23, 30), caller, target, spentTokens(10), time.Second, true)
	record(t, svc, clk, localTime(beijing, 2026, time.December, 12, 0, 30), caller, target, spentTokens(20), time.Second, true)

	row := func(day, tokens int) UsageRow {
		return UsageRow{
			Day: localTime(beijing, 2026, time.December, day, 0, 0), TenantID: teamID, UserID: "member-1", ModelID: "model-1",
			ModelName: "glm-test", ProviderName: "ZHIPU-AI",
			UsageTotals: UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: int64(tokens), TotalTokens: int64(tokens), ElapsedMS: 1000},
		}
	}
	want := []UsageRow{row(11, 10), row(12, 20)}
	if rows, err := svc.Usage(ctx, UsageFilter{}); err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("Usage = (%+v, %v), want the calls on the two days of the calendar", rows, err)
	}
	// A day asked for runs between the midnights of that calendar.
	evening := UsageFilter{From: localTime(beijing, 2026, time.December, 11, 0, 0), To: localTime(beijing, 2026, time.December, 12, 0, 0)}
	if rows, err := svc.Usage(ctx, evening); err != nil || !reflect.DeepEqual(rows, want[:1]) {
		t.Fatalf("Usage for 11 December on the calendar = (%+v, %v), want the 23:30 call alone", rows, err)
	}
}

func TestQuotaAdministration(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := t.Context()

	for name, quota := range map[string]*entity.ModelQuota{
		"nil":                         nil,
		"no period":                   {Period: "week"},
		"empty":                       {},
		"negative":                    {Period: entity.QuotaPeriodDay, MaxCalls: -1},
		"negative tp":                 {Period: entity.QuotaPeriodMonth, MaxTokens: -1},
		"no limit":                    {Period: entity.QuotaPeriodDay},
		"limits nothing but a period": {Period: entity.QuotaPeriodMonth, MaxTokens: 0, MaxCalls: 0},
	} {
		if err := svc.SetQuota(ctx, quota); !errors.Is(err, ErrInvalidQuota) {
			t.Errorf("SetQuota(%s) = %v, want a rejection that names the quota as invalid", name, err)
		}
	}

	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: " team-1 ", UserID: "member-1", Period: entity.QuotaPeriodDay, MaxCalls: 5}); err != nil {
		t.Fatalf("SetQuota: %v", err)
	}
	// The same scope is replaced, not duplicated.
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, UserID: "member-1", Period: entity.QuotaPeriodDay, MaxCalls: 9, MaxTokens: 500}); err != nil {
		t.Fatalf("SetQuota again: %v", err)
	}
	// Another period on the scope is another quota.
	if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: teamID, UserID: "member-1", Period: entity.QuotaPeriodMonth, MaxCalls: 2}); err != nil {
		t.Fatalf("SetQuota for the month: %v", err)
	}
	quotas, err := svc.Quotas(ctx)
	if err != nil {
		t.Fatalf("Quotas: %v", err)
	}
	if len(quotas) != 2 || quotas[0].TenantID != teamID || quotas[0].MaxCalls != 9 || quotas[0].MaxTokens != 500 || quotas[0].ID == "" ||
		quotas[1].Period != entity.QuotaPeriodMonth || quotas[1].MaxCalls != 2 {
		t.Fatalf("quotas = %+v", quotas)
	}

	deleted := quotas[0].ID
	if err := svc.DeleteQuota(ctx, deleted); err != nil {
		t.Fatalf("DeleteQuota: %v", err)
	}
	if quotas, _ = svc.Quotas(ctx); len(quotas) != 1 || quotas[0].Period != entity.QuotaPeriodMonth {
		t.Fatalf("quotas after the deletion = %+v, want the month quota", quotas)
	}
	if err := svc.DeleteQuota(ctx, deleted); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("DeleteQuota twice: error = %v, want gorm.ErrRecordNotFound", err)
	}
}

func TestKindOf(t *testing.T) {
	for modelType, want := range map[entity.ModelType]Kind{
		entity.ModelTypeChat: KindChat, entity.ModelTypeImage2Text: KindChat, entity.ModelTypeEmbedding: KindEmbed,
		entity.ModelTypeRerank: KindRerank, entity.ModelTypeSpeech2Text: KindASR, entity.ModelTypeTTS: KindTTS,
		entity.ModelTypeOCR: KindOCR, entity.ModelTypeDecision: KindDecide,
	} {
		if got := KindOf(modelType); got != want {
			t.Errorf("KindOf(%s) = %q, want %q", modelType, got, want)
		}
	}
	if KindOf(0) != "" {
		t.Error("KindOf(0) named a kind of call")
	}
}

func TestRefusalErrors(t *testing.T) {
	cause := errors.New("store is down")
	err := unavailable("read the quotas: %w", cause)
	if !errors.Is(err, ErrGatewayUnavailable) || !errors.Is(err, cause) {
		t.Fatalf("an unavailable refusal = %v, want it to match its sentinel and keep its cause", err)
	}
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != CodeUnavailable || refusal.Error() != "the model gateway is unavailable: read the quotas: store is down" {
		t.Fatalf("refusal = %+v / %v", refusal, err)
	}
	if errors.Is(ErrModelNotAllowed, ErrQuotaExceeded) {
		t.Error("two different refusals match each other")
	}
	// A refusal with its detail still matches the sentinel, and nothing else.
	denied := refuse(ErrModelNotAllowed, "nope")
	if !errors.Is(denied, ErrModelNotAllowed) || errors.Is(denied, ErrModelNotFound) || denied.Error() != "you are not allowed to use this model: nope" {
		t.Errorf("refusal = %v", denied)
	}
}
