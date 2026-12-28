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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/xuri/excelize/v2"
)

// A spreadsheet. What a model or a caller delivered is read into tables and
// written to an .xlsx file here: no page of it is laid out, and the document
// service is asked nothing.

// Limits of a workbook.
const (
	maxSheets       = 30
	maxSheetRows    = 20000
	maxSheetColumns = 256
	// maxCellRunes is what one cell may hold, as Excel limits it.
	maxCellRunes = 32767
	// mostNumberDecimals is how many decimals a number keeps in its format.
	mostNumberDecimals = 10
	// mostNameRunes is how long a sheet's name may be, as Excel limits it.
	mostNameRunes = 31
	// leastColumnWidth and mostColumnWidth are how wide a column is made.
	leastColumnWidth = 8
	mostColumnWidth  = 60
)

// Workbook is a spreadsheet: a title and its sheets.
type Workbook struct {
	Title  string  `json:"title,omitempty"`
	Sheets []Sheet `json:"sheets"`
}

// Sheet is one worksheet: a header row, when it has one, and the rows under
// it.
type Sheet struct {
	Name   string   `json:"name"`
	Header []string `json:"header,omitempty"`
	Rows   [][]Cell `json:"rows"`
}

// Cell is one cell of a sheet. A number is kept as one, with what was written
// in Text; anything else is Text alone. A cell is never a formula: what a
// model wrote as one is kept as the text it is.
type Cell struct {
	Text     string  `json:"text"`
	IsNumber bool    `json:"is_number,omitempty"`
	Number   float64 `json:"number,omitempty"`
}

// tableKeys are what a table's rows are written under.
var tableKeys = []string{"rows", "data", "body", "records", "values"}

// sheetKeys are what a workbook's sheets are written under.
var sheetKeys = []string{"sheets", "worksheets", "tables"}

// NewWorkbook coerces what a model answered, or a caller had, into a
// workbook: sheets under their names, or one table on its own, written as
// lists or as records. order is the keys of the answer in the order they were
// written: they are the columns of records. What cannot be read as a table is
// dropped, and notes says what was dropped or cut.
func NewWorkbook(raw any, order []string, notes *[]string) *Workbook {
	book := &Workbook{}
	object, isObject := objectOf(raw)
	if isObject {
		// One key wrapping the answer is taken off.
		if inner, wrapped := Unwrap(object); wrapped {
			object = inner
		}
	}
	var source []any
	switch {
	case !isObject:
		// Tables without an object around them: the rows of one, or sheets.
		source = []any{raw}
		if items, _ := arrayOf(raw); sheetsListed(items) {
			source = items
		}
	case firstOf(object, sheetKeys...) != nil:
		book.Title = Text(firstOf(object, "title"))
		source, _ = arrayOf(firstOf(object, sheetKeys...))
	default:
		source = []any{object}
	}
	blank, cut := 0, 0
	for _, item := range source {
		sheet, kept, dropped := tableOf(item, order)
		blank += dropped
		if !kept {
			continue
		}
		if len(sheet.Rows) > maxSheetRows {
			cut += len(sheet.Rows) - maxSheetRows
			sheet.Rows = sheet.Rows[:maxSheetRows]
		}
		book.Sheets = append(book.Sheets, sheet)
	}
	if len(book.Sheets) > maxSheets {
		*notes = append(*notes, "工作表超过了 "+strconv.Itoa(maxSheets)+" 张，只保留了前面的")
		book.Sheets = book.Sheets[:maxSheets]
	}
	if blank > 0 {
		*notes = append(*notes, "有 "+strconv.Itoa(blank)+" 个空行，已丢弃")
	}
	if cut > 0 {
		*notes = append(*notes, "有 "+strconv.Itoa(cut)+" 行超出了单张工作表的上限，只保留了前面的")
	}
	book.Sheets = nameSheets(book.Sheets)
	return book
}

// sheetsListed says a list holds sheets, each an object with the rows of one,
// and not the rows of a single table.
func sheetsListed(items []any) bool {
	if len(items) == 0 {
		return false
	}
	for _, item := range items {
		named, ok := objectOf(item)
		if !ok || firstOf(named, tableKeys...) == nil {
			return false
		}
	}
	return true
}

