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

package component

import (
	"context"
	"fmt"
	"testing"

	"hanhai-mingwei/internal/agent/runtime"
)

// A user message asks for a document changed once. Called again in the same
// message, naming the first version, the new one or no document, the tool
// answers with the version the message already has and no model is asked
// again. Several ways of changing it, each named with a variant, are several
// versions. Another message asks for the change again.
func TestAMessageChangesADocumentOnceHoweverManyTimesTheModelCallsToChangeIt(t *testing.T) {
	b := openDocuments(t, sheetSaid, sheetRevisedSaid, sheetRevisedSaid, sheetRevisedSaid, sheetRevisedSaid)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "把这份预算整理成 Excel 表格，再加一列合计"
	state.Sys["message_id"] = "message-1"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, toolArgs(t, map[string]string{
		"request": "整理成 Excel 表格", "content": "研发 120.5 万元，市场 80 万元", "output_format": "xlsx",
	}))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)
	firstID, _ := first["doc_id"].(string)
	revise := documentTool(t, "ReviseDocument")

	out, err = revise.InvokableRun(ctx, `{"feedback":"加一列合计"}`)
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, second := told(t, out)
	secondID, _ := second["doc_id"].(string)
	if secondID == "" || secondID == firstID {
		t.Fatalf("the change: %v, of %v", second, first)
	}
	for name, call := range map[string]string{
		"the first version in other words": fmt.Sprintf(`{"feedback":"把合计放到每一行","document_id":%q}`, firstID),
		"unrequested variant":              fmt.Sprintf(`{"feedback":"再加合计","document_id":%q,"variant":"方案二"}`, firstID),
		"the new version":                  fmt.Sprintf(`{"feedback":"加一列合计","document_id":%q}`, secondID),
		"no document":                      `{"feedback":"加一列合计"}`,
	} {
		out, err = revise.InvokableRun(ctx, call)
		if err != nil {
			t.Fatalf("InvokableRun, %s: %v", name, err)
		}
		if _, again := told(t, out); again["doc_id"] != secondID {
			t.Fatalf("asked for the change again, %s: %v, want %s", name, again["doc_id"], secondID)
		}
	}
	if b.writer.asks != 2 {
		t.Fatalf("the model was asked %d times, want once for the document and once for its change", b.writer.asks)
	}
	if _, total, err := b.store.List(ctx, "session-1", 1, 10); err != nil || total != 2 {
		t.Fatalf("%d documents were kept, want two, %v", total, err)
	}

	// Several ways of changing it in one message are several versions, each of
	// the document changed; a way named again is the version it already has.
	state.Sys["message_id"], state.Sys["query"] = "message-variants", "请改两版，一版保守，一版大胆"
	b.writer.answers = []string{sheetRevisedSaid, sheetRevisedSaid}
	out, err = revise.InvokableRun(ctx, fmt.Sprintf(`{"feedback":"换成英文表头","document_id":%q,"variant":"保守"}`, firstID))
	if err != nil {
		t.Fatalf("InvokableRun the cautious way: %v", err)
	}
	_, cautious := told(t, out)
	cautiousID, _ := cautious["doc_id"].(string)
	out, err = revise.InvokableRun(ctx, fmt.Sprintf(`{"feedback":"换成深色表头","document_id":%q,"variant":"大胆"}`, firstID))
	if err != nil {
		t.Fatalf("InvokableRun the bold way: %v", err)
	}
	_, bold := told(t, out)
	boldID, _ := bold["doc_id"].(string)
	if cautiousID == "" || boldID == "" || cautiousID == secondID || boldID == secondID || boldID == cautiousID {
		t.Fatalf("the ways: %v, %v, beside %v", cautiousID, boldID, secondID)
	}
	out, err = revise.InvokableRun(ctx, fmt.Sprintf(`{"feedback":"标题不要动","document_id":%q,"variant":" 保守 "}`, firstID))
	if err != nil {
		t.Fatalf("InvokableRun the cautious way again: %v", err)
	}
	if _, again := told(t, out); again["doc_id"] != cautiousID {
		t.Fatalf("the cautious way named again: %v, want %s", again["doc_id"], cautiousID)
	}
	for _, id := range []string{cautiousID, boldID} {
		view, err := b.store.Get(ctx, id)
		if err != nil || view.ParentID != firstID || view.FamilyID != firstID || view.Format != "xlsx" {
			t.Fatalf("the version %s as kept: %+v, %v", id, view, err)
		}
	}
	if b.writer.asks != 4 {
		t.Fatalf("the model was asked %d times, want four", b.writer.asks)
	}
	if _, total, err := b.store.List(ctx, "session-1", 1, 10); err != nil || total != 4 {
		t.Fatalf("%d documents were kept, want four, %v", total, err)
	}

	// Another message asks for the change again.
	state.Sys["message_id"], state.Sys["query"] = "message-2", "再加一行总计"
	b.writer.answers = []string{sheetRevisedSaid}
	out, err = revise.InvokableRun(ctx, fmt.Sprintf(`{"feedback":"再加一行总计","document_id":%q}`, secondID))
	if err != nil {
		t.Fatalf("InvokableRun in the next message: %v", err)
	}
	_, third := told(t, out)
	thirdID, _ := third["doc_id"].(string)
	view, err := b.store.Get(ctx, thirdID)
	if err != nil || thirdID == secondID || view.ParentID != secondID || view.FamilyID != firstID {
		t.Fatalf("the change the next message asked for: %+v, %v, of %s", view, err, secondID)
	}
	if b.writer.asks != 5 {
		t.Fatalf("the model was asked %d times, want five", b.writer.asks)
	}
}

