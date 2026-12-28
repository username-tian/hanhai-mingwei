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

// What a document's making really entered is kept with its row as each step
// begins, and told to whoever asks as it is kept: no step is told of before it
// began, and none is told of by a clock.

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/docgen/progress"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
)

// toldService is the document service as the pipeline is to tell of its steps
// through progress.Tell: as the content is laid out, and as the file is
// rendered. The steps the pipeline tells of inside itself, as a model writing,
// are not seen at this boundary; the two told here stand for the pipeline's
// telling until the pipeline tells of them itself.
type toldService struct{ docgen.Service }

func (s toldService) Compose(ctx context.Context, request clientsvc.ComposeRequest) (*clientsvc.ComposeResult, error) {
	progress.Tell(ctx, progress.Layout)
	return s.Service.Compose(ctx, request)
}

func (s toldService) Render(ctx context.Context, request clientsvc.RenderRequest) (*clientsvc.RenderResult, error) {
	progress.Tell(ctx, progress.Export)
	return s.Service.Render(ctx, request)
}

// toldChat is a chat model that tells as it is asked, and answers as the test
// wrote once the test lets it.
type toldChat struct {
	fakeChat
	arrived chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *toldChat) ChatWithMessages(ctx context.Context, messages []models.Message, config *models.ChatConfig, usage *common.ModelUsage) (*models.ChatResponse, error) {
	if clientsvctest.PlanAsked(messages) {
		// A plan is answered at once: the telling here stands for the writing alone.
		return c.fakeChat.ChatWithMessages(ctx, messages, config, usage)
	}
	progress.Tell(ctx, progress.Writing)
	c.once.Do(func() { close(c.arrived) })
	<-c.release
	return c.fakeChat.ChatWithMessages(ctx, messages, config, usage)
}

// toldSource is a model source whose writer tells as it is asked.
type toldSource struct {
	writer *toldChat
}

func (s *toldSource) Writer(context.Context, string) (docgen.ChatModel, error) { return s.writer, nil }
func (s *toldSource) Critic(context.Context) (docgen.ChatModel, error)         { return nil, nil }

// openTold is a bench whose making tells of the steps the pipeline is to tell
// of, and whose writer holds its answer back until the test lets it.
func openTold(t *testing.T, answers ...string) (*bench, *toldChat) {
	t.Helper()
	writer := &toldChat{fakeChat: fakeChat{answers: answers}, arrived: make(chan struct{}), release: make(chan struct{})}
	b := open(t, &fakeChat{}, nil)
	b.store.models = &toldSource{writer: writer}
	b.store.service = toldService{Service: clientsvc.Default()}
	return b, writer
}

// stagesOf is the stages of steps, in order.
func stagesOf(steps []progress.Step) []progress.Stage {
	stages := make([]progress.Stage, 0, len(steps))
	for _, step := range steps {
		stages = append(stages, step.Stage)
	}
	return stages
}

// enteredInOrder fails the test unless the steps have the stages in want
// among them, each after the one before it.
func enteredInOrder(t *testing.T, steps []progress.Step, want ...progress.Stage) {
	t.Helper()
	stages, next := stagesOf(steps), 0
	for _, stage := range stages {
		if next < len(want) && stage == want[next] {
			next++
		}
	}
	if next != len(want) {
		t.Fatalf("the making entered %v; want %v among them, in that order", stages, want)
	}
}

