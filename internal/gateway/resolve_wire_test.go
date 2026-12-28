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

package gateway_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// What the main service's model factory needs of the resolve route, and of the
// provider route, over the wire.

func TestWireResolvePurposes(t *testing.T) {
	w := newWire(t)
	caller := protocol.Caller{UserID: wireUser, TenantID: wireTeam}

	// A read says what a model is and builds no driver. model-listed is for
	// the users on its allow list, which user-wire is not on, and is still
	// theirs to read.
	status, _, body := w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{
		Caller: caller, Target: protocol.RefTarget("model-listed", ""), Purpose: protocol.ForRead,
	})
	if status != http.StatusOK || !strings.Contains(body, `"model_id":"model-listed"`) || !strings.Contains(body, `"driver_name":""`) {
		t.Fatalf("a read of model-listed is %d %s, want the model and no driver", status, body)
	}

	// An endpoint that cannot be served stops a call, and not a read.
	instance := w.db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-compat")
	if err := instance.Update("extra", "invalid JSON").Error; err != nil {
		t.Fatalf("break the instance endpoint: %v", err)
	}
	status, _, body = w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{
		Caller: caller, Target: protocol.RefTarget("model-chat", ""), Purpose: protocol.ForRead,
	})
	if status != http.StatusOK || !strings.Contains(body, `"model_id":"model-chat"`) {
		t.Fatalf("a read of a model whose endpoint cannot be served is %d %s, want the model", status, body)
	}
	if status, _, body = w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{
		Caller: caller, Target: protocol.RefTarget("model-chat", ""),
	}); status == http.StatusOK {
		t.Errorf("a call resolved a model whose endpoint cannot be served: %s", body)
	}
	if err := instance.Update("extra", `{"base_url":"`+w.endpoint+`"}`).Error; err != nil {
		t.Fatalf("restore the instance endpoint: %v", err)
	}

	// A default is the caller's default reference, as their settings spell it,
	// and nothing more: the model it names is not looked at.
	askDefault := func() (int, *protocol.Error, string) {
		status, _, body := w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{
			Caller: caller, Target: protocol.Target{Type: protocol.TypeChat}, Purpose: protocol.ForDefault,
		})
		return status, failure(t, body), body
	}
	status, answered, body := askDefault()
	if status != http.StatusNotFound || answered.Code != protocol.CodeNotFound || !slices.Contains(answered.Detail.Causes, protocol.CauseNoDefaultModel) {
		t.Fatalf("a default that is not set is %d %s, want 404 that names the cause", status, body)
	}
	if err := w.db.Model(&entity.UserTenant{}).Where("id = ?", "ut-user").Update("llm_id", "model-listed").Error; err != nil {
		t.Fatalf("set the user's default chat model: %v", err)
	}
	status, _, body = askDefault()
	if status != http.StatusOK {
		t.Fatalf("the user's default is %d %s, want 200", status, body)
	}
	var answer protocol.ResolveResponse
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("the answer %s is not the gateway's: %v", body, err)
	}
	if answer.Ref != "model-listed" || answer.ModelID != "" || answer.Local || answer.Inline {
		t.Fatalf("the default = %+v, want the reference and nothing more", answer)
	}

	// The types of a composite name are every row's that carries the name.
	status, _, body = w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{
		Caller: caller, Target: protocol.RefTarget("mistral-ocr-2501@default@Mistral", ""), Purpose: protocol.ForTypes,
	})
	if err := json.Unmarshal([]byte(body), &answer); err != nil || status != http.StatusOK {
		t.Fatalf("the types of a composite name are %d %s", status, body)
	}
	if answer.Ref != "mistral-ocr-2501@default@Mistral" || !reflect.DeepEqual(answer.Info.ModelTypes, []string{"ocr"}) {
		t.Fatalf("the types = %+v, want the reference and [ocr]", answer)
	}

	// A purpose the gateway does not know is refused, and so is a description
	// that names no model.
	for name, request := range map[string]protocol.ResolveRequest{
		"an unknown purpose":                      {Caller: caller, Target: protocol.RefTarget("model-chat", ""), Purpose: "everything"},
		"types of no model":                       {Caller: caller, Target: protocol.Target{Type: protocol.TypeChat}, Purpose: protocol.ForTypes},
		"a default that names a model":            {Caller: caller, Target: protocol.RefTarget("model-chat", protocol.TypeChat), Purpose: protocol.ForDefault},
		"a default read from a caller of no team": {Caller: protocol.Caller{UserID: wireUser}, Target: protocol.Target{Type: protocol.TypeChat}, Purpose: protocol.ForDefault},
	} {
		if status, _, body := w.post(t, wireToken, "/v1/resolve", request); status != http.StatusBadRequest || failure(t, body).Code != protocol.CodeBadRequest {
			t.Errorf("%s is %d %s, want 400 bad_request", name, status, body)
		}
	}
}

