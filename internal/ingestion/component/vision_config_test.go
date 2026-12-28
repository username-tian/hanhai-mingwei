package component

import (
	"strings"
	"testing"

	deepdoctype "hanhai-mingwei/internal/deepdoc/parser/type"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/parser/media"
	"hanhai-mingwei/internal/parser/parser"
)

func TestParserGlobalVisionModel(t *testing.T) {
	originalAnalyzer := deepdoctype.NativeDocAnalyzerFactory
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = originalAnalyzer })
	for _, fileType := range []string{"html", "image"} {
		for _, tc := range []struct {
			name    string
			enabled bool
			model   string
			want    string
		}{
			{"selected", true, "model-B", "model-B"},
			{"default", true, "", "tenant-default"},
			{"disabled", false, "model-B", ""},
		} {
			t.Run(fileType+"/"+tc.name, func(t *testing.T) {
				// The team's default vision model is asked for by no name.
				b := swapVisionGlobals(t, (&visionEnhanceCaptureInvoker{}).invoke, fakePrompt)
				b.addModelsUnder("OpenAI-API-Compatible", benchModel{id: "model-B", name: "vendor-vision-b", types: entity.ModelTypeImage2Text})
				component, err := NewParserComponent(map[string]any{
					"enable_vision_enhancement": tc.enabled,
					"vlm":                       map[string]any{"llm_id": tc.model},
					"html":                      map[string]any{"vlm": map[string]any{"llm_id": "stale-family-model"}},
					"image":                     map[string]any{"parse_method": "ocr", "vlm": map[string]any{"llm_id": "stale-family-model"}},
				})
				if err != nil {
					t.Fatal(err)
				}
				binary := picturePNG(t)
				filename := "figure.png"
				if fileType == "html" {
					filename = "figure.html"
					binary = []byte(`<p><img src="data:image/png;base64,` + visionTestPNGBase64(t) + `" alt="figure"></p>`)
				}
				ctx := media.WithCache(t.Context(), &materializeCache{data: picturePNG(t)})
				result, err := component.Invoke(ctx, nil, map[string]any{"name": filename, "file_type": fileType, "binary": binary, "tenant_id": "t1"})
				if err != nil {
					t.Fatal(err)
				}
				asks := b.asked()
				for _, ask := range asks {
					if ask.Type != entity.ModelTypeImage2Text.String() {
						t.Fatalf("a vision model was asked for as a %s one: %+v", ask.Type, asks)
					}
				}
				switch tc.want {
				case "":
					if len(asks) != 0 {
						t.Fatalf("disabled enhancement asked the gateway for %+v", asks)
					}
				case "tenant-default":
					if len(asks) == 0 || asks[0].Named {
						t.Fatalf("asked for %+v, want the team's default vision model", asks)
					}
				default:
					// Asked once for the model and then once for the call: the
					// family's stale model is never the one.
					if len(asks) != 2 || asks[0].Ref != tc.want || asks[1].Ref != tc.want {
						t.Fatalf("asked for %+v, want the global model %s alone", asks, tc.want)
					}
				}
				if fileType == "image" {
					jsonDocs := result["json"].([]parser.DocItem)
					items := parser.ItemsToMaps(jsonDocs)
					if !strings.Contains(items[0]["text"].(string), "OCR text") {
						t.Fatalf("OCR text lost: %v", items)
					}
				}
			})
		}
	}
}

func TestParserGlobalVisionConfigValidation(t *testing.T) {
	for _, tc := range []struct {
		value     any
		wantError string
	}{
		{"model-B", "vlm must be an object"},
		{map[string]any{"llm_id": 42}, "vlm.llm_id must be a string"},
		{map[string]any{"lang": 42}, "vlm.lang must be a string"},
	} {
		_, err := NewParserComponent(map[string]any{"vlm": tc.value})
		if err == nil || !strings.Contains(err.Error(), tc.wantError) {
			t.Fatalf("vlm %v: error = %v, want %s", tc.value, err, tc.wantError)
		}
	}
	component, err := NewParserComponent(map[string]any{"vlm": map[string]any{"lang": "Japanese"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := component.(*ParserComponent).setups["vlm"]; exists {
		t.Fatal("global vlm was interpreted as a file family")
	}
	if got := component.(*ParserComponent).vision.language; got != "Japanese" {
		t.Fatalf("vision.language = %q, want Japanese", got)
	}
}

// The global vision model is the vision one; an audio setup's own llm_id names
// its speech-to-text model, and nothing else is asked for.
func TestParserGlobalVisionDoesNotOverrideASR(t *testing.T) {
	b := newBench(t)
	// The global vision model exists, and must not be asked for.
	b.vision("a description")
	b.addModelsUnder("OpenAI-API-Compatible", benchModel{id: "asr-model", name: "vendor-asr-b", types: entity.ModelTypeSpeech2Text})
	b.answer(transcriptionAnswer("transcribed"))

	component, err := NewParserComponent(map[string]any{
		"enable_vision_enhancement": true,
		"vlm":                       map[string]any{"llm_id": "model-B"},
		"audio":                     map[string]any{"vlm": map[string]any{"llm_id": "asr-model"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := component.Invoke(t.Context(), nil, map[string]any{"name": "test.mp3", "file_type": "audio", "binary": []byte("fake-audio"), "tenant_id": "t1"})
	if err != nil {
		t.Fatal(err)
	}
	jsonDocs := result["json"].([]parser.DocItem)
	items := parser.ItemsToMaps(jsonDocs)
	asks := b.asked()
	if len(asks) == 0 {
		t.Fatal("the gateway was asked for no model")
	}
	for _, ask := range asks {
		if ask.Ref != "asr-model" || ask.Type != entity.ModelTypeSpeech2Text.String() {
			t.Fatalf("asked for %+v, want the speech-to-text model asr-model alone", asks)
		}
	}
	if len(items) != 1 || items[0]["text"] != "transcribed" {
		t.Fatalf("items = %v", items)
	}
}
