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
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// sender is how a driver hands over what a model produces as it produces it.
type sender func(answer, reason *string) error

// resolve answers what a target is for a caller: the model's metadata, and
// never a credential.
func (s *server) resolve(w *response, r *http.Request) {
	body, failure := readBody(w, r)
	if failure != nil {
		writeError(w, failure)
		return
	}
	var request protocol.ResolveRequest
	if failure := decode(body, &request); failure != nil {
		writeError(w, failure)
		return
	}
	caller := modelconfig.Caller{UserID: strings.TrimSpace(request.Caller.UserID), TenantID: strings.TrimSpace(request.Caller.TenantID)}
	resolved, refusal := s.svc.describeTarget(r.Context(), caller, request)
	if refusal != nil {
		writeError(w, wireError(refusal))
		return
	}
	writeJSON(w, http.StatusOK, resolved.describe())
}

// call makes one call, streamed or not. The call goes the one way there is:
// the caller is authorized, the quotas are checked, the model is called and
// what the call used is recorded, whether it succeeded or failed.
func (s *server) call(w *response, r *http.Request, kind protocol.Kind, stream bool) {
	if !slices.Contains(protocol.Kinds[:], kind) {
		writeError(w, protocol.NewError(protocol.CodeNotFound, "the gateway makes no %q call", kind))
		return
	}
	if stream && !kind.Streams() {
		writeError(w, protocol.NewError(protocol.CodeNotFound, "a %s call is not streamed", kind))
		return
	}
	body, failure := readBody(w, r)
	if failure != nil {
		writeError(w, failure)
		return
	}
	var request protocol.CallRequest
	if failure := decode(body, &request); failure != nil {
		writeError(w, failure)
		return
	}
	caller := modelconfig.Caller{UserID: strings.TrimSpace(request.Caller.UserID), TenantID: strings.TrimSpace(request.Caller.TenantID)}
	resolved, refusal := s.svc.resolveTarget(r.Context(), caller, request.Target, kind)
	if refusal != nil {
		writeError(w, wireError(refusal))
		return
	}
	if resolved.owningTeam {
		// The model is called as the team that owns it, by nobody in
		// particular: that is the team its quota and its usage are counted to.
		caller = modelconfig.Caller{TenantID: resolved.target.TenantID}
	}
	ref := reference(request.Target)
	if resolved.local {
		writeError(w, protocol.NewError(protocol.CodeBadRequest,
			"%s runs in the main service, which calls it itself: the gateway describes it and makes no call to it", ref))
		return
	}
	if failure := resolved.servesCall(kind, ref); failure != nil {
		writeError(w, wireError(failure))
		return
	}
	if resolved.target != nil && resolved.target.Driver == nil {
		// A provider with no driver is reached by relayed requests alone.
		writeError(w, protocol.NewError(protocol.CodeBadRequest,
			"model %q has no driver to make a %s call: it is reached by relayed requests alone", ref, kind))
		return
	}
	invocation, failure := prepare(kind, request.Config, request.Request)
	if failure != nil {
		writeError(w, failure)
		return
	}

	target := resolved.target
	usage := &common.ModelUsage{
		UserID: caller.UserID, TenantID: caller.TenantID,
		ProviderName: target.ProviderName, InstanceID: target.InstanceID, ModelName: target.ModelName,
	}
	var streamTo sender
	if stream {
		streamTo = func(answer, reason *string) error {
			return writeFrame(w, protocol.StreamFrame{Answer: answer, Reason: reason})
		}
	}
	// The driver reads who is calling off the context, as it does in the main
	// service.
	ctx := permission.WithIdentity(r.Context(), caller.UserID, caller.TenantID)
	var result any
	err := s.svc.Call(ctx, caller, target, Kind(kind), Request{Thinking: invocation.thinking}, func(ctx context.Context) (common.ModelUsage, error) {
		var callErr error
		result, callErr = invocation.make(ctx, target, usage, streamTo)
		return *usage, callErr
	})
	usage.APIKey = ""
	if err != nil {
		// A stream that began is ended as a stream. Anything else is answered
		// as a document, with the status of the failure.
		if w.written {
			_ = writeFrame(w, protocol.StreamFrame{Error: wireError(err)})
			return
		}
		writeError(w, wireError(err))
		return
	}
	if stream {
		frame := protocol.StreamFrame{Usage: usage}
		// Only a completion collects anything over its stream.
		if invocation.toolCalls != nil {
			if calls := invocation.toolCalls(); len(calls) > 0 {
				frame.ToolCalls = calls
			}
		}
		_ = writeFrame(w, frame)
		return
	}
	encoded, err := protocol.Encode(protocol.ResultOf(kind, result))
	if err != nil {
		writeError(w, protocol.NewError(protocol.CodeProviderError, "encode what the model returned: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, protocol.CallResponse{Result: encoded, Usage: *usage})
}

// provider runs a provider's management operation, or a verification, against
// the model a caller is trying a provider out with: given inline, or saved as
// a provider instance. It is how an administrator finds out whether a provider
// can be used before anything is saved for it. Nothing is authorized, counted
// or recorded: no quota is spent on finding out whether a model answers.
func (s *server) provider(w *response, r *http.Request, operation protocol.Operation) {
	if !slices.Contains(protocol.Operations[:], operation) {
		writeError(w, protocol.NewError(protocol.CodeNotFound, "the gateway runs no %q operation", operation))
		return
	}
	body, failure := readBody(w, r)
	if failure != nil {
		writeError(w, failure)
		return
	}
	var request protocol.ProviderRequest
	if failure := decode(body, &request); failure != nil {
		writeError(w, failure)
		return
	}
	resolved, refusal := s.svc.providerTarget(r.Context(), request.ProviderTarget)
	if refusal != nil {
		writeError(w, wireError(refusal))
		return
	}
	target := resolved.target
	if operation.Verifies() && strings.TrimSpace(target.ModelName) == "" {
		writeError(w, protocol.NewError(protocol.CodeBadRequest, "a verification names the model it is made of"))
		return
	}
	ctx := permission.WithIdentity(r.Context(),
		strings.TrimSpace(request.Caller.UserID), strings.TrimSpace(request.Caller.TenantID))
	var (
		result any
		err    error
	)
	switch operation {
	case protocol.OpListModels:
		result, err = target.Driver.ListModels(ctx, target.APIConfig)
	case protocol.OpBalance:
		result, err = target.Driver.Balance(ctx, target.APIConfig)
	case protocol.OpCheckConnection:
		err = target.Driver.CheckConnection(ctx, target.APIConfig)
	case protocol.OpListTasks:
		result, err = target.Driver.ListTasks(ctx, target.APIConfig)
	case protocol.OpShowTask:
		result, err = target.Driver.ShowTask(ctx, strings.TrimSpace(request.TaskID), target.APIConfig)
	case protocol.OpVerifyChat:
		err = verifyChat(ctx, target)
	case protocol.OpVerifyEmbedding:
		err = verifyEmbedding(ctx, target)
	case protocol.OpVerifyRerank:
		err = verifyRerank(ctx, target)
	case protocol.OpVerifySpeech:
		err = verifySpeech(ctx, target)
	case protocol.OpVerifyASR:
		err = verifyASR(ctx, target)
	case protocol.OpVerifyOCR:
		err = verifyOCR(ctx, target)
	case protocol.OpVerifyDecision:
		err = verifyDecision(ctx, target)
	}
	if err != nil {
		writeError(w, wireError(err))
		return
	}
	encoded, err := protocol.Encode(result)
	if err != nil {
		writeError(w, protocol.NewError(protocol.CodeProviderError, "encode what the provider returned: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, protocol.ProviderResponse{Result: encoded})
}

// invocation is a call the route has read: what the call asked of the model,
// how to make it, and what the driver reports once it is over.
type invocation struct {
	// thinking says whether the request switched the model's deep thinking on
	// or off. It is nil when the request said nothing.
	thinking *bool
	// call is the driver's method of the kind. stream is set for a streamed
	// call and receives what the model produces as it does.
	call func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, stream sender) (any, error)
	// toolCalls is what the driver collected by the end of a stream.
	toolCalls func() []map[string]any
}

// make runs the driver's method. A panic in a driver is caught here, so the
// call is recorded as failed like any other, the caller is told, and the
// gateway and the other calls it is making go on.
func (i *invocation) make(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, stream sender) (result any, err error) {
	defer func() {
		if failure := recover(); failure != nil {
			err = fmt.Errorf("the model driver panicked: %v", failure)
			common.Error("A model driver panicked", err,
				zap.String("model", target.ModelName), zap.String("stack", string(debug.Stack())))
		}
	}()
	return i.call(ctx, target, usage, stream)
}

// prepare reads the configuration and the request of a call of kind.
func prepare(kind protocol.Kind, config, request json.RawMessage) (*invocation, *protocol.Error) {
	switch kind {
	case protocol.KindChat:
		var (
			chatConfig *protocol.ChatConfig
			chat       *protocol.ChatRequest
		)
		if failure := readCall(config, request, &chatConfig, &chat); failure != nil {
			return nil, failure
		}
		return chatInvocation(chatConfig, chat)
	case protocol.KindEmbed:
		var (
			embedConfig *protocol.EmbedConfig
			embed       *protocol.EmbedRequest
		)
		if failure := readCall(config, request, &embedConfig, &embed); failure != nil {
			return nil, failure
		}
		return &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, _ sender) (any, error) {
			return target.Driver.Embed(ctx, &target.ModelName, embed.Model(), target.APIConfig, embedConfig.Model(), usage)
		}}, nil
	case protocol.KindRerank:
		var (
			rerankConfig *protocol.RerankConfig
			rerank       *protocol.RerankRequest
		)
		if failure := readCall(config, request, &rerankConfig, &rerank); failure != nil {
			return nil, failure
		}
		return &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, _ sender) (any, error) {
			return target.Driver.Rerank(ctx, &target.ModelName, rerank.Model(), target.APIConfig, rerankConfig.Model(), usage)
		}}, nil
	case protocol.KindASR:
		var (
			asrConfig *protocol.ASRConfig
			asr       *protocol.ASRRequest
		)
		if failure := readCall(config, request, &asrConfig, &asr); failure != nil {
			return nil, failure
		}
		return &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, stream sender) (any, error) {
			file, remove, err := transcriptionFile(asr)
			if remove != nil {
				defer remove()
			}
			if err != nil {
				return nil, err
			}
			if stream != nil {
				return nil, target.Driver.TranscribeAudioWithSender(ctx, &target.ModelName, file, target.APIConfig, asrConfig.Model(), usage, stream)
			}
			return target.Driver.TranscribeAudio(ctx, &target.ModelName, file, target.APIConfig, asrConfig.Model(), usage)
		}}, nil
	case protocol.KindTTS:
		var (
			ttsConfig *protocol.TTSConfig
			tts       *protocol.TTSRequest
		)
		if failure := readCall(config, request, &ttsConfig, &tts); failure != nil {
			return nil, failure
		}
		return &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, stream sender) (any, error) {
			var content *string
			if tts != nil {
				content = tts.AudioContent
			}
			if stream != nil {
				return nil, target.Driver.AudioSpeechWithSender(ctx, &target.ModelName, content, target.APIConfig, ttsConfig.Model(), usage, stream)
			}
			return target.Driver.AudioSpeech(ctx, &target.ModelName, content, target.APIConfig, ttsConfig.Model(), usage)
		}}, nil
	case protocol.KindOCR:
		var (
			ocrConfig *protocol.OCRConfig
			document  *protocol.DocumentRequest
		)
		if failure := readCall(config, request, &ocrConfig, &document); failure != nil {
			return nil, failure
		}
		if document == nil {
			document = &protocol.DocumentRequest{}
		}
		return &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, _ sender) (any, error) {
			return target.Driver.OCRFile(ctx, &target.ModelName, document.Content, document.URL, target.APIConfig, ocrConfig.Model(), usage)
		}}, nil
	case protocol.KindParseFile:
		var (
			parseConfig *protocol.ParseFileConfig
			document    *protocol.DocumentRequest
		)
		if failure := readCall(config, request, &parseConfig, &document); failure != nil {
			return nil, failure
		}
		if document == nil {
			document = &protocol.DocumentRequest{}
		}
		return &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, _ sender) (any, error) {
			return target.Driver.ParseFile(ctx, &target.ModelName, document.Content, document.URL, target.APIConfig, parseConfig.Model(), usage)
		}}, nil
	case protocol.KindDecide:
		// The questions are all a decision takes; it has no configuration.
		var decision *protocol.DecideRequest
		if failure := readCall(nil, request, nil, &decision); failure != nil {
			return nil, failure
		}
		questions, err := decision.Model()
		if err != nil {
			return nil, protocol.NewError(protocol.CodeBadRequest, "the decision request cannot be read: %s", err)
		}
		return &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, _ sender) (any, error) {
			return target.Driver.Decide(ctx, &target.ModelName, questions, target.APIConfig, usage)
		}}, nil
	}
	return nil, protocol.NewError(protocol.CodeBadRequest, "%q is not a kind of call", kind)
}

