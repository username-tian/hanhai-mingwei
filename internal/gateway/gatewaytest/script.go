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

import "net/http"

// Script answers one request a vendor was asked, with the body of the request
// already read. It is what a test writes in place of the vendor's own answers
// when a call needs an answer of a particular shape: a completion that calls a
// tool, a stream that reasons first, a provider's protocol the vendor does not
// speak by default.
type Script func(w http.ResponseWriter, r *http.Request, body map[string]any)

// Script makes the vendor hand every request to answer. The request is still
// recorded, so Paths, Requests, Authorizations and Headers read what reached
// the vendor all the same.
func (v *Vendor) Script(answer Script) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.script = answer
}
