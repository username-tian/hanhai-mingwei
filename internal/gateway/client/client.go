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

// Package client is the main service's end of the model gateway. A Client
// makes every request over HTTP to the gateway, which is the one process that
// talks to a model's provider: nothing here reaches a provider, and nothing
// here holds a provider's credential. A Driver is a model driver whose calls
// are made that way, for the code that already speaks to a driver.
//
// When the gateway cannot be reached a call fails. It is never answered by
// calling the provider from here instead: the gateway is where a call is
// authorized, counted and recorded, and a call made around it would be none of
// the three.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// maxAnswerBytes is the most one answer is read to be. A call's answer is
// bounded by what a model returns, which is less than a call's request by
// far; the bound is here so that an address that is not a gateway cannot make
// this process read without end.
const maxAnswerBytes = 1 << 30

// Options is what a Client needs: the gateway's address and its shared secret,
// and how to reach it.
type Options struct {
	// BaseURL is where the gateway listens, such as "http://127.0.0.1:9386".
	BaseURL string
	// Token is the gateway's shared secret.
	Token string
	// HTTPClient sends the requests. Nil is a client made for the gateway: it
	// goes to no proxy, the gateway being a service of this deployment, and
	// times no call out, a call taking as long as the model takes.
	HTTPClient *http.Client
}

// Client is the caller's end of the model gateway.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// New is a client of the gateway at the address.
func New(options Options) *Client {
	httpClient := options.HTTPClient
	if httpClient == nil {
		httpClient = newHTTPClient()
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(options.BaseURL), "/"),
		token:   strings.TrimSpace(options.Token),
		http:    httpClient,
	}
}

