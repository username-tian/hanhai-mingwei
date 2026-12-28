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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	models "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/modelconfig"
)

func TestThinkingParams(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dialect string
		enabled bool
		want    map[string]any
		known   bool
	}{
		{
			name: "the empty dialect leaves it to the driver", dialect: "", enabled: true, known: true,
		},
		{
			name: "zhipu on", dialect: modelconfig.DialectZhipu, enabled: true, known: true,
			want: map[string]any{"thinking": map[string]any{"type": "enabled"}},
		},
		{
			name: "zhipu off", dialect: modelconfig.DialectZhipu, enabled: false, known: true,
			want: map[string]any{"thinking": map[string]any{"type": "disabled"}},
		},
		{
			name: "qwen on", dialect: modelconfig.DialectQwen, enabled: true, known: true,
			want: map[string]any{"enable_thinking": true, "chat_template_kwargs": map[string]any{"enable_thinking": true}},
		},
		{
			name: "qwen off", dialect: modelconfig.DialectQwen, enabled: false, known: true,
			want: map[string]any{"enable_thinking": false, "chat_template_kwargs": map[string]any{"enable_thinking": false}},
		},
		{
			name: "openrouter on", dialect: modelconfig.DialectOpenRouter, enabled: true, known: true,
			want: map[string]any{"reasoning": map[string]any{"enabled": true}},
		},
		{
			name: "openrouter off", dialect: modelconfig.DialectOpenRouter, enabled: false, known: true,
			want: map[string]any{"reasoning": map[string]any{"enabled": false}},
		},
		{
			name: "the spelling is forgiving", dialect: " OpenRouter ", enabled: false, known: true,
			want: map[string]any{"reasoning": map[string]any{"enabled": false}},
		},
		{
			name: "an unknown dialect adds nothing and says so", dialect: "anthropic", enabled: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, known := ThinkingParams(tc.dialect, tc.enabled)
			if known != tc.known || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ThinkingParams(%q, %v) = (%#v, %v), want (%#v, %v)", tc.dialect, tc.enabled, got, known, tc.want, tc.known)
			}
		})
	}
}

// chatServer answers one chat completion, streamed or not, and keeps the
// request body for the test.
func chatServer(t *testing.T, bodies *[]map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the chat request: %v", err)
			return
		}
		*bodies = append(*bodies, body)
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
}

func openAI(baseURL string) models.ModelDriver {
	return models.NewOpenAIModel(map[string]string{"default": baseURL}, models.URLSuffix{Chat: "chat/completions"})
}

func openAICompatible(baseURL string) models.ModelDriver {
	return models.NewOpenAIAPICompatibleModel(map[string]string{"default": baseURL}, models.URLSuffix{Chat: "chat/completions"})
}

func vllm(baseURL string) models.ModelDriver {
	return models.NewVllmModel(map[string]string{"default": baseURL}, models.URLSuffix{Chat: "chat/completions"})
}

// thinkingFields are the root-level request fields a dialect or a driver's own
// mapping may set.
var thinkingFields = []string{"thinking", "enable_thinking", "chat_template_kwargs", "reasoning"}

