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

// Package protocol is the wire form of the model gateway: what a caller sends
// to the gateway's routes and what the gateway answers. Both ends read these
// types, the server in internal/gateway and the client in
// internal/gateway/client, so the two never disagree about a field.
//
// The package is a leaf. It depends on the model types a call carries and on
// nothing else of the server, so it can be read, and tested, on its own.
//
// A configuration and a request travel as the value of their kind: the Config
// and Request of a chat call, of an embedding call and so on. Each mirrors the
// type the provider drivers take in internal/entity/models, field for field,
// with the field's JSON name. The mirror is exact: an unset pointer stays
// unset, and an empty list stays empty, so a call made through the gateway
// reaches the provider as the same call made in-process would have. What the
// driver types keep off their own JSON is carried here too, such as the layout
// of an OCR page and the tool calls a stream ended with.
//
// Bytes travel base64-encoded, as encoding/json writes a []byte: the content
// of an OCR or a document parse, and the audio of a transcription.
package protocol

import (
	"encoding/json"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
)

// Kind is what a call does with a model. It names the route the call takes
// and the driver method the gateway invokes.
type Kind string

const (
	KindChat      Kind = "chat"       // a completion, streamed or not
	KindEmbed     Kind = "embed"      // texts or images turned into vectors
	KindRerank    Kind = "rerank"     // documents scored against a query
	KindASR       Kind = "asr"        // speech turned into text
	KindTTS       Kind = "tts"        // text turned into speech
	KindOCR       Kind = "ocr"        // text read off an image or a document
	KindDecide    Kind = "decide"     // typed questions answered about a state
	KindParseFile Kind = "parse_file" // a document parsed into layout and text
)

// Kinds lists every kind of call.
var Kinds = [...]Kind{KindChat, KindEmbed, KindRerank, KindASR, KindTTS, KindOCR, KindDecide, KindParseFile}

// Streams reports whether a kind of call can also be streamed. The drivers
// offer a streaming entry point for a completion, a transcription and speech
// synthesis.
func (k Kind) Streams() bool {
	return k == KindChat || k == KindASR || k == KindTTS
}

// ModelType is the type of model a call of this kind needs when the request
// names none. A document parser is not one model type: it is whichever model
// its catalog entry says parses documents, so the kind names no type.
func (k Kind) ModelType() entity.ModelType {
	switch k {
	case KindChat:
		return entity.ModelTypeChat
	case KindEmbed:
		return entity.ModelTypeEmbedding
	case KindRerank:
		return entity.ModelTypeRerank
	case KindASR:
		return entity.ModelTypeSpeech2Text
	case KindTTS:
		return entity.ModelTypeTTS
	case KindOCR:
		return entity.ModelTypeOCR
	case KindDecide:
		return entity.ModelTypeDecision
	default:
		return 0
	}
}

// Serves reports whether a model of the type can take a call of the kind. A
// vision model is spoken to like a chat model, so a chat call takes either.
func (k Kind) Serves(modelType entity.ModelType) bool {
	if k == KindParseFile {
		return true
	}
	wanted := k.ModelType()
	if wanted == entity.ModelTypeChat {
		return modelType.Has(entity.ModelTypeChat) || modelType.Has(entity.ModelTypeImage2Text)
	}
	return modelType.Has(wanted)
}

// ModelTypes are the types a target may say its model is, by the name the
// request carries. They are the names of entity.ModelType.
const (
	TypeChat      = "chat"
	TypeEmbedding = "embedding"
	TypeRerank    = "rerank"
	TypeSpeech    = "speech2text"
	TypeTTS       = "tts"
	TypeOCR       = "ocr"
	TypeDecision  = "decision"
	TypeImage     = "image2text"
	TypeScoring   = "scoring"
)

// Caller is who a request is for. UserID is empty for a service acting for a
// team rather than for one of its users.
type Caller struct {
	UserID   string `json:"user_id,omitempty"`
	TenantID string `json:"tenant_id"`
}