// tableOf reads one sheet of what was answered: a list, which is the rows of
// a sheet that has no name, or an object naming a sheet, a table, or one
// record. dropped is how many of its rows were empty.
func tableOf(item any, order []string) (sheet Sheet, kept bool, dropped int) {
	var rows []any
	switch typed := item.(type) {
	case []any:
		rows = typed
	case map[string]any:
		sheet.Name = Text(firstOf(typed, "name", "title", "sheet"))
		sheet.Header = listText(firstOf(typed, "header", "head", "headers", "columns", "fields"))
		if given, ok := arrayOf(firstOf(typed, tableKeys...)); ok {
			rows = given
		} else if sheet.Header == nil && sheet.Name == "" && len(typed) > 0 && record(typed) {
			// One record: each field a column, in the order it was written.
			row := make([]any, 0, len(typed))
			for _, key := range fieldOrder(typed, order) {
				sheet.Header = append(sheet.Header, key)
				row = append(row, typed[key])
			}
			rows = []any{row}
		} else {
			return sheet, false, 0
		}
	default:
		return sheet, false, 0
	}
	header, filled, blank := rowsOf(sheet.Header, rows, order)
	sheet.Header, sheet.Rows = header, filled
	return sheet, len(filled) > 0, blank
}

// record says an object is one record: nothing in it is a list or an object.
func record(object map[string]any) bool {
	for _, value := range object {
		switch value.(type) {
		case []any, map[string]any:
			return false
		}
	}
	return true
}

// fieldOrder is an object's keys: in the order the answer wrote them, and the
// ones it did not write after them, sorted.
func fieldOrder(object map[string]any, order []string) []string {
	keys := make([]string, 0, len(object))
	for _, key := range order {
		if _, has := object[key]; has {
			keys = append(keys, key)
		}
	}
	var rest []string
	for key := range object {
		if !slices.Contains(keys, key) {
			rest = append(rest, key)
		}
	}
	slices.Sort(rest)
	return append(keys, rest...)
}

// rowsOf reads the rows of a sheet against its header, which rows written as
// records name when none was given, and a first row of text may turn out to
// be. Every row is as wide as the widest; empty rows are dropped.
func rowsOf(header []string, rows []any, order []string) ([]string, [][]Cell, int) {
	var kept [][]Cell
	blank := 0
	for _, item := range rows {
		var values []any
		switch typed := item.(type) {
		case []any:
			values = typed
		case map[string]any:
			for _, key := range fieldOrder(typed, order) {
				if !slices.Contains(header, key) {
					header = append(header, key)
				}
			}
			for _, key := range header {
				values = append(values, typed[key])
			}
		default:
			if text := Text(item); text != "" {
				values = []any{text}
			}
		}
		cells := make([]Cell, len(values))
		empty := true
		for i, value := range values {
			if cells[i] = newCell(value); cells[i] != (Cell{}) {
				empty = false
			}
		}
		switch {
		case empty:
			blank++
		case len(header) == 0 && len(rows) > 1 && allText(cells) && len(kept) == 0:
			// Rows without a header: the first one, all text, is it.
			header = make([]string, len(cells))
			for i, cell := range cells {
				header[i] = cell.Text
			}
		default:
			kept = append(kept, cells)
		}
	}
	if len(kept) == 0 {
		return header, nil, blank
	}
	width := min(maxSheetColumns, max(len(header), widest(kept)))
	for len(header) < width {
		header = append(header, "")
	}
	for i := range kept {
		for len(kept[i]) < width {
			kept[i] = append(kept[i], Cell{})
		}
		kept[i] = kept[i][:width]
	}
	return header, kept, blank
}

func widest(rows [][]Cell) int {
	width := 0
	for _, row := range rows {
		width = max(width, len(row))
	}
	return width
}

func allText(cells []Cell) bool {
	for _, cell := range cells {
		if cell.IsNumber || cell.Text == "" {
			return false
		}
	}
	return len(cells) > 0
}

