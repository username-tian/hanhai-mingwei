package service

import (
	"context"

	"hanhai-mingwei/internal/agentic_rag"
	"hanhai-mingwei/internal/permission"
)

// GetAgenticRAGConfig resolves the chat's saved override against current defaults.
func (s *ChatService) GetAgenticRAGConfig(ctx context.Context, chatID string) (*agentic_rag.Settings, error) {
	chat, err := s.getChatForOperation(ctx, chatID, permission.OperationRead)
	if err != nil {
		return nil, err
	}
	override, err := agentic_rag.ParseOverride(chat.PromptConfig["agentic_rag"])
	if err != nil {
		return nil, err
	}
	return agentic_rag.GetSettings(ctx, override)
}
