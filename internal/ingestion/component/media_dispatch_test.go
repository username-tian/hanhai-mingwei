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

package component

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/dao"
	deepdocpdf "hanhai-mingwei/internal/deepdoc/parser/pdf"
	deepdoctype "hanhai-mingwei/internal/deepdoc/parser/type"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/ingestion/component/schema"
	"hanhai-mingwei/internal/parser/parser"
	"hanhai-mingwei/internal/utility"
)

type pictureOCRAnalyzer struct {
	deepdoctype.DocAnalyzer
	empty bool
}

func (*pictureOCRAnalyzer) Health() bool { return true }

func (*pictureOCRAnalyzer) DLA(context.Context, image.Image) ([]deepdoctype.DLARegion, error) {
	return nil, nil
}

func (*pictureOCRAnalyzer) TSR(context.Context, image.Image) ([]deepdoctype.TSRCell, error) {
	return nil, nil
}

func (a *pictureOCRAnalyzer) OCRDetect(ctx context.Context, img image.Image) ([]deepdoctype.OCRBox, error) {
	if a.empty {
		return nil, nil
	}
	return []deepdoctype.OCRBox{{X0: 1, Y0: 1, X1: 9, Y1: 1, X2: 9, Y2: 9, X3: 1, Y3: 9}}, nil
}

func (*pictureOCRAnalyzer) OCRRecognize(ctx context.Context, img image.Image) ([]deepdoctype.OCRText, error) {
	return []deepdoctype.OCRText{{Text: "OCR text"}}, nil
}

func TestMaybeDispatchImageOCRIndependentOfVision(t *testing.T) {
	templateData, err := os.ReadFile("../pipeline/template/ingestion_pipeline_picture.json")
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		DSL struct {
			Components map[string]struct {
				Obj struct{ Params map[string]any }
			}
		}
	}
	if err := json.Unmarshal(templateData, &template); err != nil {
		t.Fatal(err)
	}
	params := template.DSL.Components["Parser:ViewsCaptureLight"].Obj.Params
	imageSetup, ok := params["image"].(map[string]any)
	if !ok {
		t.Fatal("picture template parser params carry no image setup")
	}
	if _, has := imageSetup["parse_method"]; has {
		t.Fatal("picture template image setup must use ocr_enabled, not parse_method")
	}
	original := deepdoctype.NativeDocAnalyzerFactory
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	data := picturePNG(t)
	// The team's vision model answers "captured"; a run that carries no team
	// has none to ask.
	b := newBench(t)
	b.vision("captured")
	// ocr_enabled is the OCR switch and vision enhancement is an independent
	// toggle. The picture template ships with the switch shape, so the merged
	// setup carries ocr_enabled and parse_method is ignored even though the
	// defaults still list parse_method:"ocr".
	for _, tc := range []struct {
		name    string
		ocr     bool
		enabled bool
		tenant  string
		want    string
	}{
		{"ocr-only", true, false, "", "OCR text"},
		{"ocr-and-vision", true, true, benchTenant, "OCR text\ncaptured"},
		{"ocr-vision-unavailable", true, true, "", "OCR text"},
		{"ocr-off", false, false, "", ""},
		{"vision-only", false, true, benchTenant, "captured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			imageSetup["ocr_enabled"] = tc.ocr
			params["enable_vision_enhancement"] = tc.enabled
			component, err := NewParserComponent(params)
			if !tc.ocr && !tc.enabled {
				// Neither text source is configured: construction must fail
				// instead of producing an index-nothing pipeline.
				if err == nil || !strings.Contains(err.Error(), "no text source") {
					t.Fatalf("err = %v, want no-text-source construction error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			pc := component.(*ParserComponent)
			result, err := pc.Invoke(t.Context(), nil, map[string]any{"name": "photo.png", "file_type": "image", "binary": data, "tenant_id": tc.tenant})
			if err != nil {
				t.Fatal(err)
			}
			jsonDocs := result["json"].([]parser.DocItem)
			items := parser.ItemsToMaps(jsonDocs)
			if len(items) != 1 || items[0]["text"] != tc.want {
				t.Fatalf("items = %+v, want text %q", items, tc.want)
			}
			if items[0]["image"] == "" || items[0]["doc_type_kwd"] != "image" {
				t.Fatalf("missing image attachment: %+v", items)
			}
		})
	}
}

// TestMaybeDispatchImage_ParseMethodModelDoesNotOverrideGlobalEnhancement
// supersedes the #20668 behaviour, which treated a model named in the image
// parse_method as its own VLM permission and ran the description even with
// enable_vision_enhancement off. That bypass existed only because the old
// contract offered no other way to ask for a description. The image dropdown and
// its model picker are gone now: the switch is the single permission, and
// parse_method names at most which model to use once that permission is granted
// (see TestMaybeDispatchImage_UsesConfiguredVLMModel).
func TestMaybeDispatchImage_ParseMethodModelDoesNotOverrideGlobalEnhancement(t *testing.T) {
	// With enhancement off nothing is permitted to reach a vision model,
	// whichever model parse_method happens to name: the gateway is asked for
	// nothing at all.
	b := newBench(t)

	setups := defaultSetups()
	setups["image"]["parse_method"] = "custom-vlm@provider"

	res, dispatched, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"photo.png",
		picturePNG(t),
		b.inputs(nil),
		setups,
		false, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for VISUAL file")
	}
	if asks := b.asked(); len(asks) > 0 {
		t.Errorf("a model was asked for with enhancement off: %+v", asks)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
	text, _ := res.JSON[0].ToMap()["text"].(string)
	if strings.TrimSpace(text) != "" {
		t.Fatalf("image item text = %q, want empty: enhancement is off and OCR is off", text)
	}
	// The image itself is still carried; only the description is withheld, so
	// turning the switch on later recovers the caption without a re-upload.
	if res.JSON[0].ToMap()["image"] == "" || res.JSON[0].ToMap()["doc_type_kwd"] != "image" {
		t.Fatalf("image attachment lost: %+v", res.JSON[0])
	}
	// #20668 reported this exact configuration producing zero chunks with no
	// explanation. The answer is now a warning rather than a permission bypass.
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "the Tokenizer will discard this item") {
		t.Fatalf("silent empty result: expected a no-text-source warning, got %v", res.Warnings)
	}
}

