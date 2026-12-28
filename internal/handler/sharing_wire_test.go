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

package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func bindFromJSON(t *testing.T, body string, bind func(c *gin.Context)) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	bind(c)
}

// The frontend's sharing service sends its payload under "data"; the API
// takes it at the top level. Both shapes must bind, and a review that comes
// wrapped must not lose an explicit false.
func TestSharingBindsBothWireShapes(t *testing.T) {
	bindFromJSON(t, `{"scope":"public","comment":"c1"}`, func(c *gin.Context) {
		scope, comment, ok := bindSharingApply(c)
		if !ok || scope != "public" || comment != "c1" {
			t.Fatalf("raw apply = (%q, %q, %v)", scope, comment, ok)
		}
	})
	bindFromJSON(t, `{"data":{"scope":"public","comment":"c2"}}`, func(c *gin.Context) {
		scope, comment, ok := bindSharingApply(c)
		if !ok || scope != "public" || comment != "c2" {
			t.Fatalf("wrapped apply = (%q, %q, %v)", scope, comment, ok)
		}
	})
	bindFromJSON(t, `{"approve":true}`, func(c *gin.Context) {
		approve, _, ok := bindSharingReview(c)
		if !ok || !approve {
			t.Fatalf("raw review approve = (%v, %v)", approve, ok)
		}
	})
	bindFromJSON(t, `{"data":{"approve":true,"comment":"r"}}`, func(c *gin.Context) {
		approve, comment, ok := bindSharingReview(c)
		if !ok || !approve || comment != "r" {
			t.Fatalf("wrapped review = (%v, %q, %v)", approve, comment, ok)
		}
	})
	// An explicit false under the wrapper rejects; nothing to bind fails.
	bindFromJSON(t, `{"data":{"approve":false}}`, func(c *gin.Context) {
		approve, _, ok := bindSharingReview(c)
		if !ok || approve {
			t.Fatalf("wrapped review false = (%v, %v)", approve, ok)
		}
	})
	bindFromJSON(t, `not json`, func(c *gin.Context) {
		if _, _, ok := bindSharingReview(c); ok {
			t.Fatalf("a broken body must not bind")
		}
	})
	bindFromJSON(t, `{"data":{"permission":"use"}}`, func(c *gin.Context) {
		permission, ok := bindSharingGrant(c)
		if !ok || permission != "use" {
			t.Fatalf("wrapped grant = (%q, %v)", permission, ok)
		}
	})
}