// A dataset published to other teams is queried with the model it was built
// with. The service asks for it as the team that owns its configuration, with
// no caller at all: access to the dataset was settled before it asked.
func TestWireOwningTeamNeedsNoCaller(t *testing.T) {
	w := newWire(t)
	target := protocol.OwningTeamTarget("model-embed", protocol.TypeEmbedding)

	resolved, err := w.client.Resolve(t.Context(), modelconfig.Caller{}, target)
	if err != nil || resolved.Info.ID != "model-embed" {
		t.Fatalf("resolve a model as its owning team with no caller = (%+v, %v)", resolved, err)
	}
	embedder := w.client.NewDriver(modelconfig.Caller{}, target, resolved)
	vectors, err := embedder.Embed(t.Context(), nil,
		models.EmbedRequest{Texts: []string{"first", "second"}}, nil, &models.EmbeddingConfig{Dimension: 3}, nil)
	if err != nil || len(vectors) != 2 {
		t.Fatalf("embed as the owning team = (%+v, %v), want two vectors", vectors, err)
	}
	// The call is the owning team's, by no user: that is how it is counted.
	want := entity.ModelUsage{
		TenantID: wireTeam, UserID: "", ModelID: "model-embed", ModelName: "vendor-embed",
		ProviderName: "OpenAI-API-Compatible", ModelType: "embed", Succeeded: true, Calls: 1, PromptTokens: 4, TotalTokens: 4,
	}
	if rows := w.usageRows(t); len(rows) != 1 || !reflect.DeepEqual(counted(rows[0]), want) {
		t.Fatalf("the usage rows = %+v, want the owning team's call by no user", rows)
	}

	// A model is had as its owning team's for calls of one type: asked for as
	// what it is not, it is not found.
	wrong := protocol.OwningTeamTarget("model-embed", protocol.TypeChat)
	if _, err := w.client.Resolve(t.Context(), modelconfig.Caller{}, wrong); !errors.Is(err, gateway.ErrModelNotFound) {
		t.Errorf("an embedding model as the owning team's chat model got %v, want ErrModelNotFound", err)
	}
	// The reference has to name a saved model.
	status, _, body := w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{Target: protocol.Target{OwningTeam: true, Type: protocol.TypeEmbedding}})
	if status != http.StatusBadRequest || failure(t, body).Code != protocol.CodeBadRequest {
		t.Errorf("an owning-team target that names no model is %d %s, want 400", status, body)
	}
}

// A refusal names what it wraps, so that a caller which branches on the
// resolver's or the permission checker's own errors still can.
func TestWireRefusalNamesItsCauses(t *testing.T) {
	w := newWire(t)

	outsider := protocol.Caller{UserID: "outsider", TenantID: wireTeam}
	status, _, body := w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{Caller: outsider, Target: protocol.RefTarget("model-chat", "")})
	if answered := failure(t, body); status != http.StatusForbidden || answered.Code != protocol.CodeNotAllowed ||
		!slices.Contains(answered.Detail.Causes, protocol.CauseMembershipNotFound) {
		t.Fatalf("a user outside the team is %d %s, want 403 that names the missing membership", status, body)
	}
	_, err := w.client.Resolve(t.Context(), modelconfig.Caller(outsider), protocol.RefTarget("model-chat", ""))
	if !errors.Is(err, gateway.ErrModelNotAllowed) || !errors.Is(err, permission.ErrMembershipNotFound) || !errors.Is(err, modelconfig.ErrConfigUnavailable) {
		t.Errorf("a user outside the team got %v, want ErrModelNotAllowed that is also the resolver's and the checker's own", err)
	}

	caller := protocol.Caller{UserID: wireUser, TenantID: wireTeam}
	// A reference that names no saved model and is no composite name is the
	// resolver's own failure.
	status, _, body = w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{Caller: caller, Target: protocol.RefTarget("model-nope", "")})
	if answered := failure(t, body); status != http.StatusNotFound || answered.Code != protocol.CodeNotFound ||
		!slices.Contains(answered.Detail.Causes, protocol.CauseConfigUnavailable) {
		t.Fatalf("a reference that names no model is %d %s, want 404 that names the resolver's failure", status, body)
	}
	_, err = w.client.Resolve(t.Context(), w.as(wireUser), protocol.RefTarget("model-nope", ""))
	if !errors.Is(err, gateway.ErrModelNotFound) || !errors.Is(err, modelconfig.ErrConfigUnavailable) {
		t.Errorf("a reference that names no model got %v, want ErrModelNotFound that is also the resolver's own", err)
	}

	// A composite name whose provider the team does not have is the store's:
	// the lookup that found nothing is kept as a cause.
	unknown := protocol.RefTarget("vendor-chat@default@NoSuchProvider", "")
	status, _, body = w.post(t, wireToken, "/v1/resolve", protocol.ResolveRequest{Caller: caller, Target: unknown})
	if answered := failure(t, body); status != http.StatusNotFound || answered.Code != protocol.CodeNotFound ||
		!slices.Contains(answered.Detail.Causes, protocol.CauseConfigUnavailable) || !slices.Contains(answered.Detail.Causes, protocol.CauseRecordNotFound) {
		t.Fatalf("a composite name whose provider is not saved is %d %s, want 404 that names the lookup failure", status, body)
	}
	_, err = w.client.Resolve(t.Context(), w.as(wireUser), unknown)
	if !errors.Is(err, gateway.ErrModelNotFound) || !errors.Is(err, modelconfig.ErrConfigUnavailable) || !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a composite name whose provider is not saved got %v, want ErrModelNotFound that is also the resolver's and the store's own", err)
	}

	if rows := w.usageRows(t); len(rows) != 0 {
		t.Errorf("refused requests were counted: %+v", rows)
	}
}