// Inline is a model that has no saved configuration: the driver of a
// provider, a model name, the endpoint it is served at and the credential to
// use it there. It is how a caller reaches a local service that needs no key,
// a model the deployment configured outside the model records, or a provider
// an administrator is trying out with credentials just typed in.
type Inline struct {
	// Provider is the name of a provider in the catalog, or the name of its
	// driver.
	Provider string `json:"provider"`
	// ModelName is the model as the provider knows it. It is empty for a
	// provider's own operation, which asks about the provider and not about
	// one of its models.
	ModelName string `json:"model_name"`
	// BaseURL is where the model is served. Empty keeps the driver's own
	// endpoints for the provider.
	BaseURL string `json:"base_url,omitempty"`
	// Region is the provider's region the model is served in. Empty is the
	// provider's default one.
	Region string `json:"region,omitempty"`
	// APIKey is the credential the provider is given. Empty for a service
	// that needs none.
	APIKey string `json:"api_key,omitempty"`
}

// Target is the model a request is about: a reference the gateway resolves, or
// a model given inline.
type Target struct {
	// Ref names a saved tenant model, a composite "model@instance@provider"
	// name, a model group, or is empty for the caller's default model of Type.
	// It is nil when the model is given Inline: an empty reference and no
	// reference at all are different requests.
	Ref *string `json:"ref,omitempty"`
	// Type is what the model is asked to be, one of the Type names. A call
	// that leaves it out gets the type its kind needs.
	Type string `json:"type,omitempty"`
	// Inline gives the model instead of a reference to one.
	Inline *Inline `json:"inline,omitempty"`
	// OwningTeam resolves Ref, which has to name a saved model, as the team
	// that owns the model's configuration, with no user. It is how a dataset
	// published to other teams is queried with the model it was built with:
	// the caller was authorized to the dataset before it asked, and the
	// gateway authorizes nothing beyond that. The request's caller is not
	// read.
	OwningTeam bool `json:"owning_team,omitempty"`
}

// RefTarget is a target that names a model by reference.
func RefTarget(ref, modelType string) Target {
	return Target{Ref: &ref, Type: modelType}
}

// OwningTeamTarget is a target that names a saved model to be used by the team
// that owns its configuration.
func OwningTeamTarget(ref, modelType string) Target {
	return Target{Ref: &ref, Type: modelType, OwningTeam: true}
}

// InlineTarget is a target that gives the model itself.
func InlineTarget(inline Inline) Target {
	return Target{Inline: &inline}
}

// Purpose is how far a resolve goes.
type Purpose string

const (
	// ForCall is the purpose of a request that names none: the model as a
	// call would be made to it, held to everything a call is.
	ForCall Purpose = ""
	// ForRead is the model's metadata for a caller who makes no call: a
	// settings page or a picker asking. The gateway applies the edition's
	// rule for reading a model's metadata, reads no allow list and builds no
	// driver, so an endpoint that cannot be served does not hide what the
	// model is.
	ForRead Purpose = "read"
	// ForDefault asks which reference is the caller's default model of
	// Target.Type, and nothing more: the model it names is not resolved. It
	// is how a caller keeps a group default whole, as the group's reference,
	// instead of the one member a resolve would pick.
	ForDefault Purpose = "default"
	// ForTypes asks which model types Target.Ref can be used as, and nothing
	// more. A composite name has a row per type, and this lists them all.
	ForTypes Purpose = "types"
)

// ResolveRequest asks what a target is for a caller.
type ResolveRequest struct {
	Caller Caller `json:"caller"`
	Target Target `json:"target"`
	// Purpose says how far the resolve goes. A request that names none is
	// asking about a call.
	Purpose Purpose `json:"purpose,omitempty"`
}

