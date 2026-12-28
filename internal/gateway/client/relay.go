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

package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// relayRoute is where the gateway is asked to make a request for this process.
const relayRoute = "/v1/relay"

// Relay asks the gateway to make one HTTP request, for caller, to the provider
// instance behind target, and answers what the provider answered: its status,
// its content type, and a body that is read as the provider sends it. The
// caller closes the body, and a context that ends ends the request with it.
//
// method and path say where the request goes on the instance's base URL; path
// names no other host, and the gateway refuses one that tries to. header is
// sent with the request less the credentials in it, which the gateway replaces
// with the instance's own; body is the request's body, with
// protocol.RelayCredential where the provider takes its credential from it.
// Nothing of the instance's address or its credential is had here.
//
// The error is the gateway's refusal, as the error of a call is: the caller
// may not use the model, has no quota left, named a path the gateway will not
// send to, or the provider could not be reached at all. What the provider
// answered, whatever its status, is not an error: the status says so.
func (c *Client) Relay(ctx context.Context, caller modelconfig.Caller, target protocol.Target, method, path string, header http.Header, body []byte) (status int, contentType string, resp io.ReadCloser, err error) {
	return c.relay(ctx, caller, target, method, path, header, body, false)
}

// RelayPoll asks the gateway to make one request that reads the result of a
// task an earlier Relay gave the provider instance behind target, as a parser
// that answers a document later is asked until it has it. It goes as Relay
// does, and the gateway counts it as a poll of that request and not as a call
// of its own: it is recorded, and the quotas are not read for it.
//
// The gateway takes a request as a poll only where it is the reading of a
// result, by protocol.RelayPollRoute, and refuses it as one anywhere else:
// what does the provider's work is a call, and is counted.
func (c *Client) RelayPoll(ctx context.Context, caller modelconfig.Caller, target protocol.Target, method, path string, header http.Header, body []byte) (status int, contentType string, resp io.ReadCloser, err error) {
	return c.relay(ctx, caller, target, method, path, header, body, true)
}

func (c *Client) relay(ctx context.Context, caller modelconfig.Caller, target protocol.Target, method, path string, header http.Header, body []byte, poll bool) (status int, contentType string, resp io.ReadCloser, err error) {
	encoded, err := json.Marshal(protocol.RelayRequest{
		Caller: callerOf(caller), Target: target, Method: method, Path: path, Header: header, Body: body, Poll: poll,
	})
	if err != nil {
		return 0, "", nil, cannotEncode(err)
	}
	request, failure := c.request(ctx, relayRoute, encoded)
	if failure != nil {
		return 0, "", nil, failure
	}
	response, err := c.http.Do(request)
	if err != nil {
		return 0, "", nil, reachFailure(ctx, err)
	}
	if response.Header.Get(protocol.RelayAnswered) == "" {
		// Nothing was relayed: the body is the gateway's own account of why.
		defer response.Body.Close()
		return 0, "", nil, c.failure(response)
	}
	return response.StatusCode, response.Header.Get("Content-Type"), response.Body, nil
}

// Relay asks the gateway to make one HTTP request, for the driver's caller, to
// the provider instance of the driver's model. See Client.Relay.
func (d *Driver) Relay(ctx context.Context, method, path string, header http.Header, body []byte) (int, string, io.ReadCloser, error) {
	return d.client.Relay(ctx, d.caller, d.target, method, path, header, body)
}

// RelayPoll asks the gateway to make one request that reads the result of a
// task an earlier Relay gave the provider instance of the driver's model. See
// Client.RelayPoll.
func (d *Driver) RelayPoll(ctx context.Context, method, path string, header http.Header, body []byte) (int, string, io.ReadCloser, error) {
	return d.client.RelayPoll(ctx, d.caller, d.target, method, path, header, body)
}
