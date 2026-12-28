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

// The components' way to a model. A component asks for the model its setup
// names, or for the caller's default of a type, and is handed the model
// gateway's driver of it: a driver like the provider's own to the code that
// speaks to one, whose every call is resolved again, authorized, counted and
// recorded by the gateway. The provider's address and its credential stay
// there; nothing in this package builds a provider's driver or reads either.

package component

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/ingestion/component/schema"
	modelconfig "hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/parser/parser"
	"hanhai-mingwei/internal/permission"

	"gorm.io/gorm"
)

// modelCtx is the context the model of a component run is resolved in. The
// component knows the team its document belongs to; the context knows who is
// running it. The two agree where the context carries the same team or none,
// and the user running it stays, so that a model's allow list is read for
// them. A context that carries another team is not the document's: the model
// is then resolved for the document's team by nobody in particular, as a
// service acting for a resource is.
func modelCtx(ctx context.Context, tenantID string) context.Context {
	tenantID = strings.TrimSpace(tenantID)
	if current := permission.TenantIDFromContext(ctx); current == "" || current == tenantID {
		return permission.WithTenantID(ctx, tenantID)
	}
	return permission.WithIdentity(ctx, "", tenantID)
}

// gatewayModel is a model the gateway handed a component, ready to be called.
type gatewayModel struct {
	// driver makes the model's calls through the gateway. It is the provider's
	// driver to the code that speaks to one; the model name and the apiConfig
	// such code hands it are not read.
	driver *client.Driver
	// modelName is the model as its provider knows it.
	modelName string
	// modelID is the tenant-model row the reference resolved to, a group's
	// member included. It is empty for a composite name, which names no row of
	// its own, and it is what a group's failover retires.
	modelID string
	// fromGroup says the reference was a group's and this is the member that
	// was picked from it. A fallback to the caller's default is no member, and
	// its failure says nothing about any member's health.
	fromGroup bool
}

// chat is the model as a chat model is spoken to. A vision model is one.
func (m *gatewayModel) chat() *modelModule.ChatModel {
	return modelModule.NewChatModel(m.driver, &m.modelName, nil)
}

// name is the model as its provider knows it, for the code that takes a driver
// and the model's name.
func (m *gatewayModel) name() *string { return &m.modelName }

// cacheKey is the model as a cache of what it produced knows it: its provider's
// driver, and the model as the provider names it. A model nothing was resolved
// for has none.
func (m *gatewayModel) cacheKey() string {
	if m == nil || m.driver == nil {
		return ""
	}
	return strings.ToLower(m.driver.Name()) + "/" + m.modelName
}

// gatewayDriver resolves the model a reference names, and nothing else: a
// reference that names nothing the caller may use is an error. An empty
// reference is the caller's default model of the type.
func gatewayDriver(ctx context.Context, tenantID string, modelType entity.ModelType, modelRef string) (*client.Driver, error) {
	return driverOf(modelCtx(ctx, tenantID), protocol.RefTarget(modelRef, modelType.String()))
}

// driverOf is the gateway's driver of a target for the identity the context
// carries: what the gateway said of the model when it handed the driver over,
// and nothing of the instance's address or credential.
func driverOf(ctx context.Context, target protocol.Target) (*client.Driver, error) {
	caller := gatewayCaller(ctx)
	resolved, err := client.Default().Resolve(ctx, caller, target)
	if err != nil {
		return nil, err
	}
	return client.Default().NewDriver(caller, target, resolved), nil
}

// gatewayCaller is whom the gateway is asked as: the identity the context
// carries, once modelCtx has settled it on the document's team.
func gatewayCaller(ctx context.Context) modelconfig.Caller {
	return modelconfig.Caller{UserID: permission.UserIDFromContext(ctx), TenantID: permission.TenantIDFromContext(ctx)}
}

// describeModel asks the gateway what a target names, as a caller that makes
// no call: the model's metadata, which carries no credential.
func describeModel(ctx context.Context, tenantID string, target protocol.Target) (*client.Resolution, error) {
	ctx = modelCtx(ctx, tenantID)
	return client.Default().Read(ctx, gatewayCaller(ctx), target)
}

// relayDriver is the gateway's driver of a model that has no driver of its
// own: a provider the catalog lists with none, whose service is reached by
// relayed requests alone. The gateway resolves the model on each of them, as
// it does for every call.
func relayDriver(ctx context.Context, tenantID string, target protocol.Target, described *client.Resolution) *client.Driver {
	ctx = modelCtx(ctx, tenantID)
	caller := gatewayCaller(ctx)
	return client.Default().NewDriver(caller, target, described)
}

