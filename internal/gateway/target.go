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

package gateway

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// resolution is the model a request named, as the gateway sees it: everything
// a request may learn about it or do with it.
type resolution struct {
	// target is the resolved model, with its driver and credentials. It is nil
	// for the built-in document parser, which has no driver to call, and for
	// a model that was only read.
	target *modelconfig.Target
	// info is the model's metadata when there is no target.
	info *modelModule.ModelInfo
	// ref is the caller's default reference, for a request that asked for it
	// and nothing more.
	ref string
	// inline says the model was given in the request and has no record.
	inline bool
	// local says the model runs in the main service's own process: the
	// built-in embedding models and the built-in document parser. The gateway
	// describes such a model and does not call it.
	local bool
	// owningTeam says the model was resolved, and is called, as the team that
	// owns its configuration, with no user.
	owningTeam bool
}

// describe is the model's metadata, which carries no credential.
func (r *resolution) describe() protocol.ResolveResponse {
	var info *modelModule.ModelInfo
	if r.target != nil {
		info = r.target.Info()
	} else {
		info = r.info
	}
	// A request that asked only for a default reference was answered with it,
	// and there is no model to describe.
	response := protocol.ResolveResponse{Inline: r.inline, Local: r.local, Ref: r.ref}
	if info == nil {
		return response
	}
	response.ModelID, response.ModelName = info.ID, info.Name
	response.InstanceID, response.InstanceName = info.InstanceID, info.InstanceName
	response.ProviderName, response.GroupID = info.ProviderName, info.GroupID
	response.Info = *protocol.ModelInfoOf(info)
	if target := r.target; target != nil {
		if target.Driver != nil {
			response.DriverName = target.Driver.Name()
		}
		// The settings of the model that are not secrets go with a resolution
		// for a call, for a caller that makes the provider's request itself.
		// A reader of the model's metadata has no use for them.
		response.Options = target.Options
		capabilities := target.Capabilities
		response.Capabilities = protocol.Capabilities{
			ContextLength: capabilities.ContextLength, Vision: capabilities.Vision, Tools: capabilities.Tools,
			Local: capabilities.Local,
			Thinking: protocol.Thinking{
				Supported: capabilities.Thinking.Supported, Dialect: capabilities.Thinking.Dialect,
			},
		}
	}
	return response
}

// modelType is the type the request asks the model to be. A call names no
// type of its own when the request leaves it out: it needs the one its kind
// is made for.
func modelType(request protocol.Target, kind protocol.Kind) (entity.ModelType, *Error) {
	if strings.TrimSpace(request.Type) == "" {
		return kind.ModelType(), nil
	}
	modelType := entity.ModelTypeFromString(strings.TrimSpace(request.Type))
	if modelType == 0 {
		return 0, badRequest("type %q is not a model type; it is one of chat, embedding, rerank, speech2text, tts, ocr, decision, image2text and scoring", request.Type)
	}
	return modelType, nil
}

// runsInMainService reports whether the model a reference names runs in the
// main service's own process: the built-in document parser, and the built-in
// embedding models, which are told by their name before any saved row is read.
func runsInMainService(ref string, modelType entity.ModelType) bool {
	if ref == modelconfig.DeepDocModelRef && modelType == entity.ModelTypeOCR {
		return true
	}
	_, builtin := modelconfig.BuiltinEmbeddingName(ref)
	return builtin && modelType == entity.ModelTypeEmbedding
}

// describeTarget is what the resolve route answers: the model a request names
// for a caller, as far as its purpose asks. ForDefault is answered with the
// caller's default reference and nothing more; ForTypes with the types a
// reference can be used as; ForRead with what the model is and no driver. A
// request of any other purpose gets what a call would be made to, which for a
// target marked OwningTeam is the model as the team that owns its
// configuration uses it, with no user.
func (s *Service) describeTarget(ctx context.Context, caller modelconfig.Caller, request protocol.ResolveRequest) (*resolution, *Error) {
	target := request.Target
	switch request.Purpose {
	case protocol.ForCall:
		return s.resolveTarget(ctx, caller, target, "")
	case protocol.ForDefault:
		if target.OwningTeam || target.Inline != nil || (target.Ref != nil && strings.TrimSpace(*target.Ref) != "") {
			return nil, badRequest("a default request asks for the caller's default model of a type and nothing else: it names no model")
		}
		ref, refusal := s.defaultReference(ctx, caller, target)
		if refusal != nil {
			return nil, refusal
		}
		return &resolution{ref: ref}, nil
	case protocol.ForRead, protocol.ForTypes:
		return s.described(ctx, caller, request)
	}
	return nil, badRequest("purpose %q is not one the gateway knows: it is read, default or types", request.Purpose)
}