// ResolveResponse describes a model for a caller. It carries metadata and
// never a credential.
type ResolveResponse struct {
	ModelID      string `json:"model_id"`
	ModelName    string `json:"model_name"`
	InstanceID   string `json:"instance_id"`
	InstanceName string `json:"instance_name"`
	ProviderName string `json:"provider_name"`
	// GroupID is the model group a group reference resolved through; empty
	// for a reference that names a single model.
	GroupID string `json:"group_id"`
	// DriverName is what the provider's driver calls itself, as its Name()
	// returns it: "openai", "OpenAI-API-Compatible", "paddleocr". Callers
	// that tell drivers apart by that name keep working through the gateway.
	DriverName string `json:"driver_name"`
	// Inline says the model was given inline: it has no saved configuration
	// and no model record.
	Inline bool `json:"inline"`
	// Local says the model runs in the main service's own process, as the
	// built-in embedding models and the built-in document parser do. The
	// gateway describes such a model but does not call it: the main service
	// does.
	Local        bool         `json:"local"`
	Info         ModelInfo    `json:"info"`
	Capabilities Capabilities `json:"capabilities"`
	// Options are the settings saved with the model and its instance that are
	// not secrets, for a caller that makes the provider's request itself: an
	// engine to ask for, a time to wait. Only what the gateway names as
	// readable is ever here, and nothing of them for a model resolved only to
	// be read.
	Options map[string]string `json:"options,omitempty"`
	// Ref is the reference the gateway resolved: the one the request named,
	// or, for an empty one, the caller's default model of the type exactly as
	// their settings name it. A group default is the group's reference and
	// not a member's.
	Ref string `json:"ref"`
}

// CallRequest is one call: who makes it, with which model, how the call is
// configured and what it asks of the model.
type CallRequest struct {
	Caller Caller `json:"caller"`
	Target Target `json:"target"`
	// Config is the configuration of the call's kind. A kind without one, the
	// decision call, leaves it out.
	Config json.RawMessage `json:"config,omitempty"`
	// Request is what the call asks of the model, in the form of its kind.
	Request json.RawMessage `json:"request"`
}

// CallResponse is the outcome of a call that was made: what the model
// returned, in the form of the call's kind, and what the call used.
type CallResponse struct {
	Result json.RawMessage   `json:"result"`
	Usage  common.ModelUsage `json:"usage"`
}

// ContentType is the media type of a streamed call's response: one JSON
// object per line.
const ContentType = "application/x-ndjson"

// StreamFrame is one line of a streamed call.
//
// A delta frame carries what the model produced since the one before, as the
// driver handed it over: answer, reason, or both, and only the ones that were
// set. The last frame ends the call. It carries the usage of the whole call
// and the tool calls the model made, or the error that cut the stream short.
type StreamFrame struct {
	Answer *string `json:"-"`
	Reason *string `json:"-"`
	// Usage is set on the last frame of a call that ran to its end.
	Usage *common.ModelUsage `json:"-"`
	// ToolCalls is set on the last frame when the model called tools.
	ToolCalls []map[string]any `json:"-"`
	// Error is set on the last frame when the call failed.
	Error *Error `json:"-"`
}

// Operation is what runs against a model a provider is tried out with: the
// provider's management operations, and the calls a verification makes. None
// of them is authorized, counted or recorded: no quota is spent on finding out
// whether a model can be used, and none appears in the usage.
type Operation string