// A document's making keeps the steps it really enters as each begins, and
// tells of them to whoever asks. A page that comes back while the document is
// being made is told it is running and in which step, and finds it again among
// the documents of the conversation by the message that asked for it. Asked
// for again by that message meanwhile, it is the same document. Once made, it
// is in no step, and what its making entered is told in order.
func TestADocumentsMakingKeepsTheStepsItReallyEntersAndIsToldOfThem(t *testing.T) {
	b, writer := openTold(t, deckAnswer(t))
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	row, fresh, err := b.store.Register(ctx, ask, in)
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	// Waiting to be made, it is in no step.
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusPending || view.Stage != "" || view.StageAt != nil || view.Steps != nil {
		t.Fatalf("a document waiting to be made: %+v, %v", view, err)
	}
	made := make(chan error, 1)
	go func() { made <- b.store.Run(ctx, row.ID) }()
	<-writer.arrived

	// The page comes back while the model is being asked.
	comingBack := asOf(t, owner)
	view, err := b.store.Get(comingBack, row.ID)
	if err != nil {
		t.Fatalf("Get while the document is being made: %v", err)
	}
	if view.Status != entity.GeneratedDocumentStatusRunning || view.Stage != string(progress.Writing) || len(view.Steps) == 0 || view.StageAt == nil || view.MessageID != "message-1" {
		t.Fatalf("the document while it is being made: status %q, stage %q, steps %v, message %q", view.Status, view.Stage, stagesOf(view.Steps), view.MessageID)
	}
	enteredInOrder(t, view.Steps, progress.Writing)
	mine, total, err := b.store.List(comingBack, "session-1", 1, 10)
	if err != nil || total != 1 || len(mine) != 1 || mine[0].ID != row.ID || mine[0].Stage != string(progress.Writing) || mine[0].MessageID != "message-1" {
		t.Fatalf("the conversation's documents as the page comes back: %+v of %d, %v", mine, total, err)
	}
	// Asked for again by the message, it is the same document, and nothing is made twice.
	again, fresh, err := b.store.Register(ctx, ask, in)
	if err != nil || fresh || again.ID != row.ID {
		t.Fatalf("asked for again while it is being made: fresh %v, %+v, %v; want %s", fresh, again, err, row.ID)
	}

	close(writer.release)
	if err := <-made; err != nil {
		t.Fatalf("make the document: %v", err)
	}
	done, err := b.store.Get(comingBack, row.ID)
	if err != nil || done.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("the document made: %+v, %v", done, err)
	}
	if done.Stage != "" || done.StageAt != nil {
		t.Fatalf("a document that is finished is told to be in a step: %q at %v", done.Stage, done.StageAt)
	}
	if stages := stagesOf(done.Steps); len(stages) == 0 || stages[len(stages)-1] != progress.Saving {
		t.Fatalf("the last step of a document that is kept is not the register's own: %v", stages)
	}
	enteredInOrder(t, done.Steps, progress.Writing, progress.Layout, progress.Export, progress.Saving)
	if writer.asks != 1 {
		t.Fatalf("the model was asked %d times; want once", writer.asks)
	}
	if total := listed(t, ctx, b, "session-1"); total != 1 {
		t.Fatalf("%d documents in the conversation; want one", total)
	}
}

// A document is told to be in no step unless a step really began. One waiting
// to be made is in none. One made where the pipeline tells of none is in none
// once it is finished, and is told of what the register did itself. A document
// made before steps were kept is in none, whatever became of it.
func TestADocumentIsInNoStepUnlessAStepReallyBegan(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	ctx := asOf(t, owner)
	made, err := b.store.Generate(ctx, ask, inTurn("session-1", "message-1"))
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if made.Stage != "" || made.StageAt != nil || made.MessageID != "message-1" {
		t.Fatalf("a document made where the pipeline told of no step: stage %q, steps %v, message %q", made.Stage, stagesOf(made.Steps), made.MessageID)
	}
	enteredInOrder(t, made.Steps, progress.Saving)
	if stages := stagesOf(made.Steps); stages[len(stages)-1] != progress.Saving {
		t.Fatalf("the last step told of is not the register's own: %v", stages)
	}

	// Documents made before steps were kept, as the register kept them.
	options := `{"material":"要点"}`
	for _, status := range []string{entity.GeneratedDocumentStatusRunning, entity.GeneratedDocumentStatusFailed, entity.GeneratedDocumentStatusReady} {
		old := &entity.GeneratedDocument{
			ID: "old-" + status, TenantID: team, UserID: owner, Request: "请做一份汇报 PPT", Kind: "slides", Format: "pptx",
			Status: status, CreatedAt: b.clock, ExpiresAt: b.clock.Add(retention), Options: &options,
		}
		if err := b.db.Create(old).Error; err != nil {
			t.Fatalf("keep a document as it was kept before steps were: %v", err)
		}
		view, err := b.store.Get(ctx, old.ID)
		if err != nil || view.Status != status || view.Stage != "" || view.StageAt != nil || view.Steps != nil || view.MessageID != "" {
			t.Fatalf("a document %s from before steps were kept: %+v, %v", status, view, err)
		}
	}
}

