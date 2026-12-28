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

package dao

// A document is saved once: of the savings that would save it, one goes on,
// and only that one finishes it. One that does not happen gives the document
// back, and so is one that began and was not finished in time given back.

import (
	"testing"
	"time"

	"hanhai-mingwei/internal/entity"
)

// A finished document that was never saved is claimed by one saving alone and
// finished by that saving alone. Once saved it is not claimed, finished or
// given back again. A document that is not finished is not claimed at all.
func TestADocumentIsClaimedForSavingOnceAndFinishedByTheSavingThatClaimedIt(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	at := time.Now()
	for _, status := range []string{entity.GeneratedDocumentStatusReady, entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusFailed, entity.GeneratedDocumentStatusExpired} {
		id := "document-" + status
		if err := d.Create(ctx, db, taskDocument(id, nil, status, at)); err != nil {
			t.Fatalf("store a %s document: %v", status, err)
		}
		claimed, err := d.ClaimSave(ctx, db, id, SavingTo+"one", at)
		if err != nil || claimed != (status == entity.GeneratedDocumentStatusReady) {
			t.Fatalf("a %s document: claimed %v, %v", status, claimed, err)
		}
	}
	ready := "document-" + entity.GeneratedDocumentStatusReady

	// Another saving neither claims the document nor finishes it.
	if claimed, err := d.ClaimSave(ctx, db, ready, SavingTo+"two", at.Add(time.Second)); err != nil || claimed {
		t.Fatalf("another saving claimed the document: %v, %v", claimed, err)
	}
	if saved, err := d.FinishSave(ctx, db, ready, SavingTo+"two", "file:two", at.Add(time.Second)); err != nil || saved {
		t.Fatalf("a saving that did not claim the document finished it: %v, %v", saved, err)
	}
	kept, err := d.GetByID(ctx, db, ready)
	if err != nil || kept.SavedTo != SavingTo+"one" || kept.SavedAt == nil || !kept.SavedAt.Equal(at) {
		t.Fatalf("the document while its saving goes on: saved at %v to %q, %v", kept.SavedAt, kept.SavedTo, err)
	}

	// The saving that claimed the document finishes it.
	savedAt := at.Add(2 * time.Second)
	if saved, err := d.FinishSave(ctx, db, ready, SavingTo+"one", "file:one", savedAt); err != nil || !saved {
		t.Fatalf("the saving that claimed the document did not finish it: %v, %v", saved, err)
	}
	if claimed, err := d.ClaimSave(ctx, db, ready, SavingTo+"three", at.Add(3*time.Second)); err != nil || claimed {
		t.Fatalf("a saved document was claimed again: %v, %v", claimed, err)
	}
	if saved, err := d.FinishSave(ctx, db, ready, SavingTo+"three", "file:three", at.Add(3*time.Second)); err != nil || saved {
		t.Fatalf("a saved document was finished again: %v, %v", saved, err)
	}
	if given, err := d.ReleaseSave(ctx, db, ready, SavingTo+"one"); err != nil || given {
		t.Fatalf("a saved document was given back: %v, %v", given, err)
	}
	kept, err = d.GetByID(ctx, db, ready)
	if err != nil || kept.SavedTo != "file:one" || kept.SavedAt == nil || !kept.SavedAt.Equal(savedAt) {
		t.Fatalf("the saved document: saved at %v to %q; want %v and file:one", kept.SavedAt, kept.SavedTo, savedAt)
	}
}

