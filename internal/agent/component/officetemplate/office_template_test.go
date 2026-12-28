//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package officetemplate

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// buildDocxTemplate packs the supplied parts into a minimal DOCX container.
func buildDocxTemplate(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func readDocxPart(t *testing.T, data []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open docx: %v", err)
	}
	for _, part := range zr.File {
		if part.Name != name {
			continue
		}
		rc, err := part.Open()
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		defer rc.Close()
		content, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(content)
	}
	t.Fatalf("part %s missing", name)
	return ""
}

// TestFillDOCXTemplate_ReplacesPlaceholdersAndKeepsLayout checks the three
// placeholder forms and that table markup (merged cells use gridSpan) is
// untouched.
func TestFillDOCXTemplate_ReplacesPlaceholdersAndKeepsLayout(t *testing.T) {
	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>姓名：${name}</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>部门：【department】</w:t></w:r></w:p>` +
		`<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr>` +
		`<w:p><w:r><w:t>{{title}}</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`</w:body></w:document>`
	template := buildDocxTemplate(t, map[string]string{"word/document.xml": document})

	out, err := FillDOCXTemplate(template, map[string]string{
		"name":       "张三",
		"department": "市场部",
		"title":      "采购需求调查表",
	})
	if err != nil {
		t.Fatalf("FillDOCXTemplate: %v", err)
	}
	got := readDocxPart(t, out, "word/document.xml")
	for _, want := range []string{"姓名：张三", "部门：市场部", "采购需求调查表"} {
		if !strings.Contains(got, want) {
			t.Errorf("document.xml missing %q: %s", want, got)
		}
	}
	for _, leftover := range []string{"${name}", "【department】", "{{title}}"} {
		if strings.Contains(got, leftover) {
			t.Errorf("document.xml still contains %q", leftover)
		}
	}
	if !strings.Contains(got, `<w:gridSpan w:val="2"/>`) {
		t.Errorf("merged-cell markup was rewritten: %s", got)
	}
}

// TestFillDOCXTemplate_ReplacesPlaceholderSplitAcrossRuns covers the common
// Word case where spell-check or formatting splits ${name} into two runs.
func TestFillDOCXTemplate_ReplacesPlaceholderSplitAcrossRuns(t *testing.T) {
	document := `<w:document><w:body><w:p>` +
		`<w:r><w:t>姓名：${na</w:t></w:r>` +
		`<w:r><w:rPr><w:b/></w:rPr><w:t>me}</w:t></w:r>` +
		`</w:p></w:body></w:document>`
	template := buildDocxTemplate(t, map[string]string{"word/document.xml": document})

	out, err := FillDOCXTemplate(template, map[string]string{"name": "张三"})
	if err != nil {
		t.Fatalf("FillDOCXTemplate: %v", err)
	}
	got := readDocxPart(t, out, "word/document.xml")
	if !strings.Contains(got, "姓名：张三") {
		t.Errorf("split placeholder not filled: %s", got)
	}
	if strings.Contains(got, "${na") || strings.Contains(got, "me}") {
		t.Errorf("placeholder fragments survived: %s", got)
	}
}

// TestFillDOCXTemplate_ProcessesHeadersAndLeavesUnknownFields keeps unknown
// placeholders visible and fills header parts as well.
func TestFillDOCXTemplate_ProcessesHeadersAndLeavesUnknownFields(t *testing.T) {
	template := buildDocxTemplate(t, map[string]string{
		"word/document.xml": `<w:document><w:body><w:p><w:r><w:t>${known}</w:t></w:r></w:p></w:body></w:document>`,
		"word/header1.xml":  `<w:hdr><w:p><w:r><w:t>${known} / ${unknown}</w:t></w:r></w:p></w:hdr>`,
	})

	out, err := FillDOCXTemplate(template, map[string]string{"known": "值"})
	if err != nil {
		t.Fatalf("FillDOCXTemplate: %v", err)
	}
	if got := readDocxPart(t, out, "word/document.xml"); !strings.Contains(got, "值") {
		t.Errorf("document.xml not filled: %s", got)
	}
	header := readDocxPart(t, out, "word/header1.xml")
	if !strings.Contains(header, "值 / ${unknown}") {
		t.Errorf("header fill = %s, want known replaced and unknown preserved", header)
	}
}

