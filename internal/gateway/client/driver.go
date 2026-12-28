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
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// Driver is a model driver whose every call goes through the gateway, for one
// caller and one target. It is handed to the code that speaks to a driver in
// place of a provider's own.
//
// The model is the gateway's business. The modelName and apiConfig every
// method takes are not read: the gateway resolves the target on each call and
// holds the credential itself, so nothing a caller would hand over of a
// provider's reaches it. The usage a method is given is written the way a
// driver in the main service writes it, from what the gateway says the call
// used. The gateway's record is the record of a call: nothing is collected
// here a second time.
type Driver struct {
	client   *Client
	caller   modelconfig.Caller
	target   protocol.Target
	resolved *Resolution
}

// A Driver is a model driver, whole.
var _ models.ModelDriver = (*Driver)(nil)

// NewInstance is the driver as a model built for one call. A model is built
// with the addresses it is to use; the gateway holds the addresses of a model,
// so the new one differs from this one in nothing but being its own.
func (d *Driver) NewInstance(baseURL map[string]string) models.ModelDriver {
	built := *d
	return &built
}

// Name is what the provider's driver calls itself, as the gateway reported it.
func (d *Driver) Name() string {
	if d.resolved == nil {
		return ""
	}
	return d.resolved.DriverName
}

// Resolution is what the gateway said of the model when the driver was built,
// or nil when it was built without it.
func (d *Driver) Resolution() *Resolution {
	return d.resolved
}

func (d *Driver) ChatWithMessages(ctx context.Context, modelName string, messages []models.Message, apiConfig *models.APIConfig, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	answer, used, err := d.client.Chat(ctx, d.caller, d.target, config, messages)
	report(usage, used)
	return answer, err
}

func (d *Driver) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []models.Message, apiConfig *models.APIConfig, config *models.ChatConfig, usage *common.ModelUsage, sender func(*string, *string) error) error {
	end, err := d.client.ChatStream(ctx, d.caller, d.target, config, messages, sender)
	report(usage, end.Usage)
	if err != nil {
		return err
	}
	// What a driver collects over a stream, for the caller that reads it once
	// the stream is over.
	if config != nil {
		if len(end.ToolCalls) > 0 {
			calls := end.ToolCalls
			config.ToolCallsResult = &calls
		}
		if end.Usage.InputTokens > 0 || end.Usage.OutputTokens > 0 || end.Usage.TotalTokens > 0 {
			config.UsageResult = &models.TokenUsage{
				PromptTokens: end.Usage.InputTokens, CompletionTokens: end.Usage.OutputTokens, TotalTokens: end.Usage.TotalTokens,
			}
		}
	}
	return nil
}

func (d *Driver) Embed(ctx context.Context, modelName *string, request models.EmbedRequest, apiConfig *models.APIConfig, config *models.EmbeddingConfig, usage *common.ModelUsage) ([]models.EmbeddingData, error) {
	answer, used, err := d.client.Embed(ctx, d.caller, d.target, config, request)
	report(usage, used)
	return answer, err
}

func (d *Driver) Rerank(ctx context.Context, modelName *string, request models.RerankRequest, apiConfig *models.APIConfig, config *models.RerankConfig, usage *common.ModelUsage) (*models.RerankResponse, error) {
	answer, used, err := d.client.Rerank(ctx, d.caller, d.target, config, request)
	report(usage, used)
	return answer, err
}

func (d *Driver) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *models.APIConfig, config *models.ASRConfig, usage *common.ModelUsage) (*models.ASRResponse, error) {
	answer, used, err := d.client.Transcribe(ctx, d.caller, d.target, config, file)
	report(usage, used)
	return answer, err
}

func (d *Driver) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *models.APIConfig, config *models.ASRConfig, usage *common.ModelUsage, sender func(*string, *string) error) error {
	end, err := d.client.TranscribeStream(ctx, d.caller, d.target, config, file, sender)
	report(usage, end.Usage)
	return err
}

func (d *Driver) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *models.APIConfig, config *models.TTSConfig, usage *common.ModelUsage) (*models.TTSResponse, error) {
	answer, used, err := d.client.Speech(ctx, d.caller, d.target, config, audioContent)
	report(usage, used)
	return answer, err
}

