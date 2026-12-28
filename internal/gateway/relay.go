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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// A relay is one HTTP request the gateway makes, for a caller, to the
// provider instance behind a model. It is for a provider whose protocol no
// call kind carries whole: a document parser that answers with an archive, a
// task that is asked for its result later. The caller names a path on the
// instance and sends the body; the address of the instance and its credential
// stay here, the request is proved the way the provider's driver proves its
// own, and the provider's answer is streamed back as it is.
//
// The request goes to the instance and nowhere else. The path names no other
// host, a redirect is passed on and not followed, and nothing the caller put
// in the place of a credential is sent: a caller that holds no credential
// cannot make the gateway spend one anywhere but on the instance that saved it.

// errNoEndpoint is a model whose instance has no address a request could be
// sent to. Its cause name crosses the wire, for a caller that has an address
// of its own for the provider.
var errNoEndpoint = errors.New("the model's instance has no endpoint")

// relayKeepOut is what never travels from a caller's headers into a relayed
// request. The credentials are the gateway's to set, from the instance's own.
// What says how a request is framed, kept alive or coded is decided here too:
// the transport frames the body itself, and it asks for the coding it can read,
// so that what comes back is the provider's answer and not a coded copy of it.
var relayKeepOut = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"cookie":              {},
	"api-key":             {},
	"x-api-key":           {},
	"x-goog-api-key":      {},
	"host":                {},
	"content-length":      {},
	"transfer-encoding":   {},
	"connection":          {},
	"keep-alive":          {},
	"te":                  {},
	"trailer":             {},
	"upgrade":             {},
	"proxy-authenticate":  {},
	"expect":              {},
	"accept-encoding":     {},
}

// relayMethods are the methods a relay makes. CONNECT and TRACE are not among
// them: the first is for opening a tunnel, which a relay is not, and the second
// sends back what it was sent.
var relayMethods = map[string]struct{}{
	http.MethodGet: {}, http.MethodHead: {}, http.MethodPost: {}, http.MethodPut: {},
	http.MethodPatch: {}, http.MethodDelete: {}, http.MethodOptions: {},
}

// relayCopyBuffer is how much of the provider's answer is read before it is
// written on. An answer that arrives in pieces is written piece by piece.
const relayCopyBuffer = 32 << 10

// relay makes the request a caller asked for and streams the provider's answer
// back. The call goes the one way there is: the caller is authorized, the
// quotas are checked, and what the request did is recorded, whether the
// provider answered as hoped or not. A refusal keeps the request from being
// made and is answered as the gateway's own; once the provider has answered,
// its status and its body are the caller's, whatever they are.
//
// A poll of an earlier request is authorized and recorded the same way, and
// the quotas are not read for it: the request that gave the provider the task
// was counted. It is one only where the gateway can see it is, by relayPoll.
func (s *server) relay(w *response, r *http.Request) {
	body, failure := readBody(w, r)
	if failure != nil {
		writeError(w, failure)
		return
	}
	var request protocol.RelayRequest
	if failure := decode(body, &request); failure != nil {
		writeError(w, failure)
		return
	}
	method, path, failure := relayAim(&request)
	if failure != nil {
		writeError(w, failure)
		return
	}
	caller := modelconfig.Caller{UserID: strings.TrimSpace(request.Caller.UserID), TenantID: strings.TrimSpace(request.Caller.TenantID)}
	// A model of any type can be relayed to, since what is asked of it is the
	// caller's to know. It is held to everything a call is: resolved for the
	// caller, with its allow list read. A model that runs in the main service
	// has no instance to send to.
	resolved, refusal := s.svc.resolveTarget(r.Context(), caller, request.Target, "")
	if refusal != nil {
		writeError(w, wireError(refusal))
		return
	}
	if resolved.local {
		writeError(w, protocol.NewError(protocol.CodeBadRequest,
			"%s runs in the main service, which calls it itself: the gateway makes no request to it", reference(request.Target)))
		return
	}
	target := resolved.target
	if resolved.owningTeam {
		// The request is made as the team that owns the model, by nobody in
		// particular: that is the team its quota and its usage are counted to.
		caller = modelconfig.Caller{TenantID: target.TenantID}
	}
	poll, failure := relayPoll(&request, target, method, path)
	if failure != nil {
		writeError(w, failure)
		return
	}
	endpoint, failure := relayEndpoint(target)
	if failure != nil {
		writeError(w, failure)
		return
	}
	upstream, failure := relayUpstream(r.Context(), &request, method, path, endpoint, target)
	if failure != nil {
		writeError(w, failure)
		return
	}

	usage := &common.ModelUsage{
		UserID: caller.UserID, TenantID: caller.TenantID,
		ProviderName: target.ProviderName, InstanceID: target.InstanceID, ModelName: target.ModelName,
	}
	// The method and the path are known now; the status the provider answers
	// with is added once it has. What the path asks for is left out of the
	// record.
	relayPath, _, _ := strings.Cut(path, "?")
	detail := map[string]any{"relay_method": method, "relay_path": relayPath}
	ctx := permission.WithIdentity(r.Context(), caller.UserID, caller.TenantID)
	err := s.svc.Call(ctx, caller, target, KindRelay, Request{Poll: poll, Detail: detail}, func(ctx context.Context) (common.ModelUsage, error) {
		return relayExchange(ctx, w, upstream, target, usage, detail)
	})
	if err != nil && !w.written {
		writeError(w, wireError(err))
	}
}

