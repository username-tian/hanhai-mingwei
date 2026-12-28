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
	"errors"
	"fmt"
	"strings"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/dao/transaction"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// Factory builds the typed models the main service calls a model through, and
// answers what a model is for it. It is the one way into a model from there.
//
// Everything goes over the wire. The gateway resolves a reference: it reads
// the model's configuration, checks that the caller may use it, and keeps the
// provider's credential. What comes back is the model's metadata, and the
// typed model is built on a Driver that carries the caller and the reference.
// Every call the typed model makes is resolved again on the gateway's side,
// and authorized, counted and recorded there. The error a refusal returns
// matches the gateway's sentinels and, through its causes, the resolver's:
// errors.Is tells a default that is not set (modelconfig.ErrNoDefaultModel)
// from a configuration that cannot serve the caller
// (modelconfig.ErrConfigUnavailable), as it did before there was a wire.
//
// One kind of model is built on its own driver and called in this process: a
// model that runs here, the built-in embedding models, which the gateway
// describes and refuses to call. modelconfig.ResolveLocal is the one way to
// them, and nothing else in the main service resolves a model itself.
type Factory struct{}

// NewFactory creates a model factory.
func NewFactory() *Factory {
	return &Factory{}
}

// ModelReference returns the internal ID when available, falling back to the
// composite name for built-in or catalog-only models.
func ModelReference(info *modelModule.ModelInfo) string {
	if info == nil {
		return ""
	}
	if id := strings.TrimSpace(info.ID); id != "" {
		return id
	}
	name := strings.TrimSpace(info.Name)
	if name == "" {
		return ""
	}
	if provider := strings.TrimSpace(info.ProviderName); provider != "" {
		instance := strings.TrimSpace(info.InstanceName)
		if instance == "" {
			return name + "@" + provider
		}
		return name + "@" + instance + "@" + provider
	}
	return name
}

// identity is the caller a request carries. A factory that was never made
// cannot resolve anything.
func (f *Factory) identity(ctx context.Context) (modelconfig.Caller, error) {
	if f == nil {
		return modelconfig.Caller{}, fmt.Errorf("%w: model factory is not initialized", modelconfig.ErrConfigUnavailable)
	}
	return modelconfig.Caller{
		UserID:   permission.UserIDFromContext(ctx),
		TenantID: permission.TenantIDFromContext(ctx),
	}, nil
}

// use resolves the model a non-empty reference names for the caller in ctx.
func (f *Factory) use(ctx context.Context, modelType entity.ModelType, modelRef string) (*resolved, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return nil, err
	}
	if modelRef = strings.TrimSpace(modelRef); modelRef == "" {
		return nil, fmt.Errorf("%w: model ref is required", modelconfig.ErrConfigUnavailable)
	}
	return f.resolve(ctx, caller, protocol.RefTarget(modelRef, modelType.String()), modelType)
}

// useDefault resolves the caller's default model of a type. An empty
// reference is what tells the gateway to read the caller's settings, so no
// default is looked up in this process.
func (f *Factory) useDefault(ctx context.Context, modelType entity.ModelType) (*resolved, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return nil, err
	}
	return f.resolve(ctx, caller, protocol.RefTarget("", modelType.String()), modelType)
}

// resolve asks the gateway what a target is for a caller. A model the gateway
// says runs in this process is resolved here as well, so that it can be built
// on its own driver.
func (f *Factory) resolve(ctx context.Context, caller modelconfig.Caller, target protocol.Target, modelType entity.ModelType) (*resolved, error) {
	answer, err := Default().Resolve(ctx, caller, target)
	if err != nil {
		return nil, err
	}
	model := &resolved{caller: caller, target: target, answer: answer}
	if answer.Local {
		if model.local, err = modelconfig.ResolveLocal(ctx, dao.DB, caller, modelType, answer.Ref); err != nil {
			return nil, err
		}
	}
	return model, nil
}

// resolved is a reference the gateway described for a caller, ready to be
// built into a typed model.
type resolved struct {
	caller modelconfig.Caller
	target protocol.Target
	// answer is what the gateway said of the model.
	answer *Resolution
	// local is the model as it runs in this process. It is set only for a
	// model the gateway said runs here, and it carries no credential.
	local *modelconfig.Target
}

