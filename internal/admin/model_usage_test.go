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

package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/ingestion/testutil"
	"hanhai-mingwei/internal/modelconfig"
)

// modelResponse is the envelope the model usage and quota endpoints answer
// with.
type modelResponse struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// TestModelUsageRoutesNeedTheAdminLogin verifies that the usage and quota
// endpoints sit behind the admin login: a caller without an admin session is
// refused before any of it is read or changed.
func TestModelUsageRoutesNeedTheAdminLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	NewRouter(NewHandler(NewService())).Setup(engine)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/admin/model-usage"},
		{http.MethodGet, "/api/v1/admin/model-quotas"},
		{http.MethodPut, "/api/v1/admin/model-quotas"},
		{http.MethodDelete, "/api/v1/admin/model-quotas/quota-1"},
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(route.method, route.path, nil)
		if route.method == http.MethodPut {
			request.Header.Set("Content-Type", "application/json")
		}
		engine.ServeHTTP(recorder, request)
		var response adminTestResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s: the response is not an error envelope: %s", route.method, route.path, recorder.Body.String())
		}
		if response.Code != int(common.CodeUnauthorized) {
			t.Fatalf("%s %s without an admin session: code = %d, want %d", route.method, route.path, response.Code, common.CodeUnauthorized)
		}
	}
}

// callModelHandler calls one of the handlers the way the router does.
func callModelHandler(t *testing.T, handler gin.HandlerFunc, method, target, body string, params gin.Params) modelResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Params = params
	var payload io.Reader
	if body != "" {
		payload = strings.NewReader(body)
	}
	ctx.Request = httptest.NewRequest(method, target, payload)
	if body != "" {
		ctx.Request.Header.Set("Content-Type", "application/json")
	}
	handler(ctx)

	var response modelResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("%s %s answered %s, which is not an envelope: %v", method, target, recorder.Body.String(), err)
	}
	return response
}

// usage is a row of the usage as the gateway writes it: the start of the hour
// a call fell in on the server's calendar, as a UTC instant.
func usage(at time.Time, team, user, modelID, name, provider, modelType string, calls, prompt, completion, total int64, succeeded bool) entity.ModelUsage {
	local := at.In(time.Local)
	return entity.ModelUsage{
		ID:       common.GenerateToken(),
		TenantID: team, UserID: user, ModelID: modelID, ModelName: name, ProviderName: provider, ModelType: modelType,
		Hour:      time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, local.Location()).UTC(),
		Succeeded: succeeded, Calls: calls, PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total,
	}
}

