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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/utility/modelcontext"
)

// Capabilities is what a model can do, as the team tagged it on the
// tenant_model row and as the provider catalog completes it.
type Capabilities struct {
	// ContextLength is the input window in tokens.
	ContextLength int `json:"context_length"`
	// Vision says the model reads images.
	Vision bool `json:"vision"`
	// Tools says the model can call tools.
	Tools bool `json:"tools"`
	// Local says the model runs on the organization's own machines rather
	// than an external service.
	Local bool `json:"local"`
	// Thinking says whether the model can think deeply and which request
	// dialect switches it on.
	Thinking Thinking `json:"thinking"`
}

// Thinking says whether a model can think deeply, and which request dialect
// switches it on.
type Thinking struct {
	// Supported says whether the model can think deeply. The catalog says so
	// for a model it knows; the row's boolean thinking tag, which AddModel
	// writes from the catalog, says so for one it does not.
	Supported bool `json:"supported"`
	// Dialect is "" when the driver's own mapping for the provider switches
	// thinking on, or one of "zhipu", "qwen" and "openrouter".
	Dialect string `json:"dialect"`
}

// The request dialects a thinking_dialect tag may name.
const (
	DialectZhipu      = "zhipu"
	DialectQwen       = "qwen"
	DialectOpenRouter = "openrouter"
)

// ThinkingDialects lists the request dialects a thinking_dialect tag may name,
// in a stable order. The empty dialect is not among them: it is the absence of
// the tag, and leaves thinking to the driver's own mapping.
var ThinkingDialects = [...]string{DialectZhipu, DialectQwen, DialectOpenRouter}

// knownDialect reports whether a tag value names one of the request dialects,
// whatever its spacing and case.
func knownDialect(dialect string) bool {
	dialect = strings.ToLower(strings.TrimSpace(dialect))
	for _, candidate := range ThinkingDialects {
		if dialect == candidate {
			return true
		}
	}
	return false
}

// capabilityTags are the fields of a tenant model's extra JSON that describe
// the model itself. Every tag is optional; a row that leaves one out falls
// back to what the provider catalog says, which is what every row written
// before the tags existed does.
//
// The "thinking" field is not one of them: it is the boolean AddModel writes
// from the catalog and says whether the model thinks by default.
type capabilityTags struct {
	fields map[string]json.RawMessage
}

// decodeCapabilityTags reads the tags of a tenant model row. The row's other
// fields may hold anything, so a value that is not a JSON object leaves every
// tag unset.
func decodeCapabilityTags(extra string) capabilityTags {
	var tags capabilityTags
	if strings.TrimSpace(extra) == "" {
		return tags
	}
	_ = json.Unmarshal([]byte(extra), &tags.fields)
	return tags
}

// bool reads a boolean tag. Besides true and false it accepts what a settings
// form may send: the strings "true" and "false", and a number.
func (t capabilityTags) bool(name string) (value, ok bool) {
	raw, ok := t.fields[name]
	if !ok || isJSONNull(raw) {
		return false, false
	}
	var flag bool
	if err := json.Unmarshal(raw, &flag); err == nil {
		return flag, true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return strings.EqualFold(strings.TrimSpace(text), "true"), true
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		return number != 0, true
	}
	return false, false
}