// TestMaybeDispatchImage_OCRWithoutEnhancementSkipsVision pins the other side
// of the contract: parse_method "ocr" with enhancement off keeps running OCR
// and must not resolve any vision model.
func TestMaybeDispatchImage_OCRWithoutEnhancementSkipsVision(t *testing.T) {
	originalAnalyzer := deepdoctype.NativeDocAnalyzerFactory
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = originalAnalyzer })

	// No vision model may be asked for: the gateway is asked for nothing.
	b := newBench(t)

	setups := defaultSetups()
	setups["image"]["parse_method"] = "ocr"
	res, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), dao.DB, utility.FileTypeVISUAL, "photo.png", picturePNG(t), b.inputs(nil), setups, false, visionSettings{})
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if asks := b.asked(); len(asks) > 0 {
		t.Fatalf("a model was asked for with parse_method=ocr without enhancement: %+v", asks)
	}
	if len(res.JSON) != 1 || res.JSON[0].ToMap()["text"] != "OCR text" {
		t.Fatalf("res = %+v, want OCR text", res.JSON)
	}
}

// firstUserText extracts the text of the first "text" content part from the
// first captured user message. It scans parts by the "type" discriminator so
// the test stays valid regardless of part ordering (image_url may precede text).
func firstUserText(msgs []modelModule.Message) (string, bool) {
	if len(msgs) == 0 {
		return "", false
	}
	parts, ok := msgs[0].Content.([]interface{})
	if !ok || len(parts) == 0 {
		return "", false
	}
	for _, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if part["type"] != "text" {
			continue
		}
		if txt, ok := part["text"].(string); ok {
			return txt, true
		}
	}
	return "", false
}

