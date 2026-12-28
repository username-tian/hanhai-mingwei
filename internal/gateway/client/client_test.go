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
	"net/http"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

var caller = modelconfig.Caller{UserID: "user-1", TenantID: "team-1"}

var target = protocol.RefTarget("model-1", "")

// nowhere is an address nothing listens on.
const nowhere = "http://127.0.0.1:1"

func TestErrorMatchesTheGatewaySentinelsByCode(t *testing.T) {
	sentinels := []error{gateway.ErrModelNotFound, gateway.ErrModelNotAllowed, gateway.ErrQuotaExceeded, gateway.ErrGatewayUnavailable}
	for _, tc := range []struct {
		code     protocol.Code
		sentinel error
	}{
		{protocol.CodeNotFound, gateway.ErrModelNotFound},
		{protocol.CodeNotAllowed, gateway.ErrModelNotAllowed},
		{protocol.CodeQuotaExceeded, gateway.ErrQuotaExceeded},
		{protocol.CodeUnavailable, gateway.ErrGatewayUnavailable},
		// A gateway that refuses this process's token leaves it as without
		// a gateway as one that cannot be reached.
		{protocol.CodeUnauthorized, gateway.ErrGatewayUnavailable},
	} {
		err := error(&Error{Code: tc.code})
		if !errors.Is(err, tc.sentinel) {
			t.Errorf("an error of the code %s does not match its sentinel", tc.code)
		}
		for _, other := range sentinels {
			if other != tc.sentinel && errors.Is(err, other) {
				t.Errorf("an error of the code %s matches %v", tc.code, other)
			}
		}
	}
	// A request the gateway refused as unmakeable is the caller's own doing
	// and is no sentinel, nor is a provider's failure.
	for _, code := range []protocol.Code{protocol.CodeBadRequest, protocol.CodeProviderError} {
		for _, sentinel := range sentinels {
			if errors.Is(error(&Error{Code: code}), sentinel) {
				t.Errorf("an error of the code %s matches %v", code, sentinel)
			}
		}
	}
}

func TestProviderFailureKeepsItsStatus(t *testing.T) {
	// What the gateway answers for a provider that refused the payload.
	err := answered(&protocol.Error{
		Code: protocol.CodeProviderError, Message: "API request failed with status 400: too long",
		Detail: protocol.ErrorDetail{Status: http.StatusBadRequest, Body: "too long"},
	})
	var status *models.APIStatusError
	if !errors.As(err, &status) || status.Status != http.StatusBadRequest || status.Body != "too long" {
		t.Fatalf("the failure does not carry the provider's status and body: %v", err)
	}
	if !models.IsRequestRejected(err) {
		t.Error("a payload the provider refused was not reported as a rejected request")
	}
	// The message is the gateway's, where it said more than the status.
	if err.Error() != "API request failed with status 400: too long" {
		t.Errorf("the failure reads %q", err.Error())
	}
	// A provider that was reached and failed without an HTTP status has no
	// status to act on.
	err = answered(&protocol.Error{Code: protocol.CodeProviderError, Message: "the endpoint closed the connection"})
	if errors.As(err, &status) {
		t.Errorf("a failure without a status carries %v", status)
	}
	if errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Error("a provider's failure was taken for a gateway that cannot be reached")
	}
}

func TestQuotaRefusalCarriesTheLimit(t *testing.T) {
	detail := &protocol.Quota{Scope: "team", TenantID: "team-1", Period: "day", Metric: "tokens", Used: 100, Limit: 100}
	err := answered(&protocol.Error{Code: protocol.CodeQuotaExceeded, Message: "the day tokens quota for team team-1 is exceeded", Detail: protocol.ErrorDetail{Quota: detail}})
	if !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("a quota refusal = %v, want ErrQuotaExceeded", err)
	}
	failure := AsError(err)
	if failure == nil || failure.Quota == nil || *failure.Quota != (gateway.QuotaExceeded{
		Scope: "team", TenantID: "team-1", Period: "day", Metric: "tokens", Used: 100, Limit: 100,
	}) {
		t.Errorf("the refusal = %+v, want the limit it names", failure)
	}
	if AsError(errors.New("not the gateway's")) != nil {
		t.Error("another error was read as the client's")
	}
}

func TestDefaultClientFollowsConfigure(t *testing.T) {
	// A process that was told nothing about the gateway has none, and every
	// call says so rather than reaching for a provider.
	_, err := Default().Resolve(t.Context(), caller, target)
	if !errors.Is(err, gateway.ErrGatewayUnavailable) || !strings.Contains(err.Error(), "not told where the model gateway listens") {
		t.Fatalf("a client that was not configured gave %v, want ErrGatewayUnavailable that says so", err)
	}
	driver := Default().NewDriver(caller, target, nil)
	if _, err := driver.ChatWithMessages(t.Context(), "model-1", nil, nil, nil, nil); !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a driver of a client that was not configured gave %v, want ErrGatewayUnavailable", err)
	}
	if driver.Name() != "" {
		t.Errorf("a driver built without a resolution is called %q, want no name", driver.Name())
	}

	// Once configured, the default client is the configured one. A gateway
	// that is not there is reported as unreachable, which is another thing
	// than not having been configured.
	Configure(nowhere, "token")
	if Default() == nil || Default().baseURL != nowhere {
		t.Fatal("Configure did not set the default client")
	}
	_, err = Default().Resolve(t.Context(), caller, target)
	if !errors.Is(err, gateway.ErrGatewayUnavailable) || strings.Contains(err.Error(), "not told where") {
		t.Errorf("a gateway that is not there gave %v, want ErrGatewayUnavailable", err)
	}

	// A caller that gave up waiting gets its own cancellation back, so it
	// can tell stopping from failing.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = New(Options{BaseURL: nowhere, Token: "token"}).Resolve(ctx, caller, target)
	if !errors.Is(err, context.Canceled) || errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a cancelled call gave %v, want the cancellation and not ErrGatewayUnavailable", err)
	}
}

func TestNewDriverIsItsCallers(t *testing.T) {
	configured := New(Options{BaseURL: nowhere, Token: "token"})
	resolved := &Resolution{Info: &models.ModelInfo{ID: "model-1", Name: "gpt-test"}, DriverName: "openai"}
	driver := configured.NewDriver(caller, target, resolved)
	if driver.client != configured || driver.caller != caller || driver.target.Ref != target.Ref || driver.Resolution() != resolved {
		t.Errorf("the driver = %+v, want one of the client, the caller, the target and the resolution", driver)
	}
	if driver.Name() != "openai" {
		t.Errorf("the driver is called %q, want what the gateway reported", driver.Name())
	}
	// A model built for a call is its own driver, with everything the first
	// one was built with.
	built, ok := driver.NewInstance(map[string]string{"default": "http://ignored"}).(*Driver)
	if !ok || built == driver || built.client != driver.client || built.caller != driver.caller || built.Name() != driver.Name() {
		t.Errorf("a model built for a call = %v, want its own copy of the driver", built)
	}
	// The provider's operations need a model given inline: a saved model's
	// credential is not handed out for the asking.
	if err := driver.CheckConnection(t.Context(), &models.APIConfig{}); AsError(err) == nil || AsError(err).Code != protocol.CodeBadRequest {
		t.Errorf("a saved model's connection check gave %v, want a bad request", err)
	}
}
