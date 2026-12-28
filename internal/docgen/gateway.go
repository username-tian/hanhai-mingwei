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
	"strings"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// Gateway is the model source of the running service: the model gateway.
type Gateway struct {
	// Vision lists, by reference, the chat models that may be asked to read a
	// page. Each is asked of the gateway whether it reads images; the first
	// that does is the critic. Nil means none is looked for, and no document
	// is ever looked at by a model.
	Vision func(ctx context.Context) ([]string, error)
}

var _ ModelSource = Gateway{}

// Writer is the model that writes a document, opened through the gateway.
func (Gateway) Writer(ctx context.Context, reference string) (ChatModel, error) {
	ctx = withCallerTeam(ctx)
	if strings.TrimSpace(reference) == "" {
		return client.NewFactory().NewDefaultChatModel(ctx)
	}
	return client.NewFactory().NewChatModel(ctx, reference)
}

// withCallerTeam names the team a model is resolved in when the request
// carries none. A logged-in user's token identifies the user alone; the team
// whose models the gateway reads is the one the document's store already
// accounts the document to, the user's own team. A request that names a team
// keeps it.
func withCallerTeam(ctx context.Context) context.Context {
	if strings.TrimSpace(permission.TenantIDFromContext(ctx)) != "" {
		return ctx
	}
	userID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if userID == "" {
		return ctx
	}
	return permission.WithIdentity(ctx, userID, userID)
}

// Critic is the first model that may be asked to read a page and does read
// images. A model is picked by what the gateway says it can do, never by name.
func (g Gateway) Critic(ctx context.Context) (ChatModel, error) {
	if g.Vision == nil {
		return nil, nil
	}
	references, err := g.Vision(ctx)
	if err != nil {
		return nil, err
	}
	ctx = withCallerTeam(ctx)
	caller := modelconfig.Caller{UserID: permission.UserIDFromContext(ctx), TenantID: permission.TenantIDFromContext(ctx)}
	kind := entity.ModelTypeChat.String()
	for _, reference := range references {
		// Resolved as the call that follows would be, which is the only answer
		// that carries what a model can do; a model only read has no
		// capabilities, and a model the caller may not call is not theirs to use.
		resolved, err := client.Default().Resolve(ctx, caller, protocol.RefTarget(reference, kind))
		if err != nil || resolved == nil || !resolved.Capabilities.Vision {
			continue
		}
		if model, err := g.Writer(ctx, reference); err == nil {
			return model, nil
		}
	}
	return nil, nil
}