// TestMaybeDispatchImage_UsesSystemPrompt pins that the image branch reads the
// `system_prompt` setup key (Python/DSL contract), not `prompt`. Before the fix
// the branch read setup["prompt"] which is empty for image, so the VLM received
// the hardcoded default instead of the user-configured value.
func TestMaybeDispatchImage_UsesSystemPrompt(t *testing.T) {
	b := newBench(t)
	b.vision("captured")

	setups := defaultSetups()
	// The image family's contract key is system_prompt.
	// Also set a legacy `prompt` sentinel to assert system_prompt wins
	// when both keys are present (regression guard against re-reading
	// setup["prompt"], which is the video-family key, not image).
	setups["image"]["prompt"] = "legacy prompt"
	setups["image"]["system_prompt"] = "自定义视觉提示"

	res, dispatched, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		b.inputs(nil),
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatalf("expected dispatched=true for VISUAL file")
	}
	// After the output-shape fix the image branch returns JSON items
	// (OutputFormat=="json"), not a bare Text field. The combined text
	// now lives in JSON[0]["text"]; the legacy res.Text is no longer
	// populated for the image family.
	if !res.Produced() {
		t.Fatalf("produced = %t, want json (image family is always structured)", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1 (image result must be a single JSON item)", len(res.JSON))
	}
	if txt, _ := res.JSON[0].ToMap()["text"].(string); txt == "" {
		t.Fatalf("expected non-empty combined text in JSON[0][\"text\"]")
	}

	messages := b.vendor.chatMessages(t)
	got, ok := firstUserText(messages)
	if !ok {
		t.Fatalf("no user text reached the vision model: %#v", messages)
	}
	if !strings.Contains(got, "自定义视觉提示") || !strings.Contains(got, "Respond in Chinese.") {
		t.Fatalf("VLM user text = %q, want the configured prompt and default response language", got)
	}
}

func TestMaybeDispatchImage_DefaultPromptUsesDatasetLanguage(t *testing.T) {
	b := newBench(t)
	b.vision("captured")

	setups := defaultSetups()
	setups["image"]["lang"] = "Chinese"
	setups["image"]["system_prompt"] = ""

	_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		b.inputs(map[string]any{"lang": "Japanese"}),
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}

	messages := b.vendor.chatMessages(t)
	got, ok := firstUserText(messages)
	if !ok {
		t.Fatalf("no user text reached the vision model: %#v", messages)
	}
	if !strings.Contains(got, "Respond in Japanese.") {
		t.Fatalf("VLM user text = %q, want dataset language instruction", got)
	}
	if strings.Contains(got, "Respond in Chinese.") {
		t.Fatalf("VLM user text = %q, setup fallback overrode dataset language", got)
	}
}

func TestMaybeDispatchImage_ExplicitLanguageOverridesDatasetLanguage(t *testing.T) {
	b := newBench(t)
	b.vision("captured")

	_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		b.inputs(map[string]any{"lang": "Japanese"}),
		defaultSetups(),
		true,
		visionSettings{language: "French"},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}

	messages := b.vendor.chatMessages(t)
	got, ok := firstUserText(messages)
	if !ok {
		t.Fatalf("no user text reached the vision model: %#v", messages)
	}
	if !strings.Contains(got, "Respond in French.") {
		t.Fatalf("VLM user text = %q, want explicit enhancement language", got)
	}
	if strings.Contains(got, "Respond in Japanese.") {
		t.Fatalf("VLM user text = %q, dataset language overrode the explicit enhancement language", got)
	}
}

