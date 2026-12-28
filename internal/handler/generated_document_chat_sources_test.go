package handler

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"hanhai-mingwei/internal/service"
)

func TestChatWordVerifiedSources(t *testing.T) {
	chunks := []service.FormattedChunk{
		{DocumentID: "doc-a", DocumentName: "untrusted old title", Content: "private snippet"},
		{DocumentID: "doc-b"},
		{DocumentID: "doc-a"},
	}
	called := 0
	names := func(_ context.Context, ids []string) (map[string]string, error) {
		called++
		if !reflect.DeepEqual(ids, []string{"doc-a", "doc-b"}) {
			t.Fatalf("wrong documents: %v", ids)
		}
		return map[string]string{"doc-a": "Canonical report", "doc-b": "Current table"}, nil
	}
	out, err := verifiedChatWordSources(t.Context(), "Numbers [ID:1] from [ID:0] and [ID:2]; [1] stays.", chunks, names)
	if err != nil || called != 1 {
		t.Fatalf("got %v, authority calls %d", err, called)
	}
	want := "Numbers [Source 1] from [Source 2] and [Source 2]; [1] stays.\n\n资料来源 / Sources:\n[Source 1] Current table\n[Source 2] Canonical report\n"
	if out != want || strings.Contains(out, "private snippet") || strings.Contains(out, "untrusted") {
		t.Fatalf("result %q", out)
	}
}

func TestChatWordSourcesFailClosed(t *testing.T) {
	chunks := []service.FormattedChunk{{DocumentID: "doc-a"}}
	resolve := func(context.Context, []string) (map[string]string, error) {
		return map[string]string{"doc-a": "A"}, nil
	}
	deny := func(context.Context, []string) (map[string]string, error) { return nil, errors.New("private denied") }
	for _, tt := range []struct {
		answer string
		source chatWordNameResolver
	}{
		{"Revoked even without a marker", deny}, {"bad [ID:999]", resolve}, {"malformed [ID:foo]", resolve},
		{"no canonical document [ID:0]", func(context.Context, []string) (map[string]string, error) { return nil, nil }},
	} {
		if out, err := verifiedChatWordSources(t.Context(), tt.answer, chunks, tt.source); out != "" || !errors.Is(err, errChatWordSources) {
			t.Fatalf("accepted invalid source: %q %v", out, err)
		}
	}
	if out, err := verifiedChatWordSources(t.Context(), "Plain [1] and no source", nil, nil); out != "Plain [1] and no source" || err != nil {
		t.Fatalf("unexpected reference for ordinary text %q, %v", out, err)
	}
}

func TestChatWordReferenceShape(t *testing.T) {
	req := chatWordRequest{MessageID: "m"}
	for _, tc := range []struct {
		name     string
		value    any
		valid    bool
		expected int
	}{
		{"none", nil, true, 0},
		{"empty", map[string]any{"chunks": []any{}}, true, 0},
		{"valid", map[string]any{"chunks": []any{map[string]any{"doc_id": "doc-a"}}}, true, 1},
		{"wrong envelope", "not a map", false, 0},
		{"wrong chunks", map[string]any{"chunks": "not an array"}, false, 0},
		{"missing chunk fields", map[string]any{"chunks": []any{map[string]any{"id": "doc-a"}}}, false, 0},
		{"missing chunks with sources", map[string]any{"doc_aggs": []any{"doc-a"}}, false, 0},
		{"empty chunks with sources", map[string]any{"chunks": []any{}, "doc_aggs": []any{"doc-a"}}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &service.ChatSessionPayload{Messages: []map[string]any{{"id": "m", "role": "assistant", "reference": tc.value}}}
			items, err := chatWordReferences(req, p)
			if (err == nil) != tc.valid || len(items) != tc.expected {
				t.Fatalf("refs %v, err %v", items, err)
			}
		})
	}
}
