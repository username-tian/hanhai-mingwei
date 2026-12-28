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

// A document is saved once whatever may be asked at once, and nothing that is
// in the caller's files already is taken away.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/common"
	docgenstore "hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/service/file"
)

// copiesIn is how many files the caller's file space holds, folders apart.
func copiesIn(t *testing.T, b *documentBench) int64 {
	t.Helper()
	var copies int64
	if err := b.db.Model(&entity.File{}).Where("type <> ?", file.FileTypeFolder).Count(&copies).Error; err != nil {
		t.Fatalf("count the copies: %v", err)
	}
	return copies
}

// Of the requests to save a document that arrive together one puts the copy in
// the caller's files and is answered with it. The others are refused before
// they put anything anywhere, and are answered as a document saved already
// is. One copy of the document is in the caller's files, the document says
// once where it was saved, one saving is on the record, and a copy that was in
// the caller's files already stays there as it was.
func TestADocumentIsSavedOnceHoweverManyTimesItIsAskedForAtOnce(t *testing.T) {
	b := openDocuments(t, deckAnswerOf(t), deckAnswerOf(t))
	start := func() string {
		t.Helper()
		code, view, _ := b.call(t, http.MethodPost, docgenstore.Route, map[string]any{"request": "请做一份关于“企业知识库试点”的汇报 PPT。", "format": "pptx"})
		if code != common.CodeSuccess {
			t.Fatalf("start the document: code %d, %v", code, view)
		}
		id := view["id"].(string)
		b.until(t, id, entity.GeneratedDocumentStatusReady)
		return id
	}
	// A copy of another document is in the caller's files already.
	earlier := start()
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+earlier+"/save", nil); code != common.CodeSuccess {
		t.Fatalf("save the other document: code %d", code)
	}
	_, before, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+earlier, nil)
	beforeTo, _ := before["saved_to"].(string)
	if before["saved"] != true || !strings.HasPrefix(beforeTo, "file:") || copiesIn(t, b) != 1 {
		t.Fatalf("the other document: saved %v to %q, with %d copies", before["saved"], beforeTo, copiesIn(t, b))
	}

	id := start()
	const askers = 8
	var together sync.WaitGroup
	codes := make(chan common.ErrorCode, askers)
	for range askers {
		together.Add(1)
		go func() {
			defer together.Done()
			code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/save", nil)
			codes <- code
		}()
	}
	together.Wait()
	close(codes)
	saved, refused := 0, 0
	for code := range codes {
		switch code {
		case common.CodeSuccess:
			saved++
		case common.CodeConflict:
			refused++
		default:
			t.Fatalf("a request to save was answered %d", code)
		}
	}
	if saved != 1 || refused != askers-1 {
		t.Fatalf("%d requests were answered the saving and %d the refusal; want one and %d", saved, refused, askers-1)
	}
	if copies := copiesIn(t, b); copies != 2 {
		t.Fatalf("%d copies are in the caller's files, want one of each document", copies)
	}

	// The document says once where it was saved, and the place names a file of the caller's.
	_, kept, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+id, nil)
	savedTo, _ := kept["saved_to"].(string)
	var copy int64
	if err := b.db.Model(&entity.File{}).Where("id = ?", strings.TrimPrefix(savedTo, "file:")).Count(&copy).Error; err != nil || copy != 1 {
		t.Fatalf("where the document says it was saved, %q, names %d files, %v", savedTo, copy, err)
	}
	if kept["saved"] != true || kept["saved_at"] == nil {
		t.Fatalf("the saved document: %v", kept)
	}
	done := strings.Join(b.events.operations(), ";") + ";"
	if strings.Count(done, "document.save "+id+";") != 1 {
		t.Fatalf("%d savings are on the record, want one: %s", strings.Count(done, "document.save "+id+";"), done)
	}
	// The copy that was in the caller's files already is as it was.
	if _, after, _ := b.call(t, http.MethodGet, docgenstore.Route+"/"+earlier, nil); after["saved_to"] != beforeTo {
		t.Fatalf("the other document was saved to %q, was %q", after["saved_to"], beforeTo)
	}

	// A request after it changes nothing.
	if code, _, _ := b.call(t, http.MethodPost, docgenstore.Route+"/"+id+"/save", nil); code != common.CodeConflict {
		t.Fatalf("the document was saved again: code %d", code)
	}
	if copies := copiesIn(t, b); copies != 2 {
		t.Fatalf("%d copies are in the caller's files after it was asked again, want two", copies)
	}
}

// A saving that did not finish in time is answered as one to ask for again,
// and with why the document is not saved: not as wrong with what the caller
// asked, and not with what went wrong in the storing of the file.
func TestASavingThatDidNotFinishInTimeIsAnsweredAsOneToAskForAgain(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, docgenstore.Route+"/d1/save", nil)
	respondDocumentError(c, fmt.Errorf("failed to store file: %w", docgenstore.ErrSaveStalled))
	var answer struct {
		Code    common.ErrorCode `json:"code"`
		Message string           `json:"message"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil || recorder.Code != http.StatusOK {
		t.Fatalf("the answer: %d %s, %v", recorder.Code, recorder.Body.String(), err)
	}
	if answer.Code != common.CodeServiceUnavailable || !strings.Contains(answer.Message, docgenstore.ErrSaveStalled.Error()) {
		t.Fatalf("answered code %d %q, want %d and to be told %q", answer.Code, answer.Message, common.CodeServiceUnavailable, docgenstore.ErrSaveStalled.Error())
	}
}
