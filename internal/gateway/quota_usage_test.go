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
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

// countUsageReads counts how often the gateway reads its usage while a test
// runs. A sum is scanned through one processor of the store and a lookup
// through another, so both are counted.
func countUsageReads(t *testing.T, svc *Service) *int {
	t.Helper()
	reads := 0
	count := func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "model_usage" {
			reads++
		}
	}
	const name = "test:count_usage_reads"
	if err := svc.db.Callback().Row().After("gorm:row").Register(name, count); err != nil {
		t.Fatalf("count the usage reads: %v", err)
	}
	if err := svc.db.Callback().Query().After("gorm:query").Register(name, count); err != nil {
		t.Fatalf("count the usage reads: %v", err)
	}
	t.Cleanup(func() {
		_ = svc.db.Callback().Row().Remove(name)
		_ = svc.db.Callback().Query().Remove(name)
	})
	return &reads
}

// A reader of the quotas is given the window the check counts a quota over, on
// whatever calendar the server keeps, and none for a period the gateway cannot
// count.
func TestQuotaWindowsAreTheWindowsTheCheckCounts(t *testing.T) {
	quotas := []entity.ModelQuota{
		{Period: entity.QuotaPeriodDay},
		{Period: entity.QuotaPeriodMonth},
		// A quota from before the gateway counted periods, on one it cannot
		// count.
		{Period: "week"},
	}
	for _, loc := range []*time.Location{time.UTC, beijing, newYork, delhi} {
		for _, now := range []time.Time{
			localTime(loc, 2026, time.December, 11, 10, 30),
			localTime(loc, 2026, time.December, 31, 23, 30),
			localTime(loc, 2027, time.January, 1, 0, 30),
			localTime(loc, 2028, time.February, 29, 12, 0),
		} {
			svc, _ := newTestService(t)
			svc.loc = loc
			windows := svc.QuotaWindows(quotas, now)
			if len(windows) != len(quotas) {
				t.Fatalf("%s at %s: %d windows were given for %d quotas", loc, now, len(windows), len(quotas))
			}
			for i := 0; i < 2; i++ {
				from := svc.quotaStart(quotas[i].Period, now)
				if until := svc.quotaEnd(quotas[i].Period, from); windows[i] != (QuotaWindow{From: from, To: until}) {
					t.Errorf("%s at %s: the %s is given %+v, want the window from %s to %s the check counts over",
						loc, now, quotas[i].Period, windows[i], from, until)
				}
			}
			if windows[2] != (QuotaWindow{}) {
				t.Errorf("%s at %s: a quota on a week is given %+v, want no window", loc, now, windows[2])
			}
		}
	}
}