// TestMaybeDispatchImage_GlobalVisionPromptDrivesImage locks the moved
// contract: the image description reads its prompt from the global vlm block,
// and a legacy per-family value only applies when the global one is unset.
// Captions follow the explicit enhancement language when set, otherwise the
// knowledge base language (see TestMaybeDispatchImage_DefaultPromptUsesDatasetLanguage).
func TestMaybeDispatchImage_GlobalVisionPromptDrivesImage(t *testing.T) {
	b := newBench(t)
	b.vision("captured")

	for _, tc := range []struct {
		name         string
		inputs       map[string]any
		familyLang   string
		globalPrompt string
		familyPrompt string
		language     string
		want         string
		wantLanguage string
	}{
		{
			name:         "global prompt wins over the family value",
			inputs:       map[string]any{"lang": "Japanese"},
			globalPrompt: "global prompt",
			familyPrompt: "family prompt",
			language:     "French",
			want:         "global prompt",
			wantLanguage: "Respond in French.",
		},
		{
			name:         "family prompt still applies when global is unset",
			inputs:       map[string]any{"lang": "Japanese"},
			familyPrompt: "family prompt",
			want:         "family prompt",
			wantLanguage: "Respond in Japanese.",
		},
		{
			name:       "language comes from the dataset, not the enhancement settings",
			inputs:     map[string]any{"lang": "Japanese"},
			familyLang: "Chinese",
			want:       "Respond in Japanese.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.vendor.forget()
			setups := defaultSetups()
			setups["image"]["lang"] = tc.familyLang
			setups["image"]["system_prompt"] = tc.familyPrompt
			_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), dao.DB, utility.FileTypeVISUAL, "test.png", picturePNG(t),
				b.inputs(tc.inputs), setups, true,
				visionSettings{systemPrompt: tc.globalPrompt, language: tc.language},
			)
			if err != nil {
				t.Fatalf("maybeDispatchImage: %v", err)
			}
			messages := b.vendor.chatMessages(t)
			got, ok := firstUserText(messages)
			if !ok {
				t.Fatalf("no user text reached the vision model: %#v", messages)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("VLM user text = %q, want %q", got, tc.want)
			}
			if tc.wantLanguage != "" && !strings.Contains(got, tc.wantLanguage) {
				t.Fatalf("VLM user text = %q, want %q", got, tc.wantLanguage)
			}
		})
	}
}

// TestMaybeDispatchImage_ReturnsJSONWithImage pins the output-shape fix:
// the image branch must return a JSON item carrying the `image` attachment
// (data URI) and `doc_type_kwd:"image"`, mirroring Python
// rag/app/picture.py:71-72. Before the fix the branch returned a bare Text
// string with JSON=nil, dropping the image attachment and (on the default
// json path) causing OneChunker/TokenChunker to reject the payload.
func TestMaybeDispatchImage_ReturnsJSONWithImage(t *testing.T) {
	b := newBench(t)
	b.vision("captured")

	setups := defaultSetups()
	ctx := t.Context()
	res, dispatched, err := maybeDispatchImage(ctx, parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		b.inputs(nil),
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatalf("expected dispatched=true")
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want json", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
	item := res.JSON[0].ToMap()
	if got, _ := item["doc_type_kwd"].(string); got != "image" {
		t.Errorf("doc_type_kwd = %q, want \"image\"", got)
	}
	img, _ := item["image"].(string)
	if !strings.HasPrefix(img, "data:") || !strings.Contains(img, ";base64,") {
		t.Errorf("image = %q, want a data URI (data:<mime>;base64,<b64>)", img)
	}
	if txt, _ := item["text"].(string); txt == "" {
		t.Errorf("text field empty; want non-empty VLM description")
	}
}

// TestMaybeDispatchImage_HardcodesJSONOutput verifies the image family
// always emits structured JSON items. Python rag/app/picture.py:chunk()
// has no output format concept — it always returns a structured doc.
func TestMaybeDispatchImage_HardcodesJSONOutput(t *testing.T) {
	b := newBench(t)
	b.vision("captured")

	setups := defaultSetups()
	ctx := t.Context()
	res, _, err := maybeDispatchImage(ctx, parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		b.inputs(nil),
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want json", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
}

// TestMaybeDispatchAudio_JSONCarriesTranscription pins that the ASR
// transcription is carried in the JSON items (not only in the Text field).
// Before the fix the branch returned Text only with an empty JSON slice, and
// the Invoke switch silently dropped the transcription because it has no
// "json" branch.
func TestMaybeDispatchAudio_JSONCarriesTranscription(t *testing.T) {
	const want = "hello world"
	b := newBench(t)
	b.hearing(want)

	setups := defaultSetups()

	ctx := t.Context()
	res, dispatched, err := maybeDispatchAudio(
		ctx,
		dao.DB,
		utility.FileTypeAURAL,
		"test.mp3",
		[]byte("fake-audio"),
		b.inputs(nil),
		setups,
	)
	if err != nil {
		t.Fatalf("maybeDispatchAudio: %v", err)
	}
	if !dispatched {
		t.Fatalf("expected dispatched=true for AURAL file")
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want json", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1 (transcription must be carried as a JSON item)", len(res.JSON))
	}
	if got, _ := res.JSON[0].ToMap()["text"].(string); got != want {
		t.Fatalf("JSON[0].text = %q, want %q", got, want)
	}
	if got, _ := res.JSON[0].ToMap()["doc_type_kwd"].(string); got != "text" {
		t.Fatalf("JSON[0].doc_type_kwd = %q, want text", got)
	}
}

// TestMaybeDispatchAudio_DefaultOutputFormatJson covers that
// maybeDispatchAudio always returns a JSON transcription item.
func TestMaybeDispatchAudio_DefaultOutputFormatJson(t *testing.T) {
	const want = "hello world"
	b := newBench(t)
	b.hearing(want)
	setups := map[string]schema.ParserSetup{"audio": {}}
	res, dispatched, err := maybeDispatchAudio(
		context.Background(),
		nil,
		utility.FileTypeAURAL,
		"test.mp3",
		[]byte("fake-audio"),
		b.inputs(nil),
		setups,
	)
	if err != nil {
		t.Fatalf("maybeDispatchAudio: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for AURAL file")
	}
	if !res.Produced() {
		t.Fatalf("default produced = %t, want true", res.Produced())
	}
}

// TestMaybeDispatchImage_UsesConfiguredVLMModel: with enhancement on, the
// model the image parse_method names is the one asked for, as a vision model,
// and the team's default vision model is not.
func TestMaybeDispatchImage_UsesConfiguredVLMModel(t *testing.T) {
	const ref = "custom-vlm@OpenAI-API-Compatible"
	b := newBench(t)
	// The team also has a default vision model, which must not be asked for.
	b.vision("captured")
	b.addModelsUnder("OpenAI-API-Compatible", benchModel{name: "custom-vlm", types: entity.ModelTypeImage2Text})

	setups := defaultSetups()
	setups["image"]["parse_method"] = ref

	_, dispatched, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		b.inputs(nil),
		setups,
		true, visionSettings{modelID: "global-vision-model"},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for VISUAL file")
	}
	asks := b.asked()
	if len(asks) == 0 {
		t.Fatal("the gateway was asked for no model")
	}
	if asks[0].Ref != ref {
		t.Errorf("model ref = %q, want %q", asks[0].Ref, ref)
	}
	if asks[0].Type != entity.ModelTypeImage2Text.String() {
		t.Errorf("model type = %q, want %q", asks[0].Type, entity.ModelTypeImage2Text)
	}
	for _, ask := range asks {
		if !ask.Named {
			t.Errorf("the team's default vision model was asked for, want only %q: %+v", ref, asks)
			break
		}
	}
}

