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

package service

import (
	"errors"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

func TestBotServiceChatbotEndpointsUseChatPermissions(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.Chat{}); err != nil {
		t.Fatalf("migrate chat: %v", err)
	}
	pushServiceDB(t, db)

	status := string(entity.StatusValid)
	name := "shared bot"
	if err := db.Create(&entity.Chat{
		ID:           "chat-1",
		TenantID:     "owner-1",
		Name:         &name,
		LLMID:        "model-1",
		LLMSetting:   entity.JSONMap{},
		PromptType:   "simple",
		PromptConfig: entity.JSONMap{},
		KBIDs:        entity.JSONSlice{},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("seed chat: %v", err)
	}

	svc := NewBotService(nil)
	ownerCtx := serviceTestContext(t, "owner-1", "owner-1", "outsider")
	_, _, _, _, _, code, err := svc.ChatbotInfo(ownerCtx, "chat-1")
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("ChatbotInfo(owner) = (%d, %v), want success", code, err)
	}

	outsiderCtx := serviceTestContext(t, "outsider", "owner-1", "owner-1")
	_, _, _, _, _, code, err = svc.ChatbotInfo(outsiderCtx, "chat-1")
	if !errors.Is(err, permission.ErrPermissionDenied) || code != common.CodeNotFound {
		t.Fatalf("ChatbotInfo(outsider) = (%d, %v), want hidden permission denial", code, err)
	}

	_, code, err = svc.ChatbotCompletion(outsiderCtx, "chat-1", ChatbotCompletionRequest{Question: "hello"})
	if !errors.Is(err, permission.ErrPermissionDenied) || code != common.CodeNotFound {
		t.Fatalf("ChatbotCompletion(outsider) = (%d, %v), want hidden permission denial", code, err)
	}
}

func TestAgentbotMissingAndPrivateSharesAreUnavailableForInputsAndRetry(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.ResourceGrant{}, &entity.ResourcePublication{}, &entity.UserCanvasVersion{}); err != nil {
		t.Fatal(err)
	}
	pushServiceDB(t, db)
	makeCanvasWithDSL(t, "shared", "owner", "team", "v1", keyedAnswer("Message"))
	ctx := serviceTestContext(t, "member", "team")
	svc := NewBotService(NewAgentServiceWithOptions(nil, nil, nil))
	for _, id := range []string{"shared", "missing"} {
		title, _, _, _, _, code, err := svc.AgentbotInputs(ctx, id)
		if title != "" || code != common.CodeNotFound || !errors.Is(err, dao.ErrUserCanvasNotFound) {
			t.Fatalf("inputs: %q %d %v", title, code, err)
		}
		ch, code, err := svc.AgentbotCompletion(ctx, id, AgentbotCompletionRequest{Question: "hello", RequestKey: "retry-12345"})
		if ch != nil || code != common.CodeNotFound || !errors.Is(err, dao.ErrUserCanvasNotFound) {
			t.Fatalf("retry: %d %v", code, err)
		}
	}
	invalid := errors.New("invalid question")
	if code, err := agentbotFailure(invalid); code != common.CodeDataError || err != invalid {
		t.Fatal("input error misclassified as a revoked share")
	}
}