// described is a reference described without being resolved for a call: what
// the model is, or the types it can be used as. No driver is built and no
// allow list is read.
func (s *Service) described(ctx context.Context, caller modelconfig.Caller, request protocol.ResolveRequest) (*resolution, *Error) {
	target := request.Target
	if target.OwningTeam || target.Inline != nil || target.Ref == nil {
		return nil, badRequest("a %s request names a model by reference", request.Purpose)
	}
	caller.UserID, caller.TenantID = strings.TrimSpace(caller.UserID), strings.TrimSpace(caller.TenantID)
	if caller.TenantID == "" {
		return nil, badRequest("caller.tenant_id is required: a model reference is resolved among the models of the caller's team")
	}
	if s.db == nil {
		return nil, unavailable("the model store is not connected")
	}
	ref := strings.TrimSpace(*target.Ref)
	if request.Purpose == protocol.ForTypes {
		types, err := modelconfig.ResolveTypes(ctx, s.db, caller, ref)
		if err != nil {
			return nil, resolveFailure(err)
		}
		names := make([]string, 0, len(types))
		for _, modelType := range types {
			names = append(names, modelType.String())
		}
		return &resolution{info: &modelModule.ModelInfo{ModelTypes: names}, ref: ref}, nil
	}
	var modelType entity.ModelType
	if name := strings.TrimSpace(target.Type); name != "" {
		if modelType = entity.ModelTypeFromString(name); modelType == 0 {
			return nil, badRequest("type %q is not a model type; it is one of chat, embedding, rerank, speech2text, tts, ocr, decision, image2text and scoring", target.Type)
		}
	}
	if runsInMainService(ref, modelType) {
		local, err := modelconfig.ResolveLocal(ctx, s.db, caller, modelType, ref)
		if err != nil {
			return nil, resolveFailure(err)
		}
		return &resolution{target: local, local: true, ref: ref}, nil
	}
	// A built-in embedding model is told by its name. A read that names no
	// type is told it is an embedding model, as the types of a reference are.
	if modelType == 0 {
		if _, builtin := modelconfig.BuiltinEmbeddingName(ref); builtin {
			modelType = entity.ModelTypeEmbedding
		}
	}
	info, err := modelconfig.ResolveInfo(ctx, s.db, caller, modelType, ref)
	if err != nil {
		return nil, resolveFailure(err)
	}
	return &resolution{info: info, ref: ref}, nil
}

// defaultReference is the caller's default reference of the model type a
// target names, as their settings spell it and before anything is picked from
// it: a group default is the group's reference. The model it names is not
// looked at.
func (s *Service) defaultReference(ctx context.Context, caller modelconfig.Caller, target protocol.Target) (string, *Error) {
	caller.UserID, caller.TenantID = strings.TrimSpace(caller.UserID), strings.TrimSpace(caller.TenantID)
	if caller.TenantID == "" {
		return "", badRequest("caller.tenant_id is required: a default model is read among the models of the caller's team")
	}
	if strings.TrimSpace(target.Type) == "" {
		return "", badRequest("type is required: a default model is read for one model type")
	}
	modelType := entity.ModelTypeFromString(strings.TrimSpace(target.Type))
	if modelType == 0 {
		return "", badRequest("type %q is not a model type; it is one of chat, embedding, rerank, speech2text, tts, ocr, decision, image2text and scoring", target.Type)
	}
	if s.db == nil {
		return "", unavailable("the model store is not connected")
	}
	ref, err := modelconfig.DefaultReference(ctx, s.db, caller, modelType)
	if err != nil {
		return "", resolveFailure(err)
	}
	return ref, nil
}

