package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/service"
)

func TestChatWordCanonicalReply(t *testing.T) {
	owner := "u-1"
	req := chatWordRequest{ChatID: "a", SessionID: "s", MessageID: "m"}
	reply := map[string]any{"id": "m", "role": "assistant", "content": "<think>internal</think>Result<retrieving><think>nested</think>unfinished"}
	question := map[string]any{"id": "m", "role": "user", "content": "Question"}
	session := &service.ChatSessionPayload{ID: "s", ChatID: "a", UserID: &owner, Source: entity.ChatSessionSourceNormal, Messages: []map[string]any{question, reply}}
	if text, ok := chatWordMaterial(req, owner, session); !ok || text != "Result" {
		t.Fatalf("expected only the canonical reply; got %q, %t", text, ok)
	}
	plain := *session
	plain.Messages = []map[string]any{question, {"id": "m", "role": "assistant", "content": "**ERROR** represents a log level."}}
	if _, ok := chatWordMaterial(req, owner, &plain); !ok {
		t.Fatal("ordinary Markdown about an error is a valid reply")
	}
	for _, tt := range []struct {
		name   string
		change func(*service.ChatSessionPayload)
	}{
		{"foreign owner", func(p *service.ChatSessionPayload) { other := "other"; p.UserID = &other }},
		{"foreign chat", func(p *service.ChatSessionPayload) { p.ChatID = "other" }},
		{"foreign session", func(p *service.ChatSessionPayload) { p.ID = "other" }},
		{"public embed", func(p *service.ChatSessionPayload) { p.Source = entity.ChatSessionSourceEmbedWeb }},
		{"message duplicated", func(p *service.ChatSessionPayload) { p.Messages = []map[string]any{reply, reply} }},
		{"no assistant", func(p *service.ChatSessionPayload) { p.Messages = []map[string]any{question} }},
		{"body too long", func(p *service.ChatSessionPayload) {
			p.Messages = []map[string]any{{"id": "m", "role": "assistant", "content": strings.Repeat("界", 23000)}}
		}},
		{"legacy agent network failure", func(p *service.ChatSessionPayload) {
			p.Messages = []map[string]any{question, {"id": "m", "role": "assistant", "content": "**ERROR**: component: Agent.Invoke: [GraphRunError] dial: network is unreachable"}}
		}},
		{"failed after partial output", func(p *service.ChatSessionPayload) {
			p.Messages = []map[string]any{question, {"id": "m", "role": "assistant", "status": "failed", "content": "unfinished"}}
		}},
		{"reply says the turn failed", func(p *service.ChatSessionPayload) {
			p.Messages = []map[string]any{question, {"id": "m", "role": "assistant", "content": "**ERROR**: 本轮回答没有完成，请稍后重试。"}}
		}},
		{"failed reply after its thinking", func(p *service.ChatSessionPayload) {
			p.Messages = []map[string]any{question, {"id": "m", "role": "assistant", "content": "<think>internal</think>**ERROR**: dial udp 10.0.0.1:53: network is unreachable"}}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := *session
			tt.change(&p)
			if _, ok := chatWordMaterial(req, owner, &p); ok {
				t.Fatal("accepted unusable reply")
			}
		})
	}
}

type chatWordReaderFunc func(context.Context, string, string) (*service.ChatSessionPayload, common.ErrorCode, error)

func (f chatWordReaderFunc) GetSession(ctx context.Context, chatID, sessionID string, _ ...dao.ConversationHistoryOptions) (*service.ChatSessionPayload, common.ErrorCode, error) {
	return f(ctx, chatID, sessionID)
}

func TestChatWordDoesNotOpenStoreAfterAuthFailure(t *testing.T) {
	h := (&GeneratedDocumentHandler{}).WithChatReader(chatWordReaderFunc(func(_ context.Context, chatID, sessionID string) (*service.ChatSessionPayload, common.ErrorCode, error) {
		if chatID != "a" || sessionID != "s" {
			t.Fatal("unexpected source")
		}
		return nil, common.CodeForbidden, errors.New("private lookup diagnostic")
	}))
	c, w := componentCtx(t, http.MethodPost, "/generated-documents/from-chat", `{"chat_id":"a","session_id":"s","message_id":"m","material":"ignored"}`)
	h.StartChatWord(c)
	var body struct{ Code common.ErrorCode }
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != common.CodeNotFound || strings.Contains(w.Body.String(), "private lookup diagnostic") {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
}
