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

package handler

import (
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/agent/canvas"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/utility"
)

// agentRunRefusal is a run the model gateway refused, as the caller is answered
// with it: the HTTP status that says what was refused, the application code of
// the same number, the gateway's own name for the refusal, and the gateway's
// words, which for a quota that is used up say which limit and how much of it.
type agentRunRefusal struct {
	status  int
	code    common.ErrorCode
	name    string
	message string
}

// Error makes the refusal the error the adapters that answer with one read.
func (r *agentRunRefusal) Error() string { return r.message }

// agentRunRefusalFromError is the refusal a run that failed before any event
// was emitted carries, and nil when the error is not a model gateway refusal.
// The error is classified by the canvas runner's own rule so that a refusal
// answered up front and one answered in an error event are the same answer.
func agentRunRefusalFromError(err error) *agentRunRefusal {
	if err == nil {
		return nil
	}
	failure := canvas.ErrorEventFor(err)
	status, code, refused := failure.Refusal()
	if !refused {
		return nil
	}
	return &agentRunRefusal{status: status, code: code, name: failure.Code, message: failure.Message}
}

// agentRunRefusalOf is the refusal an error event carries, and nil for a run
// that failed for any other reason.
func agentRunRefusalOf(ev canvas.RunEvent) *agentRunRefusal {
	if ev.Type != "error" {
		return nil
	}
	var failure canvas.ErrorEvent
	if err := json.Unmarshal([]byte(ev.Data), &failure); err != nil {
		return nil
	}
	status, code, refused := failure.Refusal()
	if !refused {
		return nil
	}
	return &agentRunRefusal{
		status: status, code: code, name: failure.Code, message: agentRunEventMessage(ev, "Agent run failed."),
	}
}

// answerAgentRunRefusal answers a caller with the refusal of their run, when
// nothing was streamed to them before it: the status of a response can be set
// only until its first byte. It reports whether it answered.
func answerAgentRunRefusal(c *gin.Context, refusal *agentRunRefusal, streamed bool) bool {
	if refusal == nil || streamed {
		return false
	}
	dropStreamHeaders(c)
	common.Respond(c, refusal.status, refusal.code, nil, refusal.message)
	return true
}

// dropStreamHeaders drops the headers set ahead of a stream's first frame, for
// a response answered whole instead.
func dropStreamHeaders(c *gin.Context) {
	header := c.Writer.Header()
	header.Del("Content-Type")
	header.Del("Cache-Control")
	header.Del("Connection")
}

func agentRunEventMessage(ev canvas.RunEvent, fallback string) string {
	var payload canvas.ErrorEvent
	if err := json.Unmarshal([]byte(ev.Data), &payload); err == nil {
		if payload.Kind == canvas.RunErrorKindInternal {
			return canvas.InternalRunErrorMessage
		}
		if payload.Message != "" {
			return payload.Message
		}
	}
	if message := strings.TrimSpace(ev.Data); message != "" {
		return message
	}
	return fallback
}

func convertAgentRunErrorToMessage(ev canvas.RunEvent) canvas.RunEvent {
	ev.Type = "message"
	ev.Data = utility.MustJSON(map[string]string{
		"content": agentRunEventMessage(ev, "Agent run failed."),
	})
	return ev
}

func agentWaitingForUser(ev canvas.RunEvent) canvas.WaitingForUserEvent {
	var waiting canvas.WaitingForUserEvent
	if err := json.Unmarshal([]byte(ev.Data), &waiting); err != nil {
		return canvas.WaitingForUserEvent{}
	}
	return waiting
}

func agentWaitingForUserMessage(ev canvas.RunEvent) string {
	waiting := agentWaitingForUser(ev)
	message := "Agent is waiting for user input."
	if waiting.CpnID != "" {
		message += " cpn_id: " + waiting.CpnID
	}
	if waiting.Tips != "" {
		message += " " + waiting.Tips
	}
	return message
}