var (
	// plainNumber is a number written as text, and nothing else.
	plainNumber = regexp.MustCompile(`^[+-]?\d+(\.\d+)?$`)
	// groupedNumber is a number written with its thousands set off.
	groupedNumber = regexp.MustCompile(`^[+-]?\d{1,3}(,\d{3})+(\.\d+)?$`)
)

// newCell reads one value of a table into a cell: a number as a number, text
// that can be nothing but a number as one too, and anything else as its text.
func newCell(value any) Cell {
	switch typed := value.(type) {
	case nil:
		return Cell{}
	case json.Number:
		return numberCell(typed.String(), true)
	case float64:
		return numberCell(strconv.FormatFloat(typed, 'f', -1, 64), true)
	case bool:
		return Cell{Text: strconv.FormatBool(typed)}
	case string:
		return textCell(typed)
	}
	if text := Text(value); text != "" {
		return textCell(text)
	}
	return Cell{}
}

func textCell(text string) Cell {
	text = strings.TrimSpace(cellText(text))
	if text == "" {
		return Cell{}
	}
	return numberCell(text, false)
}

// numberCell reads what was written as a number. One written as text is a
// number only where nothing else was meant: an identifier with a leading
// zero, or with more digits than Excel shows whole, stays text. A number that
// is not one is the text it is.
func numberCell(literal string, written bool) Cell {
	literal = strings.TrimSpace(cellText(literal))
	grouped := groupedNumber.MatchString(literal)
	if !written && !grouped && !plainNumber.MatchString(literal) {
		return Cell{Text: literal}
	}
	digits := strings.ReplaceAll(strings.TrimLeft(literal, "+-"), ",", "")
	whole, _, _ := strings.Cut(digits, ".")
	if !written && (len(whole) > 1 && whole[0] == '0' || !strings.Contains(digits, ".") && len(whole) > 11) {
		return Cell{Text: literal}
	}
	number, err := strconv.ParseFloat(digits, 64)
	if err != nil || math.IsInf(number, 0) || math.IsNaN(number) {
		return Cell{Text: literal}
	}
	return Cell{Text: literal, IsNumber: true, Number: number}
}

// cellText is a text a cell may hold: no character a sheet cannot carry, and
// no longer than a cell is.
func cellText(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return -1
		}
		return r
	}, text)
	if runes := []rune(text); len(runes) > maxCellRunes {
		return string(runes[:maxCellRunes])
	}
	return text
}

// nameSheets is the sheets as Excel names them: nothing a sheet may not be
// called, each told from the others.
func nameSheets(sheets []Sheet) []Sheet {
	used := make(map[string]bool, len(sheets))
	for i, sheet := range sheets {
		sheets[i].Name = sheetName(sheet.Name, i+1, used)
	}
	return sheets
}

// sheetName is a name a sheet may have. raw is what was written for it, and
// index is its place, 1-based, when nothing was.
func sheetName(raw string, index int, used map[string]bool) string {
	name := strings.Trim(strings.TrimSpace(raw), "'")
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if runes := []rune(name); len(runes) > mostNameRunes {
		name = string(runes[:mostNameRunes])
	}
	if name == "" {
		name = "Sheet" + strconv.Itoa(index)
	}
	for count := 2; used[strings.ToLower(name)]; count++ {
		suffix := " (" + strconv.Itoa(count) + ")"
		base := name
		if runes := []rune(base); len(runes)+len(suffix) > mostNameRunes {
			base = string(runes[:mostNameRunes-len(suffix)])
		}
		name = base + suffix
	}
	used[strings.ToLower(name)] = true
	return name
}

