package docgen

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/docgen/progress"
)

// The stages of a document's making as the pipeline tells of them: each as it
// is entered, by whoever is told in the context, and none where none began.

// listening is the context of a team with a teller in it that keeps every
// stage it is told of, as it is told; what comes back hands them over.
func listening(t *testing.T) (context.Context, func() []progress.Stage) {
	t.Helper()
	var stages []progress.Stage
	tell := func(_ context.Context, stage progress.Stage) { stages = append(stages, stage) }
	return progress.WithTeller(teamContext(t), tell), func() []progress.Stage { return slices.Clone(stages) }
}

// enteredOf fails the test unless the making told exactly the stages want, in
// that order and no more. Told as they came, before anyone sets two of a kind
// in a row as one.
func enteredOf(t *testing.T, told func() []progress.Stage, want ...progress.Stage) {
	t.Helper()
	if got := told(); !slices.Equal(got, want) {
		t.Fatalf("the making entered %v; want %v", stagesWritten(got), stagesWritten(want))
	}
}

// stagesWritten is stages as they are written.
func stagesWritten(stages []progress.Stage) []string {
	written := make([]string, len(stages))
	for i, stage := range stages {
		written[i] = string(stage)
	}
	return written
}

// oneListAfterAnother is what the document service reports of a deck that
// reads as one list after another.
func oneListAfterAnother() clientsvc.Health {
	return clientsvc.Health{OK: true, Issues: []clientsvc.Issue{{Page: 0, Code: clientsvc.IssueMonotonous, Severity: clientsvc.SeverityInfo,
		Detail: "6 content pages in a row are laid out the same way (bullets); the deck reads as one long list"}}}
}

// Every stage is told as it begins, and in the order it begins. A deck that
// says what it is about is planned, written, laid out, rendered and looked
// over; one that still reads as one list after another is written again from
// its writing on. The plan is its own stage: writing is not told of it. A deck
// the request only named begins at its writing. A text format is written and
// nothing more. Text a caller already has is laid out and rendered, and
// nothing is done about what the check measured. A revision where the user
// said only that it is not good begins at the look at the pages; one that only
// changes the look begins at the layout.
func TestTheStagesOfAMakingAreToldAsTheyAreEntered(t *testing.T) {
	service := clientsvctest.Start(t)
	service.Unhealthy(oneListAfterAnother(), clientsvctest.Pages(7))
	ctx, told := listening(t)
	writer := &scripted{answers: []string{writtenDeck(7), revisedDeck(7)}}
	if _, err := generator(writer, nil, nil).Generate(ctx, Request{Text: aboutAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	enteredOf(t, told, progress.Planning, progress.Writing, progress.Layout, progress.Export, progress.Check,
		progress.Writing, progress.Layout, progress.Export, progress.Check)

	// A deck the request only named, with nothing wrong with it.
	service.Reset()
	ctx, told = listening(t)
	writer = &scripted{answers: []string{writtenDeck(4)}}
	if _, err := generator(writer, nil, nil).Generate(ctx, Request{Text: noCountAsked}); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check)

	// A text format is the model's text written out: nothing is laid out,
	// rendered or looked over.
	writer = &scripted{answers: []string{"正文"}}
	if _, err := generator(writer, nil, nil).Generate(ctx, Request{Text: "把要点写成 Markdown", Format: "md"}); err != nil {
		t.Fatalf("Generate a text format: %v", err)
	}
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check, progress.Writing)

	// Text a caller already has is laid out and rendered without a model, and
	// nothing is done about what the check measured.
	writer = &scripted{}
	if _, err := generator(writer, nil, nil).Write(ctx, Input{Text: "## 第一节\n\n正文一\n\n---\n\n## 第二节\n\n正文二"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check, progress.Writing, progress.Layout, progress.Export)
	if _, err := generator(writer, nil, nil).Write(ctx, Input{Text: "原文", Format: "txt"}); err != nil {
		t.Fatalf("Write a text file: %v", err)
	}
	// A text file is the text as it is: nothing was entered for it.
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check, progress.Writing, progress.Layout, progress.Export)
	if writer.calls() != 0 {
		t.Fatalf("the model was asked %d times for text a caller already had, want none", writer.calls())
	}

	// A revision where the user said only that it is not good: the pages are
	// looked at first, then the deck is written again. No time is left for the
	// system to revise on its own: this is the user's round.
	critic := &scripted{answers: []string{fixture(t, "revise-critique.json")}}
	writer = &scripted{answers: []string{fixture(t, "deck-fenced.txt"), fixture(t, "revise-wrong-closer.txt")}}
	g := generator(writer, critic, nil)
	g.Budget = time.Nanosecond
	first, err := g.Generate(ctx, Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check, progress.Writing, progress.Layout, progress.Export,
		progress.Writing, progress.Layout, progress.Export, progress.Check)
	if _, err := g.Revise(ctx, first, Request{Text: noCountAsked}, "不好看"); err != nil {
		t.Fatalf("Revise: %v", err)
	}
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check, progress.Writing, progress.Layout, progress.Export,
		progress.Writing, progress.Layout, progress.Export, progress.Check,
		progress.Check, progress.Writing, progress.Layout, progress.Export, progress.Check)

	// A revision that only changes the look: the content is laid out again and
	// rendered, and no model writes.
	first = &Result{Content: deckContent(t, 4), Checkup: Checkup{OK: true}}
	if _, err := generator(&scripted{}, nil, nil).Revise(ctx, first, Request{Text: noCountAsked}, "内容不要动，配色换成绿色，排版紧凑一点"); err != nil {
		t.Fatalf("Revise the look alone: %v", err)
	}
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check, progress.Writing, progress.Layout, progress.Export,
		progress.Writing, progress.Layout, progress.Export, progress.Check,
		progress.Check, progress.Writing, progress.Layout, progress.Export, progress.Check,
		progress.Layout, progress.Export)
}

