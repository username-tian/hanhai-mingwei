//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package component

import (
	"context"
	"strings"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/tokenizer"
)

// directTestChat captures what the chat invoker received, so the tests can
// prove tenant/model/params were resolved from the explicit request and NOT
// from a CanvasState attached to the context.
type directTestChat struct {
	contents []string
	models   []string
}

func (d *directTestChat) Chat(_ context.Context, req extractorChatRequest) (*extractorChatResponse, error) {
	if req.Model != nil {
		d.models = append(d.models, req.Model.modelName)
	}
	if len(req.Messages) > 0 {
		last := req.Messages[len(req.Messages)-1].Content
		d.contents = append(d.contents, last)
	}
	return &extractorChatResponse{Content: "direct-keyword"}, nil
}

// withDirectTestChat installs the capturing chat for the test.
func withDirectTestChat(t *testing.T) *directTestChat {
	t.Helper()
	chat := &directTestChat{}
	SetExtractorChatInvoker(chat)
	t.Cleanup(func() { SetExtractorChatInvoker(nil) })
	return chat
}

// directChatBench is a team behind the model gateway that saved the chat model
// id, which its provider serves as name.
func directChatBench(t *testing.T, id, name string) *bench {
	t.Helper()
	b := newBench(t)
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"}, benchModel{id: id, name: name})
	return b
}

// TestRunPostChunkDirect_ExtractorUsesExplicitParams is the adversarial test
// for B1: the Extractor must resolve its chat model for the tenant the request
// names, with NO CanvasState in the context. A wrong implementation that reads
// no tenant from the request would have no team to resolve in, and never
// reach the chat invoker — this test would fail.
func TestRunPostChunkDirect_ExtractorUsesExplicitParams(t *testing.T) {
	chat := withDirectTestChat(t)
	b := directChatBench(t, "explicit-llm", "explicit-model")

	ctx := context.Background() // deliberately NO CanvasState
	chunks := []map[string]any{{"id": "c1", "text": "the chunk body"}}
	out, err := RunPostChunkDirect(ctx, PostChunkDirectRequest{
		DB:       b.db,
		TenantID: benchTenant,
		LLMID:    "explicit-llm",
		Lang:     "English",
		ExtractorParams: map[string]any{
			"keywords": map[string]any{"top_n": 3, "enabled": true},
		},
		Chunks: chunks,
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) == 0 {
		t.Fatal("chat invoker never called — Extractor did not resolve from explicit params")
	}
	if chat.models[0] != "explicit-model" {
		t.Fatalf("chat model = %q, want explicit-model", chat.models[0])
	}
	// The model is the request's tenant's, asked of the gateway by the ID the
	// request names.
	askedToRead(t, b, "/v1/resolve", "explicit-llm")
	got, ok := out["chunks"].([]map[string]any)
	if !ok || len(got) != 1 {
		t.Fatalf("chunks = %T %v, want 1 chunk", out["chunks"], out["chunks"])
	}
	kwds, ok := got[0]["important_kwd"].([]string)
	if !ok || len(kwds) == 0 {
		t.Fatalf("important_kwd = %T %v, want extracted keywords", got[0]["important_kwd"], got[0]["important_kwd"])
	}
}

// TestRunPostChunkDirect_NoExtractorParam_SkipsLLM is the adversarial fixture
// for "no progress/warmup + no extractor when disabled": with no keyword/question
// config, the chat invoker must not be called at all.
func TestRunPostChunkDirect_NoExtractorParam_SkipsLLM(t *testing.T) {
	chat := withDirectTestChat(t)
	b := newBench(t)

	_, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		DB:              b.db,
		TenantID:        benchTenant,
		LLMID:           "explicit-llm",
		Lang:            "English",
		ExtractorParams: map[string]any{}, // all extraction disabled
		Chunks:          []map[string]any{{"id": "c1", "text": "body"}},
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) != 0 {
		t.Fatalf("chat called %d times with no extraction enabled", len(chat.models))
	}
}

// TestRunPostChunkDirect_EmptyChunks verifies the empty-input corner case:
// no model resolution, no chat, empty chunks returned.
func TestRunPostChunkDirect_EmptyChunks(t *testing.T) {
	chat := withDirectTestChat(t)
	b := newBench(t)

	out, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		TenantID: benchTenant, LLMID: "explicit-llm", Lang: "English",
		ExtractorParams: map[string]any{"keywords": map[string]any{"enabled": true, "top_n": 3}},
		Chunks:          nil,
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) != 0 {
		t.Fatalf("chat called %d times with no chunks", len(chat.models))
	}
	if got, ok := out["chunks"].([]map[string]any); !ok || len(got) != 0 {
		t.Fatalf("chunks = %T %v, want empty", out["chunks"], out["chunks"])
	}
	if asks := b.asked(); len(asks) != 0 {
		t.Fatalf("the gateway was asked %+v, want nothing for no chunks", asks)
	}
}

