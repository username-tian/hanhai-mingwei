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

// ChatConfig configures a completion. It is the wire form of
// models.ChatConfig, which a caller hands to a driver as it is.
//
// Fields are spelled out even when they are unset, a pointer as null: what
// was unset arrives unset, and nothing that was set to a zero value is taken
// for unset.
type ChatConfig struct {
	Stream           *bool     `json:"stream"`
	Vision           *bool     `json:"vision"`
	Thinking         *bool     `json:"thinking"`
	MaxTokens        *int      `json:"max_tokens"`
	Temperature      *float64  `json:"temperature"`
	TopP             *float64  `json:"top_p"`
	PresencePenalty  *float64  `json:"presence_penalty"`
	FrequencyPenalty *float64  `json:"frequency_penalty"`
	DoSample         *bool     `json:"do_sample"`
	Stop             *[]string `json:"stop"`
	ModelClass       *string   `json:"model_class"`
	Effort           *string   `json:"effort"`
	Verbosity        *string   `json:"verbosity"`
	JSONMode         *bool     `json:"json_mode"`
	// Tools is the tool list the model may call, and ToolChoice and
	// ToolChoiceValue say which it has to.
	Tools           any     `json:"tools"`
	ToolChoice      *string `json:"tool_choice"`
	ToolChoiceValue any     `json:"tool_choice_value"`
	// ExtraBody carries the provider-specific fields that are merged into the
	// request body after the driver's own, so they win. It is how a thinking
	// dialect reaches the provider.
	ExtraBody map[string]any `json:"extra_body"`
}

// ChatConfigOf is the wire form of a completion's configuration. A nil
// configuration stays nil.
func ChatConfigOf(config *models.ChatConfig) *ChatConfig {
	if config == nil {
		return nil
	}
	return &ChatConfig{
		Stream: config.Stream, Vision: config.Vision, Thinking: config.Thinking,
		MaxTokens: config.MaxTokens, Temperature: config.Temperature, TopP: config.TopP,
		PresencePenalty: config.PresencePenalty, FrequencyPenalty: config.FrequencyPenalty,
		DoSample: config.DoSample, Stop: config.Stop, ModelClass: config.ModelClass,
		Effort: config.Effort, Verbosity: config.Verbosity, JSONMode: config.JSONMode,
		Tools: config.Tools, ToolChoice: config.ToolChoice, ToolChoiceValue: config.ToolChoiceValue,
		ExtraBody: config.ExtraBody,
	}
}

// Model is the in-process form of a completion's configuration. A nil wire
// form stays nil.
func (c *ChatConfig) Model() *models.ChatConfig {
	if c == nil {
		return nil
	}
	return &models.ChatConfig{
		Stream: c.Stream, Vision: c.Vision, Thinking: c.Thinking,
		MaxTokens: c.MaxTokens, Temperature: c.Temperature, TopP: c.TopP,
		PresencePenalty: c.PresencePenalty, FrequencyPenalty: c.FrequencyPenalty,
		DoSample: c.DoSample, Stop: c.Stop, ModelClass: c.ModelClass,
		Effort: c.Effort, Verbosity: c.Verbosity, JSONMode: c.JSONMode,
		Tools: c.Tools, ToolChoice: c.ToolChoice, ToolChoiceValue: c.ToolChoiceValue,
		ExtraBody: c.ExtraBody,
	}
}

// ChatRequest is what a completion asks of the model.
type ChatRequest struct {
	// Messages is the conversation so far.
	Messages []models.Message `json:"messages"`
}

// ChatRequestOf is the wire form of what a completion asks.
func ChatRequestOf(messages []models.Message) *ChatRequest {
	return &ChatRequest{Messages: messages}
}

// ChatRequestModel is the in-process form of what a completion asks.
func ChatRequestModel(r *ChatRequest) []models.Message {
	if r == nil {
		return nil
	}
	return r.Messages
}

