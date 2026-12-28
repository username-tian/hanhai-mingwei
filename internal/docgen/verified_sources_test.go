package docgen

import "testing"

func TestVerifiedSourcesArePreservedOutsideModelOutput(t *testing.T) {
	doc := &Document{Blocks: []Block{{Type: "p", Text: "94%"}}}
	names := []string{"Native-Citation-Sample.pdf"}
	rendered := documentWithVerifiedSources(doc, names)
	if len(doc.Blocks) != 1 || len(rendered.Blocks) != 3 || rendered.Blocks[2].Items[0] != names[0] {
		t.Fatalf("verified source lost or model output mutated: %+v", rendered.Blocks)
	}
	if second := documentWithVerifiedSources(doc, names); len(second.Blocks) != 3 {
		t.Fatalf("repeated render duplicated verified section: %+v", second.Blocks)
	}
	if documentWithVerifiedSources(doc, nil) != doc {
		t.Fatal("a source-free document changed")
	}
}