// info is the model's metadata.
func (m *resolved) info() *modelModule.ModelInfo {
	if m.local != nil {
		return m.local.Info()
	}
	return m.answer.Info
}

// name is the model as its provider knows it.
func (m *resolved) name() *string {
	name := m.answer.Info.Name
	return &name
}

// contextLength is the model's input window in tokens, zero when unknown.
func (m *resolved) contextLength() int {
	if m.local != nil {
		return m.local.Capabilities.ContextLength
	}
	return m.answer.Capabilities.ContextLength
}

// driver is what the typed models of this model are built on: the model's
// own driver when it runs in this process, and otherwise the gateway's.
func (m *resolved) driver() modelModule.ModelDriver {
	if m.local != nil {
		return m.local.Driver
	}
	return Default().NewDriver(m.caller, m.target, m.answer)
}

// apiConfig is the endpoint and credential the model is called with. Only a
// model that runs in this process has one here: for every other the gateway
// holds it.
func (m *resolved) apiConfig() *modelModule.APIConfig {
	if m.local != nil {
		return m.local.APIConfig
	}
	return nil
}

// callable refuses a model that runs in this process and has nothing to be
// called through: the built-in document parser, which the server runs where it
// parses documents and no driver reaches.
func (m *resolved) callable() error {
	if m.local != nil && m.local.Driver == nil {
		return fmt.Errorf("%w: %s runs in this process and has no model to call", modelconfig.ErrConfigUnavailable, m.answer.Ref)
	}
	return nil
}

func chatModelOf(m *resolved) *modelModule.ChatModel {
	info := m.info()
	return modelModule.NewChatModelWithInfo(m.driver(), m.name(), m.apiConfig(), info, info.ID)
}

func embeddingModelOf(m *resolved) *modelModule.EmbeddingModel {
	info := m.info()
	return modelModule.NewEmbeddingModelWithInfo(m.driver(), m.name(), m.apiConfig(), m.contextLength(), info, info.ID)
}

func rerankModelOf(m *resolved) *modelModule.RerankModel {
	info := m.info()
	return modelModule.NewRerankModelWithInfo(m.driver(), m.name(), m.apiConfig(), m.contextLength(), info, info.ID)
}

// NewChatModel resolves a chat model in the Tenant scope carried by ctx.
func (f *Factory) NewChatModel(ctx context.Context, modelRef string) (*modelModule.ChatModel, error) {
	model, err := f.use(ctx, entity.ModelTypeChat, modelRef)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	return chatModelOf(model), nil
}

// NewDefaultChatModel constructs the tenant's configured default chat model.
func (f *Factory) NewDefaultChatModel(ctx context.Context) (*modelModule.ChatModel, error) {
	model, err := f.useDefault(ctx, entity.ModelTypeChat)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	return chatModelOf(model), nil
}

// NewEmbeddingModel resolves and constructs an embedding model.
func (f *Factory) NewEmbeddingModel(ctx context.Context, modelRef string) (*modelModule.EmbeddingModel, error) {
	model, err := f.use(ctx, entity.ModelTypeEmbedding, modelRef)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	return embeddingModelOf(model), nil
}

// NewDefaultEmbeddingModel constructs the tenant's configured default embedding model.
func (f *Factory) NewDefaultEmbeddingModel(ctx context.Context) (*modelModule.EmbeddingModel, error) {
	model, err := f.useDefault(ctx, entity.ModelTypeEmbedding)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	return embeddingModelOf(model), nil
}

