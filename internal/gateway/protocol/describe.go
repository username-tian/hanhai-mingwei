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

package protocol

import (
	"hanhai-mingwei/internal/entity/models"
)

// ModelInfo describes a model without its credentials. It is the wire form of
// models.ModelInfo: the same fields, each under a name of its own, because
// that type is handed around in-process and has names only for Go.
//
// The usage template a model carries in-process is left out on purpose: it is
// the construction-time identity of a usage record, and it belongs to the
// process that makes a call, not to the gateway that describes the model.
type ModelInfo struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ProviderName string `json:"provider_name"`
	InstanceID   string `json:"instance_id"`
	InstanceName string `json:"instance_name"`
	// GroupID is the model group a group reference resolved through.
	GroupID string `json:"group_id"`
	// ModelTypes are the model's types by the name the catalog gives them,
	// such as "chat" and "vlm".
	ModelTypes    []string `json:"model_types"`
	ContextLength int      `json:"context_length"`
	// MaxOutput is the most tokens the model can generate for one call.
	MaxOutput     int                   `json:"max_output"`
	SupportsTools bool                  `json:"supports_tools"`
	ModelClass    string                `json:"model_class"`
	Thinking      *models.ModelThinking `json:"thinking,omitempty"`
	Catalog       *models.Model         `json:"catalog,omitempty"`
}

// ModelInfoOf is the wire form of a model's metadata. A nil info stays nil.
func ModelInfoOf(info *models.ModelInfo) *ModelInfo {
	if info == nil {
		return nil
	}
	return &ModelInfo{
		ID: info.ID, Name: info.Name, ProviderName: info.ProviderName,
		InstanceID: info.InstanceID, InstanceName: info.InstanceName,
		GroupID: info.GroupID, ModelTypes: info.ModelTypes,
		ContextLength: info.ContextLength, MaxOutput: info.MaxOutput,
		SupportsTools: info.SupportsTools, ModelClass: info.ModelClass,
		Thinking: info.Thinking, Catalog: info.Catalog,
	}
}

// Model is the in-process form of a model's metadata. A nil wire form stays
// nil.
func (m *ModelInfo) Model() *models.ModelInfo {
	if m == nil {
		return nil
	}
	return &models.ModelInfo{
		ID: m.ID, Name: m.Name, ProviderName: m.ProviderName,
		InstanceID: m.InstanceID, InstanceName: m.InstanceName,
		GroupID: m.GroupID, ModelTypes: m.ModelTypes,
		ContextLength: m.ContextLength, MaxOutput: m.MaxOutput,
		SupportsTools: m.SupportsTools, ModelClass: m.ModelClass,
		Thinking: m.Thinking, Catalog: m.Catalog,
	}
}

// Thinking says whether a model can think deeply, and which request dialect
// switches it on.
type Thinking struct {
	Supported bool `json:"supported"`
	// Dialect is empty when the driver's own mapping for the provider switches
	// thinking, or one of "zhipu", "qwen" and "openrouter".
	Dialect string `json:"dialect"`
}

// Capabilities is what a model can do, as the team tagged it and as the
// provider catalog completes it.
type Capabilities struct {
	// ContextLength is the input window in tokens.
	ContextLength int `json:"context_length"`
	// Vision says the model reads images.
	Vision bool `json:"vision"`
	// Tools says the model can call tools.
	Tools bool `json:"tools"`
	// Local says the model runs on the organization's own machines rather
	// than an external service. It is a tag about where the model is hosted,
	// not about which process makes the call: a model that runs inside the
	// main service is ResolveResponse.Local.
	Local bool `json:"local"`
	// Thinking says whether the model can think deeply and which request
	// dialect switches it on.
	Thinking Thinking `json:"thinking"`
}