// TestRunPostChunkDirect_SummaryEnablesQuestions verifies the coupled-field
// case: enabling summary+questions makes two distinct LLM calls, both using the
// explicit model — the extractor chain runs in full without Invoke.
func TestRunPostChunkDirect_SummaryEnablesQuestions(t *testing.T) {
	chat := withDirectTestChat(t)
	b := directChatBench(t, "explicit-llm", "explicit-model")

	_, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		DB:       b.db,
		TenantID: benchTenant, LLMID: "explicit-llm", Lang: "English",
		ExtractorParams: map[string]any{
			"questions": map[string]any{"enabled": true, "top_n": 2},
			"summary":   map[string]any{"enabled": true},
		},
		Chunks: []map[string]any{{"id": "c1", "text": strings.Repeat("body ", 20)}},
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) < 2 {
		t.Fatalf("chat calls = %d, want >=2 (questions + summary), got prompts=%v", len(chat.models), chat.contents)
	}
}

// TestRunPostChunkDirect_ResolvesModelFromDB: the Extractor resolves the model
// the request names by its ID to the team's saved model, with nothing stubbed.
func TestRunPostChunkDirect_ResolvesModelFromDB(t *testing.T) {
	chat := withDirectTestChat(t)
	b := directChatBench(t, "model-1", "gpt-4o")

	_, err := RunPostChunkDirect(context.Background(), PostChunkDirectRequest{
		DB:       b.db,
		TenantID: benchTenant,
		LLMID:    "model-1", // a saved model's ID
		Lang:     "English",
		ExtractorParams: map[string]any{
			"keywords": map[string]any{"enabled": true, "top_n": 3},
		},
		Chunks: []map[string]any{{"id": "c1", "text": "chunk body"}},
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	if len(chat.models) == 0 {
		t.Fatal("chat invoker never called — model was not resolved")
	}
	if chat.models[0] != "gpt-4o" {
		t.Fatalf("resolved model = %q, want gpt-4o (the saved model's name)", chat.models[0])
	}
	askedToRead(t, b, "/v1/resolve", "model-1")
}

// TestRunPostChunkDirect_RunsTagsPhase pins finding #2: the direct executor
// must run the SAME Extractor as the ingestion canvas, including the Tags
// phase that the hand-rolled phase list omitted. With a tag source that
// deterministically matches the chunk text, tag_feas must be produced.
func TestRunPostChunkDirect_RunsTagsPhase(t *testing.T) {
	tokenizer.SetEngineType("infinity")
	t.Cleanup(func() { tokenizer.SetEngineType("") })

	db := withFileComponentTestDB(t)
	ms := withMemoryStorage(t)
	pushExtractorTagChatStub(t, nil)
	// The team's chat model is what a chunk the tag source does not match is
	// tagged with.
	b := newBench(t)
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"}, benchModel{id: "chat", name: "vendor-chat"})

	const (
		fileID   = "tag-file-direct"
		bucket   = "kb-tags"
		location = "tags/tags.csv"
	)
	tenantID := benchTenant
	csv := []byte("\"retrieval augmented generation vector search database\",\"RAG,Search\"\n")
	loc := location
	if err := db.Create(&entity.File{
		ID: fileID, ParentID: bucket, TenantID: tenantID, CreatedBy: tenantID,
		Name: "tags.csv", Type: "doc", Location: &loc,
	}).Error; err != nil {
		t.Fatalf("seed file row: %v", err)
	}
	if err := ms.Put(t.Context(), bucket, location, csv); err != nil {
		t.Fatalf("seed storage: %v", err)
	}

	chunks := []map[string]any{{
		"id":   "c1",
		"text": "retrieval augmented generation system with vector search database",
	}}
	out, err := RunPostChunkDirect(t.Context(), PostChunkDirectRequest{
		DB:       db,
		TenantID: tenantID,
		LLMID:    "chat",
		Lang:     "English",
		ExtractorParams: map[string]any{
			"tags": map[string]any{
				"enabled":     true,
				"top_n":       3,
				"tag_file_id": fileID,
			},
		},
		Chunks: chunks,
	})
	if err != nil {
		t.Fatalf("RunPostChunkDirect: %v", err)
	}
	got, ok := out["chunks"].([]map[string]any)
	if !ok || len(got) != 1 {
		t.Fatalf("chunks = %T %v, want 1 chunk", out["chunks"], out["chunks"])
	}
	feas, ok := got[0][common.TAG_FLD].(OrderedTagWeights)
	if !ok || len(feas) == 0 {
		t.Fatalf("tag_feas = %T %v, want the Tags phase to populate it", got[0][common.TAG_FLD], got[0][common.TAG_FLD])
	}
}
