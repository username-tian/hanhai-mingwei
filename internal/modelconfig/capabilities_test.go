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

package modelconfig

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
)

// catalogChatModel stands in for a provider catalog entry: a chat model that
// calls tools and thinks, reads images, and declares both of its windows.
func catalogChatModel() *modelModule.Model {
	contextLength, maxOutput := 200000, 32000
	return &modelModule.Model{
		Name:          "catalog-chat",
		ContextLength: &contextLength,
		MaxOutput:     &maxOutput,
		ModelTypes:    []string{"chat", "vision"},
		ModelTypeMap:  map[string]bool{"chat": true, "vision": true},
		Thinking:      &modelModule.ModelThinking{},
		Tools:         &modelModule.ModelTools{Support: true},
	}
}

// mergeCatalogChatModel overlays a chat row carrying extra onto the catalog
// model the way Resolve does. The row enrolls the model for chat, so the
// result lists chat only, whatever other types the catalog gives it.
func mergeCatalogChatModel(t *testing.T, extra string) *modelModule.Model {
	t.Helper()
	entry := *catalogChatModel()
	row := &entity.TenantModel{ModelName: entry.Name, ModelType: int(entity.ModelTypeChat), Extra: extra}
	merged, err := modelInfoWithTenantExtra(&entry, row)
	if err != nil {
		t.Fatalf("modelInfoWithTenantExtra(%s): %v", extra, err)
	}
	return merged
}

// readCapabilities is what Resolve makes of a chat row with the given tags on
// the catalog model, served by an instance with the given credential
// configuration.
func readCapabilities(t *testing.T, extra, instanceAPIKey string) Capabilities {
	t.Helper()
	return capabilitiesOf(extra, mergeCatalogChatModel(t, extra), instanceAPIKey)
}

func TestCapabilitiesFallBackToTheCatalogEntry(t *testing.T) {
	// A row written before the tags existed says nothing about the model; the
	// catalog answers for it.
	want := Capabilities{ContextLength: 200000, Tools: true, Thinking: Thinking{Supported: true}}
	if capabilities := readCapabilities(t, `{}`, ""); !reflect.DeepEqual(capabilities, want) {
		t.Fatalf("capabilities = %+v, want the catalog's %+v", capabilities, want)
	}

	// The tags that predate the capability set still count: max_tokens was the
	// context window and is_tools the tool switch.
	legacy := Capabilities{ContextLength: 4096, Thinking: Thinking{Supported: true}}
	if capabilities := readCapabilities(t, `{"max_tokens":4096,"is_tools":false}`, ""); !reflect.DeepEqual(capabilities, legacy) {
		t.Errorf("legacy tags gave %+v, want %+v", capabilities, legacy)
	}
	// is_tools also sits in the credential configuration of older provider
	// instances.
	fromInstance := Capabilities{ContextLength: 200000, Thinking: Thinking{Supported: true}}
	if capabilities := readCapabilities(t, `{}`, `{"is_tools":false}`); !reflect.DeepEqual(capabilities, fromInstance) {
		t.Errorf("the instance's is_tools gave %+v, want %+v", capabilities, fromInstance)
	}
	// A tools tag is newer than either and wins.
	if capabilities := readCapabilities(t, `{"is_tools":false,"tools":true}`, `{"is_tools":false}`); !capabilities.Tools {
		t.Errorf("tools = false with a tools tag over two is_tools flags, want true")
	}

	// With no catalog entry behind it, a row is what its tags say and nothing
	// more.
	untagged := capabilitiesOf(`{}`, nil, "")
	if untagged != (Capabilities{}) {
		t.Errorf("capabilities without a catalog entry = %+v, want none", untagged)
	}
	tagged := capabilitiesOf(`{"context_length":8192,"vision":true,"tools":true,"thinking_dialect":"qwen"}`, nil, "")
	if want := (Capabilities{ContextLength: 8192, Vision: true, Tools: true, Thinking: Thinking{Dialect: "qwen"}}); tagged != want {
		t.Errorf("capabilities from tags alone = %+v, want %+v", tagged, want)
	}
}

