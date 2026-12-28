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

package gatewaytest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
)

// Refusing points this process's model gateway client at a gateway that
// answers every request with answer: a refusal on the gateway's wire, as the
// client reads it. It is for a test of what the main service does with a
// refusal; that the gateway refuses what it should is its own tests' to hold.
// The client is put back when the test ends.
func Refusing(t testing.TB, answer *protocol.Error) *Refusal {
	t.Helper()
	gateway := &Refusal{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		gateway.mu.Lock()
		gateway.requests++
		gateway.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.Code.Status())
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(server.Close)
	client.Configure(server.URL, common.GenerateToken())
	t.Cleanup(client.Reset)
	return gateway
}

// Refusal is a gateway that refuses everything.
type Refusal struct {
	mu       sync.Mutex
	requests int
}

// Requests is how many requests reached the gateway, retries included.
func (g *Refusal) Requests() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.requests
}

// Unreachable points this process's model gateway client at a gateway nobody
// listens on. The client is put back when the test ends.
func Unreachable(t testing.TB) {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client.Configure(server.URL, common.GenerateToken())
	t.Cleanup(client.Reset)
}
