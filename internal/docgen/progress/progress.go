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

// Package progress names the steps a document's making goes through, and
// carries to the document pipeline who is to be told as each step is entered.
//
// Nothing here tells a step on its own. A step is told by the code that begins
// it, and never by the passing of time: a caller who is told of a document
// hears what really began and no more.
package progress

import (
	"context"
	"time"
)

// A Stage is one step of a document's making. A document's status says where
// it stands as a whole, pending, running, ready, failed; a stage says which
// step the running is in.
type Stage string

const (
	// Planning is the document planned, page by page.
	Planning Stage = "planning"
	// Writing is a model writing the content, or a revision of it.
	Writing Stage = "writing"
	// Layout is the content laid out as pages.
	Layout Stage = "layout"
	// Check is the pages looked over: what the health check measured, and a
	// model that reads them where there is one.
	Check Stage = "check"
	// Export is the file rendered.
	Export Stage = "export"
	// Saving is the file and its pages put where they are kept.
	Saving Stage = "saving"
)

// Step is a stage as it was entered, and when.
type Step struct {
	Stage Stage     `json:"stage"`
	At    time.Time `json:"at"`
}

// Teller is told, in the context of the making, as the document made in it
// enters a stage.
type Teller func(ctx context.Context, stage Stage)

type told struct{}

// WithTeller is ctx with tell told of the stages the document made in it
// enters. It is what the register hands the pipeline it has make a document.
func WithTeller(ctx context.Context, tell Teller) context.Context {
	return context.WithValue(ctx, told{}, tell)
}

// Tell says the document made in ctx has entered stage. Where nobody is told,
// as when the pipeline is tried on its own, it is nothing.
func Tell(ctx context.Context, stage Stage) {
	if tell, ok := ctx.Value(told{}).(Teller); ok && tell != nil {
		tell(ctx, stage)
	}
}
