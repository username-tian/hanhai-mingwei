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
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"
)

// keyNotingRunner is a chat runner that notes the conversation a request is
// sent into and the key it named its turn with, and answers nothing.
type keyNotingRunner struct{ key, session string }

func (r *keyNotingRunner) RunAgent(ctx context.Context, _, sessionID, _ string, _ any, _ []map[string]interface{}) (<-chan canvas.RunEvent, error) {
	r.key = service.AgentRequestKeyFromContext(ctx)
	r.session = sessionID
	events := make(chan canvas.RunEvent)
	close(events)
	return events, nil
}

// A chat completion names its turn with the key the client sent, when the key
// is one a turn can be told by. A client that sends none, or sends another
// kind of name, is answered as before.
func TestAChatCompletionNamesItsTurnWithTheClientsRequestKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const key = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f"
	for _, sent := range []struct{ field, key string }{
		{`,"request_key":"` + key + `"`, key},
		{`,"request_key":"has spaces in it"`, ""},
		{`,"request_key":"short"`, ""},
		{"", ""},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions",
			strings.NewReader(`{"agent_id":"a1","stream":false,"query":"hi"`+sent.field+`}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("user", &entity.User{ID: "u1"})
		c.Set("user_id", "u1")

		runner := &keyNotingRunner{}
		(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)
		if runner.key != sent.key {
			t.Fatalf("a request with %s named its turn %q, want %q", sent.field, runner.key, sent.key)
		}
		if w.Code != http.StatusOK {
			t.Fatalf("status %d, body %s", w.Code, w.Body.String())
		}
	}
}

// A request that names no conversation and names itself with a key goes into
// one conversation however many times the client sends it, so a sending that
// dropped before the client was told the id opens no second one when it is
// sent again. The conversation is the caller's own, in their team, on the
// canvas: another key, canvas, user or team opens another. A request that
// names no key opens a conversation of the server's own each time, as before,
// and a request that names its conversation keeps it.
func TestANewConversationNamedWithAKeyIsOpenedOnceHoweverManyTimesTheRequestIsSent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const key = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f"
	const named = `,"request_key":"` + key + `"`
	body := func(canvas, fields string) string {
		return `{"agent_id":"` + canvas + `","stream":false,"query":"hi"` + fields + `}`
	}
	send := func(user, team, body string) *keyNotingRunner {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/agents/chat/completions", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request = c.Request.WithContext(permission.WithIdentity(c.Request.Context(), user, team))
		c.Set("user", &entity.User{ID: user})
		c.Set("user_id", user)
		runner := &keyNotingRunner{}
		(&AgentHandler{chatRunner: runner}).AgentChatCompletions(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d, body %s", w.Code, w.Body.String())
		}
		return runner
	}

	first := send("u1", "t1", body("a1", named))
	second := send("u1", "t1", body("a1", named))
	if first.session == "" || second.session != first.session || first.key != key || second.key != key {
		t.Fatalf("the request is sent into %q and then %q, naming its turn %q and %q", first.session, second.session, first.key, second.key)
	}
	for name, other := range map[string]*keyNotingRunner{
		"another key":    send("u1", "t1", body("a1", `,"request_key":"request-0002"`)),
		"another canvas": send("u1", "t1", body("a2", named)),
		"another user":   send("u2", "t1", body("a1", named)),
		"another team":   send("u1", "t2", body("a1", named)),
	} {
		if other.session == first.session {
			t.Fatalf("%s opens the conversation %q", name, first.session)
		}
	}
	for name, fields := range map[string]string{"no key": "", "a key that is not a name": `,"request_key":"short"`} {
		if one, two := send("u1", "t1", body("a1", fields)), send("u1", "t1", body("a1", fields)); one.session == two.session {
			t.Fatalf("a request with %s opens the conversation %q twice", name, one.session)
		}
	}
	if kept := send("u1", "t1", body("a1", `,"session_id":"conversation-mine"`+named)); kept.session != "conversation-mine" || kept.key != key {
		t.Fatalf("a request that names its conversation is sent into %q as the turn %q", kept.session, kept.key)
	}
}