const (
	OpListModels      Operation = "list_models"      // the models a provider serves
	OpBalance         Operation = "balance"          // what an account of a provider has left
	OpCheckConnection Operation = "check_connection" // whether the provider is reached and takes the credential
	OpListTasks       Operation = "list_tasks"       // the tasks a provider is running or has run
	OpShowTask        Operation = "show_task"        // one task of a provider, with what it produced
	// The verifications. Each is the call a provider's form makes to find out
	// whether a model of that kind answers: a completion of "Hi", "test"
	// embedded, "test" scored against itself, "hello" spoken, a silent
	// recording transcribed, a one-pixel image read, and one yes-or-no
	// question decided. The call fails with the provider's own error, or
	// with one that says the model answered nothing usable.
	OpVerifyChat      Operation = "verify_chat"
	OpVerifyEmbedding Operation = "verify_embedding"
	OpVerifyRerank    Operation = "verify_rerank"
	OpVerifySpeech    Operation = "verify_speech"
	OpVerifyASR       Operation = "verify_asr"
	OpVerifyOCR       Operation = "verify_ocr"
	OpVerifyDecision  Operation = "verify_decision"
)

// Operations lists every management operation and verification.
var Operations = [...]Operation{
	OpListModels, OpBalance, OpCheckConnection, OpListTasks, OpShowTask,
	OpVerifyChat, OpVerifyEmbedding, OpVerifyRerank, OpVerifySpeech, OpVerifyASR, OpVerifyOCR, OpVerifyDecision,
}

// Verifies reports whether the operation is a verification, which is made of
// one model. A provider's own operation is not, and names no model.
func (o Operation) Verifies() bool {
	switch o {
	case OpVerifyChat, OpVerifyEmbedding, OpVerifyRerank, OpVerifySpeech, OpVerifyASR, OpVerifyOCR, OpVerifyDecision:
		return true
	}
	return false
}

// Saved is a provider instance that is saved, and what its owner changes for
// one run against it. Nothing of it is stored.
type Saved struct {
	// InstanceID is the saved provider instance.
	InstanceID string `json:"instance_id"`
	// ModelName is the model a verification is made of. A provider's own
	// operations leave it empty.
	ModelName string `json:"model_name,omitempty"`
	// APIKeyConfig holds the fields of the instance's credential configuration
	// that are not secrets, such as a region or an API version, and replaces
	// their saved values for the run. The gateway reads the credential itself:
	// it is not in the request, and never leaves the gateway.
	APIKeyConfig json.RawMessage `json:"api_key_config,omitempty"`
	// BaseURL and Region, when set, replace the endpoint the instance saved.
	BaseURL *string `json:"base_url,omitempty"`
	Region  *string `json:"region,omitempty"`
}

// ProviderTarget is the model a management operation or a verification runs
// against: given inline, or saved as a provider instance.
type ProviderTarget struct {
	Inline *Inline `json:"inline,omitempty"`
	Saved  *Saved  `json:"saved,omitempty"`
}

// InlineProvider is a target that gives the model inline.
func InlineProvider(inline Inline) ProviderTarget {
	return ProviderTarget{Inline: &inline}
}

// SavedProvider is a target that names a saved provider instance.
func SavedProvider(saved Saved) ProviderTarget {
	return ProviderTarget{Saved: &saved}
}

// OfModel is the same provider for another model, which is how one
// verification after another tells them apart.
func (t ProviderTarget) OfModel(modelName string) ProviderTarget {
	if t.Inline != nil {
		return InlineProvider(Inline{Provider: t.Inline.Provider, ModelName: modelName, BaseURL: t.Inline.BaseURL, Region: t.Inline.Region, APIKey: t.Inline.APIKey})
	}
	if t.Saved != nil {
		saved := *t.Saved
		saved.ModelName = modelName
		return SavedProvider(saved)
	}
	return t
}

// ProviderRequest asks for a management operation or a verification against a
// model. Its target is the model inline, or a saved provider instance.
type ProviderRequest struct {
	Caller Caller `json:"caller"`
	ProviderTarget
	// TaskID names the task that ShowTask asks about.
	TaskID string `json:"task_id,omitempty"`
}

// ProviderResponse is the answer to a management operation. Result is what
// the operation returned, and nothing at all for a connection check or a
// verification, which say everything by succeeding.
type ProviderResponse struct {
	Result json.RawMessage `json:"result"`
}