// TestThinkingParamsReachTheWire sends a chat request through the real
// OpenAI-compatible drivers with a dialect's fields in the extra body, and
// reads what arrived at the endpoint. Where a driver maps thinking by itself,
// the dialect's fields are the last word.
func TestThinkingParamsReachTheWire(t *testing.T) {
	// The endpoint is this test's own server on 127.0.0.1, which the strict
	// SSRF guard refuses.
	t.Setenv(common.EnvAllowAnyHost, "true")
	on, off := true, false
	nested := func(t *testing.T, body map[string]any, field string) map[string]any {
		t.Helper()
		value, ok := body[field].(map[string]any)
		if !ok {
			t.Fatalf("%s = %#v in %v, want an object", field, body[field], body)
		}
		return value
	}
	exactly := func(t *testing.T, body map[string]any, want map[string]any) {
		t.Helper()
		for _, field := range thinkingFields {
			if value, _ := body[field]; !reflect.DeepEqual(value, want[field]) {
				t.Errorf("%s = %#v in %v, want %#v", field, value, body, want[field])
			}
		}
	}
	bothPlaces := func(t *testing.T, body map[string]any, want bool) {
		t.Helper()
		if body["enable_thinking"] != want || nested(t, body, "chat_template_kwargs")["enable_thinking"] != want {
			t.Fatalf("enable_thinking = %#v and %#v in %v, want %v in both places", body["enable_thinking"], body["chat_template_kwargs"], body, want)
		}
	}

	for _, tc := range []struct {
		name     string
		dialect  string
		model    string
		enabled  bool
		thinking *bool
		driver   func(baseURL string) models.ModelDriver
		check    func(t *testing.T, body map[string]any)
	}{
		{
			name: "zhipu on an OpenAI-compatible endpoint", dialect: modelconfig.DialectZhipu, model: "glm-4.7", enabled: true,
			driver: openAICompatible,
			check: func(t *testing.T, body map[string]any) {
				exactly(t, body, map[string]any{"thinking": map[string]any{"type": "enabled"}})
			},
		},
		{
			name: "zhipu off on an OpenAI-compatible endpoint", dialect: modelconfig.DialectZhipu, model: "glm-4.7", enabled: false,
			driver: openAICompatible,
			check: func(t *testing.T, body map[string]any) {
				exactly(t, body, map[string]any{"thinking": map[string]any{"type": "disabled"}})
			},
		},
		{
			// The driver maps an "off" switch into both fields for Qwen3.
			name: "qwen on the OpenAI driver beats its own Qwen3 mapping", dialect: modelconfig.DialectQwen, model: "qwen3-8b", enabled: true,
			thinking: &off, driver: openAI,
			check: func(t *testing.T, body map[string]any) {
				bothPlaces(t, body, true)
			},
		},
		{
			// vLLM forces thinking on for this Qwen3 build, whatever the
			// switch says.
			name: "qwen off on a vLLM endpoint beats the forced mapping", dialect: modelconfig.DialectQwen, model: "qwen3.8-max-preview", enabled: false,
			thinking: &on, driver: vllm,
			check: func(t *testing.T, body map[string]any) {
				bothPlaces(t, body, false)
			},
		},
		{
			name: "openrouter off on the OpenAI driver", dialect: modelconfig.DialectOpenRouter, model: "openai/gpt-5.2", enabled: false,
			driver: openAI,
			check: func(t *testing.T, body map[string]any) {
				exactly(t, body, map[string]any{"reasoning": map[string]any{"enabled": false}})
			},
		},
		{
			name: "openrouter on on the OpenAI driver", dialect: modelconfig.DialectOpenRouter, model: "openai/gpt-5.2", enabled: true,
			driver: openAI,
			check: func(t *testing.T, body map[string]any) {
				exactly(t, body, map[string]any{"reasoning": map[string]any{"enabled": true}})
			},
		},
		{
			// An unknown dialect is reported and sends nothing.
			name: "an unknown dialect adds nothing", dialect: "anthropic", model: "gpt-test", enabled: true,
			driver: openAI,
			check: func(t *testing.T, body map[string]any) {
				exactly(t, body, nil)
			},
		},
	} {
		for _, stream := range []bool{false, true} {
			name := tc.name
			if stream {
				name += ", streamed"
			}
			t.Run(name, func(t *testing.T) {
				extra, known := ThinkingParams(tc.dialect, tc.enabled)
				if known != (tc.dialect != "anthropic") {
					t.Fatalf("ThinkingParams(%q) is known = %v", tc.dialect, known)
				}
				config := &models.ChatConfig{ExtraBody: extra}
				if tc.thinking != nil {
					config.Thinking = tc.thinking
				}
				bodies := &[]map[string]any{}
				server := chatServer(t, bodies)
				defer server.Close()

				apiKey := "test-key"
				apiConfig := &models.APIConfig{ApiKey: &apiKey}
				messages := []models.Message{{Role: "user", Content: "hello"}}
				driver := tc.driver(server.URL)
				if stream {
					if err := driver.ChatStreamlyWithSender(t.Context(), tc.model, messages, apiConfig, config, nil, func(*string, *string) error { return nil }); err != nil {
						t.Fatalf("ChatStreamlyWithSender: %v", err)
					}
				} else if _, err := driver.ChatWithMessages(t.Context(), tc.model, messages, apiConfig, config, nil); err != nil {
					t.Fatalf("ChatWithMessages: %v", err)
				}

				if len(*bodies) != 1 {
					t.Fatalf("the endpoint saw %d requests, want 1", len(*bodies))
				}
				body := (*bodies)[0]
				// The extra body never touched what the driver owns, and did
				// not travel as a field of its own.
				sent, _ := body["messages"].([]any)
				if body["model"] != tc.model || body["stream"] != stream || len(sent) != 1 {
					t.Errorf("model, stream and messages = %q, %v and %d in %v, want %q, %v and 1", body["model"], body["stream"], len(sent), body, tc.model, stream)
				}
				if _, sent := body["extra_body"]; sent {
					t.Errorf("the extra body travelled as a field of its own: %v", body["extra_body"])
				}
				tc.check(t, body)
			})
		}
	}
}

