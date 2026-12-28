package file

import (
	"errors"
	"testing"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/permission/testsupport"
)

func seedFileBrowsing(t *testing.T) {
	t.Helper()
	db := setupFolderTestDB(t)
	for _, membership := range []entity.UserTenant{
		{ID: "owner-membership", UserID: "owner", TenantID: "owner", Role: string(permission.RoleOwner)},
		{ID: "reader-membership", UserID: "reader", TenantID: "owner", Role: string(permission.RoleNormal)},
	} {
		if err := db.Create(&membership).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "owner", "owner", "reader"); err != nil {
		t.Fatalf("prepare tenant permission fixture: %v", err)
	}
	for _, entry := range []entity.File{
		{ID: "root", ParentID: "root", TenantID: "owner", CreatedBy: "owner", Name: "/", Type: FileTypeFolder},
		{ID: "tags", ParentID: "root", UserID: "reader", TenantID: "owner", CreatedBy: "reader", Name: "tags.txt", Type: "doc"},
		{ID: "private", ParentID: "root", UserID: "owner", TenantID: "owner", CreatedBy: "owner", Name: "private.txt", Type: "doc"},
		{ID: "foreign-root", ParentID: "foreign-root", TenantID: "foreign", Name: "/", Type: FileTypeFolder},
		{ID: "foreign-tags", ParentID: "foreign-root", TenantID: "foreign", Name: "tags.txt", Type: "doc"},
	} {
		if err := db.Create(&entry).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestTenantMemberSeesOnlyOwnedFilesAndPaths(t *testing.T) {
	seedFileBrowsing(t)
	svc := testFileService()
	ctx := permission.WithIdentity(t.Context(), "reader", "owner")
	list, err := svc.ListFilesForTenant(ctx, "owner", "reader", "", 1, 1, nil, "")
	if err != nil {
		t.Fatalf("list tenant files: %v", err)
	}
	if list.Total != 1 {
		t.Fatalf("file count = %d, want only the owned file", list.Total)
	}
	if len(list.Files) != 1 || list.Files[0]["id"] != "tags" {
		t.Fatalf("listed files = %#v, want only owned file tags", list.Files)
	}
	if _, exists := list.Files[0]["operator_permission"]; exists {
		t.Fatal("file list must not expose independent permission state")
	}
	ancestors, err := svc.GetAllParentFoldersForTenant(ctx, "owner", "reader", "tags")
	if err != nil {
		t.Fatalf("resolve owned tenant tag file: %v", err)
	}
	if len(ancestors) != 2 {
		t.Fatalf("ancestor count = %d, want 2", len(ancestors))
	}
	if _, err := svc.GetAllParentFoldersForTenant(ctx, "owner", "reader", "private"); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("resolve private file path error = %v, want permission denied", err)
	}
	if _, err := svc.GetFileContent(ctx, "private"); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("read private file error = %v, want permission denied", err)
	}
	if err := svc.MoveFiles(ctx, []string{"private"}, "", "new-private.txt"); !errors.Is(err, permission.ErrPermissionDenied) {
		t.Fatalf("rename private file error = %v, want permission denied", err)
	}
}

// A member's library is theirs alone: nobody lists it or walks its paths in
// their place, not even a teammate or the owner of the team.
func TestTenantFileBrowsingIsOwnLibraryOnly(t *testing.T) {
	seedFileBrowsing(t)
	svc := testFileService()
	readerCtx := permission.WithIdentity(t.Context(), "reader", "owner")
	ownerCtx := permission.WithIdentity(t.Context(), "owner", "owner")
	for name, call := range map[string]func() error{
		"a teammate listed the owner's library": func() error {
			_, err := svc.ListFilesForTenant(readerCtx, "owner", "owner", "", 1, 100, nil, "")
			return err
		},
		"a teammate walked the owner's file path": func() error {
			_, err := svc.GetAllParentFoldersForTenant(readerCtx, "owner", "owner", "private")
			return err
		},
		"the owner listed a teammate's library": func() error {
			_, err := svc.ListFilesForTenant(ownerCtx, "owner", "reader", "", 1, 100, nil, "")
			return err
		},
	} {
		if err := call(); !errors.Is(err, permission.ErrResourceNotFound) {
			t.Fatalf("%s: error = %v, want resource not found", name, err)
		}
	}

	// The owner working in their own team still has their own library.
	list, err := svc.ListFilesForTenant(ownerCtx, "owner", "owner", "", 1, 100, nil, "")
	if err != nil {
		t.Fatalf("the owner listed their own library: %v", err)
	}
	var found bool
	for _, file := range list.Files {
		found = found || file["id"] == "private"
	}
	if !found {
		t.Fatalf("the owner's library = %#v, want their own file in it", list.Files)
	}
}

func TestTenantFileBrowsingRejectsNonmember(t *testing.T) {
	seedFileBrowsing(t)
	svc := testFileService()
	outsiderCtx := permission.WithIdentity(t.Context(), "outsider", "owner")
	if _, err := svc.ListFilesForTenant(outsiderCtx, "owner", "outsider", "", 1, 100, nil, ""); err == nil {
		t.Fatal("nonmember listed another tenant's files")
	}
	if _, err := svc.GetAllParentFoldersForTenant(outsiderCtx, "owner", "outsider", "tags"); err == nil {
		t.Fatal("nonmember resolved another tenant's file path")
	}
	if err := dao.DB.Model(&entity.UserTenant{}).Where("id = ?", "reader-membership").Update("status", "0").Error; err != nil {
		t.Fatal(err)
	}
	readerCtx := permission.WithIdentity(t.Context(), "reader", "owner")
	if _, err := svc.ListFilesForTenant(readerCtx, "owner", "reader", "", 1, 100, nil, ""); err == nil {
		t.Fatal("inactive member listed another tenant's files")
	}
}

func TestTenantFileBrowsingRejectsForeignEntries(t *testing.T) {
	seedFileBrowsing(t)
	svc := testFileService()
	readerCtx := permission.WithIdentity(t.Context(), "reader", "owner")
	if _, err := svc.ListFilesForTenant(readerCtx, "owner", "reader", "foreign-root", 1, 100, nil, ""); !errors.Is(err, permission.ErrResourceNotFound) {
		t.Fatalf("foreign folder error = %v, want resource not found", err)
	}
	if _, err := svc.GetAllParentFoldersForTenant(readerCtx, "owner", "reader", "foreign-tags"); !errors.Is(err, permission.ErrResourceNotFound) {
		t.Fatalf("foreign file error = %v, want resource not found", err)
	}
}
