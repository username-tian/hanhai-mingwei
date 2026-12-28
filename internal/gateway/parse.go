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

package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// A document parse the gateway runs. A provider's document parser is not
// always one request a caller could relay: MinerU's is three, and which one is
// asked is settled by the instance's address and by what the service says of
// itself when it is asked with its credential. A caller that holds neither
// cannot choose, so the whole parse is made here, and what it produced is
// handed back. It is a call like any other: the caller is authorized, the
// quotas are checked, and the call is recorded as a document parse, with the
// API that was asked.

// minerUErrorBodyBytes bounds what is read of an answer that is not the one a
// /file_parse request asked for. It is for the message of the failure, and an
// error page that says more than this says no more that matters.
const minerUErrorBodyBytes = 64 << 10

// parseDocument has the model the target names parse a document whole.
func (s *server) parseDocument(w *response, r *http.Request) {
	body, failure := readBody(w, r)
	if failure != nil {
		writeError(w, failure)
		return
	}
	var request protocol.ParseDocumentRequest
	if failure := decode(body, &request); failure != nil {
		writeError(w, failure)
		return
	}
	caller := modelconfig.Caller{UserID: strings.TrimSpace(request.Caller.UserID), TenantID: strings.TrimSpace(request.Caller.TenantID)}
	resolved, refusal := s.svc.resolveTarget(r.Context(), caller, request.Target, protocol.KindOCR)
	if refusal != nil {
		writeError(w, wireError(refusal))
		return
	}
	ref := reference(request.Target)
	if resolved.local {
		writeError(w, protocol.NewError(protocol.CodeBadRequest,
			"%s runs in the main service, which parses with it itself: the gateway makes no request to it", ref))
		return
	}
	if failure := resolved.servesCall(protocol.KindOCR, ref); failure != nil {
		writeError(w, wireError(failure))
		return
	}
	target := resolved.target
	if resolved.owningTeam {
		// The document is parsed as the team that owns the model, by nobody in
		// particular: that is the team its quota and its usage are counted to.
		caller = modelconfig.Caller{TenantID: target.TenantID}
	}
	if !isMinerUDriver(target.Driver) {
		writeError(w, protocol.NewError(protocol.CodeBadRequest,
			"the gateway runs the document parser of MinerU, and %s is not one of its models", ref))
		return
	}
	endpoint, failure := relayEndpoint(target)
	if failure != nil {
		writeError(w, failure)
		return
	}

	usage := &common.ModelUsage{
		UserID: caller.UserID, TenantID: caller.TenantID,
		ProviderName: target.ProviderName, InstanceID: target.InstanceID, ModelName: target.ModelName,
	}
	detail := map[string]any{}
	// The provider's drivers read who is calling off the context, as they do in
	// the main service.
	ctx := permission.WithIdentity(r.Context(), caller.UserID, caller.TenantID)
	var parsed protocol.ParsedDocument
	err := s.svc.Call(ctx, caller, target, KindParseFile, Request{Detail: detail}, func(ctx context.Context) (common.ModelUsage, error) {
		var callErr error
		parsed, callErr = parseMinerUDocument(ctx, &request.ParseDocument, endpoint, target, detail)
		return *usage, callErr
	})
	usage.APIKey = ""
	if err != nil {
		writeError(w, wireError(err))
		return
	}
	encoded, err := protocol.Encode(parsed)
	if err != nil {
		writeError(w, protocol.NewError(protocol.CodeProviderError, "encode what the model returned: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, protocol.CallResponse{Result: encoded, Usage: *usage})
}

// isMinerUDriver reports whether a provider's driver is MinerU's, self-hosted
// or hosted.
func isMinerUDriver(driver models.ModelDriver) bool {
	if driver == nil {
		return false
	}
	name := strings.ToLower(driver.Name())
	return name == "mineru" || name == "mineru.net"
}

// parseMinerUDocument has MinerU parse a document, and says which of its APIs
// it asked. The address settles whether the service is the hosted site, which
// takes a submitted document and answers from its own storage. A self-hosted
// one is asked, with its credential, whether it speaks MinerU 4's API; a
// service that answers nothing has failed the call as much as one that fails
// the parse itself.
func parseMinerUDocument(ctx context.Context, document *protocol.ParseDocument, endpoint string, target *modelconfig.Target, detail map[string]any) (protocol.ParsedDocument, error) {
	ctx, cancel := context.WithTimeout(ctx, minerUParseTimeout(document.TimeoutSeconds))
	defer cancel()
	mode := protocol.ParseModeFileParse
	switch {
	case models.IsMinerUCloudBase(endpoint):
		mode = protocol.ParseModeCloud
	default:
		speaksV1, err := models.MinerUSupportsV1(ctx, endpoint, minerUCard(target))
		if err != nil {
			return protocol.ParsedDocument{}, fmt.Errorf("MinerU probe: %w", err)
		}
		if speaksV1 {
			mode = protocol.ParseModeV1
		}
	}
	return parseMinerUWith(ctx, mode, document, endpoint, target, detail)
}

// parseMinerUWith has MinerU parse a document through one of its APIs. The
// caller's document settings name an engine and where it is to be found, and
// the model's own saved settings complete what they leave out.
//
// What is refused here is refused by the configuration, not by the service: an
// API that cannot leave formulas or tables out is asked to, or an engine is
// named that the API has no use for. The refusal is the gateway's own, which
// says that asking another instance of the same model would come to the same.
func parseMinerUWith(ctx context.Context, mode string, document *protocol.ParseDocument, endpoint string, target *modelconfig.Target, detail map[string]any) (protocol.ParsedDocument, error) {
	detail["parse_mode"] = mode
	// A parse method the APIs do not know is their own choice.
	request := *document
	request.ParseMethod = models.MinerUV1OCRMode(document.ParseMethod)
	document = &request
	card := minerUCard(target)
	backend := models.ResolveMinerUBackend(document.Backend, card)
	serverURL := models.ResolveMinerUServerURL(document.ServerURL, card)
	whole := document.FormulaEnable && document.TableEnable
	var (
		parsed protocol.ParsedDocument
		err    error
	)
	switch mode {
	case protocol.ParseModeCloud:
		if !whole {
			return protocol.ParsedDocument{}, badRequest("MinerU cloud does not support disabling formula or table extraction")
		}
		if err = models.ValidateMinerUConfigForAPI(backend, serverURL, true); err != nil {
			return protocol.ParsedDocument{}, badRequest("%v", err)
		}
		var result *models.MinerUV1Result
		result, err = models.ParseMinerUCloud(ctx, endpoint, card, document.FileName, document.Content, backend, document.ParseMethod, document.Language)
		if err == nil {
			parsed = parsedOf(result)
		}
	case protocol.ParseModeV1:
		if err = models.ValidateMinerUConfigForAPI(backend, serverURL, true); err != nil {
			return protocol.ParsedDocument{}, badRequest("MinerU config: %v", err)
		}
		// V1's job request has no switches for what is extracted, so a choice it
		// cannot make is refused before anything is uploaded.
		if !whole {
			return protocol.ParsedDocument{}, badRequest("MinerU V1 does not support disabling formula or table extraction; use a /file_parse server to configure these switches")
		}
		var result *models.MinerUV1Result
		result, err = models.ParseMinerUV1(ctx, endpoint, card, document.FileName, document.Content, backend, document.ParseMethod, minerUParseTimeout(document.TimeoutSeconds))
		if err == nil {
			parsed = parsedOf(result)
		}
	default:
		// The old API takes the document and the switches in one form, and
		// answers with an archive. What it cannot be asked for is refused here
		// before the document is sent anywhere: an engine it has no use for, and
		// one that needs the address of the model server where none is named.
		if err = models.ValidateMinerUConfigForAPI(backend, serverURL, false); err != nil {
			return protocol.ParsedDocument{}, badRequest("MinerU config: %v", err)
		}
		var zip []byte
		zip, err = minerUFileParse(ctx, document, endpoint, target, backend, serverURL)
		if err == nil {
			parsed = protocol.ParsedDocument{Zip: zip}
		}
	}
	if err != nil {
		return protocol.ParsedDocument{}, fmt.Errorf("MinerU %s: %w", mode, err)
	}
	parsed.Mode = mode
	return parsed, nil
}

// parsedOf is what the V1 APIs produced, as the caller is handed it.
func parsedOf(result *models.MinerUV1Result) protocol.ParsedDocument {
	if result == nil {
		return protocol.ParsedDocument{}
	}
	return protocol.ParsedDocument{Markdown: result.Markdown, Zip: result.Zip}
}

// minerUFileParse sends a document to a MinerU service's /file_parse and reads
// the archive it answers with. The form is the caller's document and its
// settings; the credential is the instance's, and it goes where the service
// reads it, as its driver puts it.
func minerUFileParse(ctx context.Context, document *protocol.ParseDocument, endpoint string, target *modelconfig.Target, backend, serverURL string) ([]byte, error) {
	body, contentType, err := models.MinerUFileParseForm(models.MinerUFileParse{
		Content: document.Content, ParseMethod: document.ParseMethod, Language: document.Language,
		Backend: backend, ServerURL: serverURL,
		FormulaEnable: document.FormulaEnable, TableEnable: document.TableEnable,
	})
	if err != nil {
		return nil, err
	}
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/file_parse", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	upstream.Header.Set("Content-Type", contentType)
	if token := relayToken(target); token != "" {
		upstream.Header.Set("Authorization", "Bearer "+token)
	}
	// The old API is a service its owner runs where they choose, and was asked
	// with no guard on the address but its scheme.
	response, err := relayClient(false).Do(upstream)
	if err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, minerUErrorBodyBytes))
		if readErr != nil {
			return nil, fmt.Errorf("HTTP %d: read error response: %w", response.StatusCode, readErr)
		}
		return nil, fmt.Errorf("HTTP %d: %w", response.StatusCode,
			&models.APIStatusError{Status: response.StatusCode, Body: minerUErrorText(raw)})
	}
	zip, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(zip) == 0 {
		return nil, fmt.Errorf("empty response")
	}
	return zip, nil
}

// minerUErrorText is what an answer that is not the one asked for says. An
// HTML page is not an API's answer: it says the address is a site's front end
// and not its API, which is what the caller needs to know.
func minerUErrorText(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "<!doctype") || strings.HasPrefix(lower, "<html") {
		return "HTML error page; the MinerU base URL is not an API endpoint"
	}
	return text
}

// minerUCard is the instance's credential as it was saved, which for MinerU is
// a card: the token, and the settings of its service with it.
func minerUCard(target *modelconfig.Target) string {
	if config := target.APIConfig; config != nil && config.ApiKey != nil {
		return *config.ApiKey
	}
	return ""
}

// minerUParseTimeout is how long a parse may take, as the caller's document
// settings bounded it, or as long as a parse of MinerU's takes when they did
// not.
func minerUParseTimeout(seconds int) time.Duration {
	if seconds <= 0 {
		return models.DefaultMinerUV1ParseTimeout
	}
	return time.Duration(seconds) * time.Second
}