// relayPoll says of a relay request that calls itself a poll whether it is
// one: the request by which the model's provider is asked for the result of a
// task it was given, which protocol.RelayPollRoute knows. A poll is recorded
// and is not held to the call quotas, so nothing else may go as one: a request
// that says it is a poll and is not the reading of a result is refused, before
// the provider is asked anything.
func relayPoll(request *protocol.RelayRequest, target *modelconfig.Target, method, path string) (bool, *protocol.Error) {
	if !request.Poll {
		return false, nil
	}
	if target.Driver != nil && protocol.RelayPollRoute(target.Driver.Name(), method, path) {
		return true, nil
	}
	place, _, _ := strings.Cut(path, "?")
	return false, protocol.NewError(protocol.CodeBadRequest,
		"a poll of a relay reads the result of a task the model's provider was given, and %s %s is not one", method, place)
}

// relayAim is the method and the place a relay request goes to: what the
// gateway makes of what the caller asked for, or why it makes nothing of it.
func relayAim(request *protocol.RelayRequest) (method, path string, failure *protocol.Error) {
	method = strings.ToUpper(strings.TrimSpace(request.Method))
	if _, allowed := relayMethods[method]; !allowed {
		return "", "", protocol.NewError(protocol.CodeBadRequest, "a relay makes no %q request", request.Method)
	}
	path = request.Path
	if refused := relayPathRefusal(path); refused != nil {
		return "", "", refused
	}
	// The instance's credential goes into the body of a request where the
	// caller put the marker for it, and nowhere else. A marker anywhere else
	// is not read as one, and is not sent: the credential would be put where
	// the provider does not take it from, or where it would be kept on record.
	if refused := relayMarkerRefusal(path, request.Header); refused != nil {
		return "", "", refused
	}
	return method, path, nil
}

// relayMarkerRefusal says why the credential marker may not be where the
// request has it, or that it is nowhere but in the body. The marker is read as
// it is written and as a form escapes it.
func relayMarkerRefusal(path string, header http.Header) *protocol.Error {
	misplaced := func() *protocol.Error {
		return protocol.NewError(protocol.CodeBadRequest, "the credential marker of a relay goes in the body of the request and in nothing else")
	}
	carries := func(text string) bool {
		lower := strings.ToLower(text)
		return strings.Contains(lower, protocol.RelayCredential) ||
			strings.Contains(lower, strings.ToLower(url.QueryEscape(protocol.RelayCredential)))
	}
	if carries(path) {
		return misplaced()
	}
	for name, values := range header {
		if carries(name) {
			return misplaced()
		}
		for _, value := range values {
			if carries(value) {
				return misplaced()
			}
		}
	}
	return nil
}

