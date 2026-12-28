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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"

	"gorm.io/gorm"
)

const (
	streamName    = "AUDIT"
	subject       = "audit.event"
	consumerName  = "audit-writer"
	batchSize     = 200
	batchMaxBytes = 8 << 20
)

// Options configures the pipeline.
type Options struct {
	// NATSURL is the message queue the events travel through. Empty leaves
	// events in the local spool until a queue is configured.
	NATSURL string
	// SpoolDir holds the events that could not be handed to the queue.
	SpoolDir string
	// Store keeps the chained events.
	Store Store
	// DB holds the chain. Nil selects the metadata database.
	DB *gorm.DB
}

// Pipeline carries an event from the moment it is recorded to the store:
//
//	record → durable queue → chain → store
//
// An event that cannot be handed to the queue is appended to a local spool
// file and forwarded as soon as the queue is back, so a queue outage costs
// delay, not events.
type Pipeline struct {
	opts     Options
	spoolDir string
	db       *gorm.DB

	mu     sync.Mutex
	nc     *nats.Conn
	js     jetstream.JetStream
	spool  *os.File
	writer *bufio.Writer
	lost   bool

	cancel func()
	done   sync.WaitGroup
}

var active struct {
	sync.RWMutex
	pipeline *Pipeline
}

// Start connects the pipeline and makes it the one Record writes to. A queue
// or store that is down does not stop startup: the pipeline keeps retrying and
// events accumulate in the queue or in the spool.
func Start(ctx context.Context, opts Options) (*Pipeline, error) {
	if opts.SpoolDir == "" {
		opts.SpoolDir = filepath.Join(os.TempDir(), "hanhai-mingwei", "audit-spool")
	}
	if err := os.MkdirAll(opts.SpoolDir, 0o750); err != nil {
		return nil, fmt.Errorf("create the audit spool directory: %w", err)
	}
	if opts.DB == nil {
		opts.DB = dao.DB
	}
	workerCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	p := &Pipeline{opts: opts, spoolDir: opts.SpoolDir, db: opts.DB, cancel: cancel}
	p.connect()

	p.done.Add(2)
	go p.forever(workerCtx, p.forwardSpool)
	go p.forever(workerCtx, p.writeQueued)

	active.Lock()
	active.pipeline = p
	active.Unlock()
	common.Info("Audit pipeline started", zap.String("spool", p.spoolDir), zap.Bool("queue", p.connected()))
	return p, nil
}

// forever runs one worker until the pipeline is closed. The pause between
// rounds is also how a worker waits for the queue to come back.
func (p *Pipeline) forever(ctx context.Context, round func(context.Context)) {
	defer p.done.Done()
	for ctx.Err() == nil {
		round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (p *Pipeline) connected() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.js != nil
}

// connect opens the queue connection and prepares the stream and the
// consumer. It does nothing while a connection is open.
func (p *Pipeline) connect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.opts.NATSURL == "" || p.js != nil {
		return
	}
	nc, err := nats.Connect(p.opts.NATSURL,
		nats.Name("hanhai-mingwei-audit"),
		nats.MaxReconnects(-1),
		nats.ReconnectHandler(func(*nats.Conn) { common.Info("Audit queue reconnected") }),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				common.Warn("Audit queue disconnected; audit events wait in the local spool", zap.String("error", err.Error()))
			}
		}),
	)
	if err != nil {
		common.Warn("Audit queue is unreachable; audit events wait in the local spool",
			zap.String("url", p.opts.NATSURL), zap.String("error", err.Error()))
		return
	}
	js, err := jetstream.New(nc)
	if err == nil {
		_, err = js.CreateOrUpdateStream(context.Background(), jetstream.StreamConfig{
			Name:      streamName,
			Subjects:  []string{subject},
			Retention: jetstream.WorkQueuePolicy,
			Storage:   jetstream.FileStorage,
			// Without limits the queue keeps every event until the writer has
			// stored it, whatever the load.
			Discard: jetstream.DiscardNew,
		})
	}
	if err == nil {
		_, err = js.CreateOrUpdateConsumer(context.Background(), streamName, jetstream.ConsumerConfig{
			Durable:       consumerName,
			AckPolicy:     jetstream.AckExplicitPolicy,
			DeliverPolicy: jetstream.DeliverAllPolicy,
			AckWait:       30 * time.Second,
			MaxDeliver:    -1,
			MaxWaiting:    batchSize,
		})
	}
	if err != nil {
		common.Warn("Audit queue is not ready; audit events wait in the local spool", zap.String("error", err.Error()))
		nc.Close()
		return
	}
	p.nc, p.js = nc, js
}

