//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package component

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"hanhai-mingwei/internal/agent/runtime"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway/client"
)

const scoringResponseLimit = 8 << 20

// scoringRequestTimeout bounds one scoring request, as long as a scoring
// model was ever waited for.
const scoringRequestTimeout = 120 * time.Second

// scoringModel is the scoring model a reference names, as far as ScoredSwitch
// needs it: the model as its provider knows it, how a request reaches it,
// where its endpoint lies on its instance, and what it takes.
type scoringModel struct {
	name     string
	poster   scoringPoster
	basePath string
	caps     scoringCapabilities
}

// scoringPoster is how one scoring request reaches its model. It answers the
// provider's body and status; a request that could not be made, or that the
// model gateway refused to make, is an error.
type scoringPoster interface {
	Post(ctx context.Context, call scoringCall) (body []byte, status int, err error)
}

// relayScoringPoster sends a scoring request through the model gateway's
// relay: the gateway makes the request to the model's instance, with the
// instance's own credential, and streams the provider's answer back. Nothing
// of the instance's address or its credential is had here.
type relayScoringPoster struct {
	driver *client.Driver
}

// Post satisfies scoringPoster. The gateway's refusal of the request, and a
// provider that could not be reached, are errors; what the provider answered,
// whatever its status, is not.
func (p relayScoringPoster) Post(ctx context.Context, call scoringCall) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, scoringRequestTimeout)
	defer cancel()
	status, _, body, err := p.driver.Relay(ctx, http.MethodPost, call.Path, scoringHeader(call.Headers), call.Body)
	if err != nil {
		return nil, 0, err
	}
	defer body.Close()
	payload, err := io.ReadAll(io.LimitReader(body, scoringResponseLimit))
	if err != nil {
		return nil, status, err
	}
	return payload, status, nil
}

// scoringHeader is what a scoring request says of itself besides its body.
// The instance's credential is not among it: the gateway adds its own.
func scoringHeader(extra map[string]string) http.Header {
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json")
	for key, value := range extra {
		header.Set(key, value)
	}
	return header
}

// modelOrDefault is the scoring model a reference names, resolved through the
// gateway — or the model the component was built with, when it was built with
// one, as a test builds it.
func (c *ScoredSwitchComponent) modelOrDefault(ctx context.Context, ref string) (scoringModel, error) {
	if c != nil && c.poster != nil {
		return scoringModel{name: ref, poster: c.poster, basePath: c.basePath}, nil
	}
	return resolveScoringModel(ctx, ref)
}

// scoringBasePathOption is how the gateway names, among a model's options,
// the path of its instance's base URL: the path alone, as it was saved.
const scoringBasePathOption = "base_path"

// resolveScoringModel asks the gateway for the scoring model a reference
// names, for the caller in ctx: the model as its provider knows it, the
// driver a request to it is relayed through, the path of its instance, and
// what the model takes. What comes back carries no address but the path, and
// no credential.
func resolveScoringModel(ctx context.Context, ref string) (scoringModel, error) {
	driver, err := modelFactory.Driver(ctx, entity.ModelTypeScoring, ref)
	if err != nil {
		return scoringModel{}, err
	}
	resolved := driver.Resolution()
	basePath, addressed := resolved.Options[scoringBasePathOption]
	if !addressed {
		// Nothing names where the model's instance is served, so no request
		// could say where it goes. The relay would refuse an empty path with
		// less to go on.
		return scoringModel{}, noScoringAddressError(ref)
	}
	return scoringModel{
		name:     resolved.Info.Name,
		poster:   relayScoringPoster{driver: driver},
		basePath: basePath,
		caps:     scoringCapabilitiesOf(resolved, ref),
	}, nil
}

// noScoringAddressError is the refusal of a scoring model whose instance has
// no service address.
func noScoringAddressError(ref string) error {
	return runtime.NewUserFacingError(fmt.Sprintf("the scoring model %q has no service address configured: give its provider instance a base URL", ref))
}

// scoringCapabilitiesOf is what a scoring model takes, as the gateway lists
// the settings saved with it. They are read for a model named by its row's
// id, which is how the canvas names one it configured; a model named
// otherwise, by model@instance@provider, is asked nothing about what it takes:
// nothing is held back from a request to it. A row that declares a capability
// nowhere does not have it.
func scoringCapabilitiesOf(resolved *client.Resolution, ref string) scoringCapabilities {
	options := resolved.Options
	supports := func(flag string) bool { return extraBool(options[flag]) }
	return scoringCapabilities{
		Known:         modelRowID(ref) && resolved.Info != nil && resolved.Info.ID != "",
		Image:         supports("supports_image"),
		Box:           supports("supports_box"),
		Noul:          supports("supports_noul"),
		Score:         supports("supports_score"),
		Fields:        supports("supports_fields"),
		FieldText:     supports("supports_field_text"),
		FieldNumber:   supports("supports_field_number"),
		FieldDate:     supports("supports_field_date"),
		FieldTime:     supports("supports_field_time"),
		FieldDateTime: supports("supports_field_datetime"),
		FieldDuration: supports("supports_field_duration"),
		FieldList:     supports("supports_field_list"),
		FieldEstimate: supports("supports_field_estimate"),
		FieldForecast: supports("supports_field_forecast"),
	}
}

// modelRowID reports whether a reference is the id of a model row, as a
// canvas saves the model its picker selected: 32 hexadecimal digits, and
// so neither a composite name nor a group.
func modelRowID(ref string) bool {
	ref = strings.TrimSpace(ref)
	if len(ref) != 32 {
		return false
	}
	for _, r := range ref {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// statusError is a provider's answer that is not a success, with the start of
// what it said.
func statusError(status int, body []byte) error {
	return fmt.Errorf("model request failed with status %d: %s", status, truncateUTF8(body, 300))
}