// Original is the workbook as it is shown to a model again: each cell as it
// was written, a number as a number, and nothing that is empty at the end of
// a row.
func (w *Workbook) Original() string {
	type row []any
	type sheet struct {
		Name   string `json:"name"`
		Header []string `json:"header,omitempty"`
		Rows   []row   `json:"rows"`
	}
	shown := struct {
		Title  string   `json:"title,omitempty"`
		Sheets []sheet  `json:"sheets"`
	}{Title: w.Title}
	for _, from := range w.Sheets {
		to := sheet{Name: from.Name, Header: trimmed(from.Header)}
		for _, cells := range from.Rows {
			line := make(row, len(cells))
			last := 0
			for i, cell := range cells {
				switch {
				case cell == (Cell{}):
					line[i] = nil
				case cell.IsNumber:
					line[i], last = cell.Number, i+1
				default:
					line[i], last = cell.Text, i+1
				}
			}
			to.Rows = append(to.Rows, line[:last])
		}
		shown.Sheets = append(shown.Sheets, to)
	}
	encoded, err := json.Marshal(shown)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// trimmed is a list without the empty names at its end.
func trimmed(names []string) []string {
	for len(names) > 0 && names[len(names)-1] == "" {
		names = names[:len(names)-1]
	}
	return names
}

// Spreadsheet writes a workbook to an .xlsx file: a header row in bold, each
// number with the decimals it was written with, each column as wide as what
// it holds. A text is a cell's text and never a formula.
func Spreadsheet(workbook *Workbook) ([]byte, error) {
	if workbook == nil {
		return nil, errors.New("the workbook has no sheet")
	}
	sheets := nameSheets(slices.Clone(workbook.Sheets))
	if len(sheets) == 0 {
		return nil, errors.New("the workbook has no sheet")
	}
	book := excelize.NewFile()
	defer book.Close()
	header, err := book.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"D9E1F2"}},
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
	})
	if err != nil {
		return nil, fmt.Errorf("the style of a header row: %w", err)
	}
	formats := map[string]int{}
	for i, sheet := range sheets {
		if i > 0 {
			if _, err := book.NewSheet(sheet.Name); err != nil {
				return nil, fmt.Errorf("the sheet %q: %w", sheet.Name, err)
			}
		} else if sheet.Name != "Sheet1" {
			if err := book.SetSheetName("Sheet1", sheet.Name); err != nil {
				return nil, fmt.Errorf("the sheet %q: %w", sheet.Name, err)
			}
		}
		if err := writeSheet(book, sheet, header, formats); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	if err := book.Write(&out); err != nil {
		return nil, fmt.Errorf("write the workbook: %w", err)
	}
	return out.Bytes(), nil
}

// writeSheet writes one sheet's header and rows, and makes its columns as
// wide as what they hold.
func writeSheet(book *excelize.File, sheet Sheet, header int, formats map[string]int) error {
	var widths []int
	// fit notes how wide a column has to be for a text.
	fit := func(col int, text string) {
		for len(widths) <= col {
			widths = append(widths, 0)
		}
		widths[col] = max(widths[col], displayWidth(text))
	}
	write := func(col, row int, cell Cell) error {
		ref, err := excelize.CoordinatesToCellName(col+1, row)
		if err != nil {
			return err
		}
		if !cell.IsNumber {
			return book.SetCellStr(sheet.Name, ref, cell.Text)
		}
		if err := book.SetCellValue(sheet.Name, ref, cell.Number); err != nil {
			return err
		}
		style, err := numberStyle(book, formats, cell.Text)
		if err != nil || style < 0 {
			return err
		}
		return book.SetCellStyle(sheet.Name, ref, ref, style)
	}
	at := 1
	for col, name := range sheet.Header {
		if err := write(col, at, Cell{Text: name}); err != nil {
			return fmt.Errorf("write %s!%d: %w", sheet.Name, col, err)
		}
		ref, _ := excelize.CoordinatesToCellName(col+1, at)
		if err := book.SetCellStyle(sheet.Name, ref, ref, header); err != nil {
			return fmt.Errorf("style %s!%s: %w", sheet.Name, ref, err)
		}
		fit(col, name)
	}
	if len(sheet.Header) > 0 {
		at++
		if err := book.SetPanes(sheet.Name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
			return fmt.Errorf("freeze the header of %q: %w", sheet.Name, err)
		}
	}
	for r, cells := range sheet.Rows {
		for c, cell := range cells {
			if cell == (Cell{}) {
				continue
			}
			if err := write(c, at+r, cell); err != nil {
				return fmt.Errorf("write %s!%d,%d: %w", sheet.Name, c, at+r, err)
			}
			fit(c, cell.Text)
		}
	}
	for col, width := range widths {
		name := columnName(col + 1)
		if err := book.SetColWidth(sheet.Name, name, name, float64(min(mostColumnWidth, max(leastColumnWidth, width+2)))); err != nil {
			return fmt.Errorf("the width of %s!%s: %w", sheet.Name, name, err)
		}
	}
	return nil
}

