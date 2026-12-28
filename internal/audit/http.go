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
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// Limits of what one event carries. Text cut at a limit is kept up to the
// limit and the event is marked incomplete.
const (
	maxRequestBody  = 16 << 10
	maxQuestion     = 64 << 10
	maxAnswerBuffer = 4 << 20
	maxAnswer       = 1 << 20
)

// credentialMarkers mark a call whose bodies hold credentials. The bodies of
// such a call are never recorded, whatever else the call does.
var credentialMarkers = []string{"login", "logout", "password", "token", "/auth", "api_key", "apikey", "credential", "secret", "/keys"}

// answerMarkers mark a call that produces an answer to a question.
var answerMarkers = []string{"completions", "/runs", "agentbots", "chatbots", "/chat/"}

// Middleware records every call that passes through it. It is placed after
// the authentication middleware, so it sees who is calling. category is
// CategoryRequest or CategoryAdmin.
func Middleware(category string) gin.HandlerFunc {
	roles := newRoleCache()
	return func(c *gin.Context) {
		started := time.Now()
		path := strings.ToLower(c.Request.URL.Path)
		holdsCredentials := containsAny(path, credentialMarkers)
		producesAnswer := containsAny(path, answerMarkers)

		// 工单 P0-1: 私聊请求体、问题和流式回答的内容一律不在源头采集——
		// 审计只记录路由模板、操作者、团队、动作、耗时、状态、请求 ID 与安全
		// 错误码。历史事件里的内容由管理端摘要投影过滤（不靠页面隐藏）。
		_ = holdsCredentials
		_ = producesAnswer
		capture := newCapture(c.Writer, false)

		c.Next()

		if c.Request.Method == http.MethodOptions {
			return
		}
		// detail 为空：内容不再入审计。capture 仍负责状态码与写超时穿透。
		var raw json.RawMessage
		userID, tenantID := c.GetString("user_id"), c.GetString("tenant_id")
		Record(Event{
			Category:   category,
			Operation:  c.Request.Method + " " + routeOf(c),
			APIPath:    c.Request.URL.Path,
			HTTPMethod: c.Request.Method,
			StatusCode: capture.status(),
			DurationMS: time.Since(started).Milliseconds(),
			UserID:     userID,
			TenantID:   tenantID,
			Role:       roles.role(c.Request.Context(), userID, tenantID),
			IP:         c.ClientIP(),
			UserAgent:  c.GetHeader("User-Agent"),
			AuthVia:    authVia(c),
			RequestID:  c.GetHeader("X-Request-Id"),
			Detail:     raw,
		})
	}
}

func containsAny(text string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func routeOf(c *gin.Context) string {
	if route := c.FullPath(); route != "" {
		return route
	}
	return c.Request.URL.Path
}

func authVia(c *gin.Context) string {
	if c.GetBool("auth_via_api_token") {
		return "api_token"
	}
	return "session"
}

// readJSONBody returns the JSON body of a call without consuming it for the
// handler. Only bodies within the limit are read whole; a longer one is put
// back untouched and is not returned.
func readJSONBody(c *gin.Context) []byte {
	if c.Request.Body == nil || c.Request.Method == http.MethodGet {
		return nil
	}
	if !strings.Contains(c.GetHeader("Content-Type"), "application/json") {
		return nil
	}
	// giveBack hands the handler what was read here followed by what was not,
	// so that a body left unread, or too long to be recorded, reaches the
	// handler whole.
	giveBack := func(read []byte) {
		c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(read), c.Request.Body))
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRequestBody+1))
	if err != nil {
		giveBack(body)
		return nil
	}
	if len(body) > maxRequestBody {
		// Too long to record. Handing on the first 16 KB alone cut a long
		// question, or a large agent setting, off where the limit fell, and
		// the handler answered a request it could not read whole.
		giveBack(body)
		return nil
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	return body
}

// redactedKeys name the fields whose values are never recorded.
var redactedKeys = []string{"password", "passwd", "api_key", "apikey", "secret", "token", "authorization", "access_token", "client_secret", "private_key"}

// sanitize drops credential fields from a JSON body wherever they appear.
func sanitize(body []byte) json.RawMessage {
	var value any
	if json.Unmarshal(body, &value) != nil {
		// Not valid JSON: keep nothing rather than risk a credential.
		return json.RawMessage(`{}`)
	}
	redact(value)
	clean, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return clean
}

func redact(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, inner := range typed {
			if containsAny(strings.ToLower(key), redactedKeys) {
				typed[key] = "[redacted]"
				continue
			}
			redact(inner)
		}
	case []any:
		for _, inner := range typed {
			redact(inner)
		}
	}
}

// questionKeys are the fields a question is sent in, most specific first.
var questionKeys = []string{"query", "question", "prompt", "input", "q"}

