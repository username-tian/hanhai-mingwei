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

package audit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func init() {
	// The middleware calls Record through a variable; the request tests point
	// it at themselves for the duration of one call.
	defaultRecord = Record
}

var defaultRecord func(Event)
var recorded []Event

// call runs one signed-in request through the middleware and returns the
// event it produced.
func call(t *testing.T, method, path, contentType, body string, reply gin.HandlerFunc) Event {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorded = nil
	Record = func(event Event) { recorded = append(recorded, event) }
	t.Cleanup(func() { Record = defaultRecord })
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if strings.HasPrefix(path, "/api/v1/") {
			c.Set("user_id", "user-1")
			c.Set("tenant_id", "tenant-1")
		}
		c.Next()
	}, Middleware(CategoryRequest))
	router.Handle(method, path, reply)
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	router.ServeHTTP(httptest.NewRecorder(), request)
	if len(recorded) != 1 {
		t.Fatalf("the call produced %d events, want 1", len(recorded))
	}
	return recorded[0]
}

func readDetail(t *testing.T, event Event) map[string]json.RawMessage {
	t.Helper()
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(event.Detail, &detail); err != nil {
		t.Fatalf("detail %s is not an object: %v", event.Detail, err)
	}
	return detail
}

func wantText(t *testing.T, detail map[string]json.RawMessage, key, want string) {
	t.Helper()
	var got string
	if err := json.Unmarshal(detail[key], &got); err != nil {
		t.Fatalf("%s is not text: %s", key, detail[key])
	}
	if got != want {
		t.Fatalf("%s = %q, want %q", key, got, want)
	}
}

// TestStreamOutlivesWriteTimeoutThroughMiddleware is the long answer: a run
// that goes on past http.Server.WriteTimeout stays connected only because its
// handler clears the deadline through c.Writer. The middleware swaps c.Writer
// for its copy, and the controller could not see through it.
func TestStreamOutlivesWriteTimeoutThroughMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	Record = func(Event) {}
	t.Cleanup(func() { Record = defaultRecord })

	const writeTimeout = 200 * time.Millisecond
	router := gin.New()
	router.Use(Middleware(CategoryRequest))
	router.GET("/api/v1/agents/chat/completions", func(c *gin.Context) {
		// What every streaming handler does before its first frame.
		if err := http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{}); err != nil {
			t.Errorf("clearing the write deadline through the middleware: %v", err)
		}
		c.Header("Content-Type", "text/event-stream")
		time.Sleep(3 * writeTimeout)
		_, _ = c.Writer.WriteString("data: hello\n\n")
		c.Writer.Flush()
	})
	server := httptest.NewUnstartedServer(router)
	server.Config.WriteTimeout = writeTimeout
	server.Start()
	t.Cleanup(server.Close)

	response, err := http.Get(server.URL + "/api/v1/agents/chat/completions")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("reading a stream that outlived the write timeout: %v", err)
	}
	if want := "data: hello\n\n"; string(body) != want {
		t.Fatalf("stream = %q, want %q", body, want)
	}
}