func TestShowModelUsageAggregatesTheCalls(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.ModelUsage{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	handler := &Handler{}
	now := time.Now()
	for _, row := range []entity.ModelUsage{
		usage(now, "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "chat", 2, 10, 5, 15, true),
		usage(now, "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "chat", 1, 0, 0, 0, false),
		usage(now, "team-1", "user-2", "model-2", "bge-m3", "Builtin", "embed", 3, 7, 0, 7, true),
		usage(now.AddDate(0, 0, -28), "team-2", "user-3", "model-1", "gpt-test", "OpenAI", "chat", 1, 4, 0, 4, true),
		// Old enough to be past the thirty days a report covers by default.
		usage(now.AddDate(0, 0, -40), "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "chat", 9, 90, 0, 90, true),
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("write a usage row: %v", err)
		}
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	fourWeeksAgo := today.AddDate(0, 0, -28)
	ask := func(t *testing.T, query string) (gateway.UsageReport, modelResponse) {
		t.Helper()
		response := callModelHandler(t, handler.ShowModelUsage, http.MethodGet, "/api/v1/admin/model-usage?"+query, "", nil)
		var report gateway.UsageReport
		if response.Code == int(common.CodeSuccess) {
			if err := json.Unmarshal(response.Data, &report); err != nil {
				t.Fatalf("the report %s cannot be read: %v", response.Data, err)
			}
		}
		return report, response
	}
	// group holds the rows of one grouping and the total of the report.
	type group struct {
		key   gateway.UsageGroup
		usage gateway.UsageTotals
	}
	expect := func(t *testing.T, got gateway.UsageReport, wantTotal gateway.UsageTotals, want ...group) {
		t.Helper()
		if len(got.Rows) != len(want) {
			t.Fatalf("the report has %d rows %+v, want %d", len(got.Rows), got.Rows, len(want))
		}
		for i, want := range want {
			row := got.Rows[i]
			key := row
			key.UsageTotals = gateway.UsageTotals{}
			if !reflect.DeepEqual(key, want.key) || row.UsageTotals != want.usage {
				t.Errorf("row %d = %+v, want the group %+v with %+v", i, row, want.key, want.usage)
			}
		}
		if got.Total != wantTotal {
			t.Errorf("the report totals %+v, want %+v", got.Total, wantTotal)
		}
	}

	// By day, over the last thirty, is the report asked for by default.
	report, response := ask(t, "")
	if response.Code != int(common.CodeSuccess) || report.GroupBy != "day" {
		t.Fatalf("the default report = (%d %s, %s), want a successful one by day", response.Code, response.Message, report.GroupBy)
	}
	if !report.From.Equal(today.AddDate(0, 0, -29)) || !report.To.Equal(today) {
		t.Errorf("the report covers %s to %s, want the thirty days ending today", report.From.Format(time.DateOnly), report.To.Format(time.DateOnly))
	}
	expect(t, report, gateway.UsageTotals{Calls: 7, SucceededCalls: 6, PromptTokens: 21, CompletionTokens: 5, TotalTokens: 26},
		group{key: gateway.UsageGroup{Day: &fourWeeksAgo}, usage: gateway.UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 4, TotalTokens: 4}},
		group{key: gateway.UsageGroup{Day: &today}, usage: gateway.UsageTotals{Calls: 6, SucceededCalls: 5, PromptTokens: 17, CompletionTokens: 5, TotalTokens: 22}},
	)

	// The days named are the days counted: an old call is in a report that
	// reaches back for it, and a day after the last one is left out.
	from := today.AddDate(0, 0, -60).Format(time.DateOnly)
	if report, response = ask(t, "from="+from); response.Code != int(common.CodeSuccess) {
		t.Fatalf("a report from %s = %d %s", from, response.Code, response.Message)
	}
	expect(t, report, gateway.UsageTotals{Calls: 16, SucceededCalls: 15, PromptTokens: 111, CompletionTokens: 5, TotalTokens: 116},
		group{key: gateway.UsageGroup{Day: ptrDay(today.AddDate(0, 0, -40))}, usage: gateway.UsageTotals{Calls: 9, SucceededCalls: 9, PromptTokens: 90, TotalTokens: 90}},
		group{key: gateway.UsageGroup{Day: &fourWeeksAgo}, usage: gateway.UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 4, TotalTokens: 4}},
		group{key: gateway.UsageGroup{Day: &today}, usage: gateway.UsageTotals{Calls: 6, SucceededCalls: 5, PromptTokens: 17, CompletionTokens: 5, TotalTokens: 22}},
	)

	// A team, a user or a model narrows the calls.
	if report, _ = ask(t, "tenant_id=team-2"); report.Total != (gateway.UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 4, TotalTokens: 4}) {
		t.Errorf("the usage of team-2 = %+v", report.Total)
	}
	if report, _ = ask(t, "user_id=user-1"); report.Total != (gateway.UsageTotals{Calls: 3, SucceededCalls: 2, PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}) {
		t.Errorf("the usage of user-1 = %+v", report.Total)
	}
	if report, _ = ask(t, "model_id=model-2"); report.Total != (gateway.UsageTotals{Calls: 3, SucceededCalls: 3, PromptTokens: 7, TotalTokens: 7}) {
		t.Errorf("the usage of model-2 = %+v", report.Total)
	}

	// Every other grouping sums the same calls by another value.
	all := gateway.UsageTotals{Calls: 7, SucceededCalls: 6, PromptTokens: 21, CompletionTokens: 5, TotalTokens: 26}
	for query, want := range map[string][]group{
		"group_by=team": {
			{key: gateway.UsageGroup{TenantID: "team-1"}, usage: gateway.UsageTotals{Calls: 6, SucceededCalls: 5, PromptTokens: 17, CompletionTokens: 5, TotalTokens: 22}},
			{key: gateway.UsageGroup{TenantID: "team-2"}, usage: gateway.UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 4, TotalTokens: 4}},
		},
		"group_by=user": {
			{key: gateway.UsageGroup{TenantID: "team-1", UserID: "user-1"}, usage: gateway.UsageTotals{Calls: 3, SucceededCalls: 2, PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}},
			{key: gateway.UsageGroup{TenantID: "team-1", UserID: "user-2"}, usage: gateway.UsageTotals{Calls: 3, SucceededCalls: 3, PromptTokens: 7, TotalTokens: 7}},
			{key: gateway.UsageGroup{TenantID: "team-2", UserID: "user-3"}, usage: gateway.UsageTotals{Calls: 1, SucceededCalls: 1, PromptTokens: 4, TotalTokens: 4}},
		},
		"group_by=model": {
			{key: gateway.UsageGroup{ModelID: "model-1", ModelName: "gpt-test", ProviderName: "OpenAI"}, usage: gateway.UsageTotals{Calls: 4, SucceededCalls: 3, PromptTokens: 14, CompletionTokens: 5, TotalTokens: 19}},
			{key: gateway.UsageGroup{ModelID: "model-2", ModelName: "bge-m3", ProviderName: "Builtin"}, usage: gateway.UsageTotals{Calls: 3, SucceededCalls: 3, PromptTokens: 7, TotalTokens: 7}},
		},
		"group_by=provider": {
			{key: gateway.UsageGroup{ProviderName: "Builtin"}, usage: gateway.UsageTotals{Calls: 3, SucceededCalls: 3, PromptTokens: 7, TotalTokens: 7}},
			{key: gateway.UsageGroup{ProviderName: "OpenAI"}, usage: gateway.UsageTotals{Calls: 4, SucceededCalls: 3, PromptTokens: 14, CompletionTokens: 5, TotalTokens: 19}},
		},
		"group_by=type": {
			{key: gateway.UsageGroup{ModelType: "chat"}, usage: gateway.UsageTotals{Calls: 4, SucceededCalls: 3, PromptTokens: 14, CompletionTokens: 5, TotalTokens: 19}},
			{key: gateway.UsageGroup{ModelType: "embed"}, usage: gateway.UsageTotals{Calls: 3, SucceededCalls: 3, PromptTokens: 7, TotalTokens: 7}},
		},
	} {
		if report, response = ask(t, query); response.Code != int(common.CodeSuccess) || report.GroupBy != strings.TrimPrefix(query, "group_by=") {
			t.Fatalf("%s = (%d %s, grouped by %s)", query, response.Code, response.Message, report.GroupBy)
		}
		expect(t, report, all, want...)
	}

	// A report that cannot be answered is refused before anything is summed.
	for _, query := range []string{
		"group_by=week", "group_by=day%3BDROP%20TABLE%20model_usage", "from=2026-02-30", "from=yesterday",
		"from=" + today.Format(time.DateOnly) + "&to=" + today.AddDate(0, 0, -1).Format(time.DateOnly),
		"from=" + today.AddDate(0, 0, -400).Format(time.DateOnly),
	} {
		if _, response = ask(t, query); response.Code != int(common.CodeBadRequest) {
			t.Errorf("%s was answered with code %d, want a bad request", query, response.Code)
		}
	}
}