// chatInvocation is a completion, streamed or not. It is the one kind a
// thinking dialect applies to.
func chatInvocation(config *protocol.ChatConfig, chat *protocol.ChatRequest) (*invocation, *protocol.Error) {
	parsed := config.Model()
	invocation := &invocation{call: func(ctx context.Context, target *modelconfig.Target, usage *common.ModelUsage, stream sender) (any, error) {
		completion := parsed
		if completion == nil {
			completion = &modelModule.ChatConfig{}
		}
		completion = withThinkingDialect(completion, target.Capabilities.Thinking.Dialect)
		if stream != nil {
			return nil, target.Driver.ChatStreamlyWithSender(ctx, target.ModelName, protocol.ChatRequestModel(chat), target.APIConfig, completion, usage, stream)
		}
		return target.Driver.ChatWithMessages(ctx, target.ModelName, protocol.ChatRequestModel(chat), target.APIConfig, completion, usage)
	}}
	if parsed != nil {
		invocation.thinking = parsed.Thinking
		invocation.toolCalls = func() []map[string]any {
			if parsed.ToolCallsResult != nil {
				return *parsed.ToolCallsResult
			}
			return nil
		}
	}
	return invocation, nil
}

// withThinkingDialect puts a thinking dialect's fields into a completion's
// configuration. The dialect is how the team said this model's deep thinking
// is switched, so its fields are the last word over what the driver maps by
// itself and over what the caller added to the extra body. A request that
// says nothing about thinking adds nothing, and neither does a model with no
// dialect: the driver's own mapping decides. The configuration handed in is
// not changed.
func withThinkingDialect(config *modelModule.ChatConfig, dialect string) *modelModule.ChatConfig {
	if config == nil || config.Thinking == nil || dialect == "" {
		return config
	}
	params, known := ThinkingParams(dialect, *config.Thinking)
	if !known {
		return config
	}
	withDialect := *config
	withDialect.ExtraBody = make(map[string]any, len(config.ExtraBody)+len(params))
	maps.Copy(withDialect.ExtraBody, config.ExtraBody)
	maps.Copy(withDialect.ExtraBody, params)
	return &withDialect
}

