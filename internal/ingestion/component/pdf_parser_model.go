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

package component

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/ingestion/component/schema"
	"hanhai-mingwei/internal/parser/parser"
)

// tenantPDFParserEngine identifies the two parser backends that are reached as
// a service by requests the parser writes itself, SoMark and OpenDataLoader,
// and are not a model driver a typed model is built on. Their address and
// their credential stay with the model gateway, which makes each request.
func tenantPDFParserEngine(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "somark":
		return "somark"
	case "opendataloader":
		return "opendataloader"
	}
	return ""
}

// somarkModelOptions are the SoMark parser's settings that a model of it may
// carry. The gateway names them with the model; a setting the parser's setup
// states itself wins.
var somarkModelOptions = []string{
	"somark_image_format", "somark_formula_format", "somark_table_format", "somark_cs_format",
	"somark_enable_text_cross_page", "somark_enable_table_cross_page",
	"somark_enable_title_level_recognition", "somark_enable_inline_image",
	"somark_enable_table_image", "somark_enable_image_understanding", "somark_keep_header_footer",
}

// maybeDispatchTenantPDFParser resolves an explicit model at execution time.
// Bare engine names retain setup/environment-based parsing. A selected tenant
// reference never falls back to another instance, environment settings or VLM.
func maybeDispatchTenantPDFParser(ctx context.Context, db *gorm.DB, filename string, binary []byte, tenantID string, setup schema.ParserSetup) (parser.ParseResult, bool, error) {
	selector, selected := resolvePDFVisionModelID(setup)
	if !selected {
		return parser.ParseResult{}, false, nil
	}
	engine := ""
	if strings.Contains(selector, "@") {
		modelName, instanceName, providerName, err := common.ParseCompositeModelName(selector)
		engine = tenantPDFParserEngine(providerName)
		if engine == "" {
			return parser.ParseResult{}, false, nil
		}
		if err != nil || strings.TrimSpace(modelName) == "" || strings.TrimSpace(instanceName) == "" {
			return parser.ParseResult{}, true, fmt.Errorf("parser: invalid %s model reference", engine)
		}
	}
	if db == nil {
		if engine == "" {
			return parser.ParseResult{}, false, nil
		}
		return parser.ParseResult{}, true, fmt.Errorf("parser: %s model resolution requires a database", engine)
	}

	// What a bare selection names is read before anything is built for it, and
	// without a type: these parsers are taken only by a model of theirs, and a
	// selection naming any other model is left to the dispatch that is its own.
	if engine == "" {
		described, err := describeModel(ctx, tenantID, protocol.RefTarget(selector, ""))
		if err != nil {
			return parser.ParseResult{}, true, fmt.Errorf("parser: tenant PDF model lookup: %w", err)
		}
		if engine = tenantPDFParserEngine(described.Info.ProviderName); engine == "" {
			return parser.ParseResult{}, false, nil
		}
	}
	// The selection is read once more as the OCR model a call would be made to:
	// within the team, active, and of the type these parsers need.
	reference := protocol.RefTarget(selector, entity.ModelTypeOCR.String())
	described, err := describeModel(ctx, tenantID, reference)
	if err != nil {
		return parser.ParseResult{}, true, fmt.Errorf("parser: tenant PDF model lookup: %w", err)
	}

	options := maps.Clone(setup)
	var driver *client.Driver
	if engine == "somark" {
		resolved, err := gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, selector)
		if err != nil {
			return parser.ParseResult{}, true, fmt.Errorf("parser: tenant PDF model lookup: %w", err)
		}
		if !strings.EqualFold(resolved.Name(), "somark") {
			return parser.ParseResult{}, true, fmt.Errorf(
				"parser: SoMark requires a SoMark OCR model; found %q. Please add a SoMark OCR model to your tenant", resolved.Name())
		}
		driver = resolved
		// Only non-secret parser options belong here. Explicit pipeline options
		// win; the credential and the endpoint always come from the selected
		// instance, and stay with the gateway.
		for _, key := range somarkModelOptions {
			value, saved := resolved.Resolution().Options[key]
			if !saved {
				continue
			}
			if _, explicit := options[key]; explicit {
				continue
			}
			if strings.HasSuffix(key, "_format") {
				options[key] = value
				continue
			}
			flag, valid := savedFlag(value)
			if !valid {
				return parser.ParseResult{}, true, fmt.Errorf("parser: invalid selected PDF model option %s", key)
			}
			options[key] = flag
		}
	} else {
		// OpenDataLoader has no driver of its own: its service is reached by
		// relayed requests alone, and the gateway resolves the model on each.
		driver = relayDriver(ctx, tenantID, reference, described)
	}

	pdf := parser.NewPDFParser()
	pdf.ConfigureFromSetup(options)
	pdf.ParseMethod = engine
	pdf.UseTenantModelConfig = true
	pdf.Do = relayTransport(driver)
	if engine == "somark" {
		// SoMark reads its key from a field of its form. The parser writes the
		// gateway's marker there, and the gateway puts the instance's key in its
		// place and in nowhere else.
		pdf.SoMarkAPIKey = protocol.RelayCredential
	}
	result := pdf.ParseWithResult(ctx, filename, binary)
	if result.Err != nil {
		return result, true, result.Err
	}
	if result.File == nil {
		result.File = make(map[string]any)
	}
	result.File["parse_method"] = selector
	return result, true, nil
}

// savedFlag reads a parser setting the gateway named with a model, as the
// flag the parser's setup holds it: "true" or "1" set, "false" or "0" not.
func savedFlag(value string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}