// numberStyle is the format of a number cell: the decimals it was written
// with, and its thousands set off when they were. Under -1 is Excel's own,
// which needs no style.
func numberStyle(book *excelize.File, formats map[string]int, literal string) (int, error) {
	_, decimals, _ := strings.Cut(strings.Trim(literal, "+-"), ".")
	grouped := strings.Contains(literal, ",")
	if strings.ContainsAny(decimals, "eE") || len(decimals) > mostNumberDecimals {
		return -1, nil
	}
	if len(decimals) == 0 && !grouped {
		return -1, nil
	}
	key := strconv.Itoa(len(decimals)) + strconv.FormatBool(grouped)
	if style, ok := formats[key]; ok {
		return style, nil
	}
	format := "0"
	if grouped {
		format = "#,##0"
	}
	if len(decimals) > 0 {
		format += "." + strings.Repeat("0", len(decimals))
	}
	style, err := book.NewStyle(&excelize.Style{CustomNumFmt: &format})
	if err != nil {
		return -1, fmt.Errorf("the format of a number: %w", err)
	}
	formats[key] = style
	return style, nil
}

// columnName is a column's name in a sheet, 1-based: A, B, ... AA.
func columnName(col int) string {
	var name []byte
	for ; col > 0; col /= 26 {
		col--
		name = append([]byte{byte('A' + col%26)}, name...)
	}
	return string(name)
}

// displayWidth is how much room a text takes in a cell, in characters: a
// character of East Asia takes two, and a line break starts a new line.
func displayWidth(text string) int {
	widest := 0
	for _, line := range strings.Split(text, "\n") {
		width := 0
		for _, r := range line {
			width++
			switch {
			case r >= 0x1100 && r <= 0x115F, r >= 0x2E80 && r <= 0xA4CF, r >= 0xAC00 && r <= 0xD7A3,
				r >= 0xF900 && r <= 0xFAFF, r >= 0xFE30 && r <= 0xFE4F, r >= 0xFF00 && r <= 0xFF60,
				r >= 0xFFE0 && r <= 0xFFE6:
				width++
			}
		}
		widest = max(widest, width)
	}
	return widest
}

// The tables of a text in markup, as Markdown writes them.

// objectKey is a key of an object as a model wrote it: a quoted name before a
// colon.
var objectKey = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"\s*:`)

// keyOrder is the keys of an answer in the order they were written, each once.
// An object read into a map loses that order, and the columns of a record are
// its keys.
func keyOrder(text string) []string {
	var order []string
	seen := map[string]bool{}
	for _, found := range objectKey.FindAllStringSubmatch(answerBody(text), -1) {
		var key string
		if json.Unmarshal([]byte(`"`+found[1]+`"`), &key) != nil || key == "" || seen[key] {
			continue
		}
		seen[key] = true
		order = append(order, key)
	}
	return order
}

// dashes is the row of a pipe table that separates its header from its rows.
var dashes = regexp.MustCompile(`^:?-{1,}:?$`)

// pipeCells is a line of a pipe table as its cells. The pipes a table is
// closed with on both ends are not cells; one a cell holds is written escaped.
// A line that is not one of a table is not read.
func pipeCells(line string) ([]string, bool) {
	line = strings.TrimSpace(line)
	if !strings.Contains(line, "|") {
		return nil, false
	}
	cells := strings.Split(strings.ReplaceAll(line, `\|`, "\x00"), "|")
	if line[0] == '|' {
		cells = cells[1:]
	}
	if len(cells) > 0 && line[len(line)-1] == '|' {
		cells = cells[:len(cells)-1]
	}
	for i, cell := range cells {
		cells[i] = strings.TrimSpace(strings.ReplaceAll(cell, "\x00", "|"))
	}
	return cells, len(cells) > 0
}

