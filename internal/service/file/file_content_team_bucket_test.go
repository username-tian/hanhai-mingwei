package file

import (
	"net/url"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/storage"
)

// newDownloadService is the file service over an in-memory store and a
// database in which the given users exist.
func newDownloadService(t *testing.T, users ...string) (*FileService, storage.Storage) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.User{}); err != nil {
		t.Fatalf("migrate users: %v", err)
	}
	for _, id := range users {
		user := entity.User{ID: id, Nickname: id, Email: id + "@example.com", IsAuthenticated: "1", IsActive: "1", IsAnonymous: "0"}
		if err := db.Create(&user).Error; err != nil {
			t.Fatalf("create user %q: %v", id, err)
		}
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })

	memory := storage.NewMemoryStorage()
	factory := storage.GetStorageFactory()
	originalStorage := factory.GetStorage()
	factory.SetStorage(memory)
	t.Cleanup(func() { factory.SetStorage(originalStorage) })
	return testFileService(), memory
}

// A team is regularly one user's tenant, and what that user uploaded lives in
// the very bucket the team fallback would read. A teammate working in that
// team must not be able to download it by knowing its id.
func TestFileService_DownloadAgentFile_SkipsATeammatesOwnBucket(t *testing.T) {
	svc, memory := newDownloadService(t, "owner-1", "member-1")

	upload := []byte("the owner's own upload")
	for object, bucket := range map[string]string{"owner-report.pdf": "owner-1-downloads", "member-notes.txt": "member-1-downloads"} {
		if err := memory.Put(t.Context(), bucket, object, upload); err != nil {
			t.Fatalf("put %s: %v", object, err)
		}
	}

	inTeamOfOwner := permission.WithIdentity(t.Context(), "member-1", "owner-1")
	if blob, err := svc.DownloadAgentFile(inTeamOfOwner, "owner-report.pdf"); err == nil {
		t.Fatalf("a teammate downloaded the owner's upload: %q", blob)
	}
	// The teammate's own upload is still theirs in that team.
	blob, err := svc.DownloadAgentFile(inTeamOfOwner, "member-notes.txt")
	if err != nil || string(blob) != string(upload) {
		t.Fatalf("the teammate's own upload = (%q, %v), want it readable", blob, err)
	}
	// The owner reads what they uploaded.
	blob, err = svc.DownloadAgentFile(permission.WithIdentity(t.Context(), "owner-1", "owner-1"), "owner-report.pdf")
	if err != nil || string(blob) != string(upload) {
		t.Fatalf("the owner's own upload = (%q, %v), want it readable", blob, err)
	}
}