// EmbedConfig configures an embedding call. It is the wire form of
// models.EmbeddingConfig.
type EmbedConfig struct {
	// Dimension is the size of the vectors asked for; zero keeps the model's.
	Dimension int `json:"dimension"`
	// EncodingFormat is the form the provider returns vectors in, such as
	// "float" or "base64".
	EncodingFormat string `json:"encoding_format"`
}

// EmbedConfigOf is the wire form of an embedding call's configuration. A nil
// configuration stays nil.
func EmbedConfigOf(config *models.EmbeddingConfig) *EmbedConfig {
	if config == nil {
		return nil
	}
	return &EmbedConfig{Dimension: config.Dimension, EncodingFormat: config.EncodingFormat}
}

// Model is the in-process form of an embedding call's configuration. A nil
// wire form stays nil.
func (c *EmbedConfig) Model() *models.EmbeddingConfig {
	if c == nil {
		return nil
	}
	return &models.EmbeddingConfig{Dimension: c.Dimension, EncodingFormat: c.EncodingFormat}
}

// EmbedRequest is what an embedding call asks of the model.
type EmbedRequest struct {
	// Texts are the texts to embed.
	Texts []string `json:"texts"`
	// Images are images to embed, each one file's bytes.
	Images [][]byte `json:"images"`
	// Urls are images to embed, by where the provider can fetch them.
	Urls []string `json:"urls"`
	// Query selects the query-side encoding for providers that embed queries
	// and documents differently.
	Query bool `json:"query"`
}

// EmbedRequestOf is the wire form of what an embedding call asks.
func EmbedRequestOf(request models.EmbedRequest) *EmbedRequest {
	return &EmbedRequest{Texts: request.Texts, Images: request.Images, Urls: request.Urls, Query: request.Query}
}

// Model is the in-process form of what an embedding call asks.
func (r *EmbedRequest) Model() models.EmbedRequest {
	if r == nil {
		return models.EmbedRequest{}
	}
	return models.EmbedRequest{Texts: r.Texts, Images: r.Images, Urls: r.Urls, Query: r.Query}
}

// RerankConfig configures a rerank call. It is the wire form of
// models.RerankConfig.
type RerankConfig struct {
	// TopN is how many documents to score; zero scores them all.
	TopN int `json:"top_n"`
}

// RerankConfigOf is the wire form of a rerank call's configuration. A nil
// configuration stays nil.
func RerankConfigOf(config *models.RerankConfig) *RerankConfig {
	if config == nil {
		return nil
	}
	return &RerankConfig{TopN: config.TopN}
}

// Model is the in-process form of a rerank call's configuration. A nil wire
// form stays nil.
func (c *RerankConfig) Model() *models.RerankConfig {
	if c == nil {
		return nil
	}
	return &models.RerankConfig{TopN: c.TopN}
}

// RerankRequest is what a rerank call asks of the model.
type RerankRequest struct {
	// Query is what the documents are scored against.
	Query string `json:"query"`
	// ImageQuery is a query given as an image's bytes, and ImageQueryURL the
	// same image by where the provider can fetch it.
	ImageQuery    []byte  `json:"image_query"`
	ImageQueryURL *string `json:"image_query_url"`
	// Documents are the texts to score.
	Documents []string `json:"documents"`
	// Images are documents given as images' bytes, and ImageURLs the same
	// documents by where the provider can fetch them.
	Images    [][]byte `json:"images"`
	ImageURLs []string `json:"image_urls"`
}

// RerankRequestOf is the wire form of what a rerank call asks.
func RerankRequestOf(request models.RerankRequest) *RerankRequest {
	return &RerankRequest{
		Query: request.Query, ImageQuery: request.ImageQuery, ImageQueryURL: request.ImageQueryURL,
		Documents: request.Documents, Images: request.Images, ImageURLs: request.ImageURLs,
	}
}

// Model is the in-process form of what a rerank call asks.
func (r *RerankRequest) Model() models.RerankRequest {
	if r == nil {
		return models.RerankRequest{}
	}
	return models.RerankRequest{
		Query: r.Query, ImageQuery: r.ImageQuery, ImageQueryURL: r.ImageQueryURL,
		Documents: r.Documents, Images: r.Images, ImageURLs: r.ImageURLs,
	}
}