// NewDatasetEmbeddingModelForRetrieval resolves the embedding model of a
// dataset for a caller who is already authorized to use the dataset; it
// authorizes nothing itself.
//
// A question is embedded with the model the dataset was built with, and that
// model belongs to whoever configured it, not to the caller: a dataset
// published to other teams is still queried with its own team's model. The
// lookup therefore runs without a user identity, which is how model
// configuration owned by a team is read. The gateway passes such a caller past
// a model's allow list, access to the dataset having been settled before.
func (f *Factory) NewDatasetEmbeddingModelForRetrieval(ctx context.Context, dataset *entity.Knowledgebase) (*modelModule.EmbeddingModel, error) {
	if f == nil || dao.DB == nil || dataset == nil {
		return nil, modelconfig.ErrConfigUnavailable
	}
	owner := modelconfig.Caller{TenantID: strings.TrimSpace(dataset.TenantID)}
	id, ref := transaction.EmbeddingModelRef(dataset)
	// Names, default settings and model groups are tenant-qualified. Use the
	// dataset tenant to look up those references, never as proof of access.
	_, isGroup := common.ParseGroupModelRef(id)
	_, isBuiltin := modelconfig.BuiltinEmbeddingName(ref)
	var model *resolved
	var err error
	switch {
	case isGroup:
		// A group reference is resolved through its failover picker; it names
		// no saved model row.
		model, err = f.resolve(ctx, owner, protocol.RefTarget(id, entity.ModelTypeEmbedding.String()), entity.ModelTypeEmbedding)
	case id == "", isBuiltin && strings.TrimSpace(ptrString(dataset.TenantEmbdID)) == "":
		// No saved id, or a built-in model: the dataset names the model by its
		// composite name, or by nothing, which selects the team's default.
		model, err = f.resolve(ctx, owner, protocol.RefTarget(ref, entity.ModelTypeEmbedding.String()), entity.ModelTypeEmbedding)
	default:
		// A saved ID identifies the provider independently of the dataset. Do
		// not fall back to the legacy name if that saved configuration is
		// gone. The model is had as the team that owns it, whoever that is.
		model, err = f.resolve(ctx, modelconfig.Caller{}, protocol.OwningTeamTarget(id, entity.ModelTypeEmbedding.String()), entity.ModelTypeEmbedding)
	}
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	return embeddingModelOf(model), nil
}

func ptrString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// NewRerankModel resolves and constructs a rerank model.
func (f *Factory) NewRerankModel(ctx context.Context, modelRef string) (*modelModule.RerankModel, error) {
	model, err := f.use(ctx, entity.ModelTypeRerank, modelRef)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	return rerankModelOf(model), nil
}

// NewDefaultRerankModel constructs the tenant's configured default rerank model.
func (f *Factory) NewDefaultRerankModel(ctx context.Context) (*modelModule.RerankModel, error) {
	model, err := f.useDefault(ctx, entity.ModelTypeRerank)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	return rerankModelOf(model), nil
}

// NewOCRModel resolves and constructs an OCR model.
func (f *Factory) NewOCRModel(ctx context.Context, modelRef string) (*modelModule.OCRModel, error) {
	model, err := f.use(ctx, entity.ModelTypeOCR, modelRef)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	info := model.info()
	return modelModule.NewOCRModelWithInfo(model.driver(), model.name(), model.apiConfig(), info, info.ID), nil
}

// NewASRModel resolves and constructs a speech-to-text model.
func (f *Factory) NewASRModel(ctx context.Context, modelRef string) (*modelModule.ASRModel, error) {
	model, err := f.use(ctx, entity.ModelTypeSpeech2Text, modelRef)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	info := model.info()
	return modelModule.NewASRModelWithInfo(model.driver(), model.name(), model.apiConfig(), info, info.ID), nil
}

// NewDefaultASRModel constructs the tenant's configured default speech-to-text model.
func (f *Factory) NewDefaultASRModel(ctx context.Context) (*modelModule.ASRModel, error) {
	model, err := f.useDefault(ctx, entity.ModelTypeSpeech2Text)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	info := model.info()
	return modelModule.NewASRModelWithInfo(model.driver(), model.name(), model.apiConfig(), info, info.ID), nil
}

// NewTTSModel resolves and constructs a text-to-speech model.
func (f *Factory) NewTTSModel(ctx context.Context, modelRef string) (*modelModule.TTSModel, error) {
	model, err := f.use(ctx, entity.ModelTypeTTS, modelRef)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	info := model.info()
	return modelModule.NewTTSModelWithInfo(model.driver(), model.name(), model.apiConfig(), info, info.ID), nil
}

// NewDefaultTTSModel constructs the tenant's configured default text-to-speech model.
func (f *Factory) NewDefaultTTSModel(ctx context.Context) (*modelModule.TTSModel, error) {
	model, err := f.useDefault(ctx, entity.ModelTypeTTS)
	if err != nil {
		return nil, err
	}
	if err = model.callable(); err != nil {
		return nil, err
	}
	info := model.info()
	return modelModule.NewTTSModelWithInfo(model.driver(), model.name(), model.apiConfig(), info, info.ID), nil
}