// int reads an integer tag, given as a number or as a numeric string.
func (t capabilityTags) int(name string) (int64, bool) {
	raw, ok := t.fields[name]
	if !ok || isJSONNull(raw) {
		return 0, false
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		return int64(number), true
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, false
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil {
		return 0, false
	}
	return int64(number), true
}

// dialect reads the thinking_dialect tag as one of the request dialects. A tag
// that names none of them, or is not a string, names none: thinking is left to
// the driver's own mapping, which is where a dialect nobody knows ends up
// anyway.
func (t capabilityTags) dialect() string {
	raw, ok := t.fields["thinking_dialect"]
	if !ok {
		return ""
	}
	var dialect string
	if isJSONNull(raw) || json.Unmarshal(raw, &dialect) != nil || !knownDialect(dialect) {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(dialect))
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// capabilitiesOf reads the capability tags of a tenant model row. catalog is
// the provider catalog entry with the row's settings already applied, and may
// be nil when the catalog does not know the model. instanceAPIKey is the
// credential configuration of the provider instance, which may carry a legacy
// is_tools flag.
func capabilitiesOf(extra string, catalog *modelModule.Model, instanceAPIKey string) Capabilities {
	tags := decodeCapabilityTags(extra)
	capabilities := Capabilities{
		ContextLength: contextLengthFromCatalog(catalog),
		Vision:        supportsVision(catalog),
		Tools:         catalog != nil && catalog.Tools != nil && catalog.Tools.Support,
		Thinking: Thinking{
			Supported: catalog != nil && catalog.Thinking != nil,
			Dialect:   tags.dialect(),
		},
	}
	// max_tokens on a persisted row predates context_length and meant the
	// same thing, so the catalog value already carries it; the tag wins.
	if length, ok := tags.int("context_length"); ok && length > 0 {
		capabilities.ContextLength = int(length)
	}
	if vision, ok := tags.bool("vision"); ok {
		capabilities.Vision = vision
	}
	// is_tools is the tool switch of rows written before the tags existed, on
	// the row or in the credential configuration of the provider instance. A
	// tools tag is newer than both and wins.
	if supported, ok := extraToolSupport(extra); ok {
		capabilities.Tools = supported
	} else if supported, ok := extraToolSupport(instanceAPIKey); ok {
		capabilities.Tools = supported
	}
	if tools, ok := tags.bool("tools"); ok {
		capabilities.Tools = tools
	}
	if local, ok := tags.bool("local"); ok {
		capabilities.Local = local
	}
	return capabilities
}

// CapabilitiesOf reads the capability tags of a tenant model row the way
// Resolve does, with the catalog of providerName completing what the row
// leaves unset. The credential configuration of the provider instance is not
// consulted, so no credential is read, and neither is the model's allow list.
func CapabilitiesOf(model *entity.TenantModel, providerName string) (Capabilities, error) {
	if model == nil {
		return Capabilities{}, nil
	}
	catalogName := modelModule.CatalogProviderName(providerName)
	catalog, _ := dao.GetModelProviderManager().GetModelByName(catalogName, model.ModelName)
	catalog, err := modelInfoWithTenantExtra(catalog, model)
	if err != nil {
		return Capabilities{}, fmt.Errorf("%w: read model metadata: %v", ErrConfigUnavailable, err)
	}
	return capabilitiesOf(model.Extra, catalog, ""), nil
}

// ValidateTags checks the capability tags a caller sets on a tenant model row,
// as AddModel and AlterModel receive them. A tag that is absent or null is
// fine. One that is set has to be a value the resolver reads back: a boolean
// for the switches, a whole number of tokens of zero or more for the context
// length, and one of the known request dialects for thinking_dialect.
//
// The allow list is not a tag: it has a table of its own, and a request that
// puts it in extra is refused rather than stored where nothing reads it.
func ValidateTags(tags map[string]any) error {
	for _, name := range []string{"vision", "tools", "local", "thinking"} {
		if value, ok := tags[name]; ok && value != nil {
			if _, isBoolean := value.(bool); !isBoolean {
				return fmt.Errorf("%s must be true or false", name)
			}
		}
	}
	if value, ok := tags["context_length"]; ok && value != nil {
		if _, ok := contextLengthValue(value); !ok {
			return errors.New("context_length must be a whole number of tokens, zero or more")
		}
	}
	if value, ok := tags["thinking_dialect"]; ok && value != nil {
		dialect, isText := value.(string)
		if !isText || (strings.TrimSpace(dialect) != "" && !knownDialect(dialect)) {
			return fmt.Errorf("thinking_dialect must be empty or one of %s", strings.Join(ThinkingDialects[:], ", "))
		}
	}
	if _, ok := tags["allow_users"]; ok {
		return errors.New("allow_users does not belong in extra: it is the allow_users field of the model update")
	}
	return nil
}

// contextLengthValue reads a context_length tag a caller sets: a number, or a
// numeric string as a settings form sends, that is whole and not negative.
func contextLengthValue(value any) (int64, bool) {
	var number float64
	switch value := value.(type) {
	case float64:
		number = value
	case int:
		number = float64(value)
	case int64:
		number = float64(value)
	case json.Number:
		parsed, err := value.Float64()
		if err != nil {
			return 0, false
		}
		number = parsed
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return 0, false
		}
		number = parsed
	default:
		return 0, false
	}
	if number < 0 || number > math.MaxInt32 || number != math.Trunc(number) {
		return 0, false
	}
	return int64(number), true
}

func extraToolSupport(extra string) (bool, bool) {
	if strings.TrimSpace(extra) == "" {
		return false, false
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(extra), &fields); err != nil {
		return false, false
	}
	value, ok := fields["is_tools"]
	if !ok {
		return false, false
	}
	switch value := value.(type) {
	case bool:
		return value, true
	case string:
		return strings.EqualFold(strings.TrimSpace(value), "true"), true
	case float64:
		return value != 0, true
	default:
		return false, false
	}
}

func supportsVision(catalog *modelModule.Model) bool {
	if catalog == nil {
		return false
	}
	for _, modelType := range catalog.ModelTypes {
		if entity.ModelTypeFromString(modelType).Has(entity.ModelTypeImage2Text) {
			return true
		}
	}
	return false
}

// tenantModelExtra contains the fields of a tenant model row's extra JSON that
// resolution consumes. Other provider-specific fields remain valid and are
// ignored.
type tenantModelExtra struct {
	MaxTokens    json.RawMessage `json:"max_tokens"`
	ModelTypes   []string        `json:"model_types"`
	MaxDimension *int            `json:"max_dimension"`
	MaxBatchSize *int            `json:"max_batch_size"`
	Dimensions   []int           `json:"dimensions"`
	// Thinking is the boolean AddModel writes for a model the catalog says can
	// think: whether it does so by default.
	Thinking *bool `json:"thinking"`
}

// modelInfoWithTenantExtra overlays a tenant model row's settings onto the
// provider catalog entry. Neither input is changed: the result is a copy, and
// it stands in for the catalog entry when the catalog has none.
func modelInfoWithTenantExtra(modelInfo *modelModule.Model, modelEntity *entity.TenantModel) (*modelModule.Model, error) {
	if modelEntity == nil {
		return modelInfo, nil
	}

	model := modelModule.Model{Name: modelEntity.ModelName}
	if modelInfo != nil {
		model = *modelInfo
		model.ModelTypes = append([]string(nil), modelInfo.ModelTypes...)
		model.Dimensions = append([]int(nil), modelInfo.Dimensions...)
		model.Alias = append([]string(nil), modelInfo.Alias...)
		if modelInfo.ModelTypeMap != nil {
			model.ModelTypeMap = make(map[string]bool, len(modelInfo.ModelTypeMap))
			for modelType, enabled := range modelInfo.ModelTypeMap {
				model.ModelTypeMap[modelType] = enabled
			}
		}
		if modelInfo.Thinking != nil {
			thinking := *modelInfo.Thinking
			model.Thinking = &thinking
		}
	}
	documentParseSupported := model.ModelTypeMap["doc_parse"]

	if modelEntity.ModelType != 0 {
		setModelInfoTypes(&model, entity.ModelType(modelEntity.ModelType))
		if documentParseSupported {
			model.ModelTypeMap["doc_parse"] = true
		}
	}

	if strings.TrimSpace(modelEntity.Extra) == "" {
		return &model, nil
	}
	var extra tenantModelExtra
	if err := json.Unmarshal([]byte(modelEntity.Extra), &extra); err != nil {
		return nil, err
	}

	if maxTokens := modelcontext.MaxTokensFromJSON(extra.MaxTokens); maxTokens > 0 {
		contextLength := maxTokens
		model.ContextLength = &contextLength
	}
	if modelEntity.ModelType == 0 && len(extra.ModelTypes) > 0 {
		model.ModelTypes = append([]string(nil), extra.ModelTypes...)
		model.ModelTypeMap = make(map[string]bool, len(extra.ModelTypes))
		for _, modelType := range extra.ModelTypes {
			model.ModelTypeMap[modelType] = true
		}
		if documentParseSupported {
			model.ModelTypeMap["doc_parse"] = true
		}
	}
	if extra.MaxDimension != nil && *extra.MaxDimension > 0 {
		model.MaxDimension = extra.MaxDimension
	}
	if extra.MaxBatchSize != nil && *extra.MaxBatchSize > 0 {
		model.MaxBatchSize = extra.MaxBatchSize
	}
	if len(extra.Dimensions) > 0 {
		model.Dimensions = append([]int(nil), extra.Dimensions...)
	}
	if extra.Thinking != nil {
		if model.Thinking == nil {
			model.Thinking = &modelModule.ModelThinking{}
		}
		model.Thinking.DefaultValue = *extra.Thinking
	}

	return &model, nil
}

func setModelInfoTypes(modelInfo *modelModule.Model, modelTypes entity.ModelType) {
	if modelInfo == nil {
		return
	}
	modelInfo.ModelTypes = modelTypes.HumanReadable()
	modelInfo.ModelTypeMap = make(map[string]bool, len(modelInfo.ModelTypes))
	for _, modelType := range modelInfo.ModelTypes {
		modelInfo.ModelTypeMap[modelType] = true
	}
}

func contextLengthFromCatalog(modelInfo *modelModule.Model) int {
	if modelInfo == nil {
		return 0
	}
	if modelInfo.ContextLength != nil && *modelInfo.ContextLength > 0 {
		return *modelInfo.ContextLength
	}
	// max_tokens on persisted tenant/catalog model rows predates the split
	// between context_length and max_output. It represented the model's
	// context/input window, so never treat it as an output-generation cap.
	if modelInfo.MaxTokens != nil && *modelInfo.MaxTokens > 0 {
		return *modelInfo.MaxTokens
	}
	return 0
}

func maxOutputFromCatalog(modelInfo *modelModule.Model) int {
	if modelInfo == nil || modelInfo.MaxOutput == nil || *modelInfo.MaxOutput <= 0 {
		return 0
	}
	return *modelInfo.MaxOutput
}