// newHTTPClient is the transport to the gateway. Nothing in it bounds a call:
// a completion's answer may begin minutes after it was asked for, and a
// streamed one may go on for minutes more.
func newHTTPClient() *http.Client {
	transport := &http.Transport{
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	if standard, ok := http.DefaultTransport.(*http.Transport); ok {
		// The defaults of the process, with the two settings that would cut
		// a call short taken out.
		transport = standard.Clone()
		transport.Proxy = nil
		transport.ResponseHeaderTimeout = 0
	}
	return &http.Client{Transport: transport}
}

// defaultClient is the gateway this process is configured to use.
var defaultClient atomic.Pointer[Client]

// Configure points the process's client, the one Default returns, at the
// gateway listening at url, which it opens with token. It is called when the
// process starts, once it knows both.
func Configure(url, token string) {
	defaultClient.Store(New(Options{BaseURL: url, Token: token}))
}

// Reset forgets the gateway the process was pointed at, and Default answers
// an unconfigured client again. It is for a test that ran a gateway of its own
// and puts the process back afterwards.
func Reset() {
	defaultClient.Store(nil)
}

// Default is the process's client of the model gateway. It is never nil. When
// no gateway has been configured its every call fails with an error that
// matches gateway.ErrGatewayUnavailable.
func Default() *Client {
	if configured := defaultClient.Load(); configured != nil {
		return configured
	}
	return &Client{}
}

// Resolution is what the gateway says about a target for a caller: the
// model's metadata, what it can do and where it runs. It never carries a
// credential.
type Resolution struct {
	// Info is the model's metadata, as the main service hands it to the typed
	// models it builds.
	Info *models.ModelInfo
	// Capabilities is what the model can do.
	Capabilities modelconfig.Capabilities
	// DriverName is what the provider's driver calls itself, as its Name()
	// returns it. It is empty for a model that has no driver.
	DriverName string
	// Inline says the model was given inline and has no record of its own.
	Inline bool
	// Local says the model runs in the main service's own process, as the
	// built-in embedding models and the built-in document parser do. The
	// main service calls such a model itself: the gateway describes it and
	// refuses a call to it.
	Local bool
	// Ref is the caller's default reference of a model type, set when the
	// gateway was asked for it and nothing more.
	Ref string
	// Options are the settings saved with the model and its instance that are
	// not secrets, for a caller that makes the provider's request itself. It
	// is nil for a model resolved only to be read, and for one given inline.
	Options map[string]string
}

// Resolve asks the gateway what a target is for a caller, as a call would be
// made to it.
func (c *Client) Resolve(ctx context.Context, caller modelconfig.Caller, target protocol.Target) (*Resolution, error) {
	return c.resolve(ctx, protocol.ResolveRequest{Caller: callerOf(caller), Target: target})
}

// Read asks the gateway what a target is for a caller who will make no call:
// the model's metadata under the edition's rule for reading it. An empty
// reference is the caller's default model of the target's type.
func (c *Client) Read(ctx context.Context, caller modelconfig.Caller, target protocol.Target) (*Resolution, error) {
	return c.resolve(ctx, protocol.ResolveRequest{Caller: callerOf(caller), Target: target, Purpose: protocol.ForRead})
}

// DefaultReference asks the gateway which reference is the caller's default
// model of a model type, as their settings spell it and before anything is
// picked from it: a group default is the group's reference. The model it
// names is not looked at. The error matches modelconfig.ErrNoDefaultModel
// when none is configured.
func (c *Client) DefaultReference(ctx context.Context, caller modelconfig.Caller, modelType string) (string, error) {
	resolved, err := c.resolve(ctx, protocol.ResolveRequest{
		Caller: callerOf(caller), Target: protocol.Target{Type: modelType}, Purpose: protocol.ForDefault,
	})
	if err != nil {
		return "", err
	}
	return resolved.Ref, nil
}

// Types asks the gateway which model types a reference can be used as. A
// composite name has a row per type, and all of them are listed.
func (c *Client) Types(ctx context.Context, caller modelconfig.Caller, ref string) ([]entity.ModelType, error) {
	resolved, err := c.resolve(ctx, protocol.ResolveRequest{
		Caller: callerOf(caller), Target: protocol.RefTarget(ref, ""), Purpose: protocol.ForTypes,
	})
	if err != nil {
		return nil, err
	}
	return modelconfig.ModelTypesOf(entity.ModelTypeFromStrings(resolved.Info.ModelTypes)), nil
}

// resolve is the one request behind Resolve, Read, Types and DefaultReference.
func (c *Client) resolve(ctx context.Context, request protocol.ResolveRequest) (*Resolution, error) {
	var answer protocol.ResolveResponse
	if err := c.post(ctx, "/v1/resolve", request, &answer); err != nil {
		return nil, err
	}
	capabilities := answer.Capabilities
	return &Resolution{
		Info: answer.Info.Model(),
		Capabilities: modelconfig.Capabilities{
			ContextLength: capabilities.ContextLength, Vision: capabilities.Vision, Tools: capabilities.Tools,
			Local:    capabilities.Local,
			Thinking: modelconfig.Thinking{Supported: capabilities.Thinking.Supported, Dialect: capabilities.Thinking.Dialect},
		},
		DriverName: answer.DriverName, Inline: answer.Inline, Local: answer.Local, Ref: answer.Ref,
		Options: answer.Options,
	}, nil
}

// NewDriver is a model driver that makes every call on target for caller
// through the gateway. resolved is what Resolve answered for the two: the
// driver is built for the model the gateway described. See Driver for what it
// keeps of a driver's ways.
func (c *Client) NewDriver(caller modelconfig.Caller, target protocol.Target, resolved *Resolution) *Driver {
	return &Driver{client: c, caller: caller, target: target, resolved: resolved}
}

// The calls. Each is one request to the gateway of the driver method of its
// name, and answers what that method answers, with what the call used.

// Chat makes a completion.
func (c *Client) Chat(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.ChatConfig, messages []models.Message) (*models.ChatResponse, common.ModelUsage, error) {
	var answer models.ChatResponse
	usage, err := c.call(ctx, caller, target, protocol.KindChat, protocol.ChatConfigOf(config), protocol.ChatRequestOf(messages), &answer)
	if err != nil {
		return nil, usage, err
	}
	return &answer, usage, nil
}

// StreamEnd is how a streamed call ended: what the whole call used, and the
// tool calls a completion made along the way.
type StreamEnd struct {
	Usage common.ModelUsage
	// ToolCalls are the tool calls the model made during a streamed
	// completion. A caller reads them once the stream is over, as it reads a
	// driver's ToolCallsResult.
	ToolCalls []map[string]any
}

// ChatStream streams a completion. sender receives what the model produces as
// it does, each delta as the driver hands it over.
func (c *Client) ChatStream(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.ChatConfig, messages []models.Message, sender func(*string, *string) error) (StreamEnd, error) {
	return c.stream(ctx, caller, target, protocol.KindChat, protocol.ChatConfigOf(config), protocol.ChatRequestOf(messages), sender)
}

// Embed turns texts or images into vectors.
func (c *Client) Embed(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.EmbeddingConfig, request models.EmbedRequest) ([]models.EmbeddingData, common.ModelUsage, error) {
	var answer []models.EmbeddingData
	usage, err := c.call(ctx, caller, target, protocol.KindEmbed, protocol.EmbedConfigOf(config), protocol.EmbedRequestOf(request), &answer)
	return answer, usage, err
}

// Rerank scores documents against a query.
func (c *Client) Rerank(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.RerankConfig, request models.RerankRequest) (*models.RerankResponse, common.ModelUsage, error) {
	var answer models.RerankResponse
	usage, err := c.call(ctx, caller, target, protocol.KindRerank, protocol.RerankConfigOf(config), protocol.RerankRequestOf(request), &answer)
	if err != nil {
		return nil, usage, err
	}
	return &answer, usage, nil
}

// Transcribe turns a recording into text. The recording is the file at path.
func (c *Client) Transcribe(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.ASRConfig, path *string) (*models.ASRResponse, common.ModelUsage, error) {
	request, err := readRecording(path)
	if err != nil {
		return nil, common.ModelUsage{}, err
	}
	var answer models.ASRResponse
	usage, err := c.call(ctx, caller, target, protocol.KindASR, protocol.ASRConfigOf(config), request, &answer)
	if err != nil {
		return nil, usage, err
	}
	return &answer, usage, nil
}

// TranscribeStream streams a transcription. sender receives the text as the
// model writes it.
func (c *Client) TranscribeStream(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.ASRConfig, path *string, sender func(*string, *string) error) (StreamEnd, error) {
	request, err := readRecording(path)
	if err != nil {
		return StreamEnd{}, err
	}
	return c.stream(ctx, caller, target, protocol.KindASR, protocol.ASRConfigOf(config), request, sender)
}

// Speech turns text into speech.
func (c *Client) Speech(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.TTSConfig, audioContent *string) (*models.TTSResponse, common.ModelUsage, error) {
	var answer models.TTSResponse
	usage, err := c.call(ctx, caller, target, protocol.KindTTS, protocol.TTSConfigOf(config), protocol.TTSRequestOf(audioContent), &answer)
	if err != nil {
		return nil, usage, err
	}
	return &answer, usage, nil
}

// SpeechStream streams speech synthesis. sender receives the audio as the
// model produces it, in the chunks the driver hands over.
func (c *Client) SpeechStream(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.TTSConfig, audioContent *string, sender func(*string, *string) error) (StreamEnd, error) {
	return c.stream(ctx, caller, target, protocol.KindTTS, protocol.TTSConfigOf(config), protocol.TTSRequestOf(audioContent), sender)
}

// OCRFile reads the text off a document: its bytes, or one the provider
// fetches from url.
func (c *Client) OCRFile(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.OCRConfig, content []byte, url *string) (*models.OCRFileResponse, common.ModelUsage, error) {
	var answer *models.OCRFileResponse
	usage, err := c.call(ctx, caller, target, protocol.KindOCR, protocol.OCRConfigOf(config), protocol.DocumentRequestOf(content, url), &answer)
	if err != nil {
		return nil, usage, err
	}
	return answer, usage, nil
}

// ParseFile parses a document into layout and text.
func (c *Client) ParseFile(ctx context.Context, caller modelconfig.Caller, target protocol.Target, config *models.ParseFileConfig, content []byte, url *string) (*models.ParseFileResponse, common.ModelUsage, error) {
	var answer models.ParseFileResponse
	usage, err := c.call(ctx, caller, target, protocol.KindParseFile, protocol.ParseFileConfigOf(config), protocol.DocumentRequestOf(content, url), &answer)
	if err != nil {
		return nil, usage, err
	}
	return &answer, usage, nil
}

// Decide asks typed questions about a state.
func (c *Client) Decide(ctx context.Context, caller modelconfig.Caller, target protocol.Target, request *models.DecideRequest) (*models.DecideResponse, common.ModelUsage, error) {
	questions, err := protocol.DecideRequestOf(request)
	if err != nil {
		return nil, common.ModelUsage{}, &Error{Code: protocol.CodeBadRequest, Message: fmt.Sprintf("the decision cannot be encoded: %v", err)}
	}
	var answer models.DecideResponse
	usage, err := c.call(ctx, caller, target, protocol.KindDecide, nil, questions, &answer)
	if err != nil {
		return nil, usage, err
	}
	return &answer, usage, nil
}

// The provider's management operations and the verifications. They run against
// the model a provider is tried out with, given inline or saved as a provider
// instance, because they are how a provider is found to work before anything
// is saved for it or changed on it. Nothing is authorized, counted or
// recorded.

// ListModels lists the models a provider serves.
func (c *Client) ListModels(ctx context.Context, target protocol.ProviderTarget) ([]models.ListModelResponse, error) {
	var answer []models.ListModelResponse
	err := c.provider(ctx, protocol.OpListModels, target, "", &answer)
	return answer, err
}

// Balance is what an account of a provider has left.
func (c *Client) Balance(ctx context.Context, target protocol.ProviderTarget) (map[string]any, error) {
	var answer map[string]any
	err := c.provider(ctx, protocol.OpBalance, target, "", &answer)
	return answer, err
}

// CheckConnection reports whether a provider can be reached and accepts the
// credential.
func (c *Client) CheckConnection(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpCheckConnection, target, "", nil)
}

