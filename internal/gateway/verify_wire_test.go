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
	"net/http"
	"strings"
	"testing"

	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/gateway/protocol"
)

// A verification is a real test of the model. An endpoint that answers 200
// with nothing usable in the body — no answer, no vector, no score — used to
// verify the model, because only an error counted against it.
func TestWireVerificationFailsWhenTheModelAnswersNothingUsable(t *testing.T) {
	w := newWire(t)
	probe := gatewaytest.NewVendor(t)
	compatible := protocol.InlineProvider(protocol.Inline{
		Provider: "OpenAI-API-Compatible", ModelName: "vendor-model", BaseURL: probe.URL(), APIKey: "a-typed-in-key",
	})
	ctx := t.Context()

	probe.Script(func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			_, _ = w.Write([]byte(`{"id":"chatcmpl-empty","object":"chat.completion","model":"vendor-model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":""}}]}`))
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			_, _ = w.Write([]byte(`{"id":"emb-empty","object":"list","data":[{"index":0,"embedding":[]}]}`))
		case strings.HasSuffix(r.URL.Path, "/rerank"):
			_, _ = w.Write([]byte(`{"id":"rr-empty","results":[]}`))
		default:
			http.NotFound(w, r)
		}
	})
	for _, step := range []struct {
		name   string
		verify func() error
		want   string
	}{
		{"a completion", func() error { return w.client.VerifyChat(ctx, compatible) }, "returned no answer"},
		{"an embedding", func() error { return w.client.VerifyEmbedding(ctx, compatible) }, "returned an empty vector"},
		{"a rerank", func() error { return w.client.VerifyRerank(ctx, compatible) }, "returned no result"},
	} {
		err := step.verify()
		if err == nil || !strings.Contains(err.Error(), step.want) {
			t.Errorf("%s that answers nothing usable = %v, want a failure that says the model %s", step.name, err, step.want)
		}
	}
}