// A saving that did not happen gives the document back, held to its own name:
// the document is one that was never saved again, and another saving claims
// it. One that began long ago and was not finished is given back with the
// others like it; one that began lately, and one that finished, are not. A
// saving given back still finishes where no other began meanwhile.
func TestASavingThatDidNotHappenOrDidNotFinishIsGivenBack(t *testing.T) {
	db := taskRegister(t)
	ctx := t.Context()
	d := NewGeneratedDocumentDAO()
	now := time.Now()
	ready, late, stale, saved := "document-ready", "document-late", "document-stale", "document-saved"
	for _, id := range []string{ready, late, stale, saved} {
		if err := d.Create(ctx, db, taskDocument(id, nil, entity.GeneratedDocumentStatusReady, now.Add(-time.Hour))); err != nil {
			t.Fatalf("store %s: %v", id, err)
		}
	}
	for _, id := range []string{ready, late} {
		if claimed, err := d.ClaimSave(ctx, db, id, SavingTo+"one", now); err != nil || !claimed {
			t.Fatalf("%s: claimed %v, %v", id, claimed, err)
		}
	}
	longAgo := now.Add(-10 * time.Minute)
	if claimed, err := d.ClaimSave(ctx, db, stale, SavingTo+"old", longAgo); err != nil || !claimed {
		t.Fatalf("%s: claimed %v, %v", stale, claimed, err)
	}
	if claimed, err := d.ClaimSave(ctx, db, saved, SavingTo+"old", longAgo); err != nil || !claimed {
		t.Fatalf("%s: claimed %v, %v", saved, claimed, err)
	}
	if savedIt, err := d.FinishSave(ctx, db, saved, SavingTo+"old", "file:saved", longAgo); err != nil || !savedIt {
		t.Fatalf("%s: finished %v, %v", saved, savedIt, err)
	}

	// Held to its own name: another saving's name does not give it back.
	if given, err := d.ReleaseSave(ctx, db, ready, SavingTo+"other"); err != nil || given {
		t.Fatalf("the document was given back to a saving that did not begin it: %v, %v", given, err)
	}
	if given, err := d.ReleaseSave(ctx, db, ready, SavingTo+"one"); err != nil || !given {
		t.Fatalf("the saving that began it did not give it back: %v, %v", given, err)
	}
	if kept, _ := d.GetByID(ctx, db, ready); kept.SavedAt != nil || kept.SavedTo != "" {
		t.Fatalf("the document was not given back: saved at %v to %q", kept.SavedAt, kept.SavedTo)
	}
	// Given back, another saving claims it, and the first finishes nothing more.
	if claimed, err := d.ClaimSave(ctx, db, ready, SavingTo+"two", now); err != nil || !claimed {
		t.Fatalf("claimed again: %v, %v", claimed, err)
	}
	if savedIt, err := d.FinishSave(ctx, db, ready, SavingTo+"one", "file:late", now); err != nil || savedIt {
		t.Fatalf("a saving that was given back finished the document over another: %v, %v", savedIt, err)
	}

	// What began long ago and did not finish is given back; the rest is not.
	if given, err := d.ReleaseStaleSaves(ctx, db, now.Add(-5*time.Minute)); err != nil || given != 1 {
		t.Fatalf("given back %d savings, %v; want the one that began long ago", given, err)
	}
	for id, want := range map[string]string{
		ready: SavingTo + "two",
		late:  SavingTo + "one",
		saved: "file:saved",
	} {
		if kept, err := d.GetByID(ctx, db, id); err != nil || kept.SavedTo != want {
			t.Fatalf("%s is saved to %q, %v; want %q", id, kept.SavedTo, err, want)
		}
	}
	if kept, err := d.GetByID(ctx, db, stale); err != nil || kept.SavedAt != nil || kept.SavedTo != "" {
		t.Fatalf("the saving that began long ago was not given back: saved at %v to %q, %v", kept.SavedAt, kept.SavedTo, err)
	}
	if given, err := d.ReleaseStaleSaves(ctx, db, now.Add(-5*time.Minute)); err != nil || given != 0 {
		t.Fatalf("given back %d savings again, %v", given, err)
	}

	// A saving given back, with no other begun meanwhile, still finishes.
	if given, err := d.ReleaseSave(ctx, db, late, SavingTo+"one"); err != nil || !given {
		t.Fatalf("%s: given back %v, %v", late, given, err)
	}
	if savedIt, err := d.FinishSave(ctx, db, late, SavingTo+"one", "file:late", now); err != nil || !savedIt {
		t.Fatalf("a saving given back, with no other begun, did not finish: %v, %v", savedIt, err)
	}
	if kept, _ := d.GetByID(ctx, db, late); kept.SavedAt == nil || kept.SavedTo != "file:late" {
		t.Fatalf("%s: saved at %v to %q", late, kept.SavedAt, kept.SavedTo)
	}
}
