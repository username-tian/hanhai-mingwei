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

package client

import (
	"context"
	"fmt"
	"strings"

	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// The inline entries are for a model the caller gives as it is, instead of one
// a team saved: provider is a provider of the catalog, by its name or by its
// driver's, modelName the model as that provider knows it, and baseURL and
// apiKey where and how it is reached. It is how a caller reaches a service
// the deployment configured outside the model records, or a provider somebody
// is trying out with credentials they just typed.
//
// The model is the caller's own as the context's identity gives them, as every
// model the factory hands out is: the call is made and counted as that
// caller's. An inline model is nobody's saved configuration, so a caller
// without a team may use it. The gateway builds the driver and keeps the
// credential; what is asked of the gateway first is whether it can serve the
// model at all, so that a provider the catalog does not have is refused here
// and not at the call.

// inline resolves the model given as it is for the caller in ctx, asked for as
// no type in particular: what the catalog knows of it is what it is.
func (f *Factory) inline(ctx context.Context, provider, modelName, baseURL, apiKey string) (*resolved, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return nil, err
	}
	provider, modelName = strings.TrimSpace(provider), strings.TrimSpace(modelName)
	if provider == "" || modelName == "" {
		return nil, fmt.Errorf("%w: an inline model names a provider and a model", modelconfig.ErrConfigUnavailable)
	}
	return f.resolve(ctx, caller, protocol.InlineTarget(protocol.Inline{
		Provider: provider, ModelName: modelName, BaseURL: strings.TrimSpace(baseURL), APIKey: apiKey,
	}), 0)
}

// InlineDriver is the gateway's driver for the model, for a call that no typed
// model makes: it is to a model given as it is what Driver is to a reference.
// What the model can do is read off the driver's Resolution.
func (f *Factory) InlineDriver(ctx context.Context, provider, modelName, baseURL, apiKey string) (*Driver, error) {
	model, err := f.inline(ctx, provider, modelName, baseURL, apiKey)
	if err != nil {
		return nil, err
	}
	return Default().NewDriver(model.caller, model.target, model.answer), nil
}

// NewInlineChatModel resolves and constructs the chat model: to a model given
// as it is what NewChatModel is to a reference.
func (f *Factory) NewInlineChatModel(ctx context.Context, provider, modelName, baseURL, apiKey string) (*modelModule.ChatModel, error) {
	model, err := f.inline(ctx, provider, modelName, baseURL, apiKey)
	if err != nil {
		return nil, err
	}
	return chatModelOf(model), nil
}

// ResolveInlineInfo returns what the gateway says of the model, without
// exposing the credential it was given: to a model given as it is what
// ResolveInfo is to a reference.
func (f *Factory) ResolveInlineInfo(ctx context.Context, provider, modelName, baseURL, apiKey string) (*modelModule.ModelInfo, error) {
	model, err := f.inline(ctx, provider, modelName, baseURL, apiKey)
	if err != nil {
		return nil, err
	}
	return model.info(), nil
}
