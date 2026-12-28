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

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/server/config"
)

// The store of the running process, and the daily pass that cleans it up.
var (
	processOnce sync.Once
	process     *Store
	dailyOnce   sync.Once
)

// Default is the store of the running process, for what has no store of its
// own, as the agent tools have none. Start makes it; asked for before, it is
// made with the default retention.
func Default() *Store {
	processOnce.Do(func() {
		process = New(time.Duration(config.DefaultGeneratedDocumentRetentionDays) * 24 * time.Hour)
		process.teamDesigns = true
	})
	return process
}

// Start makes the store of the running process, keeping an unsaved document
// for retention, and runs its cleanup pass once at start and then once a day
// until ctx is done. It is called once, by the process that serves the API.
func Start(ctx context.Context, retention time.Duration) *Store {
	processOnce.Do(func() {
		process = New(retention)
		process.teamDesigns = true
	})
	dailyOnce.Do(func() { go process.expireDaily(ctx) })
	return process
}

// expireDaily runs the cleanup pass once at start, which also marks as failed
// what a stop of the service cut off, and then once a day.
func (s *Store) expireDaily(ctx context.Context) {
	for {
		// A pass that began is finished, whatever happens to the process's
		// other work meanwhile.
		if _, err := s.Expire(context.WithoutCancel(ctx)); err != nil && ctx.Err() == nil {
			common.Warn("Generated documents were not all cleaned up; the next pass tries again", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}
