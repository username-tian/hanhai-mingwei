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

package component

// How the canvas reaches a model.
//
// A node names a model by reference and by nothing else: the tenant model the
// picker saved for it, a composite "model@instance@provider" name, or a model
// group. Which provider serves that reference, at which endpoint and with
// which credential is the model gateway's to decide, and it stays there. This
// package reads no saved credential, builds no provider driver and calls no
// provider: a model is had through the factory, what a model can do is read
// off what the gateway says of it, and every call is made through the model
// the factory built.
//
// The one model that is no reference is one the canvas gives as it is, with
// the provider typed for it (see typedModelOf). It is handed to the gateway the
// same way, which builds it and keeps the credential.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cloudwego/eino/schema"

	"hanhai-mingwei/internal/agent/chat"
	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/permission"
)

// modelFactory is the one way into a model from the canvas.
var modelFactory = client.NewFactory()

// modelContext returns ctx carrying the identity a model is resolved for: the
// one the run was started with, or else the canvas run's own as its state
// holds it. A run without a user is the service acting for the team that owns
// what it runs. The two never disagree: a state that names another user or
// another team than the context does is refused. A context that carries the
// identity already is returned as it is, so every access to the model gateway
// in this package starts here: a caller that hands over a canvas run's
// context and nothing else is still resolved as the run.
func modelContext(ctx context.Context) (context.Context, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return ctx, nil
	}
	userID, _ := state.GetSysString("user_id")
	tenantID, _ := state.GetSysString("tenant_id")
	if tenantID == "" {
		// A user's personal team is named by the user, as the other readers of
		// the canvas identity have it.
		tenantID = userID
	}
	contextUserID, contextTenantID := permission.UserIDFromContext(ctx), permission.TenantIDFromContext(ctx)
	if (contextUserID != "" && userID != "" && contextUserID != userID) ||
		(contextTenantID != "" && tenantID != "" && contextTenantID != tenantID) {
		return nil, permission.ErrIdentityMismatch
	}
	if contextUserID == "" {
		contextUserID = userID
	}
	if contextTenantID == "" {
		contextTenantID = tenantID
	}
	if contextUserID == permission.UserIDFromContext(ctx) && contextTenantID == permission.TenantIDFromContext(ctx) {
		return ctx, nil
	}
	return permission.WithIdentity(ctx, contextUserID, contextTenantID), nil
}

// chatConfigOf is the configuration a seam-level chat request carries: the
// samplers, and the thinking switch, which is on only when the request says
// so. Tool binding is applied on the eino wrapper the configuration is given
// to.
func chatConfigOf(req ChatInvokeRequest) *models.ChatConfig {
	chatCfg := &models.ChatConfig{
		Temperature: req.Temperature,
		TopP:        req.TopP,
		MaxTokens:   req.MaxTokens,
	}
	chatCfg.Thinking = new(req.Thinking == "enabled")
	return chatCfg
}

// bindTools declares the request's tools on the eino wrapper. A request with
// no usable tool leaves the wrapper as it is, and the call a plain completion.
func bindTools(wrapper *models.EinoChatModel, req ChatInvokeRequest) (*models.EinoChatModel, error) {
	infos, choice := toolOptions(req.Tools, req.ToolChoice)
	if len(infos) == 0 {
		return wrapper, nil
	}
	withTools, err := wrapper.WithTools(infos)
	if err != nil {
		return nil, err
	}
	return withTools.(*models.EinoChatModel).WithToolChoice(choice), nil
}

// typedModelOf is the model the canvas gives as it is, when it typed a
// provider for it: the provider's driver, the model as that provider knows
// it, and where and with what credential it is reached. It is how a node is
// tried with a provider whose configuration is not saved yet. It is nil when
// the model is named by reference only: a key or an endpoint typed without a
// provider names no model of their own, and the reference is used as it is.
func typedModelOf(modelID, driver, apiKey, baseURL string) *chat.TypedModel {
	driver, modelID = strings.TrimSpace(driver), strings.TrimSpace(modelID)
	if driver == "" || modelID == "" {
		return nil
	}
	return &chat.TypedModel{Provider: driver, ModelName: modelID, BaseURL: strings.TrimSpace(baseURL), APIKey: apiKey}
}