// TestMaybeDispatchAudio_UsesConfiguredModel: the model the audio setup's
// vlm.llm_id names is the one asked for, as a speech-to-text model, and the
// team's default is not.
func TestMaybeDispatchAudio_UsesConfiguredModel(t *testing.T) {
	const ref = "custom-asr@OpenAI-API-Compatible"
	b := newBench(t)
	// The team also has a default speech-to-text model, which must not be
	// asked for.
	b.hearing("transcribed")
	b.addModelsUnder("OpenAI-API-Compatible", benchModel{name: "custom-asr", types: entity.ModelTypeSpeech2Text})

	setups := map[string]schema.ParserSetup{
		"audio": {"vlm": map[string]any{"llm_id": ref}},
	}
	res, dispatched, err := maybeDispatchAudio(
		t.Context(),
		dao.DB,
		utility.FileTypeAURAL,
		"test.mp3",
		[]byte("fake-audio"),
		b.inputs(nil),
		setups,
	)
	if err != nil {
		t.Fatalf("maybeDispatchAudio: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for AURAL file")
	}
	asks := b.asked()
	if len(asks) == 0 {
		t.Fatal("the gateway was asked for no model")
	}
	if asks[0].Ref != ref {
		t.Errorf("model ref = %q, want %q", asks[0].Ref, ref)
	}
	if asks[0].Type != entity.ModelTypeSpeech2Text.String() {
		t.Errorf("model type = %q, want %q", asks[0].Type, entity.ModelTypeSpeech2Text)
	}
	for _, ask := range asks {
		if !ask.Named {
			t.Errorf("the team's default speech-to-text model was asked for, want only %q: %+v", ref, asks)
			break
		}
	}
	if len(res.JSON) != 1 || res.JSON[0].ToMap()["text"] != "transcribed" {
		t.Fatalf("unexpected audio result: %#v", res.JSON)
	}
}