func ptrDay(day time.Time) *time.Time { return &day }

func TestModelQuotasAreStoredByWhatTheyHold(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.ModelQuota{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	handler := &Handler{}
	stored := func(t *testing.T) []entity.ModelQuota {
		t.Helper()
		var quotas []entity.ModelQuota
		if err := db.Order("tenant_id, user_id, model_id").Find(&quotas).Error; err != nil {
			t.Fatalf("read the quotas: %v", err)
		}
		return quotas
	}
	// A quota holds a team to a count of tokens a day, on every model.
	response := callModelHandler(t, handler.SetModelQuota, http.MethodPut, "/api/v1/admin/model-quotas",
		`{"tenant_id":"team-1","period":"day","max_tokens":1000}`, nil)
	if response.Code != int(common.CodeSuccess) {
		t.Fatalf("store a quota for a team: %d %s", response.Code, response.Message)
	}
	var answered entity.ModelQuota
	if err := json.Unmarshal(response.Data, &answered); err != nil || answered.ID == "" || answered.MaxTokens != 1000 || answered.UserID != "" || answered.ModelID != "" {
		t.Fatalf("the stored quota answered = (%+v, %v), want one with an id and the free scope it was given", answered, err)
	}

	// The scope is free: a quota may hold one user of the team, and say
	// nothing about tokens and only about calls.
	response = callModelHandler(t, handler.SetModelQuota, http.MethodPut, "/api/v1/admin/model-quotas",
		`{"tenant_id":"team-1","user_id":"user-1","period":"day","max_calls":5}`, nil)
	if response.Code != int(common.CodeSuccess) {
		t.Fatalf("store a quota for a user: %d %s", response.Code, response.Message)
	}
	if quotas := stored(t); len(quotas) != 2 {
		t.Fatalf("%d quotas are stored, want 2", len(quotas))
	}

	// A quota on a scope that has one replaces it, whichever id the request
	// carries: the id is the row's, and the row is told by what it holds.
	otherID := stored(t)[1].ID
	response = callModelHandler(t, handler.SetModelQuota, http.MethodPut, "/api/v1/admin/model-quotas",
		`{"id":"`+otherID+`","tenant_id":"team-1","period":"day","max_tokens":2000,"max_calls":0}`, nil)
	if response.Code != int(common.CodeSuccess) {
		t.Fatalf("replace a quota: %d %s", response.Code, response.Message)
	}
	quotas := stored(t)
	if len(quotas) != 2 || quotas[0].TenantID != "team-1" || quotas[0].UserID != "" || quotas[0].MaxTokens != 2000 || quotas[0].MaxCalls != 0 ||
		quotas[1].UserID != "user-1" || quotas[1].MaxCalls != 5 {
		t.Fatalf("the quotas = %+v, want the team's replaced and the user's untouched", quotas)
	}

	// A quota that would limit nothing is not stored, and neither is one the
	// gateway cannot count.
	for name, body := range map[string]string{
		"no limit":    `{"tenant_id":"team-1","period":"day"}`,
		"negative":    `{"tenant_id":"team-1","period":"day","max_tokens":-1}`,
		"no period":   `{"tenant_id":"team-1","max_tokens":10}`,
		"odd period":  `{"tenant_id":"team-1","period":"week","max_tokens":10}`,
		"not a count": `{"tenant_id":"team-1","period":"day","max_tokens":"many"}`,
	} {
		if response = callModelHandler(t, handler.SetModelQuota, http.MethodPut, "/api/v1/admin/model-quotas", body, nil); response.Code != int(common.CodeBadRequest) {
			t.Errorf("a quota with %s was answered with code %d, want a bad request", name, response.Code)
		}
	}
	if response = callModelHandler(t, handler.SetModelQuota, http.MethodPut, "/api/v1/admin/model-quotas", `{"tenant_id":`, nil); response.Code != int(common.CodeBadRequest) {
		t.Errorf("a request that is not JSON was answered with code %d, want a bad request", response.Code)
	}
	if len(stored(t)) != 2 {
		t.Errorf("a refused quota was stored: %+v", stored(t))
	}

	// The quotas are listed, and one is removed by its id.
	response = callModelHandler(t, handler.ListModelQuotas, http.MethodGet, "/api/v1/admin/model-quotas", "", nil)
	var listed struct {
		Items []entity.ModelQuota `json:"items"`
		Total int                 `json:"total"`
	}
	if err := json.Unmarshal(response.Data, &listed); err != nil || response.Code != int(common.CodeSuccess) || listed.Total != 2 || len(listed.Items) != 2 {
		t.Fatalf("the quotas listed = (%+v, %v) with code %d, want two", listed, err, response.Code)
	}
	gone := listed.Items[1]
	response = callModelHandler(t, handler.DeleteModelQuota, http.MethodDelete, "/api/v1/admin/model-quotas/"+gone.ID, "", gin.Params{{Key: "id", Value: gone.ID}})
	if response.Code != int(common.CodeSuccess) {
		t.Fatalf("delete a quota: %d %s", response.Code, response.Message)
	}
	if quotas = stored(t); len(quotas) != 1 || quotas[0].ID == gone.ID {
		t.Fatalf("after the deletion the quotas = %+v, want the other one", quotas)
	}
	response = callModelHandler(t, handler.DeleteModelQuota, http.MethodDelete, "/api/v1/admin/model-quotas/"+gone.ID, "", gin.Params{{Key: "id", Value: gone.ID}})
	if response.Code != int(common.CodeNotFound) {
		t.Errorf("deleting a quota that is gone was answered with code %d, want not found", response.Code)
	}
}

// listedQuota is a quota as the list answers with it.
type listedQuota struct {
	entity.ModelQuota
	PeriodStart *time.Time `json:"period_start"`
	UsedTokens  int64      `json:"used_tokens"`
	UsedCalls   int64      `json:"used_calls"`
}

// countUsageReads counts how often the test's store is read for its usage. A
// sum is scanned through one processor of the store and a lookup through
// another, so both are counted.
func countUsageReads(t *testing.T, db *gorm.DB) *int {
	t.Helper()
	reads := 0
	count := func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "model_usage" {
			reads++
		}
	}
	const name = "test:count_usage_reads"
	if err := db.Callback().Row().After("gorm:row").Register(name, count); err != nil {
		t.Fatalf("count the usage reads: %v", err)
	}
	if err := db.Callback().Query().After("gorm:query").Register(name, count); err != nil {
		t.Fatalf("count the usage reads: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Callback().Row().Remove(name)
		_ = db.Callback().Query().Remove(name)
	})
	return &reads
}

