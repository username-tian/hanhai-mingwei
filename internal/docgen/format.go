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
	"strings"

	"golang.org/x/text/unicode/norm"
)

// formatFamily is one format under its many names.
type formatFamily struct {
	format Format
	// names are matched anywhere in what was written.
	names []string
	// exact are matched only when they are all of what was written: a short
	// name that occurs inside longer words.
	exact []string
	// said names the format only where nothing else could have been meant,
	// as in a user's request. Empty means every name does.
	said []string
}

// autoFormat is the value returned for a format that was not said, or that
// is not recognised.
const autoFormat Format = ""

// formatCSV stands for a file of comma-separated values in the table of
// names. No file is made for it: it is there so that asking for one is
// recognised and refused, never answered with another format.
const formatCSV Format = "csv"

// formatFamilies are the formats and what a model or a user writes for them.
var formatFamilies = []formatFamily{
	{format: FormatTemplate, names: []string{"template", "模板", "套打"}},
	{format: FormatPPTXImages, names: []string{"pptximages", "图片版ppt", "图片ppt", "ppt图片版"},
		said: []string{"pptximages", "图片版ppt", "图片ppt"}},
	{format: FormatPPTX, names: []string{"pptx", "ppt", "powerpoint", "幻灯片", "演示文稿", "演示", "slides", "slide", "wps演示"},
		said: []string{"pptx", "ppt", "powerpoint", "幻灯片", "演示文稿", "slides"}},
	{format: FormatPDF, names: []string{"pdf", "便携文档"}, said: []string{"pdf"}},
	{format: FormatDOCX, names: []string{"docx", "doc", "word", "文档", "文字", "wps文字", "writer"}, exact: []string{"w3"},
		said: []string{"docx", "word", "wps文字"}},
	{format: FormatMarkdown, names: []string{"markdown"}, exact: []string{"md"}, said: []string{"markdown"}},
	{format: FormatHTML, names: []string{"html", "htm", "网页"}, said: []string{"html", "htm"}},
	{format: FormatTXT, names: []string{"txt", "纯文本"}, exact: []string{"text", "文本"}, said: []string{"txt"}},
	// A table in a document does not make a spreadsheet. Excel names the
	// spreadsheet, which is written to its file here.
	{format: FormatXLSX, names: []string{"excel", "xlsx", "xls", "电子表格", "spreadsheet", "工作表", "工作簿"},
		said: []string{"excel", "xlsx", "xls", "电子表格"}},
	{format: formatCSV, names: []string{"csv"}, said: []string{"csv"}},
}

// fillers are the words around a format name that carry no meaning for it:
// "导出为 Word 格式" says Word.
var fillers = []string{"格式", "文件", "导出为", "导出成", "导出", "输出为", "输出", "转成", "转为", "转换成", "生成", "保存为", "存为", "一份", "一个", "一种"}

// NormalizeFormat maps what a model or a user wrote for a format to the
// format. It takes any spelling of a name: "Word 文档", "w3", "PPT", "幻灯片"
// and ".pptx" are formats. What was not said, or is not recognised, is the
// empty format, which means the format is decided by the content. csv is
// recognised and refused: it names UnsupportedFormatError.
func NormalizeFormat(raw string) (Format, error) {
	folded := foldFormat(raw)
	if folded == "" {
		return autoFormat, nil
	}
	switch folded {
	case "auto", "automatic", "自动", "自动判断", "自动识别", "默认":
		return autoFormat, nil
	}
	family, _ := findFormat(folded, false)
	if family == nil {
		return autoFormat, nil
	}
	if family.format == formatCSV {
		return autoFormat, &UnsupportedFormatError{Format: strings.TrimSpace(raw)}
	}
	return family.format, nil
}

// FormatFromRequest reads the format a user asked for in what they wrote,
// when the format was not given. Only names that cannot mean anything else
// are read there: "文档" and "演示" are ordinary words in a request. A
// request that names none leaves the format to the content.
func FormatFromRequest(request string) (Format, error) {
	family, _ := findFormat(foldFormat(request), true)
	if family == nil {
		return autoFormat, nil
	}
	if family.format == formatCSV {
		return autoFormat, &UnsupportedFormatError{Format: "csv"}
	}
	return family.format, nil
}