// relayPathRefusal says why a path is not sent, or that nothing is wrong with
// it. A path names a place on the model's instance, with its query string: one
// that starts with "/" is read from the root of the instance's address, and one
// that does not is appended to the address as it was saved. Either names no
// host and no scheme, climbs no directory, and carries nothing that could
// stand for any of these once it is read again on the way.
func relayPathRefusal(path string) *protocol.Error {
	refused := func(why string) *protocol.Error {
		return protocol.NewError(protocol.CodeBadRequest, "the path of a relay %s", why)
	}
	if path == "" {
		return refused("is required")
	}
	if strings.HasPrefix(path, "//") {
		return refused("is a path on the model's instance, such as \"/file_parse\": it names no host")
	}
	if strings.Contains(path, "#") {
		return refused("carries no fragment")
	}
	if strings.Contains(path, "..") {
		return refused("climbs no directory: it carries no \"..\"")
	}
	lower := strings.ToLower(path)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%25") || strings.ContainsRune(path, '\\') {
		return refused("carries nothing encoded that could stand for a dot, a percent or a slash")
	}
	for i := 0; i < len(path); i++ {
		// A space or a control character is where a header, or another
		// request, could be started.
		if path[i] <= ' ' || path[i] == 0x7f {
			return refused("carries no space and no control character")
		}
	}
	parsed, err := url.Parse(path)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.Opaque != "" {
		return refused("is an absolute path on the model's instance: it names no host and no scheme")
	}
	return nil
}

// relayOnly is a model of a provider that has no driver, resolved for the
// relayed requests alone that reach it: what the caller may read of it says
// where on the address of its instance a request lands, as it does of a model
// that has a driver. An instance with no address is refused here, as the relay
// to it would be.
func relayOnly(target *modelconfig.Target, ref string) (*resolution, *Error) {
	endpoint, failure := relayEndpoint(target)
	if failure != nil {
		if slices.Contains(failure.Detail.Causes, protocol.CauseNoEndpoint) {
			return nil, badRequest("%w", errNoEndpoint)
		}
		return nil, badRequest("%s", failure.Message)
	}
	target.Options = modelconfig.WithBasePathOf(target.Options, endpoint)
	return &resolution{target: target, ref: ref}, nil
}