func TestCapabilityTagsOverrideCatalog(t *testing.T) {
	extra := `{"max_tokens":4096,"context_length":123456,"vision":true,"tools":false,"local":true,"thinking_dialect":" Qwen "}`
	capabilities := readCapabilities(t, extra, "")

	if capabilities.ContextLength != 123456 {
		t.Errorf("context length = %d, want the tag's 123456 over the legacy max_tokens", capabilities.ContextLength)
	}
	if !capabilities.Vision || capabilities.Tools || !capabilities.Local {
		t.Errorf("vision/tools/local = %v/%v/%v, want true/false/true", capabilities.Vision, capabilities.Tools, capabilities.Local)
	}
	if want := (Thinking{Supported: true, Dialect: "qwen"}); capabilities.Thinking != want {
		t.Errorf("thinking = %+v, want the catalog's support with the tag's dialect %+v", capabilities.Thinking, want)
	}
	// A dialect says how to ask, and leaves the catalog's default alone.
	if merged := mergeCatalogChatModel(t, extra); !reflect.DeepEqual(merged.Thinking, catalogChatModel().Thinking) {
		t.Errorf("the dialect tag moved the metadata's thinking default: %+v", merged.Thinking)
	}
}

func TestCapabilityTagsAcceptFormSpellings(t *testing.T) {
	capabilities := readCapabilities(t, `{"vision":"true","tools":"false","local":1,"context_length":"2048"}`, "")
	if !capabilities.Vision || capabilities.Tools || !capabilities.Local || capabilities.ContextLength != 2048 {
		t.Errorf("capabilities = %+v, want vision/local on, tools off, context length 2048", capabilities)
	}
}

func TestThinkingTagIsTheBooleanAddModelWrites(t *testing.T) {
	// AddModel writes the catalog's default as a bare boolean on the row. The
	// row says whether the model thinks by default, never whether it can.
	catalog := *catalogChatModel().Thinking
	on, off := catalog, catalog
	on.DefaultValue, off.DefaultValue = true, false

	for _, tc := range []struct {
		name  string
		extra string
		// wantThinking is the thinking entry the model's metadata ends up with.
		wantThinking *modelModule.ModelThinking
	}{
		{name: "no tag leaves the catalog entry", extra: `{}`, wantThinking: &catalog},
		{name: "a null tag leaves the catalog entry", extra: `{"thinking":null}`, wantThinking: &catalog},
		{name: "on by default", extra: `{"thinking":true}`, wantThinking: &on},
		{name: "off by default", extra: `{"thinking":false}`, wantThinking: &off},
		{name: "a dialect leaves the default alone", extra: `{"thinking_dialect":"qwen"}`, wantThinking: &catalog},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if capabilities := readCapabilities(t, tc.extra, ""); !capabilities.Thinking.Supported {
				t.Errorf("thinking = %+v, want the catalog's support", capabilities.Thinking)
			}
			if merged := mergeCatalogChatModel(t, tc.extra); !reflect.DeepEqual(merged.Thinking, tc.wantThinking) {
				t.Errorf("metadata thinking = %+v, want %+v", merged.Thinking, tc.wantThinking)
			}
		})
	}
}