// ListTasks lists the tasks a provider is running or has run.
func (c *Client) ListTasks(ctx context.Context, target protocol.ProviderTarget) ([]models.ListTaskStatus, error) {
	var answer []models.ListTaskStatus
	err := c.provider(ctx, protocol.OpListTasks, target, "", &answer)
	return answer, err
}

// ShowTask is one task of a provider, with what it has produced.
func (c *Client) ShowTask(ctx context.Context, target protocol.ProviderTarget, taskID string) (*models.TaskResponse, error) {
	var answer models.TaskResponse
	if err := c.provider(ctx, protocol.OpShowTask, target, taskID, &answer); err != nil {
		return nil, err
	}
	return &answer, nil
}

// The verifications. Each asks the gateway to make, for the model of the
// target, the call that finds out whether a model of that kind answers. The
// error is the provider's own, or one that says the model answered nothing
// usable. A target that names a provider without a model names the model with
// ProviderTarget.OfModel.

// VerifyChat completes a one-word message.
func (c *Client) VerifyChat(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpVerifyChat, target, "", nil)
}

// VerifyEmbedding embeds one word.
func (c *Client) VerifyEmbedding(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpVerifyEmbedding, target, "", nil)
}

// VerifyRerank scores one document against a query.
func (c *Client) VerifyRerank(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpVerifyRerank, target, "", nil)
}