// A making that fails stops in the stage it was in, and no stage after it is
// told of. A model that cannot write leaves the document in its writing; a
// document service that will not lay the content out leaves it in the layout,
// the writing told again before each time the model is asked for the document
// again, and one that cannot render leaves it in the export. A plan that cannot
// be had is still a planning that began: it is told once, and the document goes
// on from its writing. A revision the model cannot write in the self-check is
// told of, and the document is delivered as it was.
func TestAMakingThatFailsStopsInTheStageItWasIn(t *testing.T) {
	service := clientsvctest.Start(t)
	ctx, told := listening(t)
	writer := &scripted{answers: []string{"做不了。", "做不了。", "做不了。"}}
	if result, err := generator(writer, nil, nil).Generate(ctx, Request{Text: aboutAsked}); !errors.Is(err, ErrRedo) || result != nil {
		t.Fatalf("a model that cannot write: %+v, %v", result, err)
	}
	enteredOf(t, told, progress.Planning, progress.Writing)

	// A plan that cannot be had: the planning is told once, for all three
	// tries at it, and the deck is written without a plan.
	ctx, told = listening(t)
	writer = &scripted{plans: []string{"做不了。", "做不了。", "做不了。"}, answers: []string{writtenDeck(4)}}
	if _, err := generator(writer, nil, nil).Generate(ctx, Request{Text: aboutAsked}); err != nil {
		t.Fatalf("Generate with no plan to be had: %v", err)
	}
	enteredOf(t, told, progress.Planning, progress.Writing, progress.Layout, progress.Export, progress.Check)

	// The document service will not lay the content out, try as the model may.
	ctx, told = listening(t)
	for range maxAttempts {
		service.Refuse("/v1/compose", clientsvctest.Refusal("TOO_MANY_PAGES", "content holds more pages than one render takes", nil))
	}
	writer = &scripted{answers: []string{writtenDeck(4), writtenDeck(4), writtenDeck(4)}}
	if result, err := generator(writer, nil, nil).Generate(ctx, Request{Text: noCountAsked}); !errors.Is(err, ErrRedo) || result != nil {
		t.Fatalf("a service that will not lay out: %+v, %v", result, err)
	}
	if writer.calls() != maxAttempts {
		t.Fatalf("the model was asked %d times, want it asked again after each refusal", writer.calls())
	}
	// The writing is told again before the second answer and before the third:
	// the layout that refused the one before it was told after its writing.
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Writing, progress.Layout, progress.Writing, progress.Layout)

	// The document service cannot render.
	ctx, told = listening(t)
	service.Refuse("/v1/render", clientsvctest.Refusal("RENDER_FAILED", "the document service failed on the render", nil))
	writer = &scripted{answers: []string{writtenDeck(4)}}
	if result, err := generator(writer, nil, nil).Generate(ctx, Request{Text: noCountAsked}); err == nil || result != nil {
		t.Fatalf("a service that cannot render: %+v, %v", result, err)
	}
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export)

	// The revision the self-check asks for cannot be written: the document is
	// delivered as it was, and the making stopped in that writing.
	ctx, told = listening(t)
	service.Reset()
	service.Report(tooDense())
	writer = &scripted{answers: []string{writtenDeck(4)}}
	result, err := generator(writer, nil, nil).Generate(ctx, Request{Text: noCountAsked})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if notes := strings.Join(result.Notes, "\n"); !strings.Contains(notes, "自检后没有改出可用的版本") {
		t.Fatalf("what became of the revision was not said: %v", result.Notes)
	}
	// The look comes first: where no model reads images, it is entered and
	// finds none, and the writing of the revision follows it.
	enteredOf(t, told, progress.Writing, progress.Layout, progress.Export, progress.Check, progress.Check, progress.Writing)
}

// Where nobody is told, as when the pipeline is tried on its own or the teller
// is nil, the making is the same.
func TestNoOneIsToldStagesWhenNoOneListens(t *testing.T) {
	service := clientsvctest.Start(t)
	for _, ctx := range []context.Context{teamContext(t), progress.WithTeller(teamContext(t), nil)} {
		// The service consumes one measured result per render.
		service.Report(clientsvctest.Pages(4))
		service.Report(clientsvctest.Pages(4))
		writer := &scripted{answers: []string{writtenDeck(4)}}
		first, err := generator(writer, nil, nil).Generate(ctx, Request{Text: aboutAsked})
		if err != nil || writer.calls() != 1 || first.Content.Count() != 4 || !first.Checkup.OK {
			t.Fatalf("Generate with nobody told: %v, asked %d times, checkup %+v", err, writer.calls(), first.Checkup)
		}
		second, err := generator(writer, nil, nil).Revise(ctx, first, Request{Text: aboutAsked}, "内容不要动，配色换成绿色，排版紧凑一点")
		if err != nil || writer.calls() != 1 || string(second.File) != "the pptx file" || !second.Checkup.OK {
			t.Fatalf("Revise the look alone with nobody told: %v, asked %d times, checkup %+v", err, writer.calls(), second.Checkup)
		}
	}
}
