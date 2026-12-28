package pdfmethod

import "testing"

func TestPreservePDFChoicesAndExtensions(t *testing.T) {
	for _, method := range []string{"deepdoc", " PLAIN TEXT ", "MinerU", "monkeyocrv2", "unlimited-ocr-2", "tcadp parser", "Docling", "PaddleOCR", "somark", "OpenDataLoader"} {
		if !IsPDFParseMethod(method) {
			t.Fatalf("unknown built-in %q", method)
		}
	}
	for _, name := range []string{"", "tcadp", "v1@mineru", "external"} {
		if IsPDFParseMethod(name) {
			t.Fatalf("model name %q treated as method", name)
		}
	}
	t.Cleanup(func() { extension = nil })
	enabled := true
	RegisterExtension(func(raw string) bool { return enabled && raw == "external" })
	if !IsPDFParseMethod("external") {
		t.Fatal("missing registered method")
	}
	enabled = false
	if IsPDFParseMethod("external") {
		t.Fatal("stale extension")
	}
}
