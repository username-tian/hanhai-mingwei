package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"hanhai-mingwei/internal/agent/canvas"
	_ "hanhai-mingwei/internal/agent/component" // blank import: registers factories via component.init()
	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/gatewaytest"
)

func TestDeferredAgentStreamFailureText(t *testing.T) {
	deferred := &runtime.DeferredStreamError{Text: "**ERROR**: [GraphRunError] model unavailable"}
	if got := deferredAgentStreamFailureText(fmt.Errorf("agent invoke: component %q invoke: %w", "Message:x", deferred)); got != deferred.Text {
		t.Errorf("deferredAgentStreamFailureText = %q, want the Agent _ERROR text", got)
	}
	embedded := &runtime.DeferredStreamError{Text: "**ERROR**: [GraphRunError] consume deferred Agent stream: model unavailable"}
	if got := deferredAgentStreamFailureText(fmt.Errorf("agent invoke: %w", embedded)); got != embedded.Text {
		t.Errorf("marker text embedded in the _ERROR value truncated the failure text to %q", got)
	}
	if got := deferredAgentStreamFailureText(errors.New("agent invoke: Message: consume deferred Agent stream: unrelated")); got != "" {
		t.Errorf("plain error containing the marker text returned %q, want empty", got)
	}
	if got := deferredAgentStreamFailureText(fmt.Errorf("invoke: %w", &runtime.DeferredStreamError{Err: errors.New("stream dropped")})); got != "stream dropped" {
		t.Errorf("underlying stream error returned %q, want its message", got)
	}
	if got := deferredAgentStreamFailureText(fmt.Errorf("invoke: %w", &runtime.DeferredStreamError{Err: context.Canceled})); got != "" {
		t.Errorf("cancellation inside the deferred stream returned %q, want empty", got)
	}
	if got := deferredAgentStreamFailureText(errors.New("agent invoke: compile error")); got != "" {
		t.Errorf("non-deferred error returned %q, want empty", got)
	}
	if got := deferredAgentStreamFailureText(context.DeadlineExceeded); got != "" {
		t.Errorf("timeout returned %q, want empty", got)
	}
}

func TestCanvasInvokeErrorForUnmatchedSwitch(t *testing.T) {
	got := canvasInvokeError(errors.New("[GraphRunError] no tasks to execute, last completed nodes: [Switch:Route]"))
	if got.Error() != "agent invoke: Switch routing stopped because no connected branch matched the condition; check the Switch branches" {
		t.Fatalf("got %q", got)
	}

	original := errors.New("[GraphRunError] no tasks to execute, last completed nodes: [Message:Done]")
	if got := canvasInvokeError(original); !errors.Is(got, original) {
		t.Fatalf("generic graph error lost its cause: %v", got)
	}
}