// resolveTarget finds the model a request names for a caller. kind is the
// kind of call that follows, or empty when the request only asks what the
// model is.
func (s *Service) resolveTarget(ctx context.Context, caller modelconfig.Caller, request protocol.Target, kind protocol.Kind) (*resolution, *Error) {
	if request.Inline != nil {
		if request.Ref != nil || request.OwningTeam {
			return nil, badRequest("a target names a model by reference or gives it inline, not both")
		}
		if strings.TrimSpace(request.Inline.ModelName) == "" {
			return nil, badRequest("an inline model names a model: a call is made to one")
		}
		modelType, refusal := modelType(request, kind)
		if refusal != nil {
			return nil, refusal
		}
		return inlineResolution(*request.Inline, modelType)
	}
	if request.Ref == nil {
		return nil, badRequest("a target names a model: give a ref, empty for the caller's default model, or a model inline")
	}
	modelType, refusal := modelType(request, kind)
	if refusal != nil {
		return nil, refusal
	}
	if s.db == nil {
		return nil, unavailable("the model store is not connected")
	}
	ref := strings.TrimSpace(*request.Ref)
	// A model used as its owning team's is resolved without a caller: the
	// service that asks settled the caller's access to what needs the model
	// before it asked, and no user of its own is read here.
	if request.OwningTeam {
		if modelType == 0 {
			return nil, badRequest("type is required: a model is used as its owning team's for calls of one type")
		}
		target, err := modelconfig.ResolveForOwningTeam(ctx, s.db, ref, modelType)
		if err != nil {
			return nil, resolveFailure(err)
		}
		return &resolution{target: target, owningTeam: true, ref: ref}, nil
	}
	caller.UserID, caller.TenantID = strings.TrimSpace(caller.UserID), strings.TrimSpace(caller.TenantID)
	if caller.TenantID == "" {
		return nil, badRequest("caller.tenant_id is required: a model reference is resolved among the models of the caller's team")
	}
	if runsInMainService(ref, modelType) {
		local, err := modelconfig.ResolveLocal(ctx, s.db, caller, modelType, ref)
		if err != nil {
			return nil, resolveFailure(err)
		}
		return &resolution{target: local, local: true, ref: s.settledRef(ctx, caller, modelType, ref)}, nil
	}
	target, err := modelconfig.Resolve(ctx, s.db, caller, modelType, ref)
	if err != nil {
		// A provider the catalog has no driver for, as OpenDataLoader has none,
		// names no model a typed call can be made to. Its instance is still one,
		// with an address and a credential, and relayed requests reach it: the
		// reference is read once more for that alone, held to everything a call
		// holds it to.
		if endpoint, endpointErr := modelconfig.ResolveEndpoint(ctx, s.db, caller, modelType, ref); endpointErr == nil {
			return relayOnly(endpoint, ref)
		}
		return nil, resolveFailure(err)
	}
	return &resolution{target: target, ref: ref}, nil
}

// settledRef is the reference an empty one settled on: the caller's default,
// as their settings spell it. The main service builds a default that runs in
// its own process from that reference, so a local model is answered with it.
func (s *Service) settledRef(ctx context.Context, caller modelconfig.Caller, modelType entity.ModelType, ref string) string {
	if ref != "" {
		return ref
	}
	if settled, err := modelconfig.DefaultReference(ctx, s.db, caller, modelType); err == nil {
		return settled
	}
	return ""
}

// providerTarget is the model a management operation or a verification runs
// against: given inline, or saved as a provider instance. Nothing is looked up
// for the inline one and nobody is held from either.
func (s *Service) providerTarget(ctx context.Context, target protocol.ProviderTarget) (*resolution, *Error) {
	switch {
	case target.Inline != nil && target.Saved != nil:
		return nil, badRequest("a target gives the model inline or names a saved provider instance, not both")
	case target.Inline != nil:
		return inlineResolution(*target.Inline, 0)
	case target.Saved != nil:
		return s.savedResolution(ctx, *target.Saved)
	}
	return nil, badRequest("a target gives the model inline or names a saved provider instance")
}