// Record queues an event. It never blocks the caller on the store and never
// fails: an event that cannot be queued is spooled on local disk.
var Record = func(event Event) {
	active.RLock()
	p := active.pipeline
	active.RUnlock()
	// Without a pipeline there is nowhere for an event to go; tests and
	// command-line tools run that way.
	if p != nil {
		p.record(event)
	}
}

func (p *Pipeline) record(event Event) {
	if event.EventID == "" {
		event.EventID = common.GenerateUUID()
	}
	if event.Time.IsZero() {
		event.Time = time.Now()
	}
	// The store keeps milliseconds, and the hash is taken over what the store
	// keeps, so the event is cut to milliseconds before it travels.
	event.Time = event.Time.UTC().Truncate(time.Millisecond)
	payload, err := json.Marshal(event)
	if err != nil {
		common.Error("An audit event could not be encoded and was dropped", err, zap.String("operation", event.Operation))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if p.publish(ctx, payload) {
		return
	}
	p.spoolLine(payload)
}

// publish hands one event to the queue and reports whether it was accepted.
func (p *Pipeline) publish(ctx context.Context, payload []byte) bool {
	p.mu.Lock()
	js := p.js
	p.mu.Unlock()
	if js == nil {
		return false
	}
	_, err := js.Publish(ctx, subject, payload)
	return err == nil
}

// spoolLine appends an event to the current spool file.
func (p *Pipeline) spoolLine(payload []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.writer == nil {
		name := filepath.Join(p.spoolDir, fmt.Sprintf("spool-%020d-%d.jsonl", time.Now().UnixNano(), os.Getpid()))
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
		if err != nil {
			p.reportLoss(err)
			return
		}
		p.spool, p.writer = file, bufio.NewWriterSize(file, 1<<20)
	}
	if _, err := p.writer.Write(append(payload, '\n')); err != nil {
		p.reportLoss(err)
		return
	}
	// The line reaches the file before the caller goes on, so a crash loses
	// at most the events of other requests still in flight.
	if err := p.writer.Flush(); err != nil {
		p.reportLoss(err)
	}
}

func (p *Pipeline) reportLoss(err error) {
	if !p.lost {
		p.lost = true
		common.Error("Audit events cannot be spooled and are being lost", err)
	}
}

// forwardSpool republishes spooled events once the queue answers. A file is
// removed only after every line in it was accepted; a crash in between
// republishes the file, and the chain drops the duplicates.
func (p *Pipeline) forwardSpool(ctx context.Context) {
	p.mu.Lock()
	if p.writer != nil {
		_ = p.writer.Flush()
		_ = p.spool.Close()
		p.spool, p.writer = nil, nil
	}
	p.mu.Unlock()
	p.connect()
	p.mu.Lock()
	js := p.js
	p.mu.Unlock()
	if js == nil {
		return
	}
	entries, err := os.ReadDir(p.spoolDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil || entry.IsDir() {
			continue
		}
		path := filepath.Join(p.spoolDir, entry.Name())
		if err := forwardFile(ctx, js, path); err != nil {
			if ctx.Err() == nil {
				common.Warn("Spooled audit events will be forwarded again", zap.String("file", entry.Name()), zap.String("error", err.Error()))
			}
			return
		}
	}
}

func forwardFile(ctx context.Context, js jetstream.JetStream, path string) error {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64<<10), batchMaxBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		publishCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := js.Publish(publishCtx, subject, line)
		cancel()
		if err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return os.Remove(path)
}

// writeQueued stores everything the queue holds, then returns. It returns
// early, without acknowledging, when the chain or the store is down.
func (p *Pipeline) writeQueued(ctx context.Context) {
	p.connect()
	p.mu.Lock()
	js := p.js
	p.mu.Unlock()
	if js == nil {
		return
	}
	consumer, err := js.Consumer(ctx, streamName, consumerName)
	if err != nil {
		return
	}
	for ctx.Err() == nil {
		messages, err := consumer.FetchNoWait(batchSize)
		if err != nil {
			return
		}
		deliveries := make([]jetstream.Msg, 0, batchSize)
		events := make([]Event, 0, batchSize)
		for message := range messages.Messages() {
			var event Event
			if err := json.Unmarshal(message.Data(), &event); err != nil {
				// An unreadable event can never be written and would hold up
				// the queue forever.
				common.Error("An unreadable audit event was set aside", err)
				_ = message.Term()
				continue
			}
			deliveries = append(deliveries, message)
			events = append(events, event)
		}
		// An empty batch means the queue is drained for now. Fetching again
		// at once would only spin.
		if len(deliveries) == 0 {
			return
		}
		if !p.store(ctx, events) {
			return
		}
		for _, message := range deliveries {
			_ = message.Ack()
		}
	}
}