// withTypedProvider is the provider typed for a model in inputs, over the one
// the node has already: a parameter absent from inputs keeps what the node had.
func withTypedProvider(inputs map[string]any, driver, apiKey, baseURL string) (string, string, string) {
	if v, ok := stringFrom(inputs, "driver"); ok {
		driver = v
	}
	if v, ok := stringFrom(inputs, "api_key"); ok {
		apiKey = v
	}
	if v, ok := stringFrom(inputs, "base_url"); ok {
		baseURL = v
	}
	return driver, apiKey, baseURL
}

// typedModel is the model a node gives as it is, when a provider was typed for
// its model, and nil when the model is named by reference only.
func (p LLMParam) typedModel() *chat.TypedModel {
	return typedModelOf(p.ModelID, p.Driver, p.APIKey, p.BaseURL)
}

func (p AgentParam) typedModel() *chat.TypedModel {
	return typedModelOf(p.ModelID, p.Driver, p.APIKey, p.BaseURL)
}

func (p CategorizeParam) typedModel() *chat.TypedModel {
	return typedModelOf(p.ModelID, p.Driver, p.APIKey, p.BaseURL)
}

// readModelInfo is what the gateway says of a chat model, asked for what is
// prepared ahead of the call: the context window the messages are fitted to,
// and whether the model reads images. A gateway that cannot answer has failed
// the call already, so its error is returned for the run to be answered with,
// and nothing is prepared for a model nothing is known of. What the gateway
// answers stands as it is, a model with no context window configured included.
// It never settles whether the call is made: the call resolves the model again
// through the gateway, and it is the call that reports a model that cannot be
// used.
func readModelInfo(ctx context.Context, ref string, typed *chat.TypedModel) (*models.ModelInfo, error) {
	ctx, err := modelContext(ctx)
	if err != nil {
		return nil, err
	}
	if typed != nil {
		return modelFactory.ResolveInlineInfo(ctx, typed.Provider, typed.ModelName, typed.BaseURL, typed.APIKey)
	}
	return modelFactory.ResolveInfo(ctx, entity.ModelTypeChat, ref)
}

// modelTypesOf is what the gateway says a model is, as the types it can be
// used as: 0 when it says none.
func modelTypesOf(ctx context.Context, ref string, typed *chat.TypedModel) (entity.ModelType, error) {
	if typed != nil {
		info, err := readModelInfo(ctx, ref, typed)
		if err != nil {
			return 0, err
		}
		return modelTypeOf(info.ModelTypes), nil
	}
	ctx, err := modelContext(ctx)
	if err != nil {
		return 0, err
	}
	types, err := modelFactory.ResolveModelType(ctx, ref)
	if err != nil {
		return 0, err
	}
	var modelType entity.ModelType
	for _, t := range types {
		modelType |= t
	}
	return modelType, nil
}

// refusal reports a failure of the model gateway's that no retry can mend:
// the caller may not use the model, has no quota left, or names a model the
// gateway does not know. A gateway that could not be reached and a provider
// that failed the call are not refusals: the next call may reach the one and
// succeed on the other.
func refusal(err error) bool {
	failure := client.AsError(err)
	if failure == nil {
		return false
	}
	return failure.Code != protocol.CodeProviderError && failure.Code != protocol.CodeUnavailable
}

// groupMember resolves a model group reference to the member the gateway
// picks from it now, for use as modelType: the member's own reference, and
// the tenant-model ID a group failover retires when the member fails. A
// reference that is no group is returned as it is: there is no member behind
// it.
func groupMember(ctx context.Context, modelType entity.ModelType, ref string) (memberRef, memberID string, err error) {
	if _, isGroup := common.ParseGroupModelRef(ref); !isGroup {
		return ref, "", nil
	}
	ctx, err = modelContext(ctx)
	if err != nil {
		return "", "", err
	}
	info, err := modelFactory.ResolveInfo(ctx, modelType, ref)
	if err != nil {
		return "", "", err
	}
	return client.ModelReference(info), info.ID, nil
}

// driverOf is the gateway's driver for a model used as modelType, for a call
// no typed model makes, with the model as the gateway takes it: a model given
// as it is, or else the reference resolved for the caller in ctx. A group is
// first resolved to the member picked from it now, so every call made through
// the driver reaches exactly the member the reference was resolved to.
func driverOf(ctx context.Context, modelType entity.ModelType, ref string, typed *chat.TypedModel) (*client.Driver, string, error) {
	if typed != nil {
		driver, err := modelFactory.InlineDriver(ctx, typed.Provider, typed.ModelName, typed.BaseURL, typed.APIKey)
		return driver, typed.ModelName, err
	}
	memberRef, _, err := groupMember(ctx, modelType, ref)
	if err != nil {
		return nil, "", err
	}
	driver, err := modelFactory.Driver(ctx, modelType, memberRef)
	return driver, memberRef, err
}

