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

package protocol

import (
	"net/http"
	"strings"
)

// RelayRequest asks the gateway to make one HTTP request for a caller, to the
// provider instance behind a model. It is for a provider whose protocol no
// call kind carries whole: a document parser that answers with an archive, a
// task that is asked for its result later. The caller says where the request
// goes on the instance and what it carries. The gateway holds the instance's
// address and its credential, proves the request the way the provider's driver
// does, and streams the provider's answer back as it is.
type RelayRequest struct {
	Caller Caller `json:"caller"`
	Target Target `json:"target"`
	// Method is the HTTP method of the request.
	Method string `json:"method"`
	// Path is where the request goes on the instance, with its query string if
	// any. A path that starts with "/" is read from the root of the instance's
	// address and takes the place of the path the address was saved with, as
	// "/file_parse"; one that does not, as "tasks/42/result", is appended to
	// the address as it was saved. Either way the scheme and the host are the
	// instance's. A scheme, a host, a leading "//" and a ".." segment are each
	// refused.
	Path string `json:"path"`
	// Header travels with the request, less what the gateway keeps out: the
	// credentials the caller may have set, the hop-by-hop fields, and what says
	// how the body is framed or coded. The instance's credential is the
	// gateway's to add, and it overwrites whatever the caller sent in its place.
	Header http.Header `json:"header,omitempty"`
	// Body is the request's body. For a provider that takes its credential in
	// the body rather than in a header, RelayCredential stands in for it.
	Body []byte `json:"body,omitempty"`
	// Poll says the request asks for the result of a task an earlier request
	// gave the model's provider, as a parser that answers a document later is
	// asked until it has it. The gateway honours it where it can see that the
	// request is that reading, by RelayPollRoute, and refuses it anywhere else:
	// a poll is recorded and is not held to the call quotas, so no request that
	// does the provider's work may go as one.
	Poll bool `json:"poll,omitempty"`
}

// relayPollTask stands in the segments of a poll route for the one that names
// the task.
const relayPollTask = "{task}"

// relayPollRoutes are the requests by which a provider that answers a document
// later is asked for the result of the task it was given: by the name of the
// provider's driver, its method and the segments of its path. A provider whose
// parser answers as it is asked has no route here.
var relayPollRoutes = map[string]struct {
	method   string
	segments []string
}{
	"unlimited_ocr": {http.MethodGet, []string{"tasks", relayPollTask, "result"}},
	"somark":        {http.MethodPost, []string{"parse", "async_check"}},
}

// RelayPollRoute says whether a relayed request reads the result of a task the
// provider behind a model was given. One request of a provider does, and this
// says whether the one named is it. driverName is the name of the provider's
// driver. The path is the route's segments in order, from the root of the
// instance's address or appended to it as it was saved, with the task's own id
// where the route has it; it carries no query.
//
// Nothing else is a poll, whatever a caller says of it. A poll is not held to
// the call quotas, so only a request that reads a result and can do nothing
// else is one.
func RelayPollRoute(driverName, method, path string) bool {
	route, polls := relayPollRoutes[strings.ToLower(strings.TrimSpace(driverName))]
	if !polls || !strings.EqualFold(method, route.method) || strings.ContainsAny(path, "?#") {
		return false
	}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segments) != len(route.segments) {
		return false
	}
	for i, want := range route.segments {
		if want == relayPollTask {
			if segments[i] == "" {
				return false
			}
			continue
		}
		if segments[i] != want {
			return false
		}
	}
	return true
}

// RelayCredential stands in for the instance's credential in the body of a
// relay request, where a provider reads it from a form field. The gateway puts
// the credential in its place; the caller never has it.
const RelayCredential = "{{model-gateway-credential}}"

// RelayAnswered is the header on an answer that is the provider's: its status
// and its body are passed on as they were, and an answer of any status may be
// one. An answer without it is the gateway's own, a refusal or a failure to
// reach the provider.
const RelayAnswered = "X-Model-Gateway-Relayed"

// CauseNoEndpoint: the model's instance has no address the gateway could send
// a request to.
const CauseNoEndpoint = "no_endpoint"
