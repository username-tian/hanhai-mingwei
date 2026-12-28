package component

import (
	docgenstore "hanhai-mingwei/internal/docgen/store"
	"hanhai-mingwei/internal/entity"
	"testing"
)

func TestRevisionTargetChain(t *testing.T) {
	doc := func(id, parent string) *docgenstore.View {
		return &docgenstore.View{ID: id, ParentID: parent, Format: "docx", Status: entity.GeneratedDocumentStatusReady}
	}
	chain := []*docgenstore.View{doc("third", "second"), doc("second", "first"), doc("first", "")}
	if id, err := selectRevisionTarget(chain, 3); err != nil || id != "third" {
		t.Fatalf("third revision: %s %v", id, err)
	}
	if _, err := selectRevisionTarget(append(chain, doc("branch", "first")), 4); err == nil {
		t.Fatal("ambiguous branch")
	}
	if _, err := selectRevisionTarget(chain, 4); err == nil {
		t.Fatal("partial history")
	}
	chain[0].Status = entity.GeneratedDocumentStatusFailed
	if _, err := selectRevisionTarget(chain, 3); err == nil {
		t.Fatal("silently selected older document")
	}
	chain[0].Status = entity.GeneratedDocumentStatusClarify
	if id, err := selectRevisionTarget(chain, 3); err != nil || id != "second" {
		t.Fatal("clarification must point at its parent")
	}
}