// chatModelOf is the chat model a node names, as the gateway resolves it for
// the caller in ctx: a model given as it is, or a reference. A group is first
// resolved to the member picked from it now and the model is that member's, so
// every call the model makes reaches exactly the member the reference was
// resolved to.
func chatModelOf(ctx context.Context, ref string, typed *chat.TypedModel) (*models.ChatModel, error) {
	ctx, err := modelContext(ctx)
	if err != nil {
		return nil, err
	}
	if typed != nil {
		return modelFactory.NewInlineChatModel(ctx, typed.Provider, typed.ModelName, typed.BaseURL, typed.APIKey)
	}
	memberRef, _, err := groupMember(ctx, entity.ModelTypeChat, ref)
	if err != nil {
		return nil, err
	}
	return modelFactory.NewChatModel(ctx, memberRef)
}

// chatWrapper resolves the chat model a request names and wraps it for eino,
// with the request's configuration and tools. What the gateway says of the
// model is returned with it.
func chatWrapper(ctx context.Context, req ChatInvokeRequest) (*models.EinoChatModel, *models.ModelInfo, error) {
	chatModel, err := chatModelOf(ctx, req.ModelName, req.Model)
	if err != nil {
		return nil, nil, err
	}
	wrapper, err := bindTools(models.NewEinoChatModel(chatModel, chatConfigOf(req)), req)
	if err != nil {
		return nil, nil, err
	}
	return wrapper, chatModel.Info(), nil
}

// modelTypeOf is the model type a list of type names spells. The gateway
// lists one name per type; a saved model's own type is written as several
// names joined by commas. 0 when none of the names is a type.
func modelTypeOf(names []string) entity.ModelType {
	var modelType entity.ModelType
	for _, name := range names {
		for _, part := range strings.Split(name, ",") {
			modelType |= entity.ModelTypeFromString(strings.TrimSpace(part))
		}
	}
	return modelType
}

// modelReadsImages reports whether the model takes images, and whether what
// it is built for is known at all. A vision model is one whose types include
// image2text, as the gateway lists them.
func modelReadsImages(info *models.ModelInfo) (supports, known bool) {
	if info == nil {
		return false, false
	}
	modelType := modelTypeOf(info.ModelTypes)
	return modelType.Has(entity.ModelTypeImage2Text), modelType != 0
}

// rejectUnsupportedImages refuses images handed to a model that is known not
// to read them. A model whose types the gateway did not tell is not judged:
// nothing here says it cannot.
func rejectUnsupportedImages(images []string, info *models.ModelInfo, modelRef string) error {
	if len(images) == 0 {
		return nil
	}
	if supports, known := modelReadsImages(info); known && !supports {
		return unsupportedImagesError(modelRef)
	}
	return nil
}

// unsupportedImagesError is the refusal of a run that carries images to a
// model that cannot read them.
func unsupportedImagesError(modelRef string) error {
	return runtime.NewUserFacingError(fmt.Sprintf(`Image input is not supported by the selected model %q. Please select a vision-capable model.`, modelRef))
}

// toEinoMessages converts the LLM component's Message slice to eino's.
//
// Copies Role, Content, AND UserInputMultiContent (multi-modal parts),
// including a deep copy of the *string URL pointers in each image part
// so that callers may mutate the returned messages without affecting
// the source. Without the multi-content copy and pointer deep-copy,
// vision inputs would be silently dropped or shared with the caller.
func toEinoMessages(msgs []schema.Message) []*schema.Message {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]*schema.Message, 0, len(msgs))
	for i := range msgs {
		m := msgs[i]
		role := m.Role
		if role == "" {
			role = schema.User
		}
		cloned := slices.Clone(m.UserInputMultiContent)
		for j, p := range cloned {
			if p.Image != nil {
				imgCopy := *p.Image
				if p.Image.URL != nil {
					u := *p.Image.URL
					imgCopy.URL = &u
				}
				cloned[j].Image = &imgCopy
			}
		}
		out = append(out, &schema.Message{
			Role:                  role,
			Content:               m.Content,
			UserInputMultiContent: cloned,
			ToolCalls:             m.ToolCalls,
			ToolCallID:            m.ToolCallID,
		})
	}
	return out
}
