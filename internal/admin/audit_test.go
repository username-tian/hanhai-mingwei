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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
)

// TestAuditRoutesNeedTheAdminLogin verifies that every audit endpoint sits
// behind the admin login: a caller without an admin session is refused before
// any audit data is read.
func TestAuditRoutesNeedTheAdminLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	NewRouter(NewHandler(NewService())).Setup(engine)
	for _, path := range []string{"/api/v1/admin/audit/events", "/api/v1/admin/audit/events/1", "/api/v1/admin/audit/chain", "/api/v1/admin/audit/export", "/api/v1/admin/audit/archives"} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		var response struct {
			Code common.ErrorCode `json:"code"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s: the response is not an error envelope: %s", path, recorder.Body.String())
		}
		if response.Code != common.CodeUnauthorized {
			t.Fatalf("%s without an admin session: code = %d, want %d", path, response.Code, common.CodeUnauthorized)
		}
	}
}

// TestParseAuditFilter verifies how the list parameters become a filter.
func TestParseAuditFilter(t *testing.T) {
	cases := map[string]struct {
		query    string
		want     audit.Filter
		rejected bool
	}{
		"empty": {query: "", want: audit.Filter{Limit: common.DefaultPageSize}},
		"filters": {
			query: "user_id=u1&tenant_id=t1&category=request&operation=GET+%2Fx&resource_kind=dataset&resource_id=kb&keyword=bad&result=failed&page=3&page_size=50",
			want: audit.Filter{UserID: "u1", TenantID: "t1", Category: "request", Operation: "GET /x", ResourceKind: "dataset",
				ResourceID: "kb", Keyword: "bad", Failed: boolPointer(true), Limit: 50, Offset: 100},
		},
		"times": {
			query: "from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z&result=success",
			want: audit.Filter{From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
				Failed: boolPointer(false), Limit: common.DefaultPageSize},
		},
		"bad time":   {query: "from=yesterday", rejected: true},
		"bad module": {query: "page_size=1001", rejected: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/audit/events?"+tc.query, nil)
			filter, ok := parseAuditFilter(ctx)
			if tc.rejected {
				if ok {
					t.Fatalf("the filter was accepted: %+v", filter)
				}
				return
			}
			if !ok {
				t.Fatalf("the filter was rejected: %s", recorder.Body.String())
			}
			if filter.UserID != tc.want.UserID || filter.TenantID != tc.want.TenantID || filter.Category != tc.want.Category ||
				filter.Operation != tc.want.Operation || filter.ResourceKind != tc.want.ResourceKind || filter.ResourceID != tc.want.ResourceID ||
				filter.Keyword != tc.want.Keyword || filter.Limit != tc.want.Limit || filter.Offset != tc.want.Offset ||
				!filter.From.Equal(tc.want.From) || !filter.To.Equal(tc.want.To) {
				t.Fatalf("filter = %+v, want %+v", filter, tc.want)
			}
			if (filter.Failed == nil) != (tc.want.Failed == nil) || (filter.Failed != nil && *filter.Failed != *tc.want.Failed) {
				t.Fatalf("failed = %v, want %v", filter.Failed, tc.want.Failed)
			}
		})
	}
}

func boolPointer(value bool) *bool { return &value }