// TestMiddlewareRecordsQuestionAndAnswer covers the detail a conversation
// call leaves: the question and the answer, streamed or in JSON, and who
// called.
// TestMiddlewareRecordsNoContent verifies the P0-1 contract: a chat-like call
// records the metadata (route, caller, status) and NEVER its question, answer
// or request body — at the source, not by hiding them in the admin UI.
func TestMiddlewareRecordsNoContent(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, reply string
		stream                  bool
	}{
		{
			name: "streamed chat", path: "/api/v1/chats/72b32/completions", stream: true,
			body:  `{"query":"什么是审计","kb_ids":["kb"]}`,
			reply: "data: {\"data\":{\"answer\":true,\"content\":\"审计\"}}\n\ndata: [DONE]\n\n",
		},
		{
			name: "json reply", path: "/api/v1/agentbots/agent-1/completions",
			body:  `{"messages":[{"role":"user","content":"你好"}]}`,
			reply: `{"code":0,"data":{"answer":"你也好"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := call(t, http.MethodPost, tc.path, "application/json", tc.body, func(c *gin.Context) {
				// The handler still sees the whole body: only the audit record
				// stopped carrying content.
				payload, _ := io.ReadAll(c.Request.Body)
				if string(payload) != tc.body {
					t.Errorf("the handler saw %q, want %q", payload, tc.body)
				}
				if tc.stream {
					c.Header("Content-Type", "text/event-stream")
				} else {
					c.Header("Content-Type", "application/json")
				}
				_, _ = c.Writer.WriteString(tc.reply)
			})
			if event.Operation != "POST "+tc.path || event.UserID != "user-1" || event.TenantID != "tenant-1" ||
				event.Category != CategoryRequest || event.StatusCode != http.StatusOK {
				t.Fatalf("event head = %+v", event)
			}
			if len(event.Detail) != 0 {
				t.Fatalf("content reached the detail: %s", event.Detail)
			}
			if event.Incomplete {
				t.Fatalf("the record claims incompleteness: %+v", event)
			}
		})
	}
}

// TestMiddlewareNeverRecordsCredentials verifies that a credential call leaves
// no detail at all.
func TestMiddlewareNeverRecordsCredentials(t *testing.T) {
	login := call(t, http.MethodPost, "/api/v1/auth/login", "application/json", `{"email":"a@b.c","password":"hunter2"}`, func(c *gin.Context) {
		c.Header("Content-Type", "application/json")
		_, _ = c.Writer.WriteString(`{"code":0,"data":{"access_token":"abc"}}`)
	})
	if len(login.Detail) != 0 {
		t.Fatalf("a login call recorded the detail %s", login.Detail)
	}

	provider := call(t, http.MethodPost, "/api/v1/providers/instances", "application/json",
		`{"api_key":"sk-live","name":"office","nested":{"password":"x"},"list":[{"token":"y"}]}`, func(c *gin.Context) {
			c.Status(http.StatusCreated)
		})
	if len(provider.Detail) != 0 {
		t.Fatalf("a provider call recorded the detail %s", provider.Detail)
	}
	if provider.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", provider.StatusCode)
	}
}

// TestMiddlewareKeepsMetadata verifies that the non-content record survives:
// route, caller, status and duration are what the audit page shows.
func TestMiddlewareKeepsMetadata(t *testing.T) {
	event := call(t, http.MethodGet, "/api/v1/datasets", "application/json", "", func(c *gin.Context) {
		c.Header("Content-Type", "application/json")
		_, _ = c.Writer.WriteString(`{"data":[{"name":"one very long list"}]}`)
	})
	if event.Operation != "GET /api/v1/datasets" || event.StatusCode != http.StatusOK {
		t.Fatalf("event head = %+v", event)
	}
	if len(event.Detail) != 0 {
		t.Fatalf("a list call recorded detail: %s", event.Detail)
	}
	if event.DurationMS < 0 {
		t.Fatalf("duration = %d", event.DurationMS)
	}
}

// TestMiddlewareGivesHandlerLongBody covers the body the middleware cannot
// record: one longer than its limit reaches the handler whole. It used to be
// cut off at the limit, and a long question arrived as a request that could
// not be read.
func TestMiddlewareGivesHandlerLongBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	Record = func(Event) {}
	t.Cleanup(func() { Record = defaultRecord })
	recorded := 0
	Record = func(Event) { recorded++ }

	const size = maxRequestBody + 4096
	body := []byte(`{"question":"` + strings.Repeat("长", size/3+10) + `"}`)
	if len(body) <= maxRequestBody {
		t.Fatalf("test body is %d bytes, want more than the %d byte limit", len(body), maxRequestBody)
	}

	var got []byte
	router := gin.New()
	router.Use(Middleware(CategoryRequest))
	router.POST("/api/v1/agents/chat/completions", func(c *gin.Context) {
		got, _ = io.ReadAll(c.Request.Body)
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(httptest.NewRecorder(), request)

	if len(got) != len(body) {
		t.Fatalf("the handler read %d of %d bytes of a long request body", len(got), len(body))
	}
	if !json.Valid(got) {
		t.Fatal("the long request body reached the handler damaged")
	}
	if recorded != 1 {
		t.Fatalf("the call recorded %d events, want 1", recorded)
	}
}

// TestMiddlewareGivesHandlerUnreadBody: a body the middleware does not read,
// here because it is not JSON, is left for the handler as it was.
func TestMiddlewareGivesHandlerUnreadBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	Record = func(Event) {}
	t.Cleanup(func() { Record = defaultRecord })

	body := []byte("name=file&content=" + strings.Repeat("x", 3*maxRequestBody))
	var got []byte
	router := gin.New()
	router.Use(Middleware(CategoryRequest))
	router.POST("/api/v1/kinds/none", func(c *gin.Context) {
		got, _ = io.ReadAll(c.Request.Body)
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/kinds/none", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	router.ServeHTTP(httptest.NewRecorder(), request)

	if len(got) != len(body) {
		t.Fatalf("the handler read %d of %d bytes of a body the middleware left alone", len(got), len(body))
	}
}