func TestThinkingTagIsReadInOneFormOnly(t *testing.T) {
	// The boolean is the one form the key has. Whatever else sits under it is
	// not guessed at: the row's metadata does not read, and the model is not
	// resolved on a guess.
	for _, tc := range []struct {
		name  string
		extra string
	}{
		{name: "an object", extra: `{"thinking":{"supported":true,"dialect":"qwen"}}`},
		{name: "a word", extra: `{"thinking":"on"}`},
		{name: "a number", extra: `{"thinking":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := &entity.TenantModel{ModelName: "catalog-chat", ModelType: int(entity.ModelTypeChat), Extra: tc.extra}
			if _, err := modelInfoWithTenantExtra(catalogChatModel(), row); err == nil {
				t.Error("modelInfoWithTenantExtra = nil error, want the tag refused")
			}
			if _, err := CapabilitiesOf(row, "OpenAI"); !errors.Is(err, ErrConfigUnavailable) || !strings.Contains(err.Error(), "read model metadata") {
				t.Errorf("CapabilitiesOf: error = %v, want the unreadable tag reported", err)
			}
		})
	}
}

func TestThinkingDialectTag(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra string
		want  string
	}{
		{name: "no tag", extra: `{}`},
		{name: "zhipu", extra: `{"thinking_dialect":"zhipu"}`, want: DialectZhipu},
		{name: "qwen", extra: `{"thinking_dialect":"qwen"}`, want: DialectQwen},
		{name: "openrouter", extra: `{"thinking_dialect":"openrouter"}`, want: DialectOpenRouter},
		{name: "spacing and case are forgiven", extra: `{"thinking_dialect":" OpenRouter "}`, want: DialectOpenRouter},
		{name: "an empty dialect is no dialect", extra: `{"thinking_dialect":""}`},
		{name: "a null dialect is no dialect", extra: `{"thinking_dialect":null}`},
		// A dialect nobody knows would leave thinking to the driver anyway,
		// which is what no dialect does. AlterModel refuses to write one.
		{name: "an unknown dialect is no dialect", extra: `{"thinking_dialect":"anthropic"}`},
		{name: "a dialect that is not text is no dialect", extra: `{"thinking_dialect":7}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if dialect := readCapabilities(t, tc.extra, "").Thinking.Dialect; dialect != tc.want {
				t.Errorf("dialect = %q, want %q", dialect, tc.want)
			}
		})
	}
}

func TestThinkingTagsOnAModelTheCatalogDoesNotKnow(t *testing.T) {
	// The catalog has nothing to say about the model, so the row does.
	yes, no := true, false
	for _, tc := range []struct {
		name  string
		extra string
		want  Thinking
		// wantDefault is the default the metadata ends up with. nil means the
		// model is not a thinking one.
		wantDefault *bool
	}{
		{name: "untagged", extra: `{}`},
		// A dialect says how to ask, not that the model can think.
		{name: "a dialect alone makes no thinking model", extra: `{"thinking_dialect":"qwen"}`, want: Thinking{Dialect: "qwen"}},
		{name: "it thinks, on by default", extra: `{"thinking":true,"thinking_dialect":"qwen"}`, want: Thinking{Supported: true, Dialect: "qwen"}, wantDefault: &yes},
		{name: "it thinks, off by default", extra: `{"thinking":false}`, want: Thinking{Supported: true}, wantDefault: &no},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := &modelModule.Model{Name: "local-chat", ModelTypes: []string{"chat"}, ModelTypeMap: map[string]bool{"chat": true}}
			row := &entity.TenantModel{ModelName: "local-chat", ModelType: int(entity.ModelTypeChat), Extra: tc.extra}
			merged, err := modelInfoWithTenantExtra(entry, row)
			if err != nil {
				t.Fatalf("modelInfoWithTenantExtra(%s): %v", tc.extra, err)
			}
			if capabilities := capabilitiesOf(row.Extra, merged, ""); capabilities.Thinking != tc.want {
				t.Errorf("thinking = %+v, want %+v", capabilities.Thinking, tc.want)
			}
			switch {
			case tc.wantDefault == nil && merged.Thinking != nil:
				t.Errorf("metadata thinking = %+v, want none", merged.Thinking)
			case tc.wantDefault != nil && merged.Thinking == nil:
				t.Error("metadata thinking = none, want the row's boolean")
			case tc.wantDefault != nil && merged.Thinking.DefaultValue != *tc.wantDefault:
				t.Errorf("metadata thinking = %+v, want the default %v", merged.Thinking, *tc.wantDefault)
			}
		})
	}
}

