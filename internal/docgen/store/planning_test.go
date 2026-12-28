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

package store

// A model the test scripts answers the pipeline's planning ask with a plan,
// as it is asked for one, and keeps what the test wrote for the writing.

import (
	"context"
	"strings"
	"testing"

	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
)

// The pipeline has a document planned before it is written wherever the
// request names a number of pages. The planning ask takes none of the answers
// the test wrote and is counted among none, the plan is had as asked, and the
// deck is still written as scripted and told of as held to the count it was
// asked for.
func TestAScriptedModelPlansAsItIsAskedAndKeepsItsAnswersForTheWriting(t *testing.T) {
	writer := &fakeChat{answers: []string{deckAnswer(t)}}
	b := open(t, writer, nil)
	asked := ask
	asked.Text = strings.TrimSuffix(ask.Text, "。") + "，正好 10 页。"
	view, err := b.store.Generate(asOf(t, owner), asked, Conversation{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, note := range view.Notes {
		if strings.Contains(note, "逐页计划没有做成") {
			t.Fatalf("the plan was not had, and the deck was written without it: %v", view.Notes)
		}
	}
	if health := view.Health; view.Status != entity.GeneratedDocumentStatusReady || health == nil || !health.OK || health.PagesAsked != 10 || health.PagesRule != "exact" || health.CountOff != 0 {
		t.Fatalf("the deck is not told of as made, and held to the ten pages it was asked for: status %q, health %+v", view.Status, health)
	}
	if writer.asks != 1 || len(writer.answers) != 0 {
		t.Fatalf("the model was asked %d times for what the test wrote and has %d answers left; want one ask and none left", writer.asks, len(writer.answers))
	}
}

func TestExactCountMismatchNeverBecomesReady(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	row, err := b.store.Open(ctx, ask, Conversation{})
	if err != nil {
		t.Fatal(err)
	}
	err = b.store.make(ctx, row, ask, "generate", func(*docgen.Result) map[string]any { return nil }, func(context.Context) (*docgen.Result, error) {
		return &docgen.Result{
			Content: &docgen.Content{Format: docgen.FormatPPTX},
			File:    []byte("candidate"),
			Checkup: docgen.Checkup{PagesAsked: 10, Pages: 11, PagesRule: "exact", CountOff: 1},
		}, nil
	})
	if err == nil || !strings.Contains(err.Error(), "11 页") {
		t.Fatalf("expected a specific page count failure, got %v", err)
	}
	view, err := b.store.Get(ctx, row.ID)
	if err != nil || view.Status != entity.GeneratedDocumentStatusFailed || !strings.Contains(view.Error, "11 页") {
		t.Fatalf("unexpected status after rejecting the result: %+v, %v", view, err)
	}
}