// TestImageDecoders_RegisteredFormats checks that the component package can
// decode WebP, BMP, TIFF, PNG, JPEG, and GIF payloads.
func TestImageDecoders_RegisteredFormats(t *testing.T) {
	// Fixed binary fixtures for supported image formats.
	const (
		webpB64 = "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAD8D+JaQAA3AA/ua1AAA="
		bmpB64  = "Qk1GAAAAAAAAADYAAAAoAAAAAgAAAAIAAAABACAAAAAAABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAD/AP8AAP//AAAAAA=="
		tiffB64 = "SUkqABgAAAD/AAD/AAAAAAAAAAAA/wD/DQAAAQMAAQAAAAIAAAABAQMAAQAAAAIAAAACAQMABAAAALoAAAADAQMAAQAAAAEAAAAGAQMAAQAAAAIAAAARAQQAAQAAAAgAAAAVAQMAAQAAAAQAAAAWAQMAAQAAAAIAAAAXAQQAAQAAABAAAAAaAQUAAQAAAMIAAAAbAQUAAQAAAMoAAAAoAQMAAQAAAAIAAABSAQMAAQAAAAEAAAAAAAAACAAIAAgACABIAAAAAQAAAEgAAAABAAAA"
		pngB64  = "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAFElEQVR4nGP8z8Dwn4GBgYGJAQoAHxcCAk+Uzr4AAAAASUVORK5CYII="
		jpegB64 = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/2wBDAQgJCQwLDBgNDRgyIRwhMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjL/wAARCAACAAIDASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwDi6KKK+UP38//Z"
		gifB64  = "R0lGODdhAgACAIEAAP8AAAAAAAAAAAAAACwAAAAAAgACAAAIBgABCAQQEAA7"
	)

	tests := []struct {
		format string
		b64    string
	}{
		{"webp", webpB64},
		{"bmp", bmpB64},
		{"tiff", tiffB64},
		{"png", pngB64},
		{"jpeg", jpegB64},
		{"gif", gifB64},
	}

	for _, tc := range tests {
		t.Run(tc.format, func(t *testing.T) {
			raw, err := base64.StdEncoding.DecodeString(tc.b64)
			if err != nil {
				t.Fatalf("failed to decode test %s base64: %v", tc.format, err)
			}
			decoded, format, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("image.Decode failed for %s: %v", tc.format, err)
			}
			if format != tc.format {
				t.Errorf("image.Decode format = %q, want %q", format, tc.format)
			}
			if decoded == nil {
				t.Errorf("image.Decode returned nil image for %s", tc.format)
			}
		})
	}
}

func TestMaybeDispatchImageWithoutOCRTextKeepsImage(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	for _, available := range []bool{false, true} {
		deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{empty: true}, available }
		for _, method := range []string{"ocr", ""} {
			setups := defaultSetups()
			setups["image"]["parse_method"] = method
			result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t), nil, setups, false, visionSettings{})
			if err != nil {
				t.Fatal(err)
			}
			if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "" || result.JSON[0].ToMap()["image"] == "" || len(result.Warnings) == 0 {
				t.Fatalf("method %q, available %v: result = %+v, handled = %v", method, available, result, handled)
			}
		}
	}
}

type unhealthyPictureOCRAnalyzer struct {
	deepdoctype.DocAnalyzer
}

func (*unhealthyPictureOCRAnalyzer) Health() bool { return false }

func TestMaybeDispatchImageUnhealthyOCRKeepsImage(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	// OCR methods are unimplemented: calling them would panic.
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
		return &unhealthyPictureOCRAnalyzer{}, true
	}
	result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t), nil, defaultSetups(), false, visionSettings{})
	if err != nil || result.Err != nil {
		t.Fatalf("unhealthy OCR should degrade without an error: err = %v, result.Err = %v", err, result.Err)
	}
	if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "" || result.JSON[0].ToMap()["image"] == "" {
		t.Fatalf("unhealthy OCR should retain an image without text: result = %+v, handled = %v", result, handled)
	}
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "image OCR unavailable: local OCR analyzer is unavailable") {
		t.Fatalf("missing unhealthy OCR warning: %v", result.Warnings)
	}
}