// readCall reads the configuration and the request of a call. A configuration
// that was left out leaves its pointer nil, as a configuration the kind does
// not have.
func readCall(config, request json.RawMessage, intoConfig, intoRequest any) *protocol.Error {
	if failure := decode(request, intoRequest); failure != nil {
		return failure
	}
	if len(config) == 0 || intoConfig == nil {
		return nil
	}
	return decode(config, intoConfig)
}

// transcriptionFile gives a recording a path, which is what a driver takes.
// The gateway serves another process, so a recording arrives as bytes and is
// laid down in a file of its own for the length of the call, under the name it
// came with: a provider reads a recording's format off its name, and is told
// nothing of the gateway being in between.
func transcriptionFile(call *protocol.ASRRequest) (*string, func(), error) {
	if call == nil || (len(call.Audio) == 0 && call.FileName == "") {
		// Nothing was sent for the recording. The driver says so in its own
		// words.
		return nil, nil, nil
	}
	dir, err := os.MkdirTemp("", "model-gateway-asr-")
	if err != nil {
		return nil, nil, fmt.Errorf("lay the recording down for the transcription: %w", err)
	}
	remove := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, recordingName(call.FileName))
	file, err := os.Create(path)
	if err != nil {
		remove()
		return nil, nil, fmt.Errorf("lay the recording down for the transcription: %w", err)
	}
	if _, err := file.Write(call.Audio); err != nil {
		_ = file.Close()
		remove()
		return nil, nil, fmt.Errorf("lay the recording down for the transcription: %w", err)
	}
	if err := file.Close(); err != nil {
		remove()
		return nil, nil, fmt.Errorf("lay the recording down for the transcription: %w", err)
	}
	return &path, remove, nil
}

