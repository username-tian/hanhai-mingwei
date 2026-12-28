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

package docgen

import (
	"errors"
	"testing"
)

// A format under the names a model and a user write for it.
func TestFormatNamesAreFolded(t *testing.T) {
	cases := map[string]Format{
		"word 文档": FormatDOCX, "W3": FormatDOCX, "Word": FormatDOCX, ".docx": FormatDOCX, "docx文件": FormatDOCX,
		"wps文字": FormatDOCX, "导出为 Word 格式": FormatDOCX, "Word Document": FormatDOCX,
		"ppt": FormatPPTX, "PPT": FormatPPTX, "幻灯片": FormatPPTX, "演示文稿": FormatPPTX, "PPTX": FormatPPTX, "powerpoint": FormatPPTX,
		"pptx-images": FormatPPTXImages, "pptx_images": FormatPPTXImages, "PPTX Images": FormatPPTXImages, "图片版PPT": FormatPPTXImages, "PPT图片版": FormatPPTXImages,
		"pdf": FormatPDF, "PDF 文件": FormatPDF, ".PDF": FormatPDF,
		"markdown": FormatMarkdown, "md": FormatMarkdown, "MD": FormatMarkdown,
		"html": FormatHTML, "HTML": FormatHTML, "htm": FormatHTML,
		"txt": FormatTXT, "text": FormatTXT, "纯文本": FormatTXT,
	}
	for written, want := range cases {
		got, err := NormalizeFormat(written)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", written, got, err, want)
		}
	}
	// What is not recognised is the content's to decide.
	for _, written := range []string{"", "auto", "自动", "whatever", "三个文件"} {
		if got, err := NormalizeFormat(written); err != nil || got != autoFormat {
			t.Errorf("%q: got %q, %v; want the content to decide", written, got, err)
		}
	}
}

// A spreadsheet asked for by name is one, whatever it was called; csv is
// refused, never swapped for another format; and a table in a document never
// made a spreadsheet.
func TestASpreadsheetIsNamedAndATableIsNotOne(t *testing.T) {
	for _, asked := range []string{"excel", "Excel 表格", "xlsx", ".xls", "电子表格", "spreadsheet", "工作簿"} {
		if got, err := NormalizeFormat(asked); err != nil || got != FormatXLSX {
			t.Errorf("%q: got %q, %v; want a spreadsheet", asked, got, err)
		}
	}
	for _, asked := range []string{"csv", "CSV 文件"} {
		var unsupported *UnsupportedFormatError
		_, err := NormalizeFormat(asked)
		if !errors.As(err, &unsupported) {
			t.Errorf("%q: got %v, want it refused", asked, err)
		}
	}
	if got, err := FormatFromRequest("做一份 Excel 对比表"); err != nil || got != FormatXLSX {
		t.Errorf("a spreadsheet in the request: %q, %v; want a spreadsheet", got, err)
	}
	_, err := FormatFromRequest("导出 csv")
	var unsupported *UnsupportedFormatError
	if !errors.As(err, &unsupported) {
		t.Errorf("a csv file in the request: %v, want it refused", err)
	}
	// A table in what was asked for is a document with a table in it.
	cases := map[string]Format{
		"把这份带表格的材料整理成 Word 文档": FormatDOCX,
		"生成一份对比表格，输出 pdf":      FormatPDF,
		"内容含表格，做成汇报 PPT":       FormatPPTX,
		"导出为 markdown":         FormatMarkdown,
	}
	for request, want := range cases {
		if got, err := FormatFromRequest(request); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", request, got, err, want)
		}
	}
	// A request that names none leaves it to the content: "文档", "演示",
	// "表格", "工作表" and "工作簿" are ordinary words. Asking for a report or
	// a summary, or saying hello, is not asking for a file.
	for _, request := range []string{"总结一下这周的进展", "写一份文档给我", "做一个演示", "帮我总结这份材料里的表格", "把工作表整理成报告", "你好", "帮我写一份报告"} {
		if got, err := FormatFromRequest(request); err != nil || got != autoFormat {
			t.Errorf("%q: got %q, %v; want the content to decide", request, got, err)
		}
	}
	// A deck asked for as a spreadsheet is asked for again, not made a deck
	// silently.
	spec, err := Prepare(Input{Text: `{"slides":[{"title":"对比","table":{"header":["a"],"rows":[["1"]]}}]}`, Kind: KindSlides, Format: "xlsx"})
	if spec != nil || !errors.Is(err, ErrRedo) {
		t.Fatalf("a deck asked for as a spreadsheet: %+v, %v", spec, err)
	}
}

// The file of each format.
func TestEachFormatHasItsFile(t *testing.T) {
	cases := map[Format]struct{ extension, mime string }{
		FormatDOCX:       {".docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		FormatPPTX:       {".pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		FormatPPTXImages: {".pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		FormatPDF:        {".pdf", "application/pdf"},
		FormatMarkdown:   {".md", "text/markdown; charset=utf-8"},
		FormatHTML:       {".html", "text/html; charset=utf-8"},
		FormatTXT:        {".txt", "text/plain; charset=utf-8"},
		FormatXLSX:       {".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	}
	for format, want := range cases {
		if format.Extension() != want.extension || format.MIMEType() != want.mime {
			t.Errorf("%s: %s %s", format, format.Extension(), format.MIMEType())
		}
		// A format is written out as it is, or rendered by the document
		// service; a spreadsheet is written to its file here.
		if !format.IsSheet() && format.IsText() == (format.RenderAs() != "") {
			t.Errorf("%s: it is either written out or rendered", format)
		}
	}
	if !FormatXLSX.IsSheet() || FormatDOCX.IsSheet() || FormatXLSX.IsText() || FormatXLSX.RenderAs() != "" {
		t.Errorf("a spreadsheet is written to its file: sheet %v, text %v, rendered %q", FormatXLSX.IsSheet(), FormatXLSX.IsText(), FormatXLSX.RenderAs())
	}
	if FormatTemplate.Extension() != "" || autoFormat.Extension() != "" {
		t.Errorf("a format that makes no file of its own has an extension")
	}
	if FormatXLSX.Extension() != ".xlsx" || FormatPPTXImages.RenderAs() != "pptx-images" || !FormatPPTXImages.IsDeck() || !FormatPPTX.IsDeck() || FormatDOCX.IsDeck() {
		t.Errorf("rendered names and decks: %s %v %v %v", FormatPPTXImages.RenderAs(), FormatPPTXImages.IsDeck(), FormatPPTX.IsDeck(), FormatDOCX.IsDeck())
	}
	// A deck of page pictures is a deck, and it is told apart from the editable
	// one by its name only.
	if outline, err := OutlineOf(Request{Text: "做一份总结", Format: "pptx-images"}); err != nil || outline.Kind != KindSlides || outline.Format != FormatPPTXImages {
		t.Errorf("a deck of page pictures: %+v, %v", outline, err)
	}
	if FormatPPTXImages.Label() != "PPT（图片版）" || FormatPPTX.Label() != "PPT" {
		t.Errorf("labels %q, %q", FormatPPTXImages.Label(), FormatPPTX.Label())
	}
	if got, err := FormatFromRequest("做成图片版ppt，十页"); err != nil || got != FormatPPTXImages {
		t.Errorf("a deck of page pictures in a request: %q, %v", got, err)
	}
}