// pipeTables reads the pipe tables of a text: a header row, a row of dashes
// and the rows under it. The heading right above a table names its sheet.
func pipeTables(text string) []Sheet {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var sheets []Sheet
	for i := 0; i < len(lines)-1; i++ {
		cells, ok := pipeCells(lines[i])
		if !ok {
			continue
		}
		rule, ok := pipeCells(lines[i+1])
		if !ok || len(rule) != len(cells) || !dashed(rule) {
			continue
		}
		sheet := Sheet{Name: headingAbove(lines, i), Header: make([]string, len(cells))}
		for c, cell := range cells {
			sheet.Header[c] = plain(cell)
		}
		for i += 2; i < len(lines); i++ {
			row, ok := pipeCells(lines[i])
			if !ok {
				break
			}
			cells := make([]Cell, len(row))
			for c, cell := range row {
				cells[c] = textCell(plain(cell))
			}
			sheet.Rows = append(sheet.Rows, cells)
		}
		if len(sheet.Rows) > 0 {
			sheets = append(sheets, evened(sheet))
		}
	}
	return sheets
}

// evened is a table whose header and rows are all as wide as its widest.
func evened(sheet Sheet) Sheet {
	width := len(sheet.Header)
	for _, row := range sheet.Rows {
		width = max(width, len(row))
	}
	for len(sheet.Header) < width {
		sheet.Header = append(sheet.Header, "")
	}
	for i := range sheet.Rows {
		for len(sheet.Rows[i]) < width {
			sheet.Rows[i] = append(sheet.Rows[i], Cell{})
		}
	}
	return sheet
}

func dashed(cells []string) bool {
	for _, cell := range cells {
		if !dashes.MatchString(cell) {
			return false
		}
	}
	return len(cells) > 0
}

// headingAbove is the heading written right above the line, when one is.
func headingAbove(lines []string, index int) string {
	for index--; index >= 0 && strings.TrimSpace(lines[index]) == ""; index-- {
	}
	if index < 0 {
		return ""
	}
	line := strings.TrimSpace(lines[index])
	if strings.HasPrefix(line, "#") {
		return plain(strings.TrimLeft(line, "#"))
	}
	return ""
}

// What a spreadsheet is read from.

// sheetMarkupNote is said when a model answered a spreadsheet in markup.
const sheetMarkupNote = "模型没有按 JSON 输出，已按它写的表格生成工作簿"

// prepareSheet reads what was asked of a spreadsheet: the workbook as JSON,
// or, from a model that wrote none, the pipe tables of its markup. markup is
// said of the latter; nothing is for text a caller already had.
func prepareSheet(text, markup string) (*Spec, error) {
	var notes []string
	value, repaired, err := extractJSON(text, nil)
	notes = append(notes, repaired...)
	if err == nil {
		book := NewWorkbook(value, keyOrder(text), &notes)
		if len(book.Sheets) == 0 {
			return nil, redo(reasonNothingUsable)
		}
		return &Spec{Content: Content{Path: PathSheet, Kind: KindDocument, Format: FormatXLSX, Workbook: book}, Notes: notes}, nil
	}
	if !errors.Is(err, ErrRedo) && !errors.Is(err, ErrTruncated) {
		return nil, err
	}
	// No JSON that reads. What was answered may still be tables in markup.
	body := answerBody(text)
	if jsonMark.MatchString(body) {
		return nil, err
	}
	book := &Workbook{Sheets: pipeTables(body)}
	if len(book.Sheets) == 0 {
		return nil, err
	}
	if markup != "" {
		notes = append(notes, markup)
	}
	book.Sheets = nameSheets(book.Sheets)
	return &Spec{Content: Content{Path: PathSheet, Kind: KindDocument, Format: FormatXLSX, Workbook: book}, Notes: notes}, nil
}

// prepareSheetText reads text a caller already had as a spreadsheet: a
// workbook or a table as JSON, else the pipe tables of the text.
func prepareSheetText(text string) (*Spec, error) {
	spec, err := prepareSheet(text, "")
	if err == nil || !errors.Is(err, ErrRedo) && !errors.Is(err, ErrTruncated) {
		return spec, err
	}
	return nil, fmt.Errorf("%w: no table was found in the text", ErrEmpty)
}
