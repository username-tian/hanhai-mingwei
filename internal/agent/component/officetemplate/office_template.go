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

// Package officetemplate fills an uploaded Word or Excel template.
//
// The caller supplies the original .docx/.xlsx bytes and a field map, and the
// file is edited in place so its layout — merged cells, styles, headers,
// table structure — survives. Nothing here lays a document out: a document a
// model writes is laid out and rendered by the document service.
//
// DOCX is a ZIP of OOXML parts, so the filler rewrites only the text nodes of
// word/document.xml plus the header/footer parts. A placeholder may be split
// across several <w:r> runs by Word (spell-check and formatting boundaries do
// this), which is why the replacement works on the concatenated paragraph
// text and then redistributes the result back onto the original runs.
//
// XLSX is edited through excelize, which preserves styles and merged ranges
// when only cell values change.
package officetemplate

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

var (
	docxParagraphPattern = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>`)
	docxTextRunPattern   = regexp.MustCompile(`<w:t(?:\s[^>]*)?>([^<]*)</w:t>`)
	docxTablePattern     = regexp.MustCompile(`(?s)<w:tbl(?:\s[^>]*)?>.*?</w:tbl>`)
	docxRowPattern       = regexp.MustCompile(`(?s)<w:tr(?:\s[^>]*)?>.*?</w:tr>`)
	docxCellPattern      = regexp.MustCompile(`(?s)<w:tc(?:\s[^>]*)?>.*?</w:tc>`)
	xmlEncodingPattern   = regexp.MustCompile(`(?i)(<\?xml[^>]*encoding\s*=\s*["'])([^"']+)(["'])`)
)

// templatePlaceholderForms lists the placeholder spellings a template may
// use. Every form is tried for each field.
var templatePlaceholderForms = []func(key string) string{
	func(key string) string { return "${" + key + "}" },
	func(key string) string { return "{{" + key + "}}" },
	func(key string) string { return "【" + key + "】" },
}

// FillDOCXTemplate replaces ${field} / {{field}} / 【field】 placeholders in a
// .docx template with the supplied values. Placeholders without a value are
// left untouched so the caller can see which fields are still missing.
func FillDOCXTemplate(template []byte, fields map[string]string) ([]byte, error) {
	if len(fields) == 0 {
		return nil, fmt.Errorf("docx template: no fields to fill")
	}
	zr, err := zip.NewReader(bytes.NewReader(template), int64(len(template)))
	if err != nil {
		return nil, fmt.Errorf("docx template: open zip: %w", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, part := range zr.File {
		rc, err := part.Open()
		if err != nil {
			return nil, fmt.Errorf("docx template: open %q: %w", part.Name, err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("docx template: read %q: %w", part.Name, err)
		}
		if isDOCXTextPart(part.Name) {
			if xml, ok := decodeXMLPart(data); ok {
				data = []byte(fillDOCXXML(xml, fields))
			}
		}
		hdr := part.FileHeader
		// zip.Writer recomputes the CRC and sizes; stale values from the
		// source entry make it reject the written data.
		hdr.CRC32 = 0
		hdr.CompressedSize = 0
		hdr.UncompressedSize = 0
		hdr.CompressedSize64 = 0
		hdr.UncompressedSize64 = 0
		w, err := zw.CreateHeader(&hdr)
		if err != nil {
			return nil, fmt.Errorf("docx template: create %q: %w", part.Name, err)
		}
		if _, err := w.Write(data); err != nil {
			return nil, fmt.Errorf("docx template: write %q: %w", part.Name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("docx template: close zip: %w", err)
	}
	return buf.Bytes(), nil
}

// isDOCXTextPart reports whether an OOXML part carries user-visible text.
func isDOCXTextPart(name string) bool {
	switch name {
	case "word/document.xml", "word/footnotes.xml", "word/endnotes.xml":
		return true
	}
	if !strings.HasSuffix(name, ".xml") {
		return false
	}
	return strings.HasPrefix(name, "word/header") || strings.HasPrefix(name, "word/footer")
}

// fillDOCXXML rewrites placeholders and fills label-only form fields.
// Templates come in two shapes: placeholder text ("姓名：${name}") and real
// Word forms whose table has a label cell ("姓名：") next to an empty value
// cell. Both are handled in one pass.
func fillDOCXXML(xml string, fields map[string]string) string {
	xml = docxParagraphPattern.ReplaceAllStringFunc(xml, func(paragraph string) string {
		return fillDOCXParagraph(paragraph, fields)
	})
	return fillDOCXLabels(xml, fields)
}

type docxRunSpan struct {
	start int
	end   int
}

// fillDOCXParagraph replaces placeholders inside one <w:p> element. The runs'
// text nodes are concatenated, replacements are applied to that string, and
// each run gets back the slice of the result that belongs to it. This keeps a
// placeholder that Word split across runs working without touching the
// paragraph properties, tables, or merged cells.
func fillDOCXParagraph(paragraph string, fields map[string]string) string {
	matches := docxTextRunPattern.FindAllStringSubmatchIndex(paragraph, -1)
	if len(matches) == 0 {
		return paragraph
	}
	texts := make([]string, len(matches))
	spans := make([]docxRunSpan, len(matches))
	var joined strings.Builder
	for i, m := range matches {
		texts[i] = paragraph[m[2]:m[3]]
		spans[i] = docxRunSpan{start: joined.Len(), end: joined.Len() + len(texts[i])}
		joined.WriteString(texts[i])
	}
	edits := templatePlaceholderEdits(joined.String(), fields)
	if len(edits) == 0 {
		return paragraph
	}

	// Apply from the end so earlier offsets stay valid.
	for i := len(edits) - 1; i >= 0; i-- {
		edit := edits[i]
		first := docxRunAt(spans, edit.start)
		last := docxRunAt(spans, edit.end-1)
		if first < 0 || last < 0 {
			continue
		}
		firstOffset := edit.start - spans[first].start
		if first == last {
			lastOffset := edit.end - spans[first].start
			texts[first] = texts[first][:firstOffset] + edit.replacement + texts[first][lastOffset:]
			continue
		}
		texts[first] = texts[first][:firstOffset] + edit.replacement
		for k := first + 1; k < last; k++ {
			texts[k] = ""
		}
		lastOffset := edit.end - spans[last].start
		if lastOffset < 0 {
			lastOffset = 0
		}
		if lastOffset > len(texts[last]) {
			lastOffset = len(texts[last])
		}
		texts[last] = texts[last][lastOffset:]
	}

	var out strings.Builder
	lastPos := 0
	for i, m := range matches {
		out.WriteString(paragraph[lastPos:m[2]])
		out.WriteString(texts[i])
		lastPos = m[3]
	}
	out.WriteString(paragraph[lastPos:])
	return out.String()
}

func docxRunAt(spans []docxRunSpan, pos int) int {
	for i, span := range spans {
		if pos >= span.start && pos < span.end {
			return i
		}
	}
	return -1
}

// decodeXMLPart converts an OOXML text part to UTF-8. Word normally writes
// UTF-8, but templates produced by older or third-party tools may declare GBK
// or use UTF-16; inserting UTF-8 values into those bytes would render as
// mojibake in Word.
func decodeXMLPart(data []byte) (string, bool) {
	if len(data) >= 2 {
		switch {
		case data[0] == 0xFF && data[1] == 0xFE:
			decoded, _, err := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder(), data)
			if err != nil {
				return "", false
			}
			return rewriteXMLEncoding(string(decoded)), true
		case data[0] == 0xFE && data[1] == 0xFF:
			decoded, _, err := transform.Bytes(unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder(), data)
			if err != nil {
				return "", false
			}
			return rewriteXMLEncoding(string(decoded)), true
		}
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	match := xmlEncodingPattern.FindStringSubmatchIndex(text)
	if match == nil {
		return text, true
	}
	switch strings.ToLower(strings.TrimSpace(text[match[4]:match[5]])) {
	case "gbk", "gb2312", "gb18030", "cp936":
		decoded, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), data)
		if err != nil {
			return "", false
		}
		return rewriteXMLEncoding(strings.TrimPrefix(string(decoded), "\ufeff")), true
	default:
		return text, true
	}
}

// rewriteXMLEncoding points the XML declaration at UTF-8 after transcoding.
func rewriteXMLEncoding(text string) string {
	match := xmlEncodingPattern.FindStringSubmatchIndex(text)
	if match == nil {
		return text
	}
	return text[:match[4]] + "UTF-8" + text[match[5]:]
}

type templateTextEdit struct {
	start       int
	end         int
	replacement string
}

// fillDOCXLabels fills real Word forms: a table cell whose whole text is a
// field label ("姓名：" / "单位（部门）：") gets the value in the empty cell to
// its right; a label written as its own paragraph with a blank line gets the
// value appended after the label. Each field is filled once so a repeated
// label in a multi-row table does not duplicate one person's data.
func fillDOCXLabels(xml string, fields map[string]string) string {
	values := normalizedTemplateFieldValues(fields)
	if len(values) == 0 {
		return xml
	}
	used := map[string]bool{}

	xml = docxTablePattern.ReplaceAllStringFunc(xml, func(table string) string {
		return docxRowPattern.ReplaceAllStringFunc(table, func(row string) string {
			return fillDOCXRowLabels(row, values, used)
		})
	})

	// Inline labels: "姓名：" as its own paragraph, or a label cell without a
	// usable neighbour. Placeholder replacement already ran, so a filled
	// paragraph no longer normalizes to a bare label and is skipped.
	return docxParagraphPattern.ReplaceAllStringFunc(xml, func(paragraph string) string {
		text := docxDisplayText(paragraph)
		key := normalizeTemplateLabel(text)
		value, ok := values[key]
		if !ok || used[key] || value == "" {
			return paragraph
		}
		base := strings.TrimRight(text, " \t\r\n:：_*.-—…")
		if base == "" {
			return paragraph
		}
		separator := ""
		if !strings.HasSuffix(base, ":") && !strings.HasSuffix(base, "：") {
			separator = "："
		}
		used[key] = true
		return replaceDOCXParagraphText(paragraph, base+separator+value)
	})
}

// fillDOCXRowLabels fills the value cell that follows a label cell.
func fillDOCXRowLabels(row string, values map[string]string, used map[string]bool) string {
	indexes := docxCellPattern.FindAllStringIndex(row, -1)
	if len(indexes) < 2 {
		return row
	}
	cells := make([]string, len(indexes))
	texts := make([]string, len(indexes))
	for i, index := range indexes {
		cells[i] = row[index[0]:index[1]]
		texts[i] = docxDisplayText(cells[i])
	}
	changed := false
	for i := 0; i < len(cells)-1; i++ {
		key := normalizeTemplateLabel(texts[i])
		value, ok := values[key]
		if !ok || used[key] || value == "" {
			continue
		}
		if strings.TrimSpace(texts[i+1]) != "" {
			continue
		}
		cells[i+1] = replaceDOCXCellText(cells[i+1], value)
		used[key] = true
		changed = true
	}
	if !changed {
		return row
	}
	var out strings.Builder
	last := 0
	for i, index := range indexes {
		out.WriteString(row[last:index[0]])
		out.WriteString(cells[i])
		last = index[1]
	}
	out.WriteString(row[last:])
	return out.String()
}

// docxDisplayText concatenates a fragment's visible text and unescapes XML
// entities so labels can be compared with the Agent's field keys.
func docxDisplayText(xml string) string {
	var out strings.Builder
	for _, match := range docxTextRunPattern.FindAllStringSubmatch(xml, -1) {
		out.WriteString(html.UnescapeString(match[1]))
	}
	return strings.TrimSpace(out.String())
}

// replaceDOCXCellText writes text into a table cell's first paragraph,
// reusing its paragraph/run formatting. A cell without a paragraph gets one.
func replaceDOCXCellText(cell, text string) string {
	if index := docxParagraphPattern.FindStringIndex(cell); index != nil {
		paragraph := cell[index[0]:index[1]]
		return cell[:index[0]] + replaceDOCXParagraphText(paragraph, text) + cell[index[1]:]
	}
	if end := strings.LastIndex(cell, "</w:tc>"); end >= 0 {
		run := `<w:p><w:r><w:t xml:space="preserve">` + html.EscapeString(text) + `</w:t></w:r></w:p>`
		return cell[:end] + run + cell[end:]
	}
	return cell
}

// replaceDOCXParagraphText replaces a paragraph's visible text while keeping
// its first run's formatting; other runs are cleared.
func replaceDOCXParagraphText(paragraph, text string) string {
	escaped := html.EscapeString(text)
	matches := docxTextRunPattern.FindAllStringSubmatchIndex(paragraph, -1)
	if len(matches) == 0 {
		if end := strings.Index(paragraph, "</w:p>"); end >= 0 {
			run := `<w:r><w:t xml:space="preserve">` + escaped + `</w:t></w:r>`
			return paragraph[:end] + run + paragraph[end:]
		}
		return paragraph
	}
	var out strings.Builder
	last := 0
	for i, match := range matches {
		out.WriteString(paragraph[last:match[2]])
		if i == 0 {
			out.WriteString(escaped)
		}
		last = match[3]
	}
	out.WriteString(paragraph[last:])
	return out.String()
}

// normalizedTemplateFieldValues maps normalized field labels to values so a
// template label "单位（部门）：" matches an Agent key "单位(部门)".
func normalizedTemplateFieldValues(fields map[string]string) map[string]string {
	values := make(map[string]string, len(fields))
	for key, value := range fields {
		normalized := normalizeTemplateLabel(key)
		if normalized == "" {
			continue
		}
		if _, exists := values[normalized]; !exists {
			values[normalized] = value
		}
	}
	return values
}

// normalizeTemplateLabel makes label comparison tolerant of the formatting a
// Word form adds: full-width punctuation, spaces, trailing colons, required
// markers and blank-fill underscores.
func normalizeTemplateLabel(text string) string {
	text = html.UnescapeString(text)
	text = strings.TrimSpace(text)
	text = strings.NewReplacer(
		"（", "(", "）", ")", "：", ":", "\u00a0", " ",
	).Replace(text)
	text = strings.Join(strings.Fields(text), "")
	for _, marker := range []string{"(必填)", "(选填)", "(必填项)", "(可选)"} {
		text = strings.ReplaceAll(text, marker, "")
	}
	return strings.TrimRight(text, ":_*.-—…")
}

// templatePlaceholderEdits returns non-overlapping replacements sorted by
// position. Longer keys are matched first so a field named "name" does not
// shadow "name_en" when both are present.
func templatePlaceholderEdits(text string, fields map[string]string) []templateTextEdit {
	if len(fields) == 0 || text == "" {
		return nil
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var edits []templateTextEdit
	for _, key := range keys {
		value := html.EscapeString(fields[key])
		for _, form := range templatePlaceholderForms {
			token := form(key)
			offset := 0
			for {
				index := strings.Index(text[offset:], token)
				if index < 0 {
					break
				}
				start := offset + index
				edits = append(edits, templateTextEdit{start: start, end: start + len(token), replacement: value})
				offset = start + len(token)
			}
		}
	}
	if len(edits) == 0 {
		return nil
	}
	sort.Slice(edits, func(i, j int) bool {
		if edits[i].start == edits[j].start {
			return edits[i].end > edits[j].end
		}
		return edits[i].start < edits[j].start
	})
	out := edits[:0]
	lastEnd := 0
	for _, edit := range edits {
		if edit.start < lastEnd {
			continue
		}
		out = append(out, edit)
		lastEnd = edit.end
	}
	return out
}

// FillXLSXTemplate replaces placeholders in every cell of an .xlsx template.
// Only cell values change, so styles, merged ranges, formulas in other cells
// and column widths stay intact.
func FillXLSXTemplate(template []byte, fields map[string]string) ([]byte, error) {
	if len(fields) == 0 {
		return nil, fmt.Errorf("xlsx template: no fields to fill")
	}
	book, err := excelize.OpenReader(bytes.NewReader(template))
	if err != nil {
		return nil, fmt.Errorf("xlsx template: open: %w", err)
	}
	defer book.Close()

	values := normalizedTemplateFieldValues(fields)
	usedLabels := map[string]bool{}
	for _, sheet := range book.GetSheetList() {
		rows, err := book.GetRows(sheet)
		if err != nil {
			return nil, fmt.Errorf("xlsx template: sheet %q: %w", sheet, err)
		}
		for rowIndex, row := range rows {
			for colIndex, cell := range row {
				if cell == "" {
					continue
				}
				replaced := replaceTemplatePlaceholders(cell, fields)
				if replaced == cell {
					continue
				}
				cellName, err := excelize.CoordinatesToCellName(colIndex+1, rowIndex+1)
				if err != nil {
					return nil, fmt.Errorf("xlsx template: cell(%d,%d): %w", rowIndex+1, colIndex+1, err)
				}
				if err := book.SetCellValue(sheet, cellName, replaced); err != nil {
					return nil, fmt.Errorf("xlsx template: set %s!%s: %w", sheet, cellName, err)
				}
			}
		}
		// Label-style forms put "姓名：" in one cell and leave the value cell to
		// its right empty. Fill that neighbour once per label.
		rows, err = book.GetRows(sheet)
		if err != nil {
			return nil, fmt.Errorf("xlsx template: sheet %q: %w", sheet, err)
		}
		for rowIndex, row := range rows {
			for colIndex, cell := range row {
				trimmed := strings.TrimSpace(cell)
				if !strings.HasSuffix(trimmed, ":") && !strings.HasSuffix(trimmed, "：") {
					continue
				}
				key := normalizeTemplateLabel(trimmed)
				value, ok := values[key]
				if !ok || usedLabels[key] || value == "" {
					continue
				}
				valueName, err := excelize.CoordinatesToCellName(colIndex+2, rowIndex+1)
				if err != nil {
					continue
				}
				occupied, _ := book.GetCellValue(sheet, valueName)
				if strings.TrimSpace(occupied) != "" {
					continue
				}
				if err := book.SetCellValue(sheet, valueName, value); err != nil {
					return nil, fmt.Errorf("xlsx template: set %s!%s: %w", sheet, valueName, err)
				}
				usedLabels[key] = true
			}
		}
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("xlsx template: write: %w", err)
	}
	return buf.Bytes(), nil
}

// replaceTemplatePlaceholders substitutes every known placeholder form in a
// plain-text cell value. Unknown placeholders are left untouched.
func replaceTemplatePlaceholders(text string, fields map[string]string) string {
	if text == "" || len(fields) == 0 {
		return text
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, form := range templatePlaceholderForms {
			text = strings.ReplaceAll(text, form(key), fields[key])
		}
	}
	return text
}