// TestUsageStatementsOnMySQLAndPostgreSQL reads the SQL the gateway writes on
// the two engines the unit tests cannot run, and checks the shapes that keep
// the statements portable: the added amounts are parameters, never VALUES(col)
// or excluded.col, and the usage is grouped by what is stored, with no date
// function.
func TestUsageStatementsOnMySQLAndPostgreSQL(t *testing.T) {
	// The whitespace the drivers put around commas and operators is not part
	// of the statement's meaning.
	compact := func(sql string) string { return strings.Join(strings.Fields(sql), "") }

	for _, tc := range []struct {
		name      string
		dialector gorm.Dialector
		from      string
		// update is where the part of the write that adds to an existing row
		// begins.
		update string
		// quota is how the engine reads the incoming row's call limit.
		quota string
		write []string
	}{
		{
			name:      "mysql",
			dialector: mysql.New(mysql.Config{DSN: "user:pass@tcp(127.0.0.1:1)/none", SkipInitializeWithVersion: true}),
			from:      "FROM`model_usage`",
			update:    "ONDUPLICATEKEYUPDATE",
			quota:     "`max_calls`=VALUES(`max_calls`)",
			write: []string{
				"INSERTINTO`model_usage`",
				"ONDUPLICATEKEYUPDATE",
				"`calls`=calls+?",
				"`prompt_tokens`=prompt_tokens+?",
				"`completion_tokens`=completion_tokens+?",
				"`total_tokens`=total_tokens+?",
				"`elapsed_ms`=elapsed_ms+?",
			},
		},
		{
			name:      "postgres",
			dialector: postgres.New(postgres.Config{DSN: "host=localhost user=ragflow dbname=rag_flow"}),
			from:      `FROM"model_usage"`,
			update:    "DOUPDATESET",
			quota:     `"max_calls"="excluded"."max_calls"`,
			write: []string{
				`INSERTINTO"model_usage"`,
				`ONCONFLICT("tenant_id","user_id","model_id","model_type","hour","succeeded")DOUPDATESET`,
				`"calls"=calls+$`,
				`"prompt_tokens"=prompt_tokens+$`,
				`"completion_tokens"=completion_tokens+$`,
				`"total_tokens"=total_tokens+$`,
				`"elapsed_ms"=elapsed_ms+$`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Nothing is executed: the engines are not running. Without the
			// default transaction either, a write would still open one.
			db, err := gorm.Open(tc.dialector, &gorm.Config{
				DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
				Logger: logger.Default.LogMode(logger.Silent),
			})
			if err != nil {
				t.Fatalf("open the dialector: %v", err)
			}
			svc := &Service{db: db, now: time.Now}
			ctx := t.Context()

			row := &entity.ModelUsage{
				TenantID: "team-1", UserID: "user-1", ModelID: "model-1", ModelType: "chat",
				Hour: time.Now().UTC(), Calls: 1, TotalTokens: 5,
			}
			write := svc.usageUpsert(ctx, row).Create(row)
			if write.Error != nil {
				t.Fatalf("build the usage write: %v", write.Error)
			}
			sql := compact(write.Statement.SQL.String())
			for _, want := range tc.write {
				if !strings.Contains(sql, want) {
					t.Errorf("the usage write %s does not contain %q", write.Statement.SQL.String(), want)
				}
			}
			// Only the part that adds to an existing row may not use a
			// spelling of one engine: the INSERT itself has a VALUES list on
			// both.
			update := sql[strings.Index(sql, tc.update)+len(tc.update):]
			for _, dialectOnly := range []string{"VALUES(", "excluded.", "INTERVAL", "DATE("} {
				if strings.Contains(update, dialectOnly) {
					t.Errorf("the update part of %s depends on %q, which the other engine cannot read", write.Statement.SQL.String(), dialectOnly)
				}
			}

			// A read cannot be scanned in a dry run, and a find builds the
			// same statement.
			var hours []usageHour
			read := svc.usageHourly(ctx, UsageFilter{TenantID: "team-1", From: time.Now()}).Find(&hours)
			if read.Error != nil {
				t.Fatalf("build the usage read: %v", read.Error)
			}
			sql = compact(read.Statement.SQL.String())
			for _, want := range []string{
				compact(usageSums), tc.from,
				"GROUPBYhour,tenant_id,user_id,model_id", "hour>=",
			} {
				if !strings.Contains(sql, want) {
					t.Errorf("the usage read %s does not contain %q", read.Statement.SQL.String(), want)
				}
			}

			// A quota replaces the one on its scope. Each engine spells the
			// incoming row its own way, and only the dialect may: the gateway
			// asks for the stored columns.
			var quotaWrite string
			if err := db.Callback().Create().After("gorm:create").Register("test:keep_the_statement", func(tx *gorm.DB) {
				quotaWrite = tx.Statement.SQL.String()
			}); err != nil {
				t.Fatalf("watch the writes: %v", err)
			}
			if err := svc.SetQuota(ctx, &entity.ModelQuota{TenantID: "team-1", UserID: "user-1", Period: entity.QuotaPeriodDay, MaxCalls: 5}); err != nil {
				t.Fatalf("build the quota write: %v", err)
			}
			if quotaWrite == "" || !strings.Contains(compact(quotaWrite), tc.quota) {
				t.Errorf("the quota write %s does not contain %q", quotaWrite, tc.quota)
			}
		})
	}
}
