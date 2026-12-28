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
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A capture is what a provider was asked before the model gateway carried the
// calls, and what the caller got back, for shapes of a call. It is read from a
// file the test of the old path wrote, and the same shapes are run through the
// gateway against a vendor scripted to answer as the capture's vendor did:
// what reaches the vendor, and what the caller gets, are compared with it.

// CapturedRequest is one request of a capture as the vendor saw it. The
// credential is its scheme alone.
type CapturedRequest struct {
	Method      string          `json:"method"`
	Path        string          `json:"path"`
	ContentType string          `json:"content_type"`
	Auth        string          `json:"authorization"`
	HeaderNames []string        `json:"header_names"`
	Body        json.RawMessage `json:"body"`
}

// Shape is one shape of a capture: the requests the vendor was asked, what the
// caller got back, and the failure it met when it met one.
type Shape struct {
	Name       string            `json:"name"`
	Vendor     []CapturedRequest `json:"vendor"`
	Observable json.RawMessage   `json:"observable"`
	Error      string            `json:"error,omitempty"`
}

// ReadShapes reads a capture from path, by the names of its shapes.
func ReadShapes(t testing.TB, path string) map[string]Shape {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the old path's capture: %v", err)
	}
	var shapes []Shape
	if err := json.Unmarshal(raw, &shapes); err != nil {
		t.Fatalf("read the old path's capture: %v", err)
	}
	byName := make(map[string]Shape, len(shapes))
	for _, shape := range shapes {
		byName[shape.Name] = shape
	}
	return byName
}

// AssertVendorMatch checks that what reached the vendor through the gateway is
// what the capture's did: as many requests, each with the same method, path,
// content type, headers and body, and the credential under the same scheme.
func AssertVendorMatch(t testing.TB, want []CapturedRequest, got []Request) {
	t.Helper()
	if len(got) != len(want) {
		var lines []string
		for _, request := range got {
			lines = append(lines, request.Method+" "+request.Path)
		}
		t.Fatalf("the vendor got %d requests, want %d: %s", len(got), len(want), strings.Join(lines, ", "))
	}
	for i := range want {
		w, g := want[i], got[i]
		auth := ""
		if g.Auth != "" {
			auth = g.Auth + " <redacted>"
		}
		// A capture that kept no content type of a request has nothing to
		// compare it with; the header's presence is in the header names.
		contentTypeDiffers := w.ContentType != "" && g.ContentType != w.ContentType
		if g.Method != w.Method || g.Path != w.Path || contentTypeDiffers || auth != w.Auth || !slices.Equal(g.HeaderNames, w.HeaderNames) {
			t.Errorf("request %d: got %s %s (%s, %q, %v), want %s %s (%s, %q, %v)",
				i, g.Method, g.Path, g.ContentType, auth, g.HeaderNames, w.Method, w.Path, w.ContentType, w.Auth, w.HeaderNames)
		}
		var wantBody any
		if err := json.Unmarshal(w.Body, &wantBody); err != nil {
			t.Fatalf("request %d: the old path's body does not read as JSON: %v", i, err)
		}
		if !reflect.DeepEqual(wantBody, g.Body) {
			t.Errorf("request %d %s: body changed.\n got: %s\nwant: %s", i, w.Path, Encoded(t, g.Body), w.Body)
		}
	}
}

// AssertObservableMatch checks that the caller got what the capture's did. Got
// is marshalled and read back, so that what is compared is what a caller
// observes of it, not its Go type.
func AssertObservableMatch(t testing.TB, want json.RawMessage, got any) {
	t.Helper()
	var wantValue any
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("the old path's result does not read as JSON: %v", err)
	}
	var gotValue any
	if raw := Encoded(t, got); string(raw) != "null" {
		if err := json.Unmarshal(raw, &gotValue); err != nil {
			t.Fatalf("the result does not read back as JSON: %v", err)
		}
	}
	if !reflect.DeepEqual(wantValue, gotValue) {
		t.Errorf("the caller got something else.\n got: %s\nwant: %s", Encoded(t, got), want)
	}
}

// Encoded is value as JSON, and "null" for nothing.
func Encoded(t testing.TB, value any) json.RawMessage {
	t.Helper()
	if value == nil {
		return json.RawMessage("null")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode %T: %v", value, err)
	}
	return raw
}