func TestMaybeDispatchImageRejectsUndecodableBytes(t *testing.T) {
	for _, method := range []string{"ocr", "custom-vlm"} {
		setups := defaultSetups()
		setups["image"]["parse_method"] = method
		_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", []byte("bad image"), nil, setups, false, visionSettings{})
		if err == nil || !strings.Contains(err.Error(), "decode") {
			t.Fatalf("method %q: error = %v, want decode error", method, err)
		}
	}
}

func TestMaybeDispatchImageReleasesAdmissionAfterPanic(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
		panic("OCR analyzer panic")
	}
	data := picturePNG(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected OCR analyzer panic")
			}
		}()
		_, _, _ = maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", data, nil, defaultSetups(), false, visionSettings{})
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for range deepdocpdf.DeepDocConcurrency() {
		release, err := parser.AcquireImageMedia(ctx)
		if err != nil {
			t.Fatalf("image admission leaked after panic: %v", err)
		}
		defer release()
	}
}

func TestMaybeDispatchImageDecodesRasterOnlyForOCR(t *testing.T) {
	const magic = "picture-dispatch-raster-test"
	image.RegisterFormat(magic, magic,
		func(io.Reader) (image.Image, error) { return nil, errors.New("raster decoding requested") },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 12, Height: 12}, nil })
	// The team's vision model answers "captured".
	b := newBench(t)
	b.vision("captured")
	for _, method := range []string{"custom-vlm", "ocr"} {
		t.Run(method, func(t *testing.T) {
			setups := defaultSetups()
			setups["image"]["parse_method"] = method
			result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL,
				"photo.png", []byte(magic), b.inputs(nil), setups, true, visionSettings{})
			if method == "ocr" {
				if err == nil || !strings.Contains(err.Error(), "raster decoding requested") {
					t.Fatalf("error = %v, want raster decode error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "captured" || result.JSON[0].ToMap()["image"] == "" {
				t.Fatalf("VLM result = %+v, handled = %v", result, handled)
			}
		})
	}
}

// TestMaybeDispatchImageOCRSwitch drives the new ocr_enabled shape (no
// parse_method) directly. It locks the switch semantics the dropdown used to
// encode: OCR on runs local OCR regardless of vision enhancement; OCR off with
// enhancement off yields an empty-text image that is still kept, plus a warning
// naming the dead configuration (the #20424 degradation, now diagnosable); OCR
// off with enhancement on runs only the VLM.
// The presence of ocr_enabled must also override a stale parse_method:"ocr".
func TestMaybeDispatchImageOCRSwitch(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	// The team's vision model answers "captured".
	b := newBench(t)
	b.vision("captured")

	ocrSetups := func(on bool) map[string]schema.ParserSetup {
		setups := defaultSetups()
		delete(setups["image"], "parse_method")
		setups["image"]["ocr_enabled"] = on
		return setups
	}

	t.Run("ocr-on", func(t *testing.T) {
		res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			b.inputs(nil), ocrSetups(true), false, visionSettings{})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if res.JSON[0].ToMap()["text"] != "OCR text" {
			t.Fatalf("text = %v, want OCR text", res.JSON[0].ToMap()["text"])
		}
	})
	t.Run("ocr-off-no-enhancement-keeps-empty", func(t *testing.T) {
		res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			b.inputs(nil), ocrSetups(false), false, visionSettings{})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if res.JSON[0].ToMap()["text"] != "" || res.JSON[0].ToMap()["image"] == "" {
			t.Fatalf("want empty text with image retained, got %#v", res.JSON[0])
		}
		if len(res.Warnings) == 0 {
			t.Fatalf("OCR off + enhancement off must warn that the item has no text source, got %v", res.Warnings)
		}
		if !strings.Contains(strings.Join(res.Warnings, "\n"), "the Tokenizer will discard this item") {
			t.Fatalf("missing no-text-source warning: %v", res.Warnings)
		}
	})
	t.Run("ocr-off-vision-only", func(t *testing.T) {
		res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			b.inputs(nil), ocrSetups(false), true, visionSettings{})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if res.JSON[0].ToMap()["text"] != "captured" {
			t.Fatalf("text = %v, want captured (VLM only)", res.JSON[0].ToMap()["text"])
		}
	})
	t.Run("switch-beats-stale-parse-method", func(t *testing.T) {
		setups := defaultSetups() // image still carries parse_method:"ocr"
		setups["image"]["ocr_enabled"] = false
		res, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			b.inputs(nil), setups, false, visionSettings{})
		if err != nil {
			t.Fatal(err)
		}
		if res.JSON[0].ToMap()["text"] != "" {
			t.Fatalf("ocr_enabled:false must override stale parse_method, got text %v", res.JSON[0].ToMap()["text"])
		}
	})
}