// The verifications the provider's form makes, and a provider's own operation
// that names no model, run against the endpoint the target carries.
func TestWireVerifications(t *testing.T) {
	w := newWire(t)
	probe := gatewaytest.NewVendor(t)
	compatible := protocol.InlineProvider(protocol.Inline{Provider: "OpenAI-API-Compatible", ModelName: "vendor-chat", BaseURL: probe.URL(), APIKey: "a-typed-in-key"})
	openai := protocol.InlineProvider(protocol.Inline{Provider: "OpenAI", ModelName: "vendor-asr", BaseURL: probe.URL(), APIKey: "a-typed-in-key"})
	mistral := protocol.InlineProvider(protocol.Inline{Provider: "Mistral", ModelName: "mistral-ocr-2501", BaseURL: probe.URL(), APIKey: "a-typed-in-key"})
	ctx := t.Context()

	for _, step := range []struct {
		name   string
		verify func() error
	}{
		{"a completion", func() error { return w.client.VerifyChat(ctx, compatible) }},
		{"an embedding", func() error { return w.client.VerifyEmbedding(ctx, compatible.OfModel("vendor-embed")) }},
		{"a rerank", func() error { return w.client.VerifyRerank(ctx, compatible.OfModel("vendor-rerank")) }},
		// A verification chooses no voice. The compatible driver speaks with one
		// of its own; OpenAI's refuses before anything is sent, as it does for a
		// call site that names none.
		{"a speech synthesis", func() error { return w.client.VerifySpeech(ctx, compatible.OfModel("vendor-tts")) }},
		{"a transcription", func() error { return w.client.VerifyASR(ctx, openai) }},
		{"a document reading", func() error { return w.client.VerifyOCR(ctx, mistral) }},
	} {
		if err := step.verify(); err != nil {
			t.Errorf("%s did not verify the model: %v", step.name, err)
		}
	}
	if want := []string{
		"POST /chat/completions", "POST /embeddings", "POST /rerank",
		"POST /audio/speech", "POST /audio/transcriptions", "POST /v1/ocr",
	}; !reflect.DeepEqual(probe.Paths(), want) {
		t.Errorf("the endpoint was asked for %v, want %v", probe.Paths(), want)
	}
	for _, authorization := range probe.Authorizations() {
		if authorization != "Bearer a-typed-in-key" {
			t.Errorf("the endpoint was asked as %q, want the key that was typed in", authorization)
		}
	}

	// A provider's own operation names no model. A verification has to.
	if listed, err := w.client.ListModels(ctx, protocol.InlineProvider(protocol.Inline{Provider: "OpenAI-API-Compatible", BaseURL: probe.URL()})); err != nil || len(listed) != 1 {
		t.Errorf("a provider's models with no model named = (%+v, %v), want the endpoint's", listed, err)
	}
	if err := w.client.VerifyChat(ctx, protocol.InlineProvider(protocol.Inline{Provider: "OpenAI-API-Compatible", BaseURL: probe.URL()})); client.AsError(err) == nil || client.AsError(err).Code != protocol.CodeBadRequest {
		t.Errorf("a verification that names no model got %v, want a bad request", err)
	}

	// A verification that fails ends with the provider's own error, and keeps
	// the status, as a failed call does.
	down := protocol.InlineProvider(protocol.Inline{Provider: "OpenAI-API-Compatible", ModelName: "vendor-down", BaseURL: w.endpoint})
	err := w.client.VerifyChat(ctx, down)
	if refused := client.AsError(err); refused == nil || refused.Code != protocol.CodeProviderError || !strings.Contains(refused.Message, "the vendor is down for maintenance") {
		t.Errorf("a verification the provider failed = %v, want the provider's own message", err)
	}
	var status *models.APIStatusError
	if !errors.As(err, &status) || status.Status != http.StatusServiceUnavailable {
		t.Errorf("the failed verification carries no provider status, want 503: %v", err)
	}

	// A saved instance is verified with what it saved.
	if err := w.client.VerifyASR(ctx, protocol.SavedProvider(protocol.Saved{InstanceID: "instance-openai", ModelName: "vendor-asr"})); err != nil {
		t.Errorf("a verification of a saved instance: %v", err)
	}

	// None of it is a call: nothing is counted.
	if rows := w.usageRows(t); len(rows) != 0 {
		t.Errorf("verifications were counted as calls: %+v", rows)
	}
}
