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

package bootstrap

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/server"
	"hanhai-mingwei/internal/storage"
)

// The audit record the running process writes to, and the stop of the daily
// archiving pass.
var (
	auditOnce     sync.Once
	auditStop     context.CancelFunc
	auditPipeline *audit.Pipeline
)

// StartAudit starts the audit record: the pipeline that carries events to the
// column store and the daily pass that copies old events to object storage.
// A message queue, a column store or an object storage that is down does not
// stop the server; the pipeline keeps retrying and says so in the log.
func StartAudit() (*audit.Pipeline, error) {
	pipeline, store, err := startAuditPipeline()
	if err != nil {
		return nil, err
	}
	record := server.GetConfig().GetAuditRecordConfig()
	auditOnce.Do(func() {
		ctx, stop := context.WithCancel(context.Background())
		auditStop, auditPipeline = stop, pipeline
		go archiveDaily(ctx, store, time.Duration(record.ArchiveWindowDays)*24*time.Hour)
	})
	return pipeline, nil
}

// StartAuditPipeline starts the pipeline alone, for a process that records
// events and opens no object storage to archive them to. The daily archiving
// pass needs one, and is left to the processes that have it. StopAudit closes
// what it started.
func StartAuditPipeline() (*audit.Pipeline, error) {
	pipeline, _, err := startAuditPipeline()
	return pipeline, err
}

// startAuditPipeline opens the column store and starts the pipeline that
// carries the events to it.
func startAuditPipeline() (*audit.Pipeline, audit.Store, error) {
	settings := server.GetConfig()
	record := settings.GetAuditRecordConfig()
	natsURL := ""
	if settings.QueueEngineType() == "nats" {
		queue := settings.GetNATSConfig()
		natsURL = fmt.Sprintf("nats://%s:%d", queue.Host, queue.Port)
	}
	clickhouse := settings.GetClickhouseConfig()
	store, err := audit.NewClickHouse(clickhouse, clickhouse.HTTPPort)
	if err != nil {
		return nil, nil, err
	}
	schemaCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := store.EnsureSchema(schemaCtx); err != nil {
		common.Warn("The audit column store is not ready; audit events wait in the queue",
			zap.String("error", err.Error()))
	}

	pipeline, err := audit.Start(context.Background(), audit.Options{
		NATSURL:  natsURL,
		SpoolDir: record.SpoolDir,
		Store:    store,
		DB:       dao.DB,
	})
	if err != nil {
		return nil, nil, err
	}
	auditOnce.Do(func() {
		auditPipeline = pipeline
	})
	return pipeline, store, nil
}

// StopAudit stops the archiving pass and closes the pipeline.
func StopAudit() {
	if auditStop != nil {
		auditStop()
		auditStop = nil
	}
	if auditPipeline != nil {
		auditPipeline.Close()
		auditPipeline = nil
	}
}

// archiveDaily copies the events that left the hot window to object storage,
// once at start and then once a day.
func archiveDaily(ctx context.Context, store audit.Store, window time.Duration) {
	archiver := &audit.Archiver{Store: store, DB: dao.DB, Objects: storage.GetStorageFactory().GetStorage(), Window: window}
	for {
		if _, err := archiver.Run(ctx); err != nil && ctx.Err() == nil {
			common.Warn("Audit events were not archived; the next pass tries again", zap.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}