// VerifySpeech speaks one word.
func (c *Client) VerifySpeech(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpVerifySpeech, target, "", nil)
}

// VerifyASR transcribes half a second of silence.
func (c *Client) VerifyASR(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpVerifyASR, target, "", nil)
}

// VerifyOCR reads a one-pixel image, or asks the provider's own connection
// check when its driver has one.
func (c *Client) VerifyOCR(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpVerifyOCR, target, "", nil)
}

// VerifyDecision asks one yes-or-no question.
func (c *Client) VerifyDecision(ctx context.Context, target protocol.ProviderTarget) error {
	return c.provider(ctx, protocol.OpVerifyDecision, target, "", nil)
}

func (c *Client) provider(ctx context.Context, operation protocol.Operation, target protocol.ProviderTarget, taskID string, result any) error {
	var answer protocol.ProviderResponse
	err := c.post(ctx, "/v1/provider/"+string(operation), protocol.ProviderRequest{ProviderTarget: target, TaskID: taskID}, &answer)
	if err != nil {
		return err
	}
	if result == nil || len(answer.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(answer.Result, result); err != nil {
		return unreachable("the answer of %s cannot be read: %v", operation, err)
	}
	return nil
}

// call is the one shape of a call that is not streamed. config and request
// are the wire forms of the call, and result receives what the driver of the
// kind returns.
func (c *Client) call(ctx context.Context, caller modelconfig.Caller, target protocol.Target, kind protocol.Kind, config, request, result any) (common.ModelUsage, error) {
	body, err := c.callBody(caller, target, config, request)
	if err != nil {
		return common.ModelUsage{}, err
	}
	var answer protocol.CallResponse
	if err := c.post(ctx, "/v1/call/"+string(kind), body, &answer); err != nil {
		return common.ModelUsage{}, err
	}
	if err := protocol.DecodeResult(kind, answer.Result, result); err != nil {
		return common.ModelUsage{}, unreachable("the answer of a %s call cannot be read: %v", kind, err)
	}
	return answer.Usage, nil
}

// stream is the one shape of a streamed call.
func (c *Client) stream(ctx context.Context, caller modelconfig.Caller, target protocol.Target, kind protocol.Kind, config, request any, sender func(*string, *string) error) (StreamEnd, error) {
	body, err := c.callBody(caller, target, config, request)
	if err != nil {
		return StreamEnd{}, err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return StreamEnd{}, cannotEncode(err)
	}
	httpRequest, failure := c.request(ctx, "/v1/stream/"+string(kind), encoded)
	if failure != nil {
		return StreamEnd{}, failure
	}
	httpRequest.Header.Set("Accept", protocol.ContentType)
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return StreamEnd{}, reachFailure(ctx, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return StreamEnd{}, c.failure(response)
	}
	if !strings.HasPrefix(response.Header.Get("Content-Type"), protocol.ContentType) {
		explain, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return StreamEnd{}, unanswered(response.Status, response.Header.Get("Content-Type"), explain)
	}
	return readStream(ctx, response.Body, sender)
}

// callBody is the request of a call, streamed or not.
func (c *Client) callBody(caller modelconfig.Caller, target protocol.Target, config, request any) (protocol.CallRequest, error) {
	encodedConfig, err := protocol.Encode(config)
	if err != nil {
		return protocol.CallRequest{}, cannotEncode(err)
	}
	encodedRequest, err := protocol.Encode(request)
	if err != nil {
		return protocol.CallRequest{}, cannotEncode(err)
	}
	return protocol.CallRequest{
		Caller: callerOf(caller), Target: target, Config: encodedConfig, Request: encodedRequest,
	}, nil
}

// readStream hands each delta of a streamed answer to sender until the
// gateway ends the stream.
func readStream(ctx context.Context, body io.Reader, sender func(*string, *string) error) (StreamEnd, error) {
	// A frame is read whole however long it is: a delta of a speech synthesis
	// is a piece of audio.
	reader := bufio.NewReader(body)
	for {
		line, err := reader.ReadBytes('\n')
		if frame := bytes.TrimSpace(line); len(frame) > 0 {
			delta, decodeErr := protocol.DecodeFrame(frame)
			if decodeErr != nil {
				return StreamEnd{}, unreachable("a frame of the stream cannot be read: %v", decodeErr)
			}
			switch {
			case delta.Error != nil:
				return StreamEnd{}, answered(delta.Error)
			case delta.Usage != nil:
				return StreamEnd{Usage: *delta.Usage, ToolCalls: delta.ToolCalls}, nil
			default:
				if err := sender(delta.Answer, delta.Reason); err != nil {
					// The caller stopped taking the stream. Closing the
					// answer is what tells the gateway to stop the call.
					return StreamEnd{}, err
				}
			}
		}
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			return StreamEnd{}, unreachable("it closed the stream before the call ended")
		}
		if ctx.Err() != nil {
			return StreamEnd{}, fmt.Errorf("the streamed call to the model gateway was cancelled: %w", ctx.Err())
		}
		return StreamEnd{}, unreachable("the stream broke off: %v", err)
	}
}

