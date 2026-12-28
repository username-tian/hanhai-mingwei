package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

type chatScopeTestChecker struct {
	canRead bool
	batches int
}

func (f *chatScopeTestChecker) CheckResource(context.Context, permission.ResourceRef, permission.Operation) error {
	if !f.canRead {
		return docgen.ErrForbidden
	}
	return nil
}

func (f *chatScopeTestChecker) FilterResources(_ context.Context, refs []permission.ResourceRef, _ permission.Operation) ([]permission.ResourceRef, error) {
	f.batches++
	if !f.canRead {
		return nil, nil
	}
	return refs, nil
}

func TestChatScopeRevocationHidesFilesHistoryAndRevision(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{deckAnswer(t)}}, nil)
	checker := &chatScopeTestChecker{canRead: true}
	b.store.sourcePermissions = checker
	ctx := asOf(t, owner)
	document, err := b.store.Generate(ctx, ask, Conversation{SessionID: "s", SourceDocumentIDs: []string{"source-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.store.File(ctx, document.ID); err != nil {
		t.Fatalf("read before revoke: %v", err)
	}
	checker.canRead = false
	if _, err := b.store.Get(ctx, document.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("metadata: %v", err)
	}
	if _, err := b.store.Get(asOf(t, admin), document.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("admin metadata: %v", err)
	}
	if _, _, err := b.store.File(ctx, document.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("download: %v", err)
	}
	if _, err := b.store.OpenRevision(ctx, document.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("revision: %v", err)
	}
	before := checker.batches
	if views, total, err := b.store.List(ctx, "s", 1, 10); err != nil || len(views) != 0 || total != 0 {
		t.Fatalf("list disclosed scoped file: %v %d %v", views, total, err)
	}
	if checker.batches-before != 1 {
		t.Fatal("history did not batch source checks")
	}
}

func TestChatScopeRetryRechecksAtRun(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	checker := &chatScopeTestChecker{canRead: true}
	b.store.sourcePermissions = checker
	ctx := asOf(t, owner)
	orig, err := b.store.Open(ctx, ask, Conversation{SessionID: "s", SourceDocumentIDs: []string{"source-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.dao.Update(ctx, dao.DB, orig.ID, map[string]any{"status": entity.GeneratedDocumentStatusFailed}); err != nil {
		t.Fatal(err)
	}
	retry, err := b.store.OpenAgain(ctx, orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := optionsOf(retry).SourceDocumentIDs
	if len(ids) != 1 || ids[0] != "source-a" {
		t.Fatalf("retry lost scope: %v", ids)
	}
	checker.canRead = false
	if _, err := b.store.OpenAgain(ctx, orig.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("regeneration after revoke: %v", err)
	}
	if err := b.store.Run(ctx, retry.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("worker after revoke: %v", err)
	}
	row, err := b.store.dao.GetByID(ctx, dao.DB, retry.ID)
	if err != nil || row.Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("queue did not fail closed: %+v %v", row, err)
	}
}

func TestChatScopeMalformedOptionsAreNotLegacy(t *testing.T) {
	for _, raw := range []string{`{"source_document_ids":[]}`, `{"source_document_ids":null}`, `{"source_document_ids":"x"}`, `{bad`, `null`} {
		if _, err := storedSourceScope(&entity.GeneratedDocument{Options: &raw}); !errors.Is(err, docgen.ErrForbidden) {
			t.Fatalf("accepted %q: %v", raw, err)
		}
	}
	raw := `{"made":"written_from_text"}`
	if refs, err := storedSourceScope(&entity.GeneratedDocument{Options: &raw}); err != nil || len(refs) != 0 {
		t.Fatalf("legacy: %v %v", refs, err)
	}
}

func TestChatScopeRevokedDuringRenderPreventsDelivery(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	checker := &chatScopeTestChecker{canRead: true}
	b.store.sourcePermissions = checker
	ctx := asOf(t, owner)
	row, err := b.store.Open(ctx, ask, Conversation{SessionID: "s", SourceDocumentIDs: []string{"source-a"}})
	if err != nil {
		t.Fatal(err)
	}
	err = b.store.make(ctx, row, ask, "generate", func(*docgen.Result) map[string]any { return nil }, func(context.Context) (*docgen.Result, error) {
		checker.canRead = false
		return &docgen.Result{Content: &docgen.Content{Format: docgen.FormatPPTX}, File: []byte("candidate")}, nil
	})
	if !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("expected withdrawn access to block delivery, got %v", err)
	}
	saved, err := b.store.dao.GetByID(ctx, dao.DB, row.ID)
	if err != nil || saved.Status != entity.GeneratedDocumentStatusFailed {
		t.Fatalf("unexpected state after revocation: %+v, %v", saved, err)
	}
}

func TestRevokedSourcesDoNotLeaveHolesOrHiddenParentsInHistory(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged}}, nil)
	b.store.sourcePermissions = &chatScopeTestChecker{canRead: false}
	ctx := asOf(t, owner)
	first, err := b.store.Generate(ctx, spreadsheetOf(), Conversation{SessionID: "private"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.store.Revise(ctx, first.ID, "加一列合计")
	if err != nil {
		t.Fatal(err)
	}
	hide := func(id string) {
		t.Helper()
		if err := b.store.dao.Update(ctx, dao.DB, id, map[string]any{"options": `{"source_document_ids":["withdrawn"]}`}); err != nil {
			t.Fatal(err)
		}
	}
	hide(second.ID)
	for page := 1; page <= 2; page++ {
		rows, total, err := b.store.List(ctx, "private", page, 1)
		if err != nil || total != 1 || len(rows) != 2-page || (page == 1 && rows[0].ID != first.ID) {
			t.Fatalf("page %d, %d visible of %d, %v", page, len(rows), total, err)
		}
	}
	hide(first.ID)
	if err := b.store.dao.Update(ctx, dao.DB, second.ID, map[string]any{"options": "{}"}); err != nil {
		t.Fatal(err)
	}
	view, err := b.store.Get(ctx, second.ID)
	if err != nil || view.ParentID != "" || view.FamilyID != second.ID {
		t.Fatalf("unexpected parent in details: %+v %v", view, err)
	}
	versions, err := b.store.Versions(ctx, second.ID)
	if err != nil || len(versions) != 1 || versions[0].ParentID != "" || versions[0].FamilyID != second.ID {
		t.Fatalf("unexpected parent in history: %+v %v", versions, err)
	}
}

func TestHistoryAcrossScopeBatchesWithTiedTimestamps(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	ctx := asOf(t, owner)
	checker := &chatScopeTestChecker{}
	b.store.sourcePermissions = checker
	scoped := `{"source_document_ids":["source-a"]}`
	rows := make([]*entity.GeneratedDocument, 0, 205)
	for i := 0; i < 205; i++ {
		row := &entity.GeneratedDocument{ID: fmt.Sprintf("d%03d", i), TenantID: team, UserID: owner, SessionID: "large", CreatedAt: b.clock, ExpiresAt: b.clock.Add(time.Hour), Status: entity.GeneratedDocumentStatusReady}
		if i%2 == 0 {
			row.Options = &scoped
		}
		rows = append(rows, row)
	}
	if err := b.db.CreateInBatches(rows, 20).Error; err != nil {
		t.Fatal(err)
	}
	for page := 1; page <= 3; page++ {
		got, total, err := b.store.List(ctx, "large", page, 100)
		if err != nil || total != 102 || len(got) != []int{100, 2, 0}[page-1] {
			t.Fatalf("page %d: %d/%d %v", page, len(got), total, err)
		}
		for i, v := range got {
			if want := fmt.Sprintf("d%03d", 203-2*((page-1)*100+i)); v.ID != want {
				t.Fatalf("page %d: got %s, want %s", page, v.ID, want)
			}
		}
	}
	checker.canRead = true
	got, total, err := b.store.List(ctx, "large", 3, 100)
	if err != nil || total != 205 || len(got) != 5 || got[4].ID != "d000" {
		t.Fatalf("after restoring access: %d/%d %v", len(got), total, err)
	}
}