// A change the message asked for by no name is the user's own words: a model
// that leaves the feedback out, or writes its own, gets the version the
// message already has.
func TestAChangeIsToldByTheUsersWordsHoweverTheModelWordsIt(t *testing.T) {
	b := openDocuments(t, sheetSaid, sheetRevisedSaid)
	ctx, state := documentsContext(t)
	state.Sys["query"] = "把这份预算整理成 Excel 表格，再加一列合计"
	state.Sys["message_id"] = "message-1"
	out, err := documentTool(t, "GenerateDocument").InvokableRun(ctx, toolArgs(t, map[string]string{
		"request": "整理成 Excel 表格", "content": "研发 120.5 万元，市场 80 万元", "output_format": "xlsx",
	}))
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	_, first := told(t, out)
	revise := documentTool(t, "ReviseDocument")
	out, err = revise.InvokableRun(ctx, fmt.Sprintf(`{"document_id":%q}`, first["doc_id"].(string)))
	if err != nil {
		t.Fatalf("InvokableRun with the feedback left out: %v", err)
	}
	_, second := told(t, out)
	kept, err := b.store.Get(ctx, second["doc_id"].(string))
	if err != nil || kept.ID == first["doc_id"] || len(kept.Changes) != 1 || kept.Changes[0].What != "加了一列合计" {
		t.Fatalf("the change made of the user's words alone: %+v, %v", kept, err)
	}
	out, err = revise.InvokableRun(ctx, fmt.Sprintf(`{"document_id":%q,"feedback":"加上合计那一列"}`, first["doc_id"]))
	if err != nil {
		t.Fatalf("InvokableRun with a feedback of the model's own: %v", err)
	}
	if _, again := told(t, out); again["doc_id"] != kept.ID {
		t.Fatalf("the model's own words made another version: %v, want %s", again["doc_id"], kept.ID)
	}
	if b.writer.asks != 2 {
		t.Fatalf("the model was asked %d times, want once for the document and once for its change", b.writer.asks)
	}
}

// What a canvas node delivers in a turn of a conversation is told apart by the
// node and by what the document is made of, not by the turn alone: run again
// for the same turn with the same text, the node is answered with the document
// it already made; another text, another node, a variant of its own and
// another message make documents of their own, so several generators and the
// turns of a loop never end up with one document. Where no user message ran
// the canvas, a document is made each time.
func TestACanvasNodesDeliveriesAreToldApartByTheNodeAndWhatTheyAreMadeOf(t *testing.T) {
	b := openDocuments(t)
	ctx, state := documentsContext(t)
	state.Sys["message_id"] = "message-1"
	node, err := New(componentNameDocGenerator, map[string]any{"output_format": "docx"})
	if err != nil {
		t.Fatalf("New(DocGenerator): %v", err)
	}
	// as is the context the framework invokes a canvas node in.
	as := func(nodeID string) context.Context {
		return runtime.WithComponentExecutionOptions(ctx, runtime.ComponentExecutionOptions{ComponentID: nodeID})
	}
	made := func(ctx context.Context, inputs map[string]any) string {
		t.Helper()
		out, err := node.Invoke(ctx, nil, inputs)
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		downloads, _ := out["downloads"].([]DownloadInfo)
		if len(downloads) != 1 || downloads[0].DocID == "" {
			t.Fatalf("the node's output: %v", out)
		}
		return downloads[0].DocID
	}
	const minutes = "# 纪要\n\n- 一\n- 二"
	const summary = "# 总结\n\n- 三"

	first := made(as("Generate:minutes"), map[string]any{"output": minutes})
	if again := made(as("Generate:minutes"), map[string]any{"output": minutes}); again != first {
		t.Fatalf("the node run again for the same turn made %s, want %s", again, first)
	}
	other := made(as("Generate:minutes"), map[string]any{"output": summary})
	elsewhere := made(as("Generate:summary"), map[string]any{"output": minutes})
	named := made(as("Generate:minutes"), map[string]any{"output": minutes, "variant": "第二版"})
	seen := map[string]bool{first: true}
	for name, id := range map[string]string{"another text of the node": other, "another node": elsewhere, "a variant of its own": named} {
		if id == "" || seen[id] {
			t.Fatalf("%s was answered with %s, want a document of its own", name, id)
		}
		seen[id] = true
	}
	// Another message runs the canvas again: its documents are its own.
	state.Sys["message_id"] = "message-2"
	next := made(as("Generate:minutes"), map[string]any{"output": minutes})
	if next == "" || seen[next] {
		t.Fatalf("the node run for another message was answered with %s, want a document of its own", next)
	}
	// Where no user message ran the canvas, a document is made each time.
	delete(state.Sys, "message_id")
	twice := made(as("Generate:minutes"), map[string]any{"output": minutes})
	thrice := made(as("Generate:minutes"), map[string]any{"output": minutes})
	if twice == thrice || twice == first || thrice == first {
		t.Fatalf("without a message the node made %s and %s of %s, want a document each time", twice, thrice, first)
	}
	if b.writer.asks != 0 {
		t.Fatalf("a model was asked %d times for documents of text alone", b.writer.asks)
	}
	if _, total, err := b.store.List(ctx, "session-1", 1, 10); err != nil || total != 7 {
		t.Fatalf("%d documents were kept, want seven, %v", total, err)
	}
}
