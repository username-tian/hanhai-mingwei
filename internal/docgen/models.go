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

package docgen

import (
	"context"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity/models"
)

// The chat models a document is written with. They are reached through the
// model gateway only: nothing here knows a provider or a credential.

// ChatModel is a chat model as a document is written with it. The gateway's
// typed chat model is one.
type ChatModel interface {
	ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error)
	Info() *models.ModelInfo
}

// ModelSource opens the chat models a document is written with, for the
// caller in the context.
type ModelSource interface {
	// Writer is the model that writes a document. An empty reference is the
	// caller's default chat model.
	Writer(ctx context.Context, reference string) (ChatModel, error)
	// Critic is the model that looks at rendered pages. It is nil when no
	// model the caller may use reads images.
	Critic(ctx context.Context) (ChatModel, error)
}

// tokenBudget is how many tokens a model may answer with: what was asked for,
// and never more than the model can write. The second return is false when the
// model cannot write even that little.
func tokenBudget(model ChatModel, wanted int) (int, bool) {
	if info := model.Info(); info != nil && info.MaxOutput > 0 && wanted > info.MaxOutput {
		return info.MaxOutput, info.MaxOutput >= leastTokens
	}
	return wanted, true
}

// fits says a prompt fits in what a model can read.
func fits(model ChatModel, runes int) bool {
	info := model.Info()
	if info == nil || info.ContextLength <= 0 {
		return true
	}
	// A token is fewer characters than this in Chinese and in JSON.
	return runes*2 <= info.ContextLength
}
