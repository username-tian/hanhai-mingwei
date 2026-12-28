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

package models

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"strconv"
	"strings"
)

// MinerUFileParse is what one /file_parse request asks of a MinerU service, or
// of a parser that speaks its API: the document, and the switches of the form
// it is sent in. The answer is an archive holding whatever the switches asked
// to be returned, so they are all on.
type MinerUFileParse struct {
	// Content is the document, a PDF.
	Content []byte
	// ParseMethod is "auto", "txt" or "ocr".
	ParseMethod string
	// Language is the language the text is read in, as MinerU's own code.
	Language string
	// Backend is the engine a self-hosted service is asked to run, and
	// ServerURL is where it finds the model server an engine of its own needs.
	Backend   string
	ServerURL string
	// FormulaEnable and TableEnable say whether formulas and tables are
	// extracted.
	FormulaEnable bool
	TableEnable   bool
}

// MinerUFileParseForm is the multipart form of a /file_parse request, and the
// content type it is sent under. It carries no credential: a service that
// takes one reads it from a header or from a field the caller adds, which is
// for whoever sends the form to know. The answer is asked for as an archive
// with the markdown, the content list, the images, the layout and the model's
// own output in it.
func MinerUFileParseForm(parse MinerUFileParse) (body []byte, contentType string, err error) {
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)

	part, err := writer.CreateFormFile("files", "document.pdf")
	if err != nil {
		return nil, "", fmt.Errorf("create form file: %w", err)
	}
	if _, err = part.Write(parse.Content); err != nil {
		return nil, "", fmt.Errorf("write pdf: %w", err)
	}
	fields := [][2]string{
		{"backend", parse.Backend},
		{"parse_method", parse.ParseMethod},
		{"lang_list", parse.Language},
		{"return_md", "true"},
		{"return_content_list", "true"},
		{"response_format_zip", "true"},
		{"start_page_id", "0"},
		{"end_page_id", "99999"},
		{"return_images", "true"},
		{"return_middle_json", "true"},
		{"return_model_output", "true"},
		{"formula_enable", strconv.FormatBool(parse.FormulaEnable)},
		{"table_enable", strconv.FormatBool(parse.TableEnable)},
	}
	if serverURL := strings.TrimRight(strings.TrimSpace(parse.ServerURL), "/"); serverURL != "" {
		fields = append(fields, [2]string{"server_url", serverURL})
	}
	for _, field := range fields {
		if err = writer.WriteField(field[0], field[1]); err != nil {
			return nil, "", fmt.Errorf("write the %s field of the form: %w", field[0], err)
		}
	}
	if err = writer.Close(); err != nil {
		return nil, "", fmt.Errorf("finalize form: %w", err)
	}
	return form.Bytes(), writer.FormDataContentType(), nil
}