// questionOf pulls the question out of a request body.
func questionOf(body []byte) string {
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	for _, key := range questionKeys {
		if text, ok := payload[key].(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	if messages, ok := payload["messages"].([]any); ok {
		// The last message that is not the model's own is the question.
		for i := len(messages) - 1; i >= 0; i-- {
			message, ok := messages[i].(map[string]any)
			if !ok || message["role"] == "assistant" {
				continue
			}
			return textOf(message["content"])
		}
	}
	return ""
}

// textOf reads the text of a chat content value: a string, or the text parts
// of the OpenAI chat form.
func textOf(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := make([]string, 0, len(typed))
		for _, part := range typed {
			if block, ok := part.(map[string]any); ok {
				if text, ok := block["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// cut bounds a text and reports whether it had to be cut.
func cut(text string, limit int, incomplete *bool) string {
	if len(text) <= limit {
		return text
	}
	*incomplete = true
	return text[:limit]
}

// capture is the response writer the middleware reads an answer from. It
// copies what is written only for a call that produces an answer.
type capture struct {
	gin.ResponseWriter
	keepCopy  bool
	buffer    bytes.Buffer
	streaming bool
	truncated bool
	decided   bool
}

func newCapture(writer gin.ResponseWriter, keepCopy bool) *capture {
	return &capture{ResponseWriter: writer, keepCopy: keepCopy}
}

func (c *capture) status() int {
	return c.ResponseWriter.Status()
}

// decide looks at the content type once the reply starts.
func (c *capture) decide() {
	if c.decided {
		return
	}
	c.decided = true
	contentType := strings.ToLower(c.Header().Get("Content-Type"))
	c.streaming = strings.Contains(contentType, "text/event-stream")
	c.keepCopy = c.keepCopy && (c.streaming || strings.Contains(contentType, "json"))
}

func (c *capture) keep(p []byte) {
	remaining := maxAnswerBuffer - c.buffer.Len()
	if len(p) > remaining {
		p = p[:remaining]
		c.truncated = true
	}
	c.buffer.Write(p)
}

func (c *capture) Write(p []byte) (int, error) {
	c.decide()
	if c.keepCopy {
		c.keep(p)
	}
	return c.ResponseWriter.Write(p)
}

func (c *capture) WriteString(text string) (int, error) {
	c.decide()
	if c.keepCopy {
		c.keep([]byte(text))
	}
	return c.ResponseWriter.WriteString(text)
}

func (c *capture) WriteHeaderNow() {
	c.decide()
	c.ResponseWriter.WriteHeaderNow()
}

// Unwrap lets http.ResponseController reach the connection through the copy.
// A streaming handler clears the server's write deadline through c.Writer,
// and the controller unwraps only what answers this: unreadable, every such
// clearing failed unnoticed and each stream longer than http.Server.WriteTimeout
// was cut off — unnoticeable with a fast model, routine with a slow one.
func (c *capture) Unwrap() http.ResponseWriter {
	return c.ResponseWriter
}

// answer extracts the answer text from what was written: the answer field of
// a JSON reply, or the text carried by each event of a stream.
func (c *capture) answer() string {
	if c.buffer.Len() == 0 {
		return ""
	}
	if !c.streaming {
		return answerOfJSON(c.buffer.Bytes())
	}
	var answer strings.Builder
	for line := range strings.SplitSeq(c.buffer.String(), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		if text := answerOfJSON([]byte(data)); text != "" {
			answer.WriteString(text)
		} else if !strings.HasPrefix(data, "{") && !strings.HasPrefix(data, "[") {
			answer.WriteString(data)
		}
	}
	return answer.String()
}

// answerPaths are where a reply carries its text, most specific first.
var answerPaths = [][]string{
	{"answer"}, {"content"}, {"text"},
	{"data", "answer"}, {"data", "content"},
	{"choices", "message", "content"}, {"choices", "delta", "content"},
	{"message", "content"}, {"delta", "content"},
}

// answerOfJSON reads the answer text out of a chat reply or a stream event.
func answerOfJSON(payload []byte) string {
	var value any
	if json.Unmarshal(payload, &value) != nil {
		return ""
	}
	for _, path := range answerPaths {
		if text := textAt(value, path); strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// textAt reads the text at a path of keys; a list stands for its first element.
func textAt(value any, path []string) string {
	current := value
	for i, key := range path {
		if list, ok := current.([]any); ok {
			if len(list) == 0 {
				return ""
			}
			return textAt(list[0], path[i:])
		}
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[key]
	}
	if list, ok := current.([]any); ok {
		if len(list) == 0 {
			return ""
		}
		return textOf(list[0])
	}
	return textOf(current)
}

// roleCache remembers the role a user holds in a team for a short time, so
// the middleware does not query it on every call.
type roleCache struct {
	mu      sync.Mutex
	entries map[string]roleEntry
}

type roleEntry struct {
	role  string
	until time.Time
}

func newRoleCache() *roleCache {
	return &roleCache{entries: make(map[string]roleEntry)}
}

func (r *roleCache) role(ctx context.Context, userID, tenantID string) string {
	if userID == "" || tenantID == "" {
		return ""
	}
	// A user's personal team is their own.
	if userID == tenantID {
		return string(permission.RoleOwner)
	}
	key := userID + "/" + tenantID
	r.mu.Lock()
	entry, found := r.entries[key]
	r.mu.Unlock()
	if found && time.Now().Before(entry.until) {
		return entry.role
	}
	db := dao.DB
	if db == nil {
		return ""
	}
	var membership entity.UserTenant
	role := ""
	if db.WithContext(ctx).
		Where("user_id = ? AND tenant_id = ? AND status = ?", userID, tenantID, string(entity.StatusValid)).
		Take(&membership).Error == nil {
		role = membership.Role
	}
	r.mu.Lock()
	r.entries[key] = roleEntry{role: role, until: time.Now().Add(5 * time.Minute)}
	r.mu.Unlock()
	return role
}
