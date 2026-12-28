package store

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/xuri/excelize/v2"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// What a model answers for a spreadsheet: the workbook when it is asked for,
// and the whole of it again, with what changed, when it is revised.
const (
	sheetAnswer  = `{"title":"部门预算","sheets":[{"name":"预算","header":["部门","预算（万元）"],"rows":[["研发",120.5],["市场",80]]}]}`
	sheetChanged = `{"changes":"加了一列合计","sheets":[{"name":"预算","header":["部门","预算（万元）","合计（万元）"],"rows":[["研发",120.5,120.5],["市场",80,80]]}]}`
)

// cellOf is what a kept workbook holds in a cell, as Excel reads it.
func cellOf(t *testing.T, file []byte, sheet, axis string) string {
	t.Helper()
	book, err := excelize.OpenReader(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("what was kept is not a workbook: %v", err)
	}
	defer book.Close()
	got, err := book.GetCellValue(sheet, axis, excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatalf("read %s!%s: %v", sheet, axis, err)
	}
	return got
}

// spreadsheetOf is a request for a spreadsheet and what it is made of.
func spreadsheetOf() docgen.Request {
	return docgen.Request{Text: "整理成 Excel 表格", Material: "研发 120.5 万元，市场 80 万元", Format: docgen.FormatXLSX}
}

// A spreadsheet is made without the document service, revised into a version
// of its own, and its versions are found again from either version's id by the
// user who made it, and by nobody else: not a teammate, not an administrator,
// not another team.
func TestTheVersionsOfASpreadsheetAreFoundAgainByTheirMakerAlone(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged}}, nil)
	first, err := b.store.Generate(asOf(t, owner), spreadsheetOf(), Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if first.Format != "xlsx" || first.Path != "sheet" || first.Filename != "部门预算.xlsx" || len(first.Pages) != 0 || first.PreviewURL != "" ||
		first.MimeType != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
		t.Fatalf("the spreadsheet: %+v", first)
	}
	// The file is a workbook that holds the cells as they were written.
	_, file, err := b.store.File(asOf(t, owner), first.ID)
	if err != nil {
		t.Fatalf("File: %v", err)
	}
	for cell, want := range map[string]string{"A1": "部门", "B1": "预算（万元）", "A2": "研发", "B2": "120.5", "A3": "市场", "B3": "80"} {
		if got := cellOf(t, file, "预算", cell); got != want {
			t.Fatalf("%s of the first version holds %q, want %q", cell, got, want)
		}
	}

	second, err := b.store.Revise(asOf(t, owner), first.ID, "加一列合计")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if second.ID == first.ID || second.ParentID != first.ID || second.Status != entity.GeneratedDocumentStatusReady || second.Format != "xlsx" ||
		second.Filename != first.Filename || second.SessionID != "session-1" || len(second.Changes) != 1 || second.Changes[0].What != "加了一列合计" {
		t.Fatalf("the revision: %+v", second)
	}
	// The revision is the workbook with the change in it; the first version is
	// the workbook it was.
	_, file, err = b.store.File(asOf(t, owner), second.ID)
	if err != nil {
		t.Fatalf("File of the revision: %v", err)
	}
	for cell, want := range map[string]string{"C1": "合计（万元）", "C2": "120.5", "C3": "80"} {
		if got := cellOf(t, file, "预算", cell); got != want {
			t.Fatalf("%s of the revision holds %q, want %q", cell, got, want)
		}
	}
	if got := cellOf(t, file, "预算", "B3"); got != "80" {
		t.Fatalf("the revision lost a cell the user did not name: B3 holds %q", got)
	}
	_, firstFile, err := b.store.File(asOf(t, owner), first.ID)
	if err != nil {
		t.Fatalf("File of the first version: %v", err)
	}
	if got := cellOf(t, firstFile, "预算", "C1"); got != "" {
		t.Fatalf("the first version was changed: C1 holds %q", got)
	}
	// The document service was asked nothing from the first version to the
	// last, and the model was asked once for each.
	if asked := b.service.Requests(); len(asked) != 0 {
		t.Fatalf("the document service was asked %d times: %+v", len(asked), asked)
	}
	if b.models.writer.asks != 2 {
		t.Fatalf("the model was asked %d times", b.models.writer.asks)
	}

	// Signed in again: nothing of the conversation is in hand but the id of
	// either version.
	again := asOf(t, owner)
	for _, named := range []string{first.ID, second.ID} {
		versions, err := b.store.Versions(again, named)
		if err != nil || len(versions) != 2 || versions[0].ID != first.ID || versions[0].ParentID != "" ||
			versions[1].ID != second.ID || versions[1].ParentID != first.ID ||
			versions[0].Status != entity.GeneratedDocumentStatusReady || versions[1].Status != entity.GeneratedDocumentStatusReady ||
			versions[1].Filename != "部门预算.xlsx" || versions[1].Changes[0].What != "加了一列合计" {
			t.Fatalf("the versions of %s: %+v, %v", named, versions, err)
		}
	}
	for name, caller := range map[string]context.Context{
		"a teammate":       asOf(t, mate),
		"an administrator": asOf(t, admin),
	} {
		if _, err := b.store.Versions(caller, first.ID); !errors.Is(err, docgen.ErrForbidden) {
			t.Fatalf("%s found the versions: %v, want forbidden", name, err)
		}
		if _, err := b.store.Versions(caller, second.ID); !errors.Is(err, docgen.ErrForbidden) {
			t.Fatalf("%s found the versions from the revision: %v, want forbidden", name, err)
		}
	}
	if _, err := b.store.Versions(permission.WithIdentity(t.Context(), stranger, "tenant-2"), first.ID); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("a caller of another team found the versions: %v, want not found", err)
	}
	if _, err := b.store.Versions(t.Context(), first.ID); !errors.Is(err, permission.ErrUnauthenticated) {
		t.Fatalf("nobody in particular found the versions: %v", err)
	}
	if _, err := b.store.Versions(again, "no-such-document"); !errors.Is(err, docgen.ErrNotFound) {
		t.Fatalf("the versions of a document that is not: %v", err)
	}
}

// A version the caller may no longer read is not among the versions: nothing
// is told of it, not that it is there. The document asked for is opened as
// every document is, so one the caller may not read has no versions for them.
func TestAVersionTheCallerMayNoLongerReadIsNotAmongTheVersions(t *testing.T) {
	b := open(t, &fakeChat{answers: []string{sheetAnswer, sheetChanged}}, nil)
	checker := &chatScopeTestChecker{canRead: true}
	b.store.sourcePermissions = checker
	first, err := b.store.Generate(asOf(t, owner), spreadsheetOf(), Conversation{SessionID: "session-1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := b.store.Revise(asOf(t, owner), first.ID, "加一列合计")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	// The revision alone is tied to a source document.
	if err := b.store.dao.Update(t.Context(), dao.DB, second.ID, map[string]any{"options": `{"source_document_ids":["source-a"]}`}); err != nil {
		t.Fatalf("tie the revision to a source: %v", err)
	}
	if versions, err := b.store.Versions(asOf(t, owner), first.ID); err != nil || len(versions) != 2 {
		t.Fatalf("while the source may be read: %+v, %v", versions, err)
	}
	checker.canRead = false
	versions, err := b.store.Versions(asOf(t, owner), first.ID)
	if err != nil || len(versions) != 1 || versions[0].ID != first.ID {
		t.Fatalf("after the source was withdrawn: %+v, %v", versions, err)
	}
	if _, err := b.store.Versions(asOf(t, owner), second.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("the withdrawn version was opened: %v, want forbidden", err)
	}
}