// post sends a document to a route and reads the gateway's answer into out.
func (c *Client) post(ctx context.Context, route string, document, out any) error {
	encoded, err := json.Marshal(document)
	if err != nil {
		return cannotEncode(err)
	}
	request, failure := c.request(ctx, route, encoded)
	if failure != nil {
		return failure
	}
	response, err := c.http.Do(request)
	if err != nil {
		return reachFailure(ctx, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return c.failure(response)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes))
	if err != nil {
		if ctx.Err() != nil {
			return reachFailure(ctx, ctx.Err())
		}
		return unreachable("its answer could not be read: %v", err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return unreachable("its answer cannot be read: %v", excerpt(response.Header.Get("Content-Type"), body))
	}
	return nil
}

// request is a POST to a route of the gateway, carrying the shared secret.
// It fails before anything is sent when there is no gateway to send to.
func (c *Client) request(ctx context.Context, route string, body []byte) (*http.Request, error) {
	if c == nil || c.baseURL == "" {
		return nil, unconfigured
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+route, bytes.NewReader(body))
	if err != nil {
		return nil, unreachable("%v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.token)
	return request, nil
}

// failure is the error of an answer that is not the one a request asked for.
// The gateway's own error is read as what it is; anything else is a gateway
// that could not answer.
func (c *Client) failure(response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	var failure protocol.Error
	if json.Unmarshal(body, &failure) == nil && slices.Contains(codes, failure.Code) {
		return answered(&failure)
	}
	return unanswered(response.Status, response.Header.Get("Content-Type"), body)
}

// codes are the codes the gateway answers with. An answer that carries another
// did not come from the gateway.
var codes = []protocol.Code{
	protocol.CodeNotFound, protocol.CodeNotAllowed, protocol.CodeQuotaExceeded, protocol.CodeUnauthorized,
	protocol.CodeUnavailable, protocol.CodeProviderError, protocol.CodeBadRequest,
}

// unconfigured is what every call comes to when no gateway was configured.
var unconfigured = &Error{
	Code:    protocol.CodeUnavailable,
	Message: "the model gateway is unavailable: this process was not told where the model gateway listens",
}

// reachFailure is a request that did not reach the gateway. A caller that
// gave up waiting is another matter: its own cancellation is what it gets
// back, so it can tell stopping from failing.
func reachFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("the call to the model gateway was cancelled: %w", ctx.Err())
	}
	return &Error{Code: protocol.CodeUnavailable, Message: "the model gateway is unavailable: " + err.Error(), cause: err}
}

// cannotEncode is a call that cannot be put on the wire.
func cannotEncode(err error) error {
	return &Error{Code: protocol.CodeBadRequest, Message: fmt.Sprintf("the call cannot be put on the wire: %v", err)}
}

// callerOf is the caller as the wire carries it.
func callerOf(caller modelconfig.Caller) protocol.Caller {
	return protocol.Caller{UserID: strings.TrimSpace(caller.UserID), TenantID: strings.TrimSpace(caller.TenantID)}
}

// readRecording is a recording for the wire: its bytes and its name. A driver
// takes a recording as a path, and the gateway is another process, so the
// file is read here. No path is no recording, and the driver is left to say
// so as it does in-process.
func readRecording(path *string) (*protocol.ASRRequest, error) {
	if path == nil || strings.TrimSpace(*path) == "" {
		return protocol.ASRRequestOf(nil, ""), nil
	}
	audio, err := os.ReadFile(*path)
	if err != nil {
		return nil, fmt.Errorf("failed to open audio file: %w", err)
	}
	return protocol.ASRRequestOf(audio, filepath.Base(*path)), nil
}
