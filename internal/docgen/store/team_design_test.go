package store

import (
	"errors"
	"testing"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
)

func TestTeamDesignSnapshotAndPrivateReuse(t *testing.T) {
	b := open(t, &fakeChat{}, nil)
	if err := dao.DB.AutoMigrate(&entity.TenantDocumentDesign{}); err != nil {
		t.Fatal(err)
	}
	b.store.teamDesigns = true
	ctx := asOf(t, owner)
	choice := &entity.TenantDocumentDesign{TenantID: team, Theme: "dark", Fonts: "sans", Primary: "#004488", Accent: "#00AA55"}
	if err := dao.PutTeamDocumentDesign(ctx, dao.DB, choice); err != nil {
		t.Fatal(err)
	}
	c := Conversation{SessionID: "session-a", CanvasID: "assistant"}
	row, err := b.store.Open(ctx, ask, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.Run(asOf(t, mate), row.ID); !errors.Is(err, docgen.ErrForbidden) {
		t.Fatalf("another caller claimed the job: %v", err)
	}
	choice.Theme = "fresh"
	if err := dao.PutTeamDocumentDesign(ctx, dao.DB, choice); err != nil {
		t.Fatal(err)
	}
	if look := requestOf(row).DefaultDesign; look == nil || look.Theme != "dark" || look.Brand == nil || look.Brand.Primary != "#004488" {
		t.Fatalf("lost snapshot: %+v", look)
	}
	checker := &chatScopeTestChecker{canRead: true}
	b.store.sourcePermissions = checker
	c.SourceDocumentIDs = []string{"source-a"}
	_, err = b.store.Write(ctx, docgen.Input{Text: "# 文档标题\n\n测试正文", Format: docgen.FormatDOCX, Request: "请使用深色主题"}, c)
	if err != nil {
		t.Fatal(err)
	}
	reuse := docgen.Request{Text: "沿用上一份风格，做一份新的演示文稿"}
	lookup := func(user string, conversation Conversation) (*docgen.Design, error) {
		return b.store.designFor(asOf(t, user), conversation, reuse, writtenByModel, docgen.FormatPPTX)
	}
	if look, err := lookup(owner, c); err != nil || look == nil || look.Theme != "dark" || look.Fonts != "sans" {
		t.Fatalf("missing style of the previous file: %+v, %v", look, err)
	}
	for _, other := range []Conversation{{}, {SessionID: "session-b", CanvasID: "assistant"}, {SessionID: "session-a", CanvasID: "other"}} {
		if _, err := lookup(owner, other); !errors.Is(err, ErrDesignUnavailable) {
			t.Fatalf("style crossed sessions: %v", err)
		}
	}
	if _, err := lookup(mate, c); !errors.Is(err, ErrDesignUnavailable) {
		t.Fatalf("style crossed accounts: %v", err)
	}
	checker.canRead = false
	if _, err := lookup(owner, c); !errors.Is(err, ErrDesignUnavailable) {
		t.Fatalf("withdrawn style: %v", err)
	}
	if look, err := b.store.designFor(asOf(t, mate), c, reuse, writtenFromText, docgen.FormatPDF); err != nil || look == nil || look.Theme != "fresh" {
		t.Fatalf("body text overrode team defaults: %+v, %v", look, err)
	}
}

func TestTeamDesignOnlyUsesOfflineValues(t *testing.T) {
	for _, row := range []entity.TenantDocumentDesign{
		{Theme: "unknown"}, {Fonts: "external.ttf"}, {Primary: "#112233"},
		{Primary: "#aabbcc", Accent: "#AABBCC"}, {Primary: "red", Accent: "blue"},
	} {
		if ValidTeamDesign(&row) {
			t.Fatalf("invalid style accepted: %+v", row)
		}
	}
	if !ValidTeamDesign(&entity.TenantDocumentDesign{}) {
		t.Fatal("reset must be possible")
	}
}
