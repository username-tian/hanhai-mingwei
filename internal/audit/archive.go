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

package audit

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/storage"

	"gorm.io/gorm"
)

const (
	// archiveBucket holds the archived events in object storage.
	archiveBucket = "audit-archive"
	// archivePartBytes bounds one archived object, so a month of long answers
	// is written in parts that fit in memory on a small machine.
	archivePartBytes = 32 << 20
)

// Archiver copies events that have left the hot window to object storage.
// The copy is the long-term record. The column store is only the fast query
// layer, and it is never emptied by the archiver: with both copies in place
// the archive is a second, independent keep of the same events.
type Archiver struct {
	// Store is read back in chain order.
	Store Store
	// DB records what has been archived. Nil selects the metadata database.
	DB *gorm.DB
	// Objects is the object storage. Nil disables archiving.
	Objects storage.Storage
	// Window is how long events stay in the hot window before they are
	// archived. Zero selects three months.
	Window time.Duration
}

// ErrArchiveDisabled is returned when no object storage is configured.
var ErrArchiveDisabled = errors.New("audit archiving is off: no object storage is configured")

// Run archives everything that has left the hot window and was not archived
// before. It reports how many events it copied.
func (a *Archiver) Run(ctx context.Context) (uint64, error) {
	if a.Objects == nil {
		return 0, ErrArchiveDisabled
	}
	if a.DB == nil {
		a.DB = dao.DB
	}
	if a.Window <= 0 {
		a.Window = 90 * 24 * time.Hour
	}

	// Events are numbered roughly in time order, so archiving is a single
	// forward pass over the chain that stops at the window.
	cutoff := time.Now().UTC().Add(-a.Window).Truncate(time.Hour)
	month := cutoff.Format("2006-01")
	var previous entity.AuditArchive
	err := a.DB.WithContext(ctx).Order("month DESC").Take(&previous).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, fmt.Errorf("read the archive records: %w", err)
	}
	if err == nil && previous.Month >= month {
		return 0, nil
	}
	afterSeq := uint64(0)
	if err == nil {
		afterSeq = previous.LastSeq
	}

	var current *archivePart
	var parts []*archivePart
	count, first, last := uint64(0), uint64(0), uint64(0)
	err = a.Store.Stream(ctx, afterSeq, func(event Event) error {
		if !event.Time.Before(cutoff) {
			return errStop
		}
		if current == nil {
			current, err = newArchivePart(ctx, a.Objects, month, len(parts))
			if err != nil {
				return err
			}
			first = event.Seq
		}
		if err := current.add(event); err != nil {
			return err
		}
		count, last = count+1, event.Seq
		if current.raw >= archivePartBytes {
			parts = append(parts, current)
			current = nil
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return 0, fmt.Errorf("read the events to archive: %w", err)
	}
	if current != nil {
		parts = append(parts, current)
	}
	if len(parts) == 0 {
		return 0, nil
	}
	contentSHA := ""
	for _, part := range parts {
		if err := part.upload(ctx); err != nil {
			return 0, err
		}
		contentSHA = linkSHA(contentSHA, part.sum)
	}
	record := &entity.AuditArchive{
		Month: month, ObjectKey: parts[0].key, FirstSeq: first, LastSeq: last, EventCount: count,
		ContentSHA: contentSHA, ArchivedAt: time.Now(), LastHash: parts[len(parts)-1].lastHash,
	}
	if err := a.DB.WithContext(ctx).Create(record).Error; err != nil {
		return 0, fmt.Errorf("record the archive: %w", err)
	}
	common.Info("Audit events archived", zap.String("month", month), zap.Uint64("events", count), zap.Int("parts", len(parts)))
	return count, nil
}

// linkSHA folds one part hash into the hash of the whole archive.
func linkSHA(previous, sum string) string {
	digest := sha256.Sum256([]byte(previous + sum))
	return hex.EncodeToString(digest[:])
}

// archivePart is one compressed object of events in chain order.
type archivePart struct {
	objects  storage.Storage
	key      string
	gzip     *bytes.Buffer
	writer   *gzip.Writer
	raw      int
	sum      string
	lastHash string
}

func newArchivePart(_ context.Context, objects storage.Storage, month string, index int) (*archivePart, error) {
	part := &archivePart{objects: objects, key: fmt.Sprintf("%s/part-%05d.jsonl.gz", month, index)}
	part.gzip = &bytes.Buffer{}
	part.writer = gzip.NewWriter(part.gzip)
	return part, nil
}

// add writes one event to the part.
func (p *archivePart) add(event Event) error {
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if _, err := p.writer.Write(append(line, '\n')); err != nil {
		return err
	}
	p.raw += len(line) + 1
	p.lastHash = event.Hash
	return nil
}

// upload closes the part and puts it to object storage.
func (p *archivePart) upload(ctx context.Context) error {
	if err := p.writer.Close(); err != nil {
		return err
	}
	payload := p.gzip.Bytes()
	digest := sha256.Sum256(payload)
	p.sum = hex.EncodeToString(digest[:])
	if err := p.objects.Put(ctx, archiveBucket, p.key, payload); err != nil {
		return fmt.Errorf("upload %s/%s: %w", archiveBucket, p.key, err)
	}
	return nil
}

// ReadPart returns one archived object.
func ReadPart(ctx context.Context, objects storage.Storage, key string) ([]Event, error) {
	payload, err := objects.Get(ctx, archiveBucket, key)
	if err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	events := make([]Event, 0)
	decoder := json.NewDecoder(reader)
	for {
		var event Event
		if err := decoder.Decode(&event); err != nil {
			if errors.Is(err, io.EOF) {
				return events, nil
			}
			return nil, err
		}
		events = append(events, event)
	}
}