// maxRecordingStem bounds the part of a recording's name that is kept.
const maxRecordingStem = 64

// otherNameChars is whatever a file name is not made of here: letters, digits,
// a dot, a dash or an underscore.
var otherNameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// recordingName is the name of the gateway's copy of a recording sent under
// name: the name without its suffix, with anything a file name cannot hold
// replaced and its length bounded, then the suffix if it is a plain one. The
// copy lies in a directory of its own, so the name is the recording's own.
func recordingName(name string) string {
	ext := audioExtension(name)
	stem := strings.TrimSuffix(filepath.Base(strings.TrimSpace(name)), ext)
	stem = otherNameChars.ReplaceAllString(stem, "_")
	if len(stem) > maxRecordingStem {
		stem = stem[:maxRecordingStem]
	}
	if stem == "" {
		stem = "model-gateway-asr"
	}
	return stem + ext
}

// audioExtensionChars is a file name's suffix that is only a suffix: a dot
// and letters or digits.
var audioExtensionChars = regexp.MustCompile(`^\.[A-Za-z0-9]{1,8}$`)

// audioExtension is the suffix of the name a recording was sent under, when
// it is a plain one. A provider reads the recording's format off the name it
// is given, so the gateway's copy of the recording keeps it.
func audioExtension(name string) string {
	ext := filepath.Ext(filepath.Base(name))
	if audioExtensionChars.MatchString(ext) {
		return ext
	}
	return ""
}