// What the quotas are said to have used is what the check counts: the same
// window on the gateway's calendar and the same sums over the quota's scope,
// with the reading of a task's result counted as no call. The whole list is
// answered with one reading of the usage, and a list of nothing but periods
// the gateway cannot count with none.
func TestQuotaUsagesAreWhatTheCheckCounts(t *testing.T) {
	svc, clk := newTestService(t)
	// The server keeps the calendar of UTC+8.
	svc.loc = beijing
	ctx := t.Context()
	reads := countUsageReads(t, svc)

	if usages, err := svc.QuotaUsages(ctx, nil); err != nil || len(usages) != 0 || *reads != 0 {
		t.Fatalf("with no quota, the usages = (%v, %v) after %d reads, want none and no read", usages, err, *reads)
	}

	now := localTime(beijing, 2026, time.December, 11, 10, 30)
	clk.at = now
	// spent is usage of one hour of the gateway's calendar, which the store
	// keeps as a UTC instant.
	spent := func(at time.Time, team, user, modelID, modelType string, calls, total int64, succeeded bool) entity.ModelUsage {
		return entity.ModelUsage{
			ID: common.GenerateToken(), TenantID: team, UserID: user, ModelID: modelID,
			ModelName: "glm-test", ProviderName: "ZHIPU-AI", ModelType: modelType,
			Hour: at.UTC(), Succeeded: succeeded, Calls: calls, TotalTokens: total,
		}
	}
	today := func(hour int) time.Time { return localTime(beijing, 2026, time.December, 11, hour, 0) }
	for _, row := range []entity.ModelUsage{
		spent(today(9), teamID, "member-1", "model-1", "chat", 2, 30, true),
		spent(today(9), teamID, "member-1", "model-1", "chat", 1, 0, false),
		spent(today(10), teamID, "member-2", "model-2", "embed", 3, 50, true),
		spent(today(10), "team-2", "owner-2", "model-1", "chat", 1, 70, true),
		// Reading the result of a task is no call, but what it spent is spent.
		spent(today(9), teamID, "member-1", "model-1", relayPollUsage, 7, 100, true),
		// Yesterday lies in this month, and two months ago in no period.
		spent(localTime(beijing, 2026, time.December, 10, 12, 0), teamID, "member-1", "model-1", "chat", 5, 11, true),
		spent(localTime(beijing, 2026, time.October, 10, 12, 0), teamID, "member-1", "model-1", "chat", 9, 90, true),
	} {
		if err := svc.addUsage(ctx, row); err != nil {
			t.Fatalf("write a usage row: %v", err)
		}
	}

	quotas := []entity.ModelQuota{
		// A team's day, over every user and model of it.
		{TenantID: teamID, Period: entity.QuotaPeriodDay, MaxTokens: 1000},
		// One user's month, on one model.
		{TenantID: teamID, UserID: "member-1", ModelID: "model-1", Period: entity.QuotaPeriodMonth, MaxCalls: 100},
		// One model's day, over every team.
		{ModelID: "model-1", Period: entity.QuotaPeriodDay, MaxTokens: 500},
		// Everybody's month.
		{Period: entity.QuotaPeriodMonth, MaxTokens: 100000},
	}
	for i := range quotas {
		if err := svc.SetQuota(ctx, &quotas[i]); err != nil {
			t.Fatalf("store a quota: %v", err)
		}
	}
	// A quota from before the gateway counted periods, on one it cannot count.
	uncounted := entity.ModelQuota{ID: "quota-week", Period: "week", MaxTokens: 10}
	if err := svc.db.Create(&uncounted).Error; err != nil {
		t.Fatalf("store a quota on a week: %v", err)
	}
	quotas = append(quotas, uncounted)

	usages, err := svc.QuotaUsages(ctx, quotas)
	if err != nil {
		t.Fatalf("read what the quotas used: %v", err)
	}
	if len(usages) != len(quotas) {
		t.Fatalf("%d usages were given for %d quotas", len(usages), len(quotas))
	}
	if *reads != 1 {
		t.Errorf("the usage was read %d times to answer %d quotas, want once for the whole list", *reads, len(quotas))
	}
	if usages[4] != (QuotaUsage{}) {
		t.Errorf("a quota on a week is said to be in %+v with %d tokens in %d calls used, want no window and nothing used",
			usages[4].QuotaWindow, usages[4].Tokens, usages[4].Calls)
	}
	// A list of nothing the gateway can count is answered without a read.
	if only, err := svc.QuotaUsages(ctx, quotas[4:]); err != nil || len(only) != 1 || only[0] != (QuotaUsage{}) || *reads != 1 {
		t.Errorf("a list of one quota on a week = (%v, %v) after %d reads in all, want nothing used and still the one read", only, err, *reads)
	}

	// Today's rows lie in every period. Yesterday's lie in this month's, and
	// those of two months ago in none.
	for i, want := range []struct{ tokens, calls int64 }{
		{180, 6}, {141, 8}, {200, 4}, {261, 12},
	} {
		if usages[i].Tokens != want.tokens || usages[i].Calls != want.calls {
			t.Errorf("quota %s is said to have used %d tokens in %d calls, want %d in %d",
				quotas[i].ID, usages[i].Tokens, usages[i].Calls, want.tokens, want.calls)
		}
	}

	// What is said is what the check holds the quota against: its scope over
	// the window it is given.
	windows := svc.QuotaWindows(quotas, now)
	for i, quota := range quotas[:4] {
		if usages[i].QuotaWindow != windows[i] {
			t.Errorf("quota %s is said to be in %+v, want the window %+v", quota.ID, usages[i].QuotaWindow, windows[i])
		}
		counted, err := svc.spentIn(ctx, &quota, windows[i].From, windows[i].To)
		if err != nil {
			t.Fatalf("sum what the check counts for quota %s: %v", quota.ID, err)
		}
		if usages[i].Tokens != counted.TotalTokens || usages[i].Calls != counted.Calls {
			t.Errorf("quota %s is said to have used %d tokens in %d calls, where the check counts %d in %d",
				quota.ID, usages[i].Tokens, usages[i].Calls, counted.TotalTokens, counted.Calls)
		}
	}

	// And the check refuses on it: with room for one call more than the quota
	// is said to have used, a call goes through; with exactly that many, it is
	// refused, and the refusal names that many.
	oneUser := quotas[1]
	for _, limit := range []int64{usages[1].Calls + 1, usages[1].Calls} {
		oneUser.MaxCalls = limit
		if err := svc.SetQuota(ctx, &oneUser); err != nil {
			t.Fatalf("set the limit of the quota: %v", err)
		}
		err := svc.CheckQuota(ctx, member("member-1"), chatTarget())
		if limit > usages[1].Calls {
			if err != nil {
				t.Errorf("with room for one call more than the %d listed, a call was refused: %v", usages[1].Calls, err)
			}
			continue
		}
		var refusal *Error
		if !errors.Is(err, ErrQuotaExceeded) || !errors.As(err, &refusal) || refusal.Quota == nil ||
			refusal.Quota.Used != usages[1].Calls || refusal.Quota.Metric != metricCalls || refusal.Quota.Period != oneUser.Period {
			t.Errorf("with exactly the %d calls listed, the check answered %v, want a refusal of the calls quota that names %d used",
				usages[1].Calls, err, usages[1].Calls)
		}
	}
}