// relayEndpoint is the base URL a relayed request goes to: the address of the
// model's instance, and of nothing else. The instance's own address comes
// first. Then the providers that keep their address in their credential card
// read it there. Then a driver that knows its address says it, and what is
// left is what the catalog has for the provider. An instance with none of
// these is refused: no address of the caller's may stand in for it, since the
// instance's credential would be sent there.
func relayEndpoint(target *modelconfig.Target) (string, *protocol.Error) {
	config := target.APIConfig
	card := ""
	if config != nil && config.ApiKey != nil {
		card = *config.ApiKey
	}
	inCard := func(fields ...string) string {
		for _, field := range fields {
			if value := strings.TrimSpace(models.ProviderJSONConfigValue(card, field, strings.ToUpper(field))); value != "" {
				return strings.TrimRight(value, "/")
			}
		}
		return ""
	}
	name := ""
	if target.Driver != nil {
		name = strings.ToLower(target.Driver.Name())
	}
	// MonkeyOCR's address is read as the code that called it read it: the one
	// its credential card names wins, then the instance's own, then the
	// deployment's.
	if name == "monkeyocr" {
		if base := inCard("monkeyocr_apiserver"); base != "" {
			return base, nil
		}
	}
	if config != nil && config.BaseURL != nil {
		if base := strings.TrimRight(strings.TrimSpace(*config.BaseURL), "/"); base != "" {
			return base, nil
		}
	}
	var base string
	switch {
	case target.Driver == nil:
		// A provider the catalog has no driver for, as OpenDataLoader has none,
		// is reached through its instance alone: its address is the instance's
		// own, or the one its card names under the provider's name.
		provider := relayProviderName(target)
		base = inCard(provider+"_apiserver", provider+"_base_url", "base_url")
	case name == "mineru" || name == "mineru.net":
		// The instance's address, then the one its credential card names,
		// then the deployment's own for it, and only then the driver's and
		// the catalog's.
		base = firstRelayAddress(models.ResolveMinerUAPIServer(config), relayDriverAddress(target), relayCatalogAddress(target))
	case name == "monkeyocr":
		base = firstRelayAddress(common.GetEnv(common.EnvMonkeyOCRAPIServer), relayDriverAddress(target), relayCatalogAddress(target))
	case name == "monkeyocrv2":
		base = firstRelayAddress(inCard("monkeyocrv2_server_url"), common.GetEnv(common.EnvMonkeyOCRv2ServerURL))
	case name == "unlimited_ocr":
		// The address its credential card names, then the deployment's own.
		// The driver's last resort after those, a loopback address that no
		// configuration named, is not one: an instance's credential is sent
		// nowhere the instance and the deployment did not say.
		base = firstRelayAddress(inCard("unlimited_ocr_server_url", "unlimited_ocr_apiserver"),
			common.GetEnv(common.EnvUnlimitedOCRServerURL), common.GetEnv(common.EnvUnlimitedOCRAPIServer))
	case name == "somark":
		base = firstRelayAddress(inCard("somark_apiserver", "somark_base_url"), relayDriverAddress(target))
	default:
		base = firstRelayAddress(relayDriverAddress(target), relayCatalogAddress(target))
	}
	if base == "" {
		failure := protocol.NewError(protocol.CodeBadRequest, "model %q has no endpoint to relay to: %v", relayReference(target), errNoEndpoint)
		failure.Detail.Causes = []string{protocol.CauseNoEndpoint}
		return "", failure
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", protocol.NewError(protocol.CodeBadRequest, "model %q is relayed to an address that is not an http or https one", relayReference(target))
	}
	return base, nil
}

// relayDriverAddress is the base URL as the provider's driver finds it, for a
// driver that says: one that reads the address out of the credential card, or
// has the provider's own for a region.
func relayDriverAddress(target *modelconfig.Target) string {
	getter, ok := target.Driver.(interface {
		GetBaseURL(*models.APIConfig) (string, error)
	})
	if !ok {
		return ""
	}
	base, err := getter.GetBaseURL(target.APIConfig)
	if err != nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(base), "/")
}

// relayCatalogAddress is the address the catalog has for the provider, in the
// instance's region or in its default one.
func relayCatalogAddress(target *modelconfig.Target) string {
	catalog := dao.GetModelProviderManager()
	if catalog == nil {
		return ""
	}
	provider := catalog.FindProvider(models.CatalogProviderName(target.ProviderName))
	if provider == nil {
		return ""
	}
	region := "default"
	if config := target.APIConfig; config != nil && config.Region != nil && strings.TrimSpace(*config.Region) != "" {
		region = strings.TrimSpace(*config.Region)
	}
	if base := strings.TrimRight(strings.TrimSpace(provider.URL[region]), "/"); base != "" {
		return base
	}
	return strings.TrimRight(strings.TrimSpace(provider.URL["default"]), "/")
}

func firstRelayAddress(candidates ...string) string {
	for _, candidate := range candidates {
		if candidate != "" {
			return candidate
		}
	}
	return ""
}

func relayReference(target *modelconfig.Target) string {
	if target == nil {
		return ""
	}
	if target.ModelID != "" {
		return target.ModelID
	}
	return target.ProviderName + "/" + target.ModelName
}

