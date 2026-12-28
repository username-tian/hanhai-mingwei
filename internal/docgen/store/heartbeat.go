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

// A document's making says it is there while it goes on. Whoever reads the row
// can tell a maker that is still there from one that is gone, and the process
// that reads needs to know nothing of the process that makes: several may run
// at once, and a document is never marked interrupted but on what its own row
// says.

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
)

// heartbeating writes the document's heartbeat while its making goes on, and
// stops once the function it returns is called.
func (s *Store) heartbeating(ctx context.Context, id string) (stop func()) {
	done := make(chan struct{})
	every := beatEvery
	if s.beatEvery > 0 {
		every = s.beatEvery
	}
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := s.dao.Beat(ctx, dao.DB, id, s.now()); err != nil {
					common.Warn("Generated documents: writing the heartbeat of a making", zap.String("document", id), zap.Error(err))
				}
			}
		}
	}()
	return func() { close(done) }
}

// settled is the document as it now stands. A saving that began and was not
// finished in time is given back first: the process that began it may have
// stopped, and nothing will finish it. One whose making was cut off is marked
// failed with why, and only where no newer heartbeat came since it was read: a
// maker that was only slow keeps its document. It is read again then, as
// another reader may have marked it first.
func (s *Store) settled(ctx context.Context, row *entity.GeneratedDocument) (*entity.GeneratedDocument, error) {
	if dao.Saving(row.SavedTo) && row.SavedAt != nil && row.SavedAt.Before(s.now().Add(-saveStale)) {
		// Held to the saving the row tells of: one that finished meanwhile, or
		// that another began, is left as it is.
		if _, err := s.dao.ReleaseSave(ctx, dao.DB, row.ID, row.SavedTo); err != nil {
			return nil, fmt.Errorf("give back the saving that did not finish: %w", err)
		}
		return s.dao.GetByID(ctx, dao.DB, row.ID)
	}
	if row.Status != entity.GeneratedDocumentStatusPending && row.Status != entity.GeneratedDocumentStatusRunning {
		return row, nil
	}
	now := s.now()
	staleBefore, beatBefore := now.Add(-staleAfter), now.Add(-beatStale)
	if !dao.CutOff(row, staleBefore, beatBefore) {
		return row, nil
	}
	if _, err := s.dao.InterruptIfCutOff(ctx, dao.DB, row.ID, staleBefore, beatBefore, interrupted); err != nil {
		return nil, fmt.Errorf("mark the interrupted generation: %w", err)
	}
	return s.dao.GetByID(ctx, dao.DB, row.ID)
}