// A making that fails keeps the step it stopped in and is told of it: a model
// that answers nothing leaves the document failed while it was being written,
// and a file that cannot be put where files are kept leaves it failed while it
// was being kept. Why it failed is told as before.
func TestAMakingThatFailsKeepsTheStepItStoppedIn(t *testing.T) {
	b, writer := openTold(t, "改不了。", "还是改不了。", "第三次也不行。", deckAnswer(t))
	close(writer.release)
	ctx := asOf(t, owner)
	if view, err := b.store.Generate(ctx, ask, inTurn("session-1", "message-1")); !errors.Is(err, docgen.ErrRedo) || view != nil {
		t.Fatalf("Generate: %+v, %v", view, err)
	}
	rows, total, err := b.store.List(ctx, "session-1", 1, 10)
	if err != nil || total != 1 {
		t.Fatalf("after the failure: %d documents, %v", total, err)
	}
	stopped := rows[0]
	if stopped.Status != entity.GeneratedDocumentStatusFailed || stopped.Error == "" || stopped.Stage != string(progress.Writing) || stopped.StageAt == nil || len(stopped.Steps) == 0 {
		t.Fatalf("the document that failed while it was written: status %q, error %q, stage %q, steps %v", stopped.Status, stopped.Error, stopped.Stage, stagesOf(stopped.Steps))
	}
	enteredInOrder(t, stopped.Steps, progress.Writing)

	// A file that cannot be put where files are kept.
	b.store.objects = func() storage.Storage { return nil }
	if view, err := b.store.Generate(ctx, ask, inTurn("session-1", "message-2")); !errors.Is(err, ErrNoStorage) || view != nil {
		t.Fatalf("Generate with nowhere to keep the file: %+v, %v", view, err)
	}
	rows, _, err = b.store.List(ctx, "session-1", 1, 10)
	if err != nil || rows[0].Status != entity.GeneratedDocumentStatusFailed || rows[0].Stage != string(progress.Saving) || rows[0].Error == "" {
		t.Fatalf("the document that failed while its file was kept: status %q, error %q, stage %q, steps %v", rows[0].Status, rows[0].Error, rows[0].Stage, stagesOf(rows[0].Steps))
	}
	enteredInOrder(t, rows[0].Steps, progress.Writing, progress.Layout, progress.Export, progress.Saving)
}

// A revision that asks which way to go is kept with the question and is in no
// step: it waits for the user. What its making entered until then is told, and
// no file is told of.
func TestARevisionThatAsksWhichWayToGoIsInNoStepAndKeepsWhatItEntered(t *testing.T) {
	b, writer := openTold(t, deckAnswer(t), `{"question":{"a":"深色科技风","b":"保持浅色","why":"说不清是风格还是内容"}}`)
	close(writer.release)
	ctx := asOf(t, owner)
	first, err := b.store.Generate(ctx, ask, Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.Revise(ctx, first.ID, "太素了，换个配色")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if second.Status != entity.GeneratedDocumentStatusClarify || second.Question == nil || second.Stage != "" || second.StageAt != nil {
		t.Fatalf("the revision that asks: status %q, question %+v, stage %q", second.Status, second.Question, second.Stage)
	}
	enteredInOrder(t, second.Steps, progress.Writing)
	if stages := stagesOf(second.Steps); stages[len(stages)-1] == progress.Saving {
		t.Fatalf("a revision that asks is told to have kept a file: %v", stages)
	}
}

// A document's making is found again by its maker alone, with every version
// and what each entered. A caller who comes back, as after logging in again,
// is told the attempt that failed and the step it stopped in, and the version
// made after it, as one family of the message that asked for it. Nobody else
// is answered: not a teammate, not an administrator, not another team, and
// not a caller who is nobody.
func TestAMakingIsFoundAgainByItsMakerAloneWithEveryVersionAndItsSteps(t *testing.T) {
	b, writer := openTold(t, "改不了。", "还是改不了。", "第三次也不行。", deckAnswer(t))
	close(writer.release)
	ctx := asOf(t, owner)
	in := inTurn("session-1", "message-1")
	if view, err := b.store.Generate(ctx, ask, in); !errors.Is(err, docgen.ErrRedo) || view != nil {
		t.Fatalf("Generate: %+v, %v", view, err)
	}
	done, err := b.store.Generate(ctx, ask, in)
	if err != nil || done.Status != entity.GeneratedDocumentStatusReady {
		t.Fatalf("Generate again in the message: %+v, %v", done, err)
	}

	// The maker comes back.
	again := asOf(t, owner)
	mine, total, err := b.store.List(again, "session-1", 1, 10)
	if err != nil || total != 2 || len(mine) != 2 || mine[0].ID != done.ID {
		t.Fatalf("the conversation's documents as the maker comes back: %+v of %d, %v", mine, total, err)
	}
	stopped := mine[1]
	if stopped.ID == done.ID || stopped.Status != entity.GeneratedDocumentStatusFailed || stopped.Stage != string(progress.Writing) || stopped.FamilyID != done.FamilyID {
		t.Fatalf("the attempt that failed, as the maker comes back: %+v", stopped)
	}
	if mine[0].MessageID != "message-1" || stopped.MessageID != "message-1" {
		t.Fatalf("the documents are not told to be of the message that asked: %q and %q", mine[0].MessageID, stopped.MessageID)
	}
	versions, err := b.store.Versions(again, done.ID)
	if err != nil || len(versions) != 2 || versions[0].ID != stopped.ID || versions[0].Stage != string(progress.Writing) || versions[1].ID != done.ID || versions[1].Stage != "" {
		t.Fatalf("the versions as the maker comes back: %+v, %v", versions, err)
	}

	// Nobody else is answered the document or its versions.
	if _, err := b.store.Get(asOf(t, mate), done.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate opened the document: %v; want forbidden", err)
	}
	if _, err := b.store.Versions(asOf(t, mate), done.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("a teammate read the versions: %v; want forbidden", err)
	}
	if _, err := b.store.Versions(asOf(t, admin), done.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("an administrator read the versions: %v; want forbidden", err)
	}
	if _, err := b.store.Get(permission.WithIdentity(t.Context(), owner, "tenant-2"), done.ID); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("another team opened the document: %v; want not found", err)
	}
	if _, err := b.store.Get(t.Context(), done.ID); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("nobody opened the document: %v; want unauthenticated", err)
	}
	if theirs, total, err := b.store.List(asOf(t, mate), "session-1", 1, 10); err != nil || total != 0 || len(theirs) != 0 {
		t.Fatalf("a teammate is answered %d of the documents; want none, %v", total, err)
	}
}

