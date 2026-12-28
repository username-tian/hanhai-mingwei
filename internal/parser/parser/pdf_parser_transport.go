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

package parser

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"

	"hanhai-mingwei/internal/common"
)

// Transport makes one request to the service behind a parser, and hands back
// its answer for the parser to read and close. path is where the request goes
// on that service and body is what it carries; what proves the request is the
// transport's to add, so a parser given one never holds the service's address
// or its credential.
type Transport func(ctx context.Context, method, path, contentType string, body []byte) (status int, answer io.ReadCloser, err error)

// request makes one request to the service behind a parser: through the
// transport the parser was given, and otherwise from the parser's own client,
// to path on the service's base URL. bearer proves the request the way a
// service that reads its credential from a header takes it; a transport adds
// what proves a request itself, and is given none. A parser that was given a
// transport needs no base URL.
func (p *PDFParser) request(ctx context.Context, method, baseURL, path, contentType string, body []byte, bearer string) (*http.Response, error) {
	if p.Do != nil {
		status, answer, err := p.Do(ctx, method, path, contentType, body)
		if err != nil {
			return nil, err
		}
		if answer == nil {
			answer = http.NoBody
		}
		return &http.Response{StatusCode: status, Body: answer, Header: http.Header{}}, nil
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(baseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	return common.GetSSRFHTTPClient().Do(req)
}