// relayUpstream is the request the gateway makes: the caller's, on the
// instance's address, carrying the caller's headers but for what is kept out,
// and proved with the instance's credential the way the provider's driver
// proves its own.
func relayUpstream(ctx context.Context, request *protocol.RelayRequest, method, path, endpoint string, target *modelconfig.Target) (*http.Request, *protocol.Error) {
	// The path was read to name no other host and to climb no directory, and
	// relayAddress puts it on the instance's address, so it is read as it is.
	address := relayAddress(endpoint, path)
	body := relayProved(request.Body, target)
	upstream, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, protocol.NewError(protocol.CodeBadRequest, "the request of a relay cannot be made: %v", err)
	}
	for name, values := range request.Header {
		if _, keptOut := relayKeepOut[strings.ToLower(name)]; keptOut {
			continue
		}
		upstream.Header[name] = append([]string(nil), values...)
	}
	// Whatever the Connection header names travels only with that connection.
	for _, name := range upstream.Header.Values("Connection") {
		for _, field := range strings.Split(name, ",") {
			upstream.Header.Del(strings.TrimSpace(field))
		}
	}
	if token := relayToken(target); token != "" {
		upstream.Header.Set("Authorization", "Bearer "+token)
	}
	return upstream, nil
}

// relayAddress is where a request goes on the model's instance. The scheme and
// the host are the instance's, whichever way the path is read.
//
// A path that starts with "/" is read from the root of the instance's address
// and takes the place of whatever path the address was saved with. A provider
// that moved an API to another path, or that versions it there, is reached that
// way by a caller that could not know the path the address has. A path that
// does not is appended to the address as it was saved.
func relayAddress(endpoint, path string) string {
	if !strings.HasPrefix(path, "/") {
		return strings.TrimRight(endpoint, "/") + "/" + path
	}
	origin, err := url.Parse(endpoint)
	if err != nil || origin.Host == "" {
		// relayEndpoint has read the address as an http or https one with a
		// host. Should it not be one, the path is not what is trusted with it.
		return endpoint + path
	}
	return origin.Scheme + "://" + origin.Host + path
}

// relayToken is what proves the instance's credential in the Authorization
// header, as the provider's driver sets it. A driver whose provider takes the
// credential another way, in a field of the body, proves nothing in a header;
// the caller puts protocol.RelayCredential where it goes.
func relayToken(target *modelconfig.Target) string {
	card := ""
	if config := target.APIConfig; config != nil && config.ApiKey != nil {
		card = *config.ApiKey
	}
	if target.Driver == nil {
		// A provider with no driver is reached through its instance's card, and
		// its key is the one the card names under the provider's name, or the
		// one it names for any provider.
		provider := relayProviderName(target)
		if key := models.ProviderJSONConfigValue(card, provider+"_api_key", strings.ToUpper(provider)+"_API_KEY"); key != "" {
			return strings.TrimSpace(key)
		}
		return relayCardToken(card)
	}
	switch strings.ToLower(target.Driver.Name()) {
	case "mineru", "mineru.net", "monkeyocr":
		return models.MinerUBearerTokenFromAPIKey(card)
	case "unlimited_ocr":
		return models.ResolveUnlimitedOCRBearerToken(target.APIConfig)
	case "monkeyocrv2", "somark":
		return ""
	}
	return relayCardToken(card)
}

// relayProviderName is the provider as its card names its fields: the
// provider's name in lower case, with whatever is not a letter, a digit or an
// underscore replaced by one.
func relayProviderName(target *modelconfig.Target) string {
	name := strings.ToLower(models.CatalogProviderName(target.ProviderName))
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' {
			return r
		}
		return '_'
	}, name)
}

// relayCardToken is the credential of a card: the key the card names, or the
// whole of it when it is not a card at all.
func relayCardToken(card string) string {
	if key := strings.TrimSpace(models.ProviderJSONConfigValue(card, "api_key", "API_KEY", "apiKey")); key != "" {
		return key
	}
	if !strings.HasPrefix(strings.TrimSpace(card), "{") {
		return strings.TrimSpace(card)
	}
	return ""
}