// TestFillDOCXTemplate_TranscodesGBKTemplate guards against mojibake when the
// template declares a non-UTF-8 encoding (common in old Chinese office
// templates): values must be inserted as UTF-8 and the declaration updated.
func TestFillDOCXTemplate_TranscodesGBKTemplate(t *testing.T) {
	source := `<?xml version="1.0" encoding="GBK" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>姓名：${name}</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(source))
	if err != nil {
		t.Fatalf("encode GBK template: %v", err)
	}
	template := buildDocxTemplate(t, map[string]string{"word/document.xml": string(gbk)})

	out, err := FillDOCXTemplate(template, map[string]string{"name": "张三"})
	if err != nil {
		t.Fatalf("FillDOCXTemplate: %v", err)
	}
	got := readDocxPart(t, out, "word/document.xml")
	if !utf8.ValidString(got) {
		t.Fatalf("filled part is not valid UTF-8: %q", got)
	}
	if !strings.Contains(got, `encoding="UTF-8"`) {
		t.Errorf("encoding declaration not rewritten: %s", got)
	}
	if !strings.Contains(got, "姓名：张三") {
		t.Errorf("value missing after transcode: %s", got)
	}
}

// TestFillDOCXTemplate_FillsLabelTableForm covers a real Word form: label
// cells ("姓名：") followed by an empty value cell, with no ${} placeholders.
func TestFillDOCXTemplate_FillsLabelTableForm(t *testing.T) {
	document := `<w:document><w:body><w:tbl><w:tr>` +
		`<w:tc><w:tcPr><w:tcW w:w="2000"/></w:tcPr><w:p><w:r><w:t>姓名：</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t></w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p><w:r><w:t>单位（部门）：</w:t></w:r></w:p></w:tc>` +
		`<w:tc><w:p/></w:tc>` +
		`</w:tr></w:tbl></w:body></w:document>`
	template := buildDocxTemplate(t, map[string]string{"word/document.xml": document})

	out, err := FillDOCXTemplate(template, map[string]string{
		"姓名":     "张三",
		"单位(部门)": "市场部",
	})
	if err != nil {
		t.Fatalf("FillDOCXTemplate: %v", err)
	}
	got := readDocxPart(t, out, "word/document.xml")
	if !strings.Contains(got, "张三") || !strings.Contains(got, "市场部") {
		t.Fatalf("label form not filled: %s", got)
	}
	if strings.Count(got, "张三") != 1 || strings.Count(got, "市场部") != 1 {
		t.Errorf("value written more than once: %s", got)
	}
}

// TestFillDOCXTemplate_FillsInlineLabelWithBlank covers "姓名：____" written as
// its own paragraph rather than a two-cell table row.
func TestFillDOCXTemplate_FillsInlineLabelWithBlank(t *testing.T) {
	document := `<w:document><w:body>` +
		`<w:p><w:r><w:t>姓名：____</w:t></w:r></w:p>` +
		`</w:body></w:document>`
	template := buildDocxTemplate(t, map[string]string{"word/document.xml": document})

	out, err := FillDOCXTemplate(template, map[string]string{"姓名": "张三"})
	if err != nil {
		t.Fatalf("FillDOCXTemplate: %v", err)
	}
	got := readDocxPart(t, out, "word/document.xml")
	if !strings.Contains(got, "姓名：张三") {
		t.Errorf("inline label not filled: %s", got)
	}
}

// TestFillXLSXTemplate_FillsLabelNeighbour covers "姓名：" in one cell with the
// value cell to its right left empty.
func TestFillXLSXTemplate_FillsLabelNeighbour(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	sheet := book.GetSheetName(0)
	_ = book.SetCellValue(sheet, "A1", "姓名：")
	_ = book.SetCellValue(sheet, "A2", "单位（部门）：")
	_ = book.SetCellValue(sheet, "A3", "姓名")
	buf, err := book.WriteToBuffer()
	if err != nil {
		t.Fatalf("write template: %v", err)
	}

	out, err := FillXLSXTemplate(buf.Bytes(), map[string]string{
		"姓名":     "张三",
		"单位(部门)": "市场部",
	})
	if err != nil {
		t.Fatalf("FillXLSXTemplate: %v", err)
	}
	filled, err := excelize.OpenReader(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("open filled: %v", err)
	}
	defer filled.Close()
	if got, _ := filled.GetCellValue(sheet, "B1"); got != "张三" {
		t.Errorf("B1 = %q, want 张三", got)
	}
	if got, _ := filled.GetCellValue(sheet, "B2"); got != "市场部" {
		t.Errorf("B2 = %q, want 市场部", got)
	}
	// A header without a colon must not be treated as a form label.
	if got, _ := filled.GetCellValue(sheet, "B3"); got != "" {
		t.Errorf("B3 = %q, want empty (header row should not be filled)", got)
	}
}

// TestFillXLSXTemplate_ReplacesValuesAndKeepsMerges edits only cell values.
func TestFillXLSXTemplate_ReplacesValuesAndKeepsMerges(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	sheet := book.GetSheetName(0)
	if err := book.SetCellValue(sheet, "A1", "姓名：${name}"); err != nil {
		t.Fatalf("set A1: %v", err)
	}
	if err := book.SetCellValue(sheet, "A2", "部门：{{department}}"); err != nil {
		t.Fatalf("set A2: %v", err)
	}
	if err := book.SetCellValue(sheet, "A3", "备注：【note】"); err != nil {
		t.Fatalf("set A3: %v", err)
	}
	if err := book.MergeCell(sheet, "A3", "B3"); err != nil {
		t.Fatalf("merge: %v", err)
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		t.Fatalf("write template: %v", err)
	}

	out, err := FillXLSXTemplate(buf.Bytes(), map[string]string{
		"name":       "张三",
		"department": "市场部",
		"note":       "无",
	})
	if err != nil {
		t.Fatalf("FillXLSXTemplate: %v", err)
	}
	filled, err := excelize.OpenReader(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("open filled: %v", err)
	}
	defer filled.Close()
	for cell, want := range map[string]string{
		"A1": "姓名：张三",
		"A2": "部门：市场部",
		"A3": "备注：无",
	} {
		got, err := filled.GetCellValue(sheet, cell)
		if err != nil {
			t.Fatalf("get %s: %v", cell, err)
		}
		if got != want {
			t.Errorf("%s = %q, want %q", cell, got, want)
		}
	}
	merges, err := filled.GetMergeCells(sheet)
	if err != nil {
		t.Fatalf("get merges: %v", err)
	}
	if len(merges) != 1 {
		t.Errorf("merge count = %d, want 1", len(merges))
	}
}