func (d *Driver) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *models.APIConfig, config *models.TTSConfig, usage *common.ModelUsage, sender func(*string, *string) error) error {
	end, err := d.client.SpeechStream(ctx, d.caller, d.target, config, audioContent, sender)
	report(usage, end.Usage)
	return err
}

func (d *Driver) OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *models.APIConfig, config *models.OCRConfig, usage *common.ModelUsage) (*models.OCRFileResponse, error) {
	answer, used, err := d.client.OCRFile(ctx, d.caller, d.target, config, content, url)
	report(usage, used)
	return answer, err
}

func (d *Driver) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *models.APIConfig, config *models.ParseFileConfig, usage *common.ModelUsage) (*models.ParseFileResponse, error) {
	answer, used, err := d.client.ParseFile(ctx, d.caller, d.target, config, content, url)
	report(usage, used)
	return answer, err
}

func (d *Driver) Decide(ctx context.Context, modelName *string, request *models.DecideRequest, apiConfig *models.APIConfig, usage *common.ModelUsage) (*models.DecideResponse, error) {
	answer, used, err := d.client.Decide(ctx, d.caller, d.target, request)
	report(usage, used)
	return answer, err
}

// The provider's management operations. The gateway runs them against a model
// given inline, which is how a provider is tried before anything is saved for
// it, and against nothing else: a saved model's credential is not handed out
// for the asking. The apiConfig each takes is not read.

func (d *Driver) ListModels(ctx context.Context, apiConfig *models.APIConfig) ([]models.ListModelResponse, error) {
	target, err := d.providerTarget()
	if err != nil {
		return nil, err
	}
	return d.client.ListModels(ctx, target)
}

func (d *Driver) Balance(ctx context.Context, apiConfig *models.APIConfig) (map[string]any, error) {
	target, err := d.providerTarget()
	if err != nil {
		return nil, err
	}
	return d.client.Balance(ctx, target)
}

func (d *Driver) CheckConnection(ctx context.Context, apiConfig *models.APIConfig) error {
	target, err := d.providerTarget()
	if err != nil {
		return err
	}
	return d.client.CheckConnection(ctx, target)
}

func (d *Driver) ListTasks(ctx context.Context, apiConfig *models.APIConfig) ([]models.ListTaskStatus, error) {
	target, err := d.providerTarget()
	if err != nil {
		return nil, err
	}
	return d.client.ListTasks(ctx, target)
}

func (d *Driver) ShowTask(ctx context.Context, taskID string, apiConfig *models.APIConfig) (*models.TaskResponse, error) {
	target, err := d.providerTarget()
	if err != nil {
		return nil, err
	}
	return d.client.ShowTask(ctx, target, taskID)
}

// providerTarget is the model the driver was built for when it was given
// inline.
func (d *Driver) providerTarget() (protocol.ProviderTarget, error) {
	if d.target.Inline == nil {
		return protocol.ProviderTarget{}, &Error{
			Code:    protocol.CodeBadRequest,
			Message: "the model gateway runs a provider's operations against a model given inline, and this model is named by reference",
		}
	}
	return protocol.InlineProvider(*d.target.Inline), nil
}

// report writes into the usage a caller handed over what the gateway says the
// call used: the tokens, the request's id, and how long the call took. What
// the caller holds of its own is kept, and the model's name and provider are
// filled in where the caller left them out.
func report(usage *common.ModelUsage, used common.ModelUsage) {
	if usage == nil {
		return
	}
	usage.InputTokens, usage.OutputTokens, usage.TotalTokens = used.InputTokens, used.OutputTokens, used.TotalTokens
	usage.RequestID = used.RequestID
	if usage.Type == "" {
		usage.Type = used.Type
	}
	if usage.ProviderName == "" {
		usage.ProviderName = used.ProviderName
	}
	if usage.InstanceID == "" {
		usage.InstanceID = used.InstanceID
	}
	if usage.ModelName == "" {
		usage.ModelName = used.ModelName
	}
	// A caller that stamped when the call began is told how long it took, by
	// its own clock as a driver in its process would time it.
	if !usage.StartAt.IsZero() {
		usage.ResponseTimeMS = time.Since(usage.StartAt).Milliseconds()
	}
}
