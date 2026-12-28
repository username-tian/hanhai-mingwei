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
	"fmt"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// parseRoute is where a document parse the gateway runs is asked for.
const parseRoute = "/v1/parse_document"

// ParseDocument has the model the target names parse a document whole, with
// the settings the caller's document carries. It is for a provider whose
// parser is more than one request and chooses between them by what only the
// gateway holds: the instance's address and its credential. The call is
// authorized, counted and recorded as a document parse.
//
// A refusal of the caller's settings is answered with CodeBadRequest, which
// says that the same request to any other instance of the model would be
// refused the same way.
func (c *Client) ParseDocument(ctx context.Context, caller modelconfig.Caller, target protocol.Target, document protocol.ParseDocument) (protocol.ParsedDocument, common.ModelUsage, error) {
	var answer protocol.CallResponse
	if err := c.post(ctx, parseRoute, protocol.ParseDocumentRequest{Caller: callerOf(caller), Target: target, ParseDocument: document}, &answer); err != nil {
		return protocol.ParsedDocument{}, common.ModelUsage{}, err
	}
	var parsed protocol.ParsedDocument
	if err := json.Unmarshal(answer.Result, &parsed); err != nil {
		return protocol.ParsedDocument{}, answer.Usage, unreachable("the answer of a document parse cannot be read: %v", err)
	}
	return parsed, answer.Usage, nil
}

// ParseDocument has the model this driver was built for parse a document
// whole. See Client.ParseDocument.
func (d *Driver) ParseDocument(ctx context.Context, document protocol.ParseDocument) (protocol.ParsedDocument, error) {
	parsed, _, err := d.client.ParseDocument(ctx, d.caller, d.target, document)
	if err != nil {
		return protocol.ParsedDocument{}, fmt.Errorf("parser: MinerU: %w", err)
	}
	return parsed, nil
}