// store numbers and writes one batch. It reports success only when the store
// holds every event of the batch; otherwise the messages are left for another
// delivery.
//
// When the store refuses the batch, the numbers the chain committed for it
// are given back: the head returns to where it was before the batch and the
// messages are delivered again, numbered once more from that same head. Were
// the numbers kept while the store was down, the messages would be
// acknowledged without their events ever being stored, and the chain would
// break at the first event written after the store answers.
func (p *Pipeline) store(ctx context.Context, events []Event) bool {
	if len(events) == 0 {
		return true
	}
	preSeq, preHash, err := headBefore(ctx, p.db)
	if err != nil {
		// Without the head before the batch a failed store cannot be undone;
		// the batch is still tried and a failure is reported in full.
		common.Warn("The head of the audit chain could not be read; a failed store cannot give numbers back", zap.String("error", err.Error()))
	}
	numbered, err := chain(ctx, p.db, events)
	if err != nil {
		common.Warn("Audit events stay queued until the chain answers", zap.String("error", err.Error()))
		return false
	}
	if err := p.opts.Store.Insert(ctx, numbered); err != nil {
		if unnumberErr := unnumber(ctx, p.db, preSeq, preHash, numbered); unnumberErr != nil {
			common.Error("The audit numbering could not be given back; the events of this batch are only stored if the numbering is repaired", unnumberErr, zap.Int("events", len(numbered)))
		}
		common.Warn("Audit events stay queued until the store answers", zap.Int("events", len(numbered)), zap.String("error", err.Error()))
		return false
	}
	return true
}

// Close stops the pipeline. Queued events stay in the queue and spooled
// events stay on disk for the next start.
func (p *Pipeline) Close() {
	if p == nil || p.cancel == nil {
		return
	}
	p.cancel()
	p.done.Wait()
	active.Lock()
	if active.pipeline == p {
		active.pipeline = nil
	}
	active.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.writer != nil {
		_ = p.writer.Flush()
		_ = p.spool.Close()
		p.spool, p.writer = nil, nil
	}
	if p.nc != nil {
		p.nc.Close()
		p.nc, p.js = nil, nil
	}
	p.cancel = nil
}

// Flush stores everything recorded so far and reports when the store holds it.
// It is how tests and shutdown make the pipeline catch up.
func (p *Pipeline) Flush(ctx context.Context) error {
	deadline, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		p.forwardSpool(deadline)
		p.writeQueued(deadline)
		if p.drained() {
			return nil
		}
		if deadline.Err() != nil {
			return errors.New("the audit pipeline did not catch up")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// drained reports whether the queue and the spool hold nothing.
func (p *Pipeline) drained() bool {
	entries, err := os.ReadDir(p.spoolDir)
	if err != nil || len(entries) > 0 {
		return false
	}
	p.mu.Lock()
	js := p.js
	p.mu.Unlock()
	consumer, err := js.Consumer(context.Background(), streamName, consumerName)
	if err != nil {
		return true
	}
	info, err := consumer.Info(context.Background())
	if err != nil {
		return true
	}
	return info.NumPending == 0 && info.NumAckPending == 0
}

// Break is the first place where the stored chain does not fit.
type Break struct {
	// Seq is the event at which the chain breaks; zero when it is whole.
	Seq uint64 `json:"seq"`
	// Reason says what is wrong at Seq.
	Reason string `json:"reason"`
	// Checked is the number of events that were read.
	Checked uint64 `json:"checked"`
}

var errStop = errors.New("stop reading")

// Verify checks the stored chain against itself: every number follows the one
// before, every event links to the hash before it, and no content changed
// after it was written.
func Verify(ctx context.Context, store Store) (Break, error) {
	var previous Event
	result := Break{}
	err := store.Stream(ctx, 0, func(event Event) error {
		result.Checked++
		switch {
		case previous.Seq == 0 && event.Seq != 1:
			result.Seq, result.Reason = event.Seq, fmt.Sprintf("the chain starts at event %d, not 1", event.Seq)
		case previous.Seq != 0 && event.Seq != previous.Seq+1:
			result.Seq, result.Reason = event.Seq, fmt.Sprintf("event %d follows event %d", event.Seq, previous.Seq)
		case previous.Seq != 0 && event.PrevHash != previous.Hash:
			result.Seq, result.Reason = event.Seq, "the link to the previous event does not match"
		case event.Hash != event.hashOf():
			result.Seq, result.Reason = event.Seq, "the content changed after it was written"
		default:
			previous = event
			return nil
		}
		return errStop
	})
	if errors.Is(err, errStop) {
		return result, nil
	}
	return result, err
}