// TestMaybeDispatchImageBlankVisionDescriptionWarns covers the third way an
// image can end up with no text: enhancement is permitted, OCR is off, and the
// model answers with nothing usable. The chunk is discarded downstream, so the
// dispatch has to say so rather than return a silent empty item.
func TestMaybeDispatchImageBlankVisionDescriptionWarns(t *testing.T) {
	origAnalyzer := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = origAnalyzer })
	// OCR is off, so the analyzer must never run.
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
		panic("OCR analyzer must not be used with the switch off")
	}
	// The team's vision model answers successfully, but with nothing usable.
	b := newBench(t)
	b.vision("   ")

	res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
		b.inputs(nil), imageSwitchSetups(t, false), true, visionSettings{})
	if err != nil || !handled {
		t.Fatalf("err = %v, handled = %v", err, handled)
	}
	if text, _ := res.JSON[0].ToMap()["text"].(string); strings.TrimSpace(text) != "" {
		t.Fatalf("text = %q, want empty", text)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "the Tokenizer will discard this item") {
		t.Fatalf("blank description must warn, got %v", res.Warnings)
	}
}

// imageSwitchSetups returns the image family in the new contract shape: the
// OCR choice lives in ocr_enabled and parse_method is gone.
func imageSwitchSetups(_ *testing.T, ocrEnabled bool) map[string]schema.ParserSetup {
	setups := defaultSetups()
	delete(setups["image"], "parse_method")
	setups["image"]["ocr_enabled"] = ocrEnabled
	return setups
}

func picturePNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 12, 12))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// TestMaybeDispatchVideoRejectsExplicitly pins the runtime backstop behind the
// frontend parse block: a video file whose setups declare the video family
// gets an explicit "not yet supported" error (not a silent fallback), while
// configs without a video family fall through to the generic dispatch path.
func TestMaybeDispatchVideoRejectsExplicitly(t *testing.T) {
	ctx := t.Context()
	inputs := map[string]any{"tenant_id": "t1"}

	// Main path: standard component defaults declare the video family, so the
	// branch handles the file and fails loudly.
	_, handled, err := maybeDispatchVideo(ctx, nil, utility.FileTypeVIDEO, "clip.mov", []byte("mov-bytes"), inputs, defaultSetups())
	if !handled {
		t.Fatal("maybeDispatchVideo did not handle a video file with a video setup")
	}
	if err == nil || !strings.Contains(err.Error(), "not yet supported") {
		t.Fatalf("video error = %v, want explicit not-yet-supported", err)
	}

	// Without a video family the branch stays out of the way; the generic
	// dispatch path (GetParser "unsupported file type") answers instead.
	_, handled, err = maybeDispatchVideo(ctx, nil, utility.FileTypeVIDEO, "clip.mov", []byte("mov-bytes"), inputs, map[string]schema.ParserSetup{})
	if handled || err != nil {
		t.Fatalf("handled = %v, err = %v, want pass-through without a video setup", handled, err)
	}

	// Non-video files never enter the video branch.
	_, handled, err = maybeDispatchVideo(ctx, nil, utility.FileTypeVISUAL, "photo.jpg", []byte("jpeg-bytes"), inputs, defaultSetups())
	if handled || err != nil {
		t.Fatalf("handled = %v, err = %v, want pass-through for images", handled, err)
	}
}
