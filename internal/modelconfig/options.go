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
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"hanhai-mingwei/internal/entity"
	modelModule "hanhai-mingwei/internal/entity/models"
)

// A model's configuration holds settings that are not secrets next to the
// credential: how long a parser may take, which of a provider's engines to
// ask for, what a scoring model can be asked. The document parsers of the main
// service read them to shape a request they make themselves, and a canvas
// node reads them to know what it may ask a model, so they are described with
// the model, as is the one thing about the instance's address a caller that
// makes a request itself needs: its path. Only what is named here is read out:
// a field is in these lists because it says how a provider is used, and
// nothing that opens anything is.

// instanceOptionFields are the fields of a provider instance's credential card
// that are settings of its parsers, each under its lower-case name or the
// environment variable's spelling of it.
var instanceOptionFields = []string{
	"mineru_backend", "mineru_server_url", "mineru_timeout", "mineru_timeout_seconds",
	"monkeyocr_backend", "monkeyocr_server_url",
	"monkeyocrv2_timeout",
	"unlimited_ocr_timeout",
	"paddleocr_timeout", "paddleocr_timeout_seconds",
}

// modelOptionFields are the fields of a model row's own settings that say how
// the SoMark parser behind it reads a document. Explicit settings of the
// document's parser setup win over them.
var modelOptionFields = []string{
	"somark_image_format", "somark_formula_format", "somark_table_format", "somark_cs_format",
	"somark_enable_text_cross_page", "somark_enable_table_cross_page",
	"somark_enable_title_level_recognition", "somark_enable_inline_image",
	"somark_enable_table_image", "somark_enable_image_understanding", "somark_keep_header_footer",
}

// scoringOptionFields are the fields of a scoring model's own settings that
// say what it can be asked: whether it reads an image, and which kinds of
// answer it gives. They are flags, and they are read as text the way the model's
// row holds them: "true" or "false", "1" or "0", or the word that was saved.
var scoringOptionFields = []string{
	"supports_image", "supports_box", "supports_noul", "supports_score", "supports_fields",
	"supports_field_text", "supports_field_number", "supports_field_date", "supports_field_time",
	"supports_field_datetime", "supports_field_duration", "supports_field_list",
	"supports_field_estimate", "supports_field_forecast",
}

// readableOptions is the settings of a model and of the instance that serves
// it that its caller may read. Nothing is invented: a field the configuration
// does not hold is left out, and so is one it holds empty.
func readableOptions(modelEntity *entity.TenantModel, instance *entity.TenantModelInstance) map[string]string {
	options := map[string]string{}
	card := ""
	if instance != nil {
		card = instance.APIKey
	}
	for _, field := range instanceOptionFields {
		if value := strings.TrimSpace(modelModule.ProviderJSONConfigValue(card, field, strings.ToUpper(field))); value != "" {
			options[field] = value
		}
	}
	if modelEntity == nil || strings.TrimSpace(modelEntity.Extra) == "" {
		return options
	}
	var extra map[string]any
	if err := json.Unmarshal([]byte(modelEntity.Extra), &extra); err != nil {
		return options
	}
	for _, field := range slices.Concat(modelOptionFields, scoringOptionFields) {
		if value, ok := extra[field]; ok && value != nil {
			if text := optionText(value); text != "" {
				options[field] = text
			}
		}
	}
	return options
}

// optionText is a setting as text. A flag saved as a number is "1" or "0", as
// a flag saved as a boolean is "true" or "false", so that both read the same
// to a caller that asks whether it is set.
func optionText(value any) string {
	switch typed := value.(type) {
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		if typed != 0 {
			return "1"
		}
		return "0"
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

// basePathOption names, in a model's options, the path of the address a call
// to its instance is made at. A caller that makes the provider's request
// itself cannot know it, and providers differ in whether a request's path is
// appended to it or takes its place.
const basePathOption = "base_path"

// withBasePath adds to a model's options the path of the address its instance
// is called at, found the way the code that calls a provider finds it: the
// address the instance saved, as it was saved; then what the provider's driver
// says for a driver that keeps its address in its credential card or in the
// deployment's settings for it; then the catalog's address for the provider in
// the instance's region, or in its default one. The path is all that is told
// of it. No scheme, host, port, user, query or fragment is in it, and an
// instance with no address to find adds nothing.
func withBasePath(options map[string]string, driver modelModule.ModelDriver, config *modelModule.APIConfig, catalog map[string]string) map[string]string {
	if config != nil && config.BaseURL != nil && strings.TrimSpace(*config.BaseURL) != "" {
		return withURLPath(options, *config.BaseURL)
	}
	if getter, ok := driver.(interface {
		GetBaseURL(*modelModule.APIConfig) (string, error)
	}); ok {
		if base, err := getter.GetBaseURL(config); err == nil {
			return withURLPath(options, base)
		}
		return options
	}
	region := ""
	if config != nil && config.Region != nil {
		region = strings.TrimSpace(*config.Region)
	}
	if base := catalog[region]; base != "" {
		return withURLPath(options, base)
	}
	// A region the catalog has no address for is the provider's default one,
	// as a driver reads it.
	if base := catalog["default"]; base != "" {
		return withURLPath(options, base)
	}
	return options
}

func withURLPath(options map[string]string, base string) map[string]string {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return options
	}
	if options == nil {
		options = map[string]string{}
	}
	// The path as it was written: an address whose path has an escaped
	// character in it keeps it escaped, and one that names no path names the
	// root of its instance.
	options[basePathOption] = parsed.EscapedPath()
	return options
}

// WithBasePathOf adds to a model's options the path of the address base, the
// way a model resolved with a driver carries it. It is for a model whose
// provider has no driver, where the gateway is the one that finds the address.
func WithBasePathOf(options map[string]string, base string) map[string]string {
	return withURLPath(options, base)
}
