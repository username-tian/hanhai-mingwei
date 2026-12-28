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

package entity

import (
	"strings"
	"testing"
)

func TestParseCompileDefaultsPayloadAcceptsKnownShapes(t *testing.T) {
	slots, err := ParseCompileDefaultsPayload(`{
		"wiki": {"template_id": "tpl-wiki"},
		"tree": {"disabled": true},
		"page_index": {"template_id": "tpl-pi"},
		"graph": {"template_id": "tpl-graph"},
		"mind_map": {"template_id": "tpl-mm"}
	}`)
	if err != nil {
		t.Fatalf("parse known-good payload: %v", err)
	}
	if len(slots) != 5 {
		t.Fatalf("slot count = %d, want 5", len(slots))
	}
	if slots[CompileKindWiki].TemplateID != "tpl-wiki" || slots[CompileKindWiki].Disabled {
		t.Fatalf("wiki slot = %+v", slots[CompileKindWiki])
	}
	if !slots[CompileKindTree].Disabled {
		t.Fatalf("tree slot should be disabled: %+v", slots[CompileKindTree])
	}
}

func TestParseCompileDefaultsPayloadRejectsUnknownKindAndBadSlot(t *testing.T) {
	if _, err := ParseCompileDefaultsPayload(`{"timeline": {"template_id": "x"}}`); err == nil || !strings.Contains(err.Error(), "unknown kind") {
		t.Fatalf("unknown kind error = %v, want 'unknown kind'", err)
	}
	if _, err := ParseCompileDefaultsPayload(`{"wiki": {"disabled": false}}`); err == nil || !strings.Contains(err.Error(), "needs template_id") {
		t.Fatalf("empty slot error = %v, want 'needs template_id'", err)
	}
	if _, err := ParseCompileDefaultsPayload(`not json`); err == nil {
		t.Fatalf("non-JSON payload should fail")
	}
}

func TestParseCompileDefaultsPayloadEmptyReadsAsNoDefaults(t *testing.T) {
	slots, err := ParseCompileDefaultsPayload("")
	if err != nil {
		t.Fatalf("empty payload: %v", err)
	}
	if len(slots) != 0 {
		t.Fatalf("empty payload should arrange nothing, got %d slots", len(slots))
	}
}