func TestValidateTags(t *testing.T) {
	for _, tc := range []struct {
		name string
		tags map[string]any
		// refusal is how the rejection starts. Empty means the tags pass.
		refusal string
	}{
		{name: "nothing", tags: map[string]any{}},
		{
			name: "the tags as a settings form sends them",
			tags: map[string]any{"context_length": float64(131072), "thinking_dialect": " Qwen ", "vision": true, "tools": false, "local": false, "thinking": true},
		},
		{name: "a window of zero", tags: map[string]any{"context_length": 0}},
		{name: "a window as text", tags: map[string]any{"context_length": "4096"}},
		{name: "null clears a tag", tags: map[string]any{"context_length": nil, "thinking_dialect": nil, "thinking": nil}},
		{name: "an empty dialect clears the dialect", tags: map[string]any{"thinking_dialect": ""}},
		{name: "a negative window", tags: map[string]any{"context_length": -1}, refusal: "context_length must be"},
		{name: "a fractional window", tags: map[string]any{"context_length": 4096.5}, refusal: "context_length must be"},
		{name: "a window that is not a number", tags: map[string]any{"context_length": "big"}, refusal: "context_length must be"},
		{name: "an unknown dialect", tags: map[string]any{"thinking_dialect": "anthropic"}, refusal: "thinking_dialect must be empty or one of zhipu, qwen, openrouter"},
		{name: "a dialect that is not text", tags: map[string]any{"thinking_dialect": 7}, refusal: "thinking_dialect must be"},
		{name: "thinking as an object", tags: map[string]any{"thinking": map[string]any{"supported": true}}, refusal: "thinking must be true or false"},
		{name: "a switch as text", tags: map[string]any{"vision": "true"}, refusal: "vision must be true or false"},
		{name: "the allow list in extra", tags: map[string]any{"allow_users": []any{"user-7"}}, refusal: "allow_users does not belong in extra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTags(tc.tags)
			if tc.refusal == "" {
				if err != nil {
					t.Fatalf("ValidateTags: %v, want the tags accepted", err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), tc.refusal) {
				t.Fatalf("ValidateTags: error = %v, want a refusal that starts with %q", err, tc.refusal)
			}
		})
	}

	// Fields that are not capability tags are not the validator's business,
	// and a JSON number is a number.
	if err := ValidateTags(map[string]any{"is_tools": "true", "max_tokens": 8192, "verify": "success", "context_length": json.Number("4096")}); err != nil {
		t.Errorf("ValidateTags: %v, want the other fields left alone", err)
	}
	if err := ValidateTags(nil); err != nil {
		t.Errorf("ValidateTags(nil): %v, want no error", err)
	}
}

func TestCapabilitiesOf(t *testing.T) {
	row := &entity.TenantModel{ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Extra: `{"local":true,"thinking_dialect":"zhipu","is_tools":true}`}
	capabilities, err := CapabilitiesOf(row, "OpenAI")
	if err != nil {
		t.Fatalf("CapabilitiesOf: %v", err)
	}
	// gpt-test is in no catalog, so the row alone speaks: the legacy is_tools
	// switch, and tags that say nothing about vision, thinking or a window.
	if want := (Capabilities{Tools: true, Local: true, Thinking: Thinking{Dialect: "zhipu"}}); capabilities != want {
		t.Errorf("capabilities = %+v, want %+v", capabilities, want)
	}
	if capabilities, err := CapabilitiesOf(nil, "OpenAI"); err != nil || capabilities != (Capabilities{}) {
		t.Errorf("CapabilitiesOf(nil) = (%+v, %v), want no capabilities", capabilities, err)
	}
}