// An Agent whose chat model is unavailable fails through its `_ERROR`
// output; the downstream Message records the failure while consuming the
// deferred stream. The run keeps the failure in the chat message flow (no
// error frame, so nothing is popped up as a toast), but says only that the
// turn did not finish and to try again: what went wrong inside (the model,
// its address, the network) stays in the log.
func TestRunAgent_DeferredAgentModelFailureStaysInChatStream(t *testing.T) {
	testDB := setupServiceTestDB(t)
	if err := testDB.AutoMigrate(
		&entity.UserCanvas{},
		&entity.UserCanvasVersion{},
		&entity.APIToken{},
		&entity.API4Conversation{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
		&entity.TenantModel{},
		&entity.ModelAllowedUser{}, &entity.ModelQuota{}, &entity.ModelUsage{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := dao.DB
	dao.DB = testDB
	t.Cleanup(func() { dao.DB = orig })
	gatewaytest.Start(t, testDB)

	dsl := map[string]any{
		"components": map[string]any{
			"begin_0": map[string]any{
				"obj":        map[string]any{"component_name": "Begin", "params": map[string]any{}},
				"downstream": []any{"Agent:fail_0"},
			},
			"Agent:fail_0": map[string]any{
				"obj": map[string]any{
					"component_name": "Agent",
					"params": map[string]any{
						"llm_id":   "unavailable-model",
						"driver":   "OpenAI",
						"api_key":  "test-key",
						"base_url": "http://127.0.0.1:59999/v1",
						"prompts":  []any{map[string]any{"content": "{sys.query}", "role": "user"}},
					},
				},
				"upstream":   []any{"begin_0"},
				"downstream": []any{"Message:fail_0"},
			},
			"Message:fail_0": map[string]any{
				"obj": map[string]any{
					"component_name": "Message",
					"params":         map[string]any{"content": []any{"{Agent:fail_0@content}"}},
				},
				"upstream": []any{"Agent:fail_0"},
			},
		},
		"path": []any{"begin_0", "Agent:fail_0", "Message:fail_0"},
	}
	// Model validation runs against the canvas tenant and resolves the
	// tenant owner's model configuration (provider TenantID == canvas tenant,
	// provider UserID == tenant owner).
	dao.DB.Create(&entity.TenantModelProvider{ID: "prov-deferred-fail", UserID: "user-1", ProviderName: "OpenAI-API-Compatible", TenantID: "tenant-1"})
	dao.DB.Create(&entity.TenantModelInstance{ID: "inst-deferred-fail", InstanceName: "unreachable", ProviderID: "prov-deferred-fail", APIKey: "test-key", Extra: `{"base_url": "http://127.0.0.1:59999/v1"}`})
	dao.DB.Create(&entity.TenantModel{ID: "unavailable-model", ModelName: "unavailable-model", ProviderID: "prov-deferred-fail", InstanceID: "inst-deferred-fail", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"})
	makeCanvasWithDSL(t, "canvas-deferred-fail", "user-1", "tenant-1", "v-deferred-fail", dsl)

	tracker, _ := newAgentCancelTracker(t)
	svc := NewAgentServiceWithOptions(nil, nil, tracker)
	events, err := svc.RunAgent(
		WithAgentSessionID(serviceTestContext(t, "user-1", "tenant-1"), "session-deferred-fail"),
		"canvas-deferred-fail",
		"session-deferred-fail",
		"",
		"hello", nil)
	if err != nil {
		t.Fatalf("RunAgent returned sync error: %v", err)
	}
	replay := make(chan canvas.RunEvent, 128)
	sawFailure := false
	for event := range events {
		if event.Type == "message_end" {
			var end canvas.MessageEndEvent
			if err := json.Unmarshal([]byte(event.Data), &end); err != nil {
				t.Fatal(err)
			}
			sawFailure = end.Status != nil && *end.Status == "failed" && len(end.Attachment) == 0
		}
		replay <- event
	}
	close(replay)
	if !sawFailure {
		t.Error("a model failure must carry a failed terminal status, without a file")
	}
	messages, _, errs, messageEnds, done := drainAgentEvents(t, replay)
	if len(errs) != 0 {
		t.Fatalf("model failure produced error frames %+v, want the failure kept in the message stream", errs)
	}
	if !done {
		t.Fatal("stream did not terminate with done")
	}
	if messageEnds == 0 {
		t.Fatal("deferred failure stream ended without message_end")
	}
	told := false
	for _, m := range messages {
		if m.Content == agentTurnFailureNotice {
			told = true
		}
		// The model's address and name are what went wrong inside, not an answer.
		if strings.Contains(m.Content, "127.0.0.1:59999") || strings.Contains(m.Content, "unavailable-model") {
			t.Fatalf("chat message tells what went wrong inside: %q; messages: %+v", m.Content, messages)
		}
	}
	if !told {
		t.Fatalf("no message event tells the turn did not finish; messages: %+v", messages)
	}
	assertPersistedAssistantFailure(t, "session-deferred-fail", "canvas-deferred-fail", agentTurnFailureNotice)
	assertRunMarkedFailed(t, tracker, "canvas-deferred-fail", "session-deferred-fail")
}

func TestAgentTurnFailureNoticeIsAMarkerAndNothingOfTheInside(t *testing.T) {
	if !strings.HasPrefix(agentTurnFailureNotice, "**ERROR**: ") {
		t.Fatalf("notice %q does not start with the marker a failed turn is known by", agentTurnFailureNotice)
	}
	for _, inside := range []string{"http", "://", "dial", "retry", "retries", "[GraphRunError]"} {
		if strings.Contains(agentTurnFailureNotice, inside) {
			t.Errorf("notice %q tells of the inside: %q", agentTurnFailureNotice, inside)
		}
	}
}

func assertPersistedAssistantFailure(t *testing.T, sessionID, agentID, wantText string) {
	t.Helper()
	conv, err := dao.NewAPI4ConversationDAO().GetBySessionID(t.Context(), dao.DB, sessionID, agentID)
	if err != nil {
		t.Fatalf("reload conversation: %v", err)
	}
	var history []map[string]any
	if err := json.Unmarshal(conv.Message, &history); err != nil {
		t.Fatalf("parse persisted message history: %v", err)
	}
	for _, turn := range history {
		if turn["role"] != "assistant" {
			continue
		}
		if content, _ := turn["content"].(string); strings.Contains(content, wantText) && turn["status"] == "failed" {
			return
		}
	}
	t.Fatalf("persisted assistant answer does not carry the failure text %q; history: %+v", wantText, history)
}

func assertRunMarkedFailed(t *testing.T, tracker *canvas.RunTracker, canvasID, sessionID string) {
	t.Helper()
	fields, err := tracker.Get(t.Context(), runIDFor(canvasID, map[string]any{"session_id": sessionID}))
	if err != nil {
		t.Fatalf("read run status: %v", err)
	}
	if fields["status"] != "2" {
		t.Fatalf("run status = %q, want 2 (failed); fields: %+v", fields["status"], fields)
	}
}

func TestFailedTurnRetriesOnlyItsOwnSlot(t *testing.T) {
	b := newTurnBench(t, "canvas-key", "user-1", keyedAnswer("Message"))
	const key, question = "3f2b8c1e-9d4a-4b6c-8e2f-1a2b3c4d5e6f", "first"
	send := func() sending {
		return b.send(b.as("user-1"), "canvas-key", "session-key", question, key)
	}
	if !send().ran() {
		t.Fatal("initial turn failed")
	}
	// Mark the stored test turn failed. Its original question stays in place.
	row := dao.DB.Model(&entity.API4ConversationMessage{}).
		Where("conversation_id = ? AND role = ? AND message_id = ?", "session-key", "assistant", key).
		Updates(map[string]any{"status": "failed", "content": agentTurnFailureNotice})
	if row.Error != nil || row.RowsAffected != 1 {
		t.Fatalf("seed failure: %v, rows %d", row.Error, row.RowsAffected)
	}
	if !b.send(b.as("user-1"), "canvas-key", "session-key", "second", "").ran() {
		t.Fatal("next turn failed")
	}
	if got := send(); !got.ran() || got.said() == "" || got.said() == agentTurnFailureNotice {
		t.Fatalf("replayed a failure instead of retrying: %v, %v", got.err, kindsOf(got.events))
	}
	if history := b.history("session-key"); len(history) != 4 || history[1]["status"] == "failed" || history[2]["content"] != "second" {
		t.Fatal("retry must clear failed state without duplicating or displacing other turns")
	}
	if got := send(); got.ran() || got.said() == "" {
		t.Fatal("a completed retry must replay the saved answer")
	}
}