// gatewayRefused reports whether the gateway refused a request itself: what it
// refused for the model's configuration it would refuse the same for any other
// instance of it, so the refusal says nothing about the instance's health.
func gatewayRefused(err error) bool {
	refusal := client.AsError(err)
	return refusal != nil && refusal.Code == protocol.CodeBadRequest
}

// gatewayDenied reports whether the gateway would not hand a model over at all:
// the reference names none the caller may use, or the caller may not use the one
// it names. What the gateway says of it then tells of the records behind the
// reference, which are not always the caller's team's own; a failure that is
// passed on to whoever reads a document's progress says no more than this.
func gatewayDenied(err error) bool {
	refusal := client.AsError(err)
	return refusal != nil && (refusal.Code == protocol.CodeNotFound || refusal.Code == protocol.CodeNotAllowed)
}

// groupModelFailoverCanRetry reports whether a failed model invocation should
// flip a gp- reference's current member inactive and replay on the next
// member. A rejected request (payload too large, unsupported parameter, HTTP
// 4xx other than the transient 408/429 and the member-health 401/402/403)
// would fail identically on any member, so it must not flip one; and neither
// must a request the gateway refused itself.
func groupModelFailoverCanRetry(err error) bool {
	return err != nil && !modelModule.IsRequestRejected(err) && !gatewayRefused(err)
}

// configuredAudioModelID reads the audio setup's ASR model reference.
func configuredAudioModelID(setup schema.ParserSetup) string {
	if vlm, ok := setup["vlm"].(map[string]any); ok {
		if ref, _ := vlm["llm_id"].(string); ref != "" {
			return ref
		}
	}
	return getStringOr(setup, "llm_id", "")
}

// gatewayModelOf is what the gateway said of a model when it handed over its
// driver.
func gatewayModelOf(driver *client.Driver) *gatewayModel {
	model := &gatewayModel{driver: driver}
	if resolved := driver.Resolution(); resolved != nil && resolved.Info != nil {
		model.modelName, model.modelID = resolved.Info.Name, resolved.Info.ID
	}
	return model
}

// resolveGatewayModel resolves the model a component's setup names for a
// team, or the caller's default of the type where the setup names none. A
// reference that cannot be resolved gives way to the default as well, with a
// warning: the setup's choice is not the caller's to be refused by, and the
// default is what the team configured for everyone.
func resolveGatewayModel(ctx context.Context, tenantID string, modelType entity.ModelType, modelRef, what string) (*gatewayModel, error) {
	modelRef = strings.TrimSpace(modelRef)
	var driver *client.Driver
	named := false
	if modelRef != "" {
		var err error
		if driver, err = gatewayDriver(ctx, tenantID, modelType, modelRef); err != nil {
			common.WarnCtx(ctx, "model dispatch: the model the setup named could not be resolved, falling back to the caller's default",
				zap.String("model_ref", modelRef), zap.String("tenant_id", tenantID), zap.String("model_type", modelType.String()), zap.Error(err))
		} else {
			named = true
		}
	}
	var err error
	if driver == nil {
		if driver, err = gatewayDriver(ctx, tenantID, modelType, ""); err != nil {
			return nil, fmt.Errorf("%s model: %w", what, err)
		}
	}
	model := gatewayModelOf(driver)
	if named {
		_, model.fromGroup = common.ParseGroupModelRef(modelRef)
	}
	return model, nil
}

// ocrDriverOf resolves, as an OCR model, the reference a parser's selector
// names, or the team's first model of the provider where it names none.
func ocrDriverOf(ctx context.Context, tenantID, modelRef, provider string) (*client.Driver, error) {
	if strings.TrimSpace(modelRef) == "" {
		modelRef = client.ProviderRef(provider)
	}
	return gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, modelRef)
}

// ocrDriverNamed reports whether a selector names an OCR model served by the
// provider's driver driverName. A selector with no "@" is a saved model's ID
// or a group's, and is resolved to tell; one with an "@" names its provider
// itself.
func ocrDriverNamed(ctx context.Context, db *gorm.DB, tenantID, selector, provider, driverName string) bool {
	selector = strings.TrimSpace(selector)
	if db == nil || selector == "" {
		return false
	}
	if strings.Contains(selector, "@") {
		_, _, named, err := common.ParseCompositeModelName(selector)
		return err == nil && strings.EqualFold(named, provider)
	}
	return ocrDriverIs(ctx, tenantID, selector, driverName)
}