// savedResolution is the saved provider instance a request names, with the
// endpoint and credential the gateway reads for it.
func (s *Service) savedResolution(ctx context.Context, saved protocol.Saved) (*resolution, *Error) {
	if s.db == nil {
		return nil, unavailable("the model store is not connected")
	}
	target, err := modelconfig.ResolveInstance(ctx, s.db, saved.InstanceID, saved.ModelName, modelconfig.InstanceSettings{
		APIKeyConfig: saved.APIKeyConfig, BaseURL: saved.BaseURL, Region: saved.Region,
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, refuse(ErrModelNotFound, "%w", err)
		}
		// The request named an instance whose provider or configuration cannot
		// be served. The message says which; it never has a credential in it.
		return nil, badRequest("%s", err)
	}
	return &resolution{target: target}, nil
}

// inlineResolution is the model given in the request. Nothing is looked up
// for it and nobody is held from it. The model may be left out: a provider's
// own operation asks about the provider and not about one of its models.
func inlineResolution(inline protocol.Inline, modelType entity.ModelType) (*resolution, *Error) {
	if strings.TrimSpace(inline.Provider) == "" {
		return nil, badRequest("an inline model names a provider")
	}
	target, err := modelconfig.ResolveInline(modelconfig.Inline{
		Provider: inline.Provider, ModelName: inline.ModelName, BaseURL: inline.BaseURL, Region: inline.Region,
		APIKey: inline.APIKey, ModelType: modelType,
	})
	if err != nil {
		// The request named a provider the catalog does not have. The message
		// says which; it never has a credential in it.
		return nil, badRequest("%s", err)
	}
	return &resolution{target: target, inline: true}, nil
}

// servesCall reports whether the model can take a call of the kind. A
// document parser is any model whose catalog entry says it parses documents.
func (r *resolution) servesCall(kind protocol.Kind, ref string) *Error {
	if kind == protocol.KindParseFile {
		if r.target == nil || r.target.Catalog == nil || !r.target.Catalog.ModelTypeMap["doc_parse"] {
			return badRequest("model %q is not a document parser", ref)
		}
		return nil
	}
	var modelType entity.ModelType
	if r.target != nil {
		modelType = r.target.ModelType
	}
	if !kind.Serves(modelType) {
		return badRequest("model %q is not a model a %s call can be made to", ref, kind)
	}
	return nil
}

// resolveFailure names why a resolution failed, in the gateway's terms.
//
// The resolver reports a configuration that cannot serve the caller with its
// own sentinel, whether the row is missing, disabled or outside the caller's
// reach, and it is not the only failure it can return. So the typed causes are
// read first: a permission that was refused, a record that is not there. What
// is left failed with another error, the store's, and what is left with the
// sentinel alone is a reference that names no model the gateway can hand out.
func resolveFailure(err error) *Error {
	for _, denied := range []error{
		permission.ErrPermissionDenied, permission.ErrUnauthenticated,
		permission.ErrIdentityMismatch, permission.ErrMembershipNotFound,
	} {
		if errors.Is(err, denied) {
			return refuse(ErrModelNotAllowed, "%w", err)
		}
	}
	if errors.Is(err, permission.ErrSourceUnavailable) {
		return unavailable("read the caller's membership: %w", err)
	}
	for _, missing := range []error{modelconfig.ErrNoDefaultModel, gorm.ErrRecordNotFound, permission.ErrResourceNotFound} {
		if errors.Is(err, missing) {
			return refuse(ErrModelNotFound, "%w", err)
		}
	}
	if foreignCause(err) != nil {
		return unavailable("resolve the model: %w", err)
	}
	return refuse(ErrModelNotFound, "%w", err)
}

// foreignCause is the error a resolution failed with that is not the
// resolver's own account of a configuration: the store that could not be
// read, or a rule that refused the caller. It is nil for a failure the
// resolver described with its sentinel alone.
func foreignCause(err error) error {
	if err == nil {
		return nil
	}
	if !errors.Is(err, modelconfig.ErrConfigUnavailable) {
		return err
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() error }:
		return foreignCause(wrapped.Unwrap())
	case interface{ Unwrap() []error }:
		for _, child := range wrapped.Unwrap() {
			if cause := foreignCause(child); cause != nil {
				return cause
			}
		}
	}
	return nil
}
