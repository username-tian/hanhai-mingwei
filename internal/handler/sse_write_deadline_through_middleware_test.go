//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/audit"
)

// TestClearWriteDeadlineWorksThroughMiddleware is the behavioural half of
// TestAgentHandlersClearWriteDeadline: it runs the real helper, behind the
// middleware that really wraps the writer, on a server whose write timeout the
// stream outlives. The audit middleware hands handlers a copy of the writer
// that http.ResponseController could not see through, so the clearing failed
// unnoticed and every stream longer than the write timeout was cut off.
func TestClearWriteDeadlineWorksThroughMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const writeTimeout = 200 * time.Millisecond
	router := gin.New()
	router.Use(audit.Middleware(audit.CategoryRequest))
	router.GET("/api/v1/agents/chat/completions", func(c *gin.Context) {
		clearResponseWriteDeadline(c)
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
		t.Fatalf("reading a stream that outlived the server write timeout: %v", err)
	}
	if want := "data: hello\n\n"; string(body) != want {
		t.Fatalf("stream = %q, want %q", body, want)
	}
}
