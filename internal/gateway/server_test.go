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
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
)

// endless is a body that never ends, so the only thing that stops reading it
// is the bound.
type endless struct{}

func (endless) Read(into []byte) (int, error) {
	clear(into)
	return len(into), nil
}

func TestReadBodyStopsAtTheBound(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/v1/call/ocr", endless{})
	body, failure := readBody(httptest.NewRecorder(), request)
	if failure == nil || failure.Code != protocol.CodeBadRequest || body != nil {
		t.Fatalf("a request past the bound = (%d bytes, %+v), want a bad request and no body", len(body), failure)
	}
	for _, part := range []string{"larger than", "67108864 bytes"} {
		if !strings.Contains(failure.Message, part) {
			t.Errorf("the refusal %q does not say %q", failure.Message, part)
		}
	}

	// A request inside the bound is read whole.
	request = httptest.NewRequest(http.MethodPost, "/v1/resolve", strings.NewReader(`{"target":{"ref":""}}`))
	if body, failure = readBody(httptest.NewRecorder(), request); failure != nil || string(body) != `{"target":{"ref":""}}` {
		t.Errorf("a request inside the bound = (%s, %+v), want it read whole", body, failure)
	}
}

func TestRunRefusesToOpenWithoutAToken(t *testing.T) {
	// An empty token is no token: every request would have to be answered
	// with the one refusal, so the gateway does not listen at all.
	err := Run(t.Context(), &Service{}, "127.0.0.1:0", "", nil)
	if err != ErrNoToken {
		t.Fatalf("Run without a token = %v, want ErrNoToken", err)
	}
}

func TestAuditStatus(t *testing.T) {
	// The audit record keeps the status of a call the way it keeps the status
	// of a request.
	for _, tc := range []struct {
		name    string
		failure error
		want    int
	}{
		{name: "a call the model answered", want: http.StatusOK},
		{name: "a provider that answered with a status", failure: &models.APIStatusError{Status: http.StatusTooManyRequests, Body: "slow down"}, want: http.StatusTooManyRequests},
		{name: "a provider that answered with a status, wrapped", failure: fmt.Errorf("call the model: %w", &models.APIStatusError{Status: http.StatusBadRequest}), want: http.StatusBadRequest},
		{name: "a provider that could not be reached", failure: errors.New("dial tcp: connection refused"), want: http.StatusBadGateway},
	} {
		if got := auditStatus(tc.failure); got != tc.want {
			t.Errorf("%s: the audit status = %d, want %d", tc.name, got, tc.want)
		}
	}
	// A call a caller made itself and reports as failed, without the
	// provider's status, is kept as a failed call.
	if auditStatus(errCallFailed) != http.StatusBadGateway {
		t.Errorf("a call reported failed has the audit status %d, want %d", auditStatus(errCallFailed), http.StatusBadGateway)
	}
}
