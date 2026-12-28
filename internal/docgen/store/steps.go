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

// What a document's making really entered, kept with its row as each step
// begins. A caller who comes back after the page was refreshed or the user
// logged in again is told what happened and no more: no step is told of for
// one that did not begin, and none is told of by a clock.

import (
	"context"
	"encoding/json"
	"sync"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen/progress"
	"hanhai-mingwei/internal/entity"
)

// mostSteps is how much of a making's steps are kept. A document the pipeline
// revises again and again enters the same few steps once a round; what was
// entered last is what a caller is told of.
const mostSteps = 60

// telling keeps the steps of one document's making: in memory as they are
// told, and in the register as each is, so that whoever asks is told of them.
type telling struct {
	store *Store
	id    string
	mu    sync.Mutex
	steps []progress.Step
}

// enter is the Teller of a document's making. A step told again before
// another begins is the same step: a model asked twice in a row is one
// writing.
func (t *telling) enter(ctx context.Context, stage progress.Stage) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := len(t.steps); n > 0 && t.steps[n-1].Stage == stage {
		return
	}
	steps := append(append([]progress.Step(nil), t.steps...), progress.Step{Stage: stage, At: t.store.now()})
	if len(steps) > mostSteps {
		steps = steps[len(steps)-mostSteps:]
	}
	t.steps = steps
	// The register is written though the caller went away, and only while the
	// document is still being made: one that was interrupted is told of no
	// further step. A register that cannot be written to does not stop the
	// document: it is only not told of this step.
	if _, err := t.store.dao.UpdateIfMaking(context.WithoutCancel(ctx), dao.DB, t.id, map[string]any{"steps": encoded(steps)}); err != nil {
		common.Warn("Generated documents: keeping a step of a making", zap.String("document", t.id), zap.Error(err))
	}
}

// stepsOf is what a document's making entered, as the register keeps it.
func stepsOf(row *entity.GeneratedDocument) []progress.Step {
	var steps []progress.Step
	if row.Steps != nil {
		_ = json.Unmarshal([]byte(*row.Steps), &steps)
	}
	return steps
}
