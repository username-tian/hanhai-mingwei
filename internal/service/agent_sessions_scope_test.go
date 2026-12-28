package service

import (
	"encoding/json"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
)

// A conversation with an agent belongs to the user who had it. Whoever else may
// work in the agent is held to their own, with everything a team gives them:
// the conversations of the others are not listed, not opened and not removed.
// The canvas owner has the same privacy boundary.
func TestAgentSessionsStayWithThoseWhoHadThem(t *testing.T) {
	setupAgentSessionServiceTest(t)
	createTeamSharedAgentTestFixtures(t, "owner-1", "user-1", "session-of-owner", "owner-1")
	if err := dao.NewAPI4ConversationDAO().Create(t.Context(), dao.DB, &entity.API4Conversation{
		ID: "session-of-member", DialogID: "canvas-1", UserID: "user-1", ExpUserID: sptr("user-1"),
		Message: json.RawMessage(`[{"role":"assistant","content":"mine"}]`),
	}); err != nil {
		t.Fatalf("create the member's session: %v", err)
	}
	svc := NewAgentService()
	member := serviceTestContext(t, "user-1", "owner-1", "owner-1", "user-1")
	owner := serviceTestContext(t, "owner-1", "owner-1", "owner-1", "user-1")

	listed, code, err := svc.ListAgentSessions(member, "canvas-1", ListAgentSessionsRequest{UserID: "owner-1"})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("the member listed the sessions: (%d, %v)", code, err)
	}
	if listed.Total != 1 || len(listed.Data) != 1 || listed.Data[0]["id"] != "session-of-member" {
		t.Fatalf("the member listed %+v, want only their own session by name", listed.Data)
	}
	if session, code, err := svc.GetAgentSession(member, "canvas-1", "session-of-owner", false); err == nil || code != common.CodeNotFound || session != nil {
		t.Fatalf("the member opened the owner's session = (%+v, %d, %v), want not found", session, code, err)
	}
	if _, code, err := svc.GetAgentSession(member, "canvas-1", "session-of-member", false); err != nil || code != common.CodeSuccess {
		t.Fatalf("the member opened their own session: (%d, %v)", code, err)
	}

	if listed, code, err = svc.ListAgentSessions(owner, "canvas-1", ListAgentSessionsRequest{}); err != nil || code != common.CodeSuccess || listed.Total != 1 || listed.Data[0]["id"] != "session-of-owner" {
		t.Fatalf("owner history: (%+v, %d, %v)", listed, code, err)
	}
	if listed, _, err = svc.ListAgentSessions(owner, "canvas-1", ListAgentSessionsRequest{ExpUserID: "user-1"}); err != nil || listed.Total != 0 {
		t.Fatalf("owner name filter: (%+v, %v)", listed, err)
	}
	if _, code, err := svc.GetAgentSession(owner, "canvas-1", "session-of-member", false); err == nil || code != common.CodeNotFound {
		t.Fatalf("the owner opened the member's session: (%d, %v)", code, err)
	}

	if deleted, code, err := svc.DeleteAgentSessionItem(member, "canvas-1", "session-of-owner"); err == nil || deleted {
		t.Fatalf("the member removed the owner's session = (%v, %d, %v), want a refusal", deleted, code, err)
	}
	if _, code, err := svc.DeleteAgentSessions(member, "canvas-1", nil, true); err != nil || code != common.CodeSuccess {
		t.Fatalf("the member removed all sessions: (%d, %v)", code, err)
	}
	var left []string
	if err := dao.DB.Model(&entity.API4Conversation{}).Where("dialog_id = ?", "canvas-1").Order("id").Pluck("id", &left).Error; err != nil {
		t.Fatalf("list the sessions that are left: %v", err)
	}
	if len(left) != 1 || left[0] != "session-of-owner" {
		t.Fatalf("sessions left of the agent = %v, want only the owner's", left)
	}
	if deleted, code, err := svc.DeleteAgentSessionItem(owner, "canvas-1", "session-of-owner"); err != nil || code != common.CodeSuccess || !deleted {
		t.Fatalf("the owner removed a session of the agent = (%v, %d, %v)", deleted, code, err)
	}
}