// A step told again before another begins is one step, and the register is
// written as each is told: through the context the pipeline is given, and not
// at all where nobody is told. The oldest steps give way once more are told
// than are kept.
func TestAStepToldAgainBeforeAnotherBeginsIsOneStepAndIsKeptAsTold(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	row, fresh, err := b.store.Register(ctx, ask, inTurn("session-1", "message-1"))
	if err != nil || !fresh {
		t.Fatalf("register the document: fresh %v, %+v, %v", fresh, row, err)
	}
	making := &telling{store: b.store, id: row.ID}

	making.enter(ctx, progress.Writing)
	making.enter(ctx, progress.Writing)
	progress.Tell(progress.WithTeller(ctx, making.enter), progress.Layout)
	making.enter(ctx, progress.Writing)
	// Where nobody is told, nothing is told.
	progress.Tell(ctx, progress.Export)

	kept := stepsOf(keptOf(t, ctx, b, row.ID))
	if !slices.Equal(stagesOf(kept), []progress.Stage{progress.Writing, progress.Layout, progress.Writing}) {
		t.Fatalf("the steps kept: %v", stagesOf(kept))
	}
	if !kept[0].At.Before(kept[1].At) || !kept[1].At.Before(kept[2].At) {
		t.Fatalf("the steps are not told of when each began: %+v", kept)
	}

	for round := 0; round < mostSteps; round++ {
		making.enter(ctx, progress.Check)
		making.enter(ctx, progress.Export)
	}
	kept = stepsOf(keptOf(t, ctx, b, row.ID))
	if len(kept) != mostSteps || kept[len(kept)-2].Stage != progress.Check || kept[len(kept)-1].Stage != progress.Export {
		t.Fatalf("%d steps kept, the last %v; want the last %d", len(kept), stagesOf(kept[len(kept)-2:]), mostSteps)
	}
	if kept[0].Stage == progress.Writing {
		t.Fatalf("the first steps are still kept: %v", stagesOf(kept[:3]))
	}
	// Telling of a step does not make the document anything it was not.
	if view, err := b.store.Get(ctx, row.ID); err != nil || view.Status != entity.GeneratedDocumentStatusPending {
		t.Fatalf("the document is told to be what it is not: %+v, %v", view, err)
	}
}
