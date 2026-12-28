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

package models

import "testing"

// The catalog listing says of a model that can think whether it does so by
// default: that is what adding the model stores as its thinking tag, so it is
// what the form that adds the model has to show. A model that cannot think is
// said nothing of either.
func TestListModelsSaysWhetherAModelThinksByDefault(t *testing.T) {
	pm := &ProviderManager{Providers: []Provider{{Name: "Listing", Models: []*Model{
		{Name: "thinks", Thinking: &ModelThinking{DefaultValue: true}},
		{Name: "on-request", Thinking: &ModelThinking{}},
		{Name: "plain"},
	}}}}

	listed, err := pm.ListModels("Listing")
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	byName := map[string]map[string]interface{}{}
	for _, entry := range listed {
		byName[entry["name"].(string)] = entry
	}
	for name, want := range map[string]bool{"thinks": true, "on-request": false} {
		entry := byName[name]
		if entry == nil {
			t.Fatalf("%s is not listed: %v", name, listed)
		}
		if entry["thinking"] != "supported" || entry["thinking_default"] != want {
			t.Errorf("%s is listed as %v, want a model that can think and %v by default", name, entry, want)
		}
	}
	for _, fact := range []string{"thinking", "thinking_default"} {
		if _, said := byName["plain"][fact]; said {
			t.Errorf("a model that cannot think is listed with %s: %v, want it left out", fact, byName["plain"])
		}
	}
}