// A quota is listed with what its scope has used of it in its current period,
// counted the way the quota check counts: by the server's calendar, over the
// team, user and model the quota names and over those it leaves open, with the
// reading of a task's result counted as no call. The whole list is answered
// with one reading of the usage, and an empty one with none.
func TestModelQuotasAreListedWithWhatTheCheckCounts(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.ModelQuota{}, &entity.ModelUsage{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	handler := &Handler{}
	svc := gateway.New(db)
	ctx := t.Context()
	reads := countUsageReads(t, db)
	list := func(t *testing.T) []listedQuota {
		t.Helper()
		response := callModelHandler(t, handler.ListModelQuotas, http.MethodGet, "/api/v1/admin/model-quotas", "", nil)
		var listed struct {
			Items []listedQuota `json:"items"`
			Total int           `json:"total"`
		}
		if err := json.Unmarshal(response.Data, &listed); err != nil || response.Code != int(common.CodeSuccess) {
			t.Fatalf("the quotas listed = (%s, %v) with code %d, want a successful list", response.Data, err, response.Code)
		}
		if listed.Total != len(listed.Items) {
			t.Fatalf("the list says it holds %d quotas and holds %d", listed.Total, len(listed.Items))
		}
		if len(listed.Items) == 0 && !strings.Contains(string(response.Data), `"items":[]`) {
			t.Errorf("an empty list is answered as %s, want an empty list and not nothing", response.Data)
		}
		return listed.Items
	}

	// With no quota stored, the list is empty and nothing is summed.
	if items := list(t); len(items) != 0 || *reads != 0 {
		t.Fatalf("an empty store lists %v after %d reads of the usage, want no quota and no read", items, *reads)
	}

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	// What was spent, and where. Today's rows lie in every period. Yesterday's
	// lie in this month's unless today is the first day of it, and those of two
	// months ago in no period.
	for _, row := range []entity.ModelUsage{
		usage(now, "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "chat", 2, 10, 5, 15, true),
		usage(now, "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "chat", 1, 0, 0, 0, false),
		usage(now, "team-1", "user-2", "model-1", "gpt-test", "OpenAI", "chat", 3, 7, 0, 7, true),
		usage(now, "team-1", "user-1", "model-2", "bge-m3", "Builtin", "embed", 4, 40, 0, 40, true),
		usage(now, "team-2", "user-3", "model-2", "bge-m3", "Builtin", "embed", 1, 4, 0, 4, true),
		// Reading the result of a task is no call, but what it spent is spent.
		usage(now, "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "relay_poll", 7, 100, 0, 100, true),
		usage(today.AddDate(0, 0, -1).Add(12*time.Hour), "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "chat", 5, 50, 0, 50, true),
		usage(now.AddDate(0, -2, 0), "team-1", "user-1", "model-1", "gpt-test", "OpenAI", "chat", 9, 90, 0, 90, true),
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("write a usage row: %v", err)
		}
	}

	type spent struct{ tokens, calls int64 }
	overADay := func(tokens, calls int64) spent { return spent{tokens, calls} }
	overAMonth := func(tokens, calls int64) spent {
		if today.Day() != 1 {
			return spent{tokens + 50, calls + 5}
		}
		return spent{tokens, calls}
	}
	quotas := []struct {
		quota entity.ModelQuota
		start time.Time
		spent spent
	}{
		// A team's day, over every user and model of it.
		{entity.ModelQuota{TenantID: "team-1", Period: entity.QuotaPeriodDay, MaxTokens: 1000}, today, overADay(162, 10)},
		// One user's month, on one model.
		{entity.ModelQuota{TenantID: "team-1", UserID: "user-1", ModelID: "model-1", Period: entity.QuotaPeriodMonth, MaxCalls: 100}, month, overAMonth(115, 3)},
		// One model's day, over every team.
		{entity.ModelQuota{ModelID: "model-2", Period: entity.QuotaPeriodDay, MaxTokens: 500}, today, overADay(44, 5)},
		// Everybody's month.
		{entity.ModelQuota{Period: entity.QuotaPeriodMonth, MaxTokens: 100000}, month, overAMonth(166, 11)},
		{entity.ModelQuota{TenantID: "team-1", UserID: "user-1", ModelID: "model-1", Period: entity.QuotaPeriodDay, MaxCalls: 50}, today, overADay(115, 3)},
		// Team-2 spent nothing yesterday, so its month is its day.
		{entity.ModelQuota{TenantID: "team-2", Period: entity.QuotaPeriodMonth, MaxTokens: 50}, month, spent{4, 1}},
	}
	for i := range quotas {
		if err := svc.SetQuota(ctx, &quotas[i].quota); err != nil {
			t.Fatalf("store a quota: %v", err)
		}
	}
	// A quota from before the gateway counted periods, on one it cannot count.
	uncounted := &entity.ModelQuota{ID: "quota-week", Period: "week", MaxTokens: 10}
	if err := db.Create(uncounted).Error; err != nil {
		t.Fatalf("store a quota on a week: %v", err)
	}

	items := list(t)
	if len(items) != len(quotas)+1 {
		t.Fatalf("the list holds %d quotas, want the %d stored", len(items), len(quotas)+1)
	}
	if *reads != 1 {
		t.Errorf("the usage was read %d times to list %d quotas, want once for the whole list", *reads, len(items))
	}
	byID := map[string]listedQuota{}
	for _, item := range items {
		byID[item.ID] = item
	}
	for _, want := range quotas {
		item, listed := byID[want.quota.ID]
		if !listed {
			t.Fatalf("the quota on %q/%q/%q over a %s is not listed: %+v", want.quota.TenantID, want.quota.UserID, want.quota.ModelID, want.quota.Period, items)
		}
		if item.PeriodStart == nil || !item.PeriodStart.Equal(want.start) {
			t.Errorf("quota %s: period_start = %v, want the start of the period %s", want.quota.ID, item.PeriodStart, want.start.Format(time.RFC3339))
		}
		if item.UsedTokens != want.spent.tokens || item.UsedCalls != want.spent.calls {
			t.Errorf("quota %s (%q/%q/%q over a %s) used %d tokens in %d calls, want %d in %d",
				want.quota.ID, want.quota.TenantID, want.quota.UserID, want.quota.ModelID, want.quota.Period, item.UsedTokens, item.UsedCalls, want.spent.tokens, want.spent.calls)
		}
	}
	if week := byID[uncounted.ID]; week.PeriodStart != nil || week.UsedTokens != 0 || week.UsedCalls != 0 {
		t.Errorf("a quota on a week is listed as starting %v with %d tokens in %d calls used, want no start and nothing summed", week.PeriodStart, week.UsedTokens, week.UsedCalls)
	}

	// What the list says was used is what the check counts. With room for one
	// more than that, a call on the scope is let through; with exactly what the
	// list says, it is refused, and the refusal names that many used.
	for _, check := range []struct {
		name   string
		quota  entity.ModelQuota
		by     string
		tokens int64
		calls  int64
	}{
		{"a user's calls over a day", quotas[4].quota, "calls", byID[quotas[4].quota.ID].UsedTokens, byID[quotas[4].quota.ID].UsedCalls},
		{"a team's tokens over a month", quotas[5].quota, "tokens", byID[quotas[5].quota.ID].UsedTokens, byID[quotas[5].quota.ID].UsedCalls},
	} {
		used := check.calls
		if check.by == "tokens" {
			used = check.tokens
		}
		caller := modelconfig.Caller{TenantID: check.quota.TenantID, UserID: "user-1"}
		target := &modelconfig.Target{ModelID: "model-1", TenantID: check.quota.TenantID}
		for _, limit := range []int64{used + 1, used} {
			if check.by == "tokens" {
				check.quota.MaxTokens = limit
			} else {
				check.quota.MaxCalls = limit
			}
			if err := svc.SetQuota(ctx, &check.quota); err != nil {
				t.Fatalf("set the limit of the quota: %v", err)
			}
			err := svc.CheckQuota(ctx, caller, target)
			if limit > used {
				if err != nil {
					t.Errorf("%s: with room for one more than the %d listed, a call was refused: %v", check.name, used, err)
				}
				continue
			}
			var refusal *gateway.Error
			if !errors.Is(err, gateway.ErrQuotaExceeded) || !errors.As(err, &refusal) || refusal.Quota == nil ||
				refusal.Quota.Used != used || refusal.Quota.Metric != check.by || refusal.Quota.Period != check.quota.Period {
				t.Errorf("%s: with exactly the %d listed, the check answered %v, want a refusal of the %s quota that names %d used", check.name, used, err, check.by, used)
			}
		}
	}
}
