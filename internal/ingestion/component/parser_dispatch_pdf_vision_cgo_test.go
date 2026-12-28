//go:build cgo

package component

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/parser/parser"
)

func TestDispatch_PDFVisionJSON_RealPDFFixture(t *testing.T) {
	origPromptLoader := pdfVisionPromptLoader
	pdfVisionPromptLoader = func(name string) (string, error) {
		return "Describe page {{ page }}.", nil
	}
	t.Cleanup(func() { pdfVisionPromptLoader = origPromptLoader })

	// The run names the team's saved CustomVLM, which its provider serves as
	// vendor-vision-b. The vendor reads the page prompt off the multimodal
	// payload it is asked with, and answers with a page marker.
	b := newBench(t)
	var callCount atomic.Int32
	b.visionThrough(func(ctx context.Context, messages []modelModule.Message) (*modelModule.ChatResponse, error) {
		callCount.Add(1)
		content, ok := messages[0].Content.([]interface{})
		if !ok || len(content) != 2 {
			t.Errorf("messages[0].Content = %#v, want multimodal payload", messages[0].Content)
			return nil, nil
		}
		promptBlock, ok := content[0].(map[string]any)
		if !ok {
			t.Errorf("prompt block = %T, want map[string]any", content[0])
			return nil, nil
		}
		prompt, _ := promptBlock["text"].(string)
		answer := "Recognized " + prompt + "\n\n--- Page ---"
		return &modelModule.ChatResponse{Answer: &answer}, nil
	})
	b.addModelsUnder("OpenAI-API-Compatible", benchModel{id: "CustomVLM", name: "vendor-vision-b", types: entity.ModelTypeImage2Text})

	path := filepath.Join("..", "..", "..", "test", "benchmark", "test_docs", "Doc1.pdf")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}

	setups := defaultSetups()
	setups["pdf"]["parse_method"] = "CustomVLM"
	c := &ParserComponent{setups: setups}

	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"binary":    data,
		"file_type": "pdf",
		"name":      "Doc1.pdf",
		"tenant_id": benchTenant,
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	file, ok := out["file"].(map[string]any)
	if !ok {
		t.Fatalf("file metadata missing: %T", out["file"])
	}
	pageCount, ok := file["page_count"].(int)
	if !ok || pageCount < 1 {
		t.Fatalf("file.page_count = %#v, want positive int", file["page_count"])
	}
	if got := int(callCount.Load()); got != pageCount {
		t.Fatalf("vision call count = %d, want %d", got, pageCount)
	}
	// Every page was read by the model the run named: the gateway was asked for
	// it as a vision model, and for no other. (The OCR backends are told off
	// the selector first, each by one resolve of it as an OCR model.)
	for _, ask := range b.asked() {
		if ask.Type != entity.ModelTypeImage2Text.String() {
			continue
		}
		if !ask.Named || ask.Ref != "CustomVLM" {
			t.Fatalf("asked for %+v, want the run's vision model CustomVLM alone", ask)
		}
	}
	if got := b.vendor.chatRequest(t)["model"]; got != "vendor-vision-b" {
		t.Fatalf("the vendor was asked for the model %v, want the one the team saved CustomVLM as", got)
	}

	jsonDocs, ok := out["json"].([]parser.DocItem)
	jsonItems := parser.ItemsToMaps(jsonDocs)
	if !ok || len(jsonItems) == 0 {
		t.Fatalf("json payload missing or empty: %T", out["json"])
	}
	if got, _ := jsonItems[0]["text"].(string); !strings.Contains(got, "Recognized Describe page 1.") {
		t.Fatalf("json[0].text = %q, want rendered vision answer", got)
	}
	if positions, ok := jsonItems[0]["_pdf_positions"].([][]any); !ok || len(positions) == 0 {
		t.Fatalf("json[0]._pdf_positions = %#v, want normalized page positions", jsonItems[0]["_pdf_positions"])
	}
}