// ocrDriverIs reports whether a selector resolves, within the team, to an OCR
// model whose provider's driver calls itself driverName.
func ocrDriverIs(ctx context.Context, tenantID, selector, driverName string) bool {
	driver, err := gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, selector)
	return err == nil && strings.EqualFold(driver.Name(), driverName)
}

// inlineDriver is the gateway's driver of a model that has no saved
// configuration: a local service's, at an address the caller has, that needs no
// credential. It is how a parser is asked at the address the deployment's
// settings name where a team has saved no model for it; the request is made by
// the gateway all the same.
func inlineDriver(ctx context.Context, tenantID, provider, modelName, address string) (*client.Driver, error) {
	return driverOf(modelCtx(ctx, tenantID), protocol.InlineTarget(protocol.Inline{Provider: provider, ModelName: modelName, BaseURL: address}))
}

// builtInDeepDoc reports whether a selection names the document parser built
// into this process, which is named like a model where an OCR model is
// expected. The gateway describes it and refuses a call to it: it runs here.
func builtInDeepDoc(ref string) bool {
	return strings.EqualFold(strings.TrimSpace(ref), modelconfig.DeepDocModelRef)
}

// relayAnswerBytes is the most that is read of a document a provider answers
// a relayed request with.
const relayAnswerBytes = 512 << 20

// relayDocument makes one request through the gateway to the instance behind a
// model and reads the provider's answer whole. A status the provider answered
// with is returned with the answer, for the caller that knows what its
// provider's refusals mean; what did not go through is the error.
func relayDocument(ctx context.Context, driver *client.Driver, method, path, contentType string, body []byte) (int, []byte, error) {
	return relayAnswer(ctx, driver.Relay, method, path, contentType, body)
}

// relayPoll makes one request through the gateway that asks the instance
// behind a model for the result of a task an earlier request gave it, and
// reads the answer whole. The gateway counts it as a poll of that request and
// not as a call: it is recorded, and the quotas are not read for it. The
// gateway takes it as a poll only where it is the reading of a result.
func relayPoll(ctx context.Context, driver *client.Driver, method, path string) (int, []byte, error) {
	return relayAnswer(ctx, driver.RelayPoll, method, path, "", nil)
}

// relaySend is one of the gateway driver's ways to make a request of a
// provider's instance: Relay, or RelayPoll for the reading of a task's result.
type relaySend func(ctx context.Context, method, path string, header http.Header, body []byte) (int, string, io.ReadCloser, error)

// relayAnswer is the answer of one request sent through the gateway, read
// whole. A status the provider answered with is returned with the answer; what
// did not go through is the error.
func relayAnswer(ctx context.Context, send relaySend, method, path, contentType string, body []byte) (int, []byte, error) {
	header := http.Header{}
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	status, _, reader, err := send(ctx, method, path, header, body)
	if err != nil {
		return 0, nil, err
	}
	defer reader.Close()
	answer, err := io.ReadAll(io.LimitReader(reader, relayAnswerBytes+1))
	if err != nil {
		return 0, nil, fmt.Errorf("read the provider's answer: %w", err)
	}
	if len(answer) > relayAnswerBytes {
		return 0, nil, fmt.Errorf("the provider's answer exceeds %d bytes", relayAnswerBytes)
	}
	return status, answer, nil
}

// providerErrorText is an answer that is not the one asked for, as a provider's
// driver says it: quoted, and an HTML page in its place named for what it is.
func providerErrorText(answer []byte) string {
	if text := strings.TrimSpace(string(answer)); text != "" {
		return text
	}
	return "no body"
}

// relayTransport is how a parser that runs as a service makes its requests
// through the gateway: each of them to the instance behind the model, with the
// path the parser names and nothing of the instance's address or credential.
// The form the parser writes may carry protocol.RelayCredential where the
// service reads its key; the gateway puts the instance's in its place. The
// request by which the parser asks for the result of the document it gave the
// service is a poll of the request that gave it, and is not counted as a call.
func relayTransport(driver *client.Driver) parser.Transport {
	return func(ctx context.Context, method, path, contentType string, body []byte) (int, io.ReadCloser, error) {
		header := http.Header{}
		if contentType != "" {
			header.Set("Content-Type", contentType)
		}
		send := driver.Relay
		if protocol.RelayPollRoute(driver.Name(), method, path) {
			send = driver.RelayPoll
		}
		status, _, answer, err := send(ctx, method, path, header, body)
		return status, answer, err
	}
}
