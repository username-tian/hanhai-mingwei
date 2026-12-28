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

package gatewaytest

import (
	"slices"
	"strings"
)

// Request is one request as it reached the vendor, read back for a
// comparison. The credential it carried is kept as its scheme alone: a test
// that wants it reads Authorizations.
type Request struct {
	Method      string
	Path        string
	ContentType string
	// Auth is the scheme the credential was sent under, and "" when none was.
	Auth        string
	HeaderNames []string
	Body        any
}

// RequestsSince lists the requests that reached the vendor from the n-th on,
// with their header names in lower case and in order.
func (v *Vendor) RequestsSince(n int) []Request {
	paths, bodies, auth, headers := v.Paths(), v.Requests(), v.Authorizations(), v.Headers()
	out := make([]Request, 0, max(0, len(paths)-n))
	for i := n; i < len(paths) && i < len(bodies); i++ {
		names := make([]string, 0, len(headers[i]))
		for name := range headers[i] {
			names = append(names, strings.ToLower(name))
		}
		slices.Sort(names)
		method, path, _ := strings.Cut(paths[i], " ")
		scheme, _, _ := strings.Cut(auth[i], " ")
		out = append(out, Request{
			Method: method, Path: path, ContentType: headers[i].Get("Content-Type"), Auth: scheme, HeaderNames: names, Body: bodies[i],
		})
	}
	return out
}
