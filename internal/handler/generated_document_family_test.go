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

package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	docgenstore "hanhai-mingwei/internal/docgen/store"
)

// rowsOf reads a route that answers a list of documents, as a client is
// answered it.
func rowsOf(t *testing.T, b *documentBench, path string) []map[string]any {
	t.Helper()
	_, _, listed := b.call(t, http.MethodGet, path, nil)
	var documents []map[string]any
	if err := json.Unmarshal(listed.Body.Bytes(), &struct {
		Data *[]map[string]any `json:"data"`
	}{&documents}); err != nil || listed.Code != http.StatusOK {
		t.Fatalf("listed %s: %d %s, %v", path, listed.Code, listed.Body.String(), err)
	}
	return documents
}

// Every row of the list names the first version of its family, on whichever
// page of the list the row is: a client groups a family by it without having
// every version of it on the page. A document read alone and the versions of
// one say the same, and each row keeps the document it was made of.
func TestTheListOfDocumentsNamesTheFirstVersionOfEachRowsFamily(t *testing.T) {
	b := openDocuments(t,
		`{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"},{"type":"quote","text":"小步快跑。"}]}`,
		`{"changes":"精简了第二段","edits":[{"index":2,"blocks":[{"type":"p","text":"精简后的正文。"}]}]}`,
		`{"title":"试点总结","blocks":[{"type":"h2","text":"背景"},{"type":"p","text":"正文，讲试点从哪里开始。"},{"type":"quote","text":"小步快跑。"}]}`,
	)
	started := func() string {
		code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "写一份试点总结 Word 文档", "format": "docx"})
		if code != common.CodeSuccess {
			t.Fatalf("started: code %d, %v", code, view)
		}
		id := view["id"].(string)
		b.until(t, id, entity.GeneratedDocumentStatusReady)
		return id
	}
	first := started()
	code, revision, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+first+"/revise", map[string]any{"feedback": "第二段精简一些"})
	if code != common.CodeSuccess {
		t.Fatalf("revise: code %d, %v", code, revision)
	}
	revised := revision["id"].(string)
	b.until(t, revised, entity.GeneratedDocumentStatusReady)
	second := started()

	// Newest first, two to a page: the second document and the revision on
	// the first page, the first version on the next.
	pages := [2][]map[string]any{
		rowsOf(t, b, docgenstore.Route+"?page=1&page_size=2"),
		rowsOf(t, b, docgenstore.Route+"?page=2&page_size=2"),
	}
	if len(pages[0]) != 2 || len(pages[1]) != 1 {
		t.Fatalf("the pages: %v, %v", pages[0], pages[1])
	}
	own, made, firstVersion := pages[0][0], pages[0][1], pages[1][0]
	if own["id"] != second || own["family_id"] != second {
		t.Fatalf("the second document: %v, want a family of its own", own)
	}
	if made["id"] != revised || made["family_id"] != first || made["parent_id"] != first {
		t.Fatalf("the revision: %v, want the family and the parent %s", made, first)
	}
	if firstVersion["id"] != first || firstVersion["family_id"] != first {
		t.Fatalf("the first version: %v, want the family %s", firstVersion, first)
	}

	// A document read alone.
	_, view, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+revised, nil)
	if view["family_id"] != first || view["parent_id"] != first {
		t.Fatalf("the revision read alone: %v", view)
	}
	// The versions of either.
	for _, named := range []string{first, revised} {
		versions := rowsOf(t, b, docgenstore.VersionsURL(named))
		if len(versions) != 2 || versions[0]["id"] != first || versions[1]["id"] != revised {
			t.Fatalf("the versions of %s: %v", named, versions)
		}
		for _, version := range versions {
			if version["family_id"] != first {
				t.Fatalf("a version is not told its family: %v", version)
			}
		}
		if versions[1]["parent_id"] != first {
			t.Fatalf("the revision lost the document it was made of: %v", versions[1])
		}
	}
}
