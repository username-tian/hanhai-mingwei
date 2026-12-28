package admin

import (
	"hanhai-mingwei/internal/audit"
	"strings"
	"testing"
)

func TestAuditSummaryDropsFailureText(t *testing.T) {
	e := audit.Event{Category: audit.CategoryModel, Error: "sample-private", Detail: audit.DetailOf(map[string]any{"error": "sample-private", "answer": "sample-private", "total_tokens": 42})}
	s := summarizeEvent(e)
	if s.Error != "model_call_failed" || strings.Contains(string(s.Detail), "sample-private") || !strings.Contains(string(s.Detail), "42") || e.Error != "sample-private" {
		t.Fatal("invalid model projection")
	}
	e.Category = ""
	if strings.Contains(string(summarizeEvent(e).Detail), "42") {
		t.Fatal("non-model detail exposed")
	}
}