// relayCredential is the instance's credential for the body of a request.
func relayCredential(target *modelconfig.Target) string {
	if config := target.APIConfig; config != nil && config.ApiKey != nil {
		return strings.TrimSpace(*config.ApiKey)
	}
	return ""
}

// relayProved is the body of a relayed request with the instance's credential
// in the place the caller left for it. The marker is read as the caller wrote
// it, and as a form writes it, with its braces escaped: a key a urlencoded
// field carries then arrives there escaped the way the field would have
// carried it.
func relayProved(body []byte, target *modelconfig.Target) []byte {
	credential := relayCredential(target)
	if bytes.Contains(body, []byte(protocol.RelayCredential)) {
		body = bytes.ReplaceAll(body, []byte(protocol.RelayCredential), []byte(credential))
	}
	if encoded := url.QueryEscape(protocol.RelayCredential); encoded != protocol.RelayCredential && bytes.Contains(body, []byte(encoded)) {
		body = bytes.ReplaceAll(body, []byte(encoded), []byte(url.QueryEscape(credential)))
	}
	return body
}

// relayClient reaches the provider's instance for a request the gateway makes
// itself, a relayed one or a parse. It takes an http or https address and
// nothing else, as the drivers of the document parsers do, and it waits for
// the answer as long as the caller keeps waiting, since a parser answers once
// it is done. A redirect is the provider's answer, passed on and not followed:
// the credential goes to the instance alone.
//
// strict says whether the address is held to the public-address rule besides,
// by relayStrictAddress.
//
// It is not the client the drivers use, which writes what a provider was asked
// and what it answered to the log when LLM_DEBUG is on. The body of a request
// made here carries the instance's credential in the provider's own form, a
// multipart field or a text that names nothing a log would know to redact, and
// the answer is a document, so none of it is ever written to a log.
func relayClient(strict bool) *http.Client {
	var base *http.Transport
	if standard, ok := http.DefaultTransport.(*http.Transport); ok {
		base = standard.Clone()
	} else {
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	base.MaxIdleConns, base.MaxIdleConnsPerHost = 5000, 500
	base.IdleConnTimeout, base.TLSHandshakeTimeout = 90*time.Second, 30*time.Second
	base.ResponseHeaderTimeout = 0
	return &http.Client{
		// Deliberately not common.GetSchemeSafeLongCallHTTPClient(): that one
		// wraps the transport in the LLM_DEBUG payload logger, whose redactor
		// knows JSON keys only. A relayed multipart form carries the instance's
		// credential in a form field (e.g. SoMark's api_key), so with LLM_DEBUG
		// on the secret would be logged whole. Do not "fix" this back.
		Transport: relayTransport{base: base, strict: strict},
		// Every request carries the caller's context, which bounds it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// relayStrictAddress says whether a request relayed to the model's instance is
// held to the public-address rule. SoMark is a service on the internet, and the
// parser that reaches it asks through the client that refuses a private
// address. A provider the catalog has no driver for is held to it too, unless
// the deployment says otherwise with ALLOW_ANY_HOST. The local-inference
// providers are asked where their owner runs them, on their own network, with
// no guard but the scheme.
func relayStrictAddress(target *modelconfig.Target) bool {
	return target.Driver == nil || strings.EqualFold(target.Driver.Name(), "somark")
}

// relayTransport takes an http or https address and nothing else, as the
// clients of the local-inference drivers do; and, when strict is set, an
// address that resolves to a public one, as the client of a cloud driver does.
type relayTransport struct {
	base   http.RoundTripper
	strict bool
}

func (t relayTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.strict {
		if _, _, err := common.AssertURLSafeWithContext(request.Context(), request.URL.String()); err != nil {
			return nil, err
		}
	}
	if err := common.AssertURLSchemeSafe(request.URL.String()); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(request)
}

// relayExchange sends the request and hands the caller the provider's answer
// as it comes. It is the call that Service.Call records.
//
// A request that did not go through, or an answer that broke off on its way,
// is the call's error: the record says so, and when nothing was written yet
// the gateway's own refusal reaches the caller. An answer the provider gave,
// of whatever status, is passed on whole, with the instance's credential taken
// out of one that failed; its status is in the record, and one from 400 on is
// recorded as a failed call. A caller that stops waiting takes nothing more,
// and the provider's answer stands as given.
func relayExchange(ctx context.Context, w *response, upstream *http.Request, target *modelconfig.Target, usage *common.ModelUsage, detail map[string]any) (common.ModelUsage, error) {
	response, err := relayClient(relayStrictAddress(target)).Do(upstream.WithContext(ctx))
	if err != nil {
		return *usage, fmt.Errorf("the request did not reach the model's provider: %w", err)
	}
	defer response.Body.Close()
	detail["upstream_status"] = response.StatusCode
	secrets := relaySecrets(target)
	if response.StatusCode >= http.StatusBadRequest {
		// What the record keeps says the status and no word of the provider's.
		usage.ErrorMessage = redactRelayText(fmt.Sprintf("the provider answered HTTP %d", response.StatusCode), secrets)
	}
	// What marks the answer as the provider's is set before anything else is:
	// the caller reads it to tell an answer of any status from a refusal.
	w.Header().Set(protocol.RelayAnswered, "1")
	for _, header := range [...]string{"Content-Type", "Content-Encoding", "Content-Disposition"} {
		if value := response.Header.Get(header); value != "" {
			w.Header().Set(header, value)
		}
	}
	w.WriteHeader(response.StatusCode)
	if response.StatusCode >= http.StatusBadRequest {
		// A failing answer is read whole before any of it is written, since
		// what it may say of the credential is not known until all of it is.
		answer, err := io.ReadAll(io.LimitReader(response.Body, relayErrorAnswerBytes))
		if err != nil {
			if ctx.Err() != nil {
				// The caller stopped waiting. What the provider answered is its
				// answer still, and the record keeps it by the status it gave.
				return *usage, relayStatus(response.StatusCode, usage)
			}
			return *usage, fmt.Errorf("the model's provider stopped answering: %w", err)
		}
		if _, err := w.Write(redactRelay(answer, secrets)); err != nil {
			return *usage, fmt.Errorf("the model's provider stopped answering: %w", err)
		}
		return *usage, relayStatus(response.StatusCode, usage)
	}
	if _, err := relayCopy(w, response.Body); err != nil {
		if ctx.Err() != nil {
			// The caller stopped waiting. What the provider answered is its
			// answer still, and the record keeps it by the status it gave.
			return *usage, relayStatus(response.StatusCode, usage)
		}
		return *usage, fmt.Errorf("the model's provider stopped answering: %w", err)
	}
	return *usage, relayStatus(response.StatusCode, usage)
}

// relayStatus is the error a status from 400 on is recorded under: the
// provider's status, as a driver's own failure carries it.
func relayStatus(status int, usage *common.ModelUsage) error {
	if status < http.StatusBadRequest {
		return nil
	}
	return fmt.Errorf("%s: %w", usage.ErrorMessage, &models.APIStatusError{Status: status})
}

// relayCopy writes the provider's answer on as it reads it, and sends each
// part as it is written: a stream of the provider's is a stream to the caller.
func relayCopy(w *response, body io.Reader) (int64, error) {
	buffer := make([]byte, relayCopyBuffer)
	var written int64
	for {
		read, err := body.Read(buffer)
		if read > 0 {
			n, writeErr := w.Write(buffer[:read])
			written += int64(n)
			if writeErr != nil {
				return written, writeErr
			}
			w.Flush()
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return written, nil
			}
			return written, err
		}
	}
}