// ResolveInfo returns model metadata without exposing API credentials, a
// driver, or the allow list.
func (f *Factory) ResolveInfo(ctx context.Context, modelType entity.ModelType, modelRef string) (*modelModule.ModelInfo, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return nil, err
	}
	if modelRef = strings.TrimSpace(modelRef); modelRef == "" {
		return nil, fmt.Errorf("%w: model ref is required", modelconfig.ErrConfigUnavailable)
	}
	return f.read(ctx, caller, protocol.RefTarget(modelRef, modelType.String()))
}

// ResolveDefaultInfo returns metadata for the operation tenant's default model
// without exposing its provider driver or API credentials.
func (f *Factory) ResolveDefaultInfo(ctx context.Context, modelType entity.ModelType) (*modelModule.ModelInfo, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return nil, err
	}
	return f.read(ctx, caller, protocol.RefTarget("", modelType.String()))
}

func (f *Factory) read(ctx context.Context, caller modelconfig.Caller, target protocol.Target) (*modelModule.ModelInfo, error) {
	answer, err := Default().Read(ctx, caller, target)
	if err != nil {
		return nil, err
	}
	return answer.Info, nil
}

// DefaultModelReference returns the tenant's configured default model
// reference for the given type, un-picked. Streaming call sites use it to keep
// a gp- group reference intact (instead of collapsing it to the picked member
// via ResolveDefaultInfo + ModelReference), so the stream adapter can still
// fail over across the group. The gateway reads the caller's settings; this
// process does not.
func (f *Factory) DefaultModelReference(ctx context.Context, modelType entity.ModelType) (string, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return "", err
	}
	return Default().DefaultReference(ctx, caller, modelType.String())
}

// DefaultModelRefPreservingGroup resolves the tenant's default model reference
// of modelType while keeping a gp- group default UN-picked. ResolveDefaultInfo
// + ModelReference collapse a group default to its first active member, which
// both shows a member name where the UI expects the group name and pins the
// consuming feature to one member at creation time, stripping the group's
// failover provenance. Group defaults come back as the raw gp- reference;
// anything else falls through to the resolved member reference. The error is
// ErrNoDefaultModel-wrapped when no default is configured.
func (f *Factory) DefaultModelRefPreservingGroup(ctx context.Context, modelType entity.ModelType) (string, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return "", err
	}
	if ref, refErr := Default().DefaultReference(ctx, caller, modelType.String()); refErr == nil {
		if _, isGroup := common.ParseGroupModelRef(ref); isGroup {
			return ref, nil
		}
	} else if errors.Is(refErr, modelconfig.ErrNoDefaultModel) {
		return "", refErr
	}
	info, err := f.read(ctx, caller, protocol.RefTarget("", modelType.String()))
	if err != nil {
		return "", err
	}
	return ModelReference(info), nil
}

// ResolveModelType returns every model category supported by modelRef. A
// model may expose multiple categories, such as chat and vision.
func (f *Factory) ResolveModelType(ctx context.Context, modelRef string) ([]entity.ModelType, error) {
	caller, err := f.identity(ctx)
	if err != nil {
		return nil, err
	}
	if modelRef = strings.TrimSpace(modelRef); modelRef == "" {
		return nil, fmt.Errorf("%w: model ref is required", modelconfig.ErrConfigUnavailable)
	}
	return Default().Types(ctx, caller, modelRef)
}

// Driver is the gateway's driver for a reference, for a call that no typed
// model makes: parsing a document. What the model can do is read off the
// driver's Resolution. A model that runs in this process has no gateway
// driver: the gateway describes it and refuses to call it.
func (f *Factory) Driver(ctx context.Context, modelType entity.ModelType, modelRef string) (*Driver, error) {
	model, err := f.use(ctx, modelType, modelRef)
	if err != nil {
		return nil, err
	}
	if model.local != nil {
		return nil, fmt.Errorf("%w: %s runs in this process and is not called through the gateway", modelconfig.ErrConfigUnavailable, model.answer.Ref)
	}
	return Default().NewDriver(model.caller, model.target, model.answer), nil
}