func TestModelInfoWithTenantExtraAppliesEmbeddingConstraints(t *testing.T) {
	factoryMaxDimension := 2048
	factoryBatchSize := 128
	factoryContextLength := 8192
	factoryMaxOutput := 2048
	modelInfo := &modelModule.Model{
		Name:          "embedding-3",
		ContextLength: &factoryContextLength,
		MaxOutput:     &factoryMaxOutput,
		MaxDimension:  &factoryMaxDimension,
		MaxBatchSize:  &factoryBatchSize,
		Dimensions:    []int{1024, 2048},
		ModelTypes:    []string{"embedding"},
		ModelTypeMap:  map[string]bool{"embedding": true},
	}
	modelEntity := &entity.TenantModel{
		Extra: `{"max_tokens":4096,"max_dimension":768,"max_batch_size":16,"dimensions":[384,768],"model_types":["embedding"]}`,
	}

	merged, err := modelInfoWithTenantExtra(modelInfo, modelEntity)
	if err != nil {
		t.Fatalf("modelInfoWithTenantExtra() error = %v", err)
	}
	if merged == modelInfo {
		t.Fatal("modelInfoWithTenantExtra() returned the original model pointer")
	}
	if merged.MaxDimension == nil || *merged.MaxDimension != 768 {
		t.Errorf("MaxDimension = %v, want 768", merged.MaxDimension)
	}
	if merged.MaxBatchSize == nil || *merged.MaxBatchSize != 16 {
		t.Errorf("MaxBatchSize = %v, want 16", merged.MaxBatchSize)
	}
	if merged.ContextLength == nil || *merged.ContextLength != 4096 {
		t.Errorf("ContextLength = %v, want the legacy max_tokens value 4096", merged.ContextLength)
	}
	if merged.MaxOutput == nil || *merged.MaxOutput != factoryMaxOutput {
		t.Errorf("MaxOutput = %v, want the unchanged output cap %d", merged.MaxOutput, factoryMaxOutput)
	}
	if len(merged.Dimensions) != 2 || merged.Dimensions[0] != 384 || merged.Dimensions[1] != 768 {
		t.Errorf("Dimensions = %v, want [384 768]", merged.Dimensions)
	}
	// The factory entry is shared by every tenant and stays as it was.
	if modelInfo.MaxDimension == nil || *modelInfo.MaxDimension != factoryMaxDimension {
		t.Errorf("factory MaxDimension was mutated: %v", modelInfo.MaxDimension)
	}
	if modelInfo.MaxBatchSize == nil || *modelInfo.MaxBatchSize != factoryBatchSize {
		t.Errorf("factory MaxBatchSize was mutated: %v", modelInfo.MaxBatchSize)
	}
	if len(modelInfo.Dimensions) != 2 || modelInfo.Dimensions[0] != 1024 || modelInfo.Dimensions[1] != 2048 {
		t.Errorf("factory Dimensions were mutated: %v", modelInfo.Dimensions)
	}
}

func TestModelInfoSeparatesContextLengthAndMaxOutput(t *testing.T) {
	legacyMaxTokens := 4096
	maxOutput := 1024
	modelInfo := &modelModule.Model{MaxTokens: &legacyMaxTokens, MaxOutput: &maxOutput}
	for _, modelType := range []entity.ModelType{entity.ModelTypeChat, entity.ModelTypeEmbedding, entity.ModelTypeRerank} {
		if got := contextLengthFromCatalog(modelInfo); got != legacyMaxTokens {
			t.Errorf("context length for %s = %d, want legacy max_tokens %d", modelType, got, legacyMaxTokens)
		}
	}
	if got := maxOutputFromCatalog(modelInfo); got != maxOutput {
		t.Errorf("max output = %d, want %d", got, maxOutput)
	}
	if contextLengthFromCatalog(nil) != 0 || maxOutputFromCatalog(nil) != 0 {
		t.Error("a missing catalog entry has no window and no output cap")
	}
}