// findFormat is the format named earliest in a folded text, and where. When
// unambiguousOnly is set, only names that cannot mean anything else are read.
// Of two names at one place the longer one wins: "docx" over "doc".
func findFormat(folded string, unambiguousOnly bool) (found *formatFamily, at int) {
	best, bestName := len(folded)+1, ""
	consider := func(candidate *formatFamily, name string, index int) {
		if index >= 0 && (index < best || index == best && len(name) > len(bestName)) {
			found, best, bestName = candidate, index, name
		}
	}
	for i := range formatFamilies {
		candidate := &formatFamilies[i]
		names := candidate.names
		if unambiguousOnly {
			if candidate.said == nil {
				continue
			}
			names = candidate.said
		}
		for _, name := range names {
			consider(candidate, name, strings.Index(folded, name))
		}
		if !unambiguousOnly {
			for _, name := range candidate.exact {
				if folded == name {
					consider(candidate, name, 0)
				}
			}
		}
	}
	return found, best
}

// foldFormat is a format as it was written, folded to what names are matched
// against: one case, one width, no spaces, no punctuation and no words around
// the name.
func foldFormat(raw string) string {
	folded := strings.ToLower(norm.NFKC.String(strings.TrimSpace(raw)))
	for _, filler := range fillers {
		folded = strings.ReplaceAll(folded, filler, "")
	}
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '_', '-', '.', '/', ':', '*', '?', '(', ')', '（', '）', '~', '"', '\'', '`', '、', ',', '，', '#', '@':
			return -1
		}
		return r
	}, folded)
}

// Extension is the file extension of the format, with its dot. It is empty
// for a format that is not a file of its own.
func (f Format) Extension() string {
	switch f {
	case FormatDOCX:
		return ".docx"
	case FormatPPTX, FormatPPTXImages:
		return ".pptx"
	case FormatPDF:
		return ".pdf"
	case FormatXLSX:
		return ".xlsx"
	case FormatMarkdown:
		return ".md"
	case FormatHTML:
		return ".html"
	case FormatTXT:
		return ".txt"
	}
	return ""
}

// MIMEType is how a file of the format is served.
func (f Format) MIMEType() string {
	switch f {
	case FormatDOCX:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case FormatPPTX, FormatPPTXImages:
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case FormatPDF:
		return "application/pdf"
	case FormatXLSX:
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case FormatMarkdown:
		return "text/markdown; charset=utf-8"
	case FormatHTML:
		return "text/html; charset=utf-8"
	case FormatTXT:
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}

// RenderAs is the name of the format on the document service's render route.
// It is empty for a format that is the text itself.
func (f Format) RenderAs() string {
	switch f {
	case FormatDOCX, FormatPPTX, FormatPPTXImages, FormatPDF:
		return string(f)
	}
	return ""
}

// IsDeck says the format is a page set's: PowerPoint, with pages that can be
// edited or as pictures.
func (f Format) IsDeck() bool {
	return f == FormatPPTX || f == FormatPPTXImages
}

// IsText says the format is the text written to a file as it is, with
// nothing rendered.
func (f Format) IsText() bool {
	return f == FormatMarkdown || f == FormatHTML || f == FormatTXT
}

// IsSheet says the format is a spreadsheet: written to its file here, with no
// page laid out or rendered.
func (f Format) IsSheet() bool {
	return f == FormatXLSX
}

// Label is the format as it is told to a user.
func (f Format) Label() string {
	switch f {
	case FormatDOCX:
		return "Word"
	case FormatPPTX:
		return "PPT"
	case FormatPPTXImages:
		return "PPT（图片版）"
	case FormatPDF:
		return "PDF"
	case FormatMarkdown:
		return "Markdown"
	case FormatHTML:
		return "HTML"
	case FormatTXT:
		return "纯文本"
	case FormatTemplate:
		return "模板"
	case FormatXLSX:
		return "Excel"
	}
	return string(f)
}
