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
	"encoding/json"
	"fmt"
	"mime/multipart"
	"strconv"
	"strings"
)

// What Unlimited-OCR-2 is asked and what it answers, apart from how the
// request reaches it. The driver sends them itself, and a caller that has the
// model gateway send them sends the same.

// UnlimitedOCRParseForm is the request that submits a document: a multipart
// form with the document, the engine to run it on, and the parser's options.
func UnlimitedOCRParseForm(content []byte, backend string, config *ParseFileConfig) (form []byte, contentType string, err error) {
	if len(content) == 0 {
		return nil, "", fmt.Errorf("Unlimited-OCR-2 API requires file content byte array, but content is empty")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("files", "upload_document.pdf")
	if err != nil {
		return nil, "", fmt.Errorf("failed to create multipart file field: %w", err)
	}
	if _, err = part.Write(content); err != nil {
		return nil, "", fmt.Errorf("failed to write file content: %w", err)
	}
	_ = writer.WriteField("backend", backend)

	if config != nil {
		if crop := strings.TrimSpace(config.CropMode); crop != "" {
			_ = writer.WriteField("crop_mode", crop)
		}
		if ngram := config.NoRepeatNgramSize; ngram > 0 {
			_ = writer.WriteField("no_repeat_ngram_size", strconv.Itoa(ngram))
		}
		if pg := config.PageGuard; pg != nil {
			_ = writer.WriteField("page_guard", strconv.FormatBool(*pg))
		}
	}

	if err = writer.Close(); err != nil {
		return nil, "", fmt.Errorf("failed to close multipart writer: %w", err)
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}

// UnlimitedOCRTaskIDOf reads the task a submitted document was given.
func UnlimitedOCRTaskIDOf(response []byte) (string, error) {
	var result map[string]interface{}
	if err := json.Unmarshal(response, &result); err != nil {
		return "", fmt.Errorf("failed to parse response JSON: %w, body: %s", err, string(response))
	}

	var taskID string
	if dataMap, ok := result["data"].(map[string]interface{}); ok {
		if tid, ok := dataMap["task_id"].(string); ok {
			taskID = tid
		}
	}
	if taskID == "" {
		if tid, ok := result["task_id"].(string); ok {
			taskID = tid
		}
	}

	if taskID == "" {
		return "", fmt.Errorf("failed to extract task_id from Unlimited-OCR-2 response: %s", string(response))
	}
	return taskID, nil
}

// UnlimitedOCRTaskResultOf reads what a task produced: its markdown and its
// content list, under the file they belong to or at the top of the answer.
func UnlimitedOCRTaskResultOf(response []byte) (*UnlimitedOCRTaskResult, error) {
	var result map[string]interface{}
	if err := json.Unmarshal(response, &result); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	content := ""
	var contentList []map[string]any

	// 1. Try results[filename] map
	if results, ok := result["results"].(map[string]interface{}); ok {
		for _, fileObj := range results {
			if fileMap, ok := fileObj.(map[string]interface{}); ok {
				if md, ok := fileMap["md_content"].(string); ok && md != "" && content == "" {
					content = md
				}
				if cl, ok := fileMap["content_list"].([]interface{}); ok && len(cl) > 0 && len(contentList) == 0 {
					for _, item := range cl {
						if m, ok := item.(map[string]interface{}); ok {
							contentList = append(contentList, m)
						}
					}
				}
			}
		}
	}

	// 2. Fallbacks for top-level keys
	if content == "" {
		if text, ok := result["content"].(string); ok && text != "" {
			content = text
		} else if md, ok := result["markdown"].(string); ok && md != "" {
			content = md
		}
	}

	if len(contentList) == 0 {
		if cl, ok := result["content_list"].([]interface{}); ok {
			for _, item := range cl {
				if m, ok := item.(map[string]interface{}); ok {
					contentList = append(contentList, m)
				}
			}
		}
	}

	if content == "" && len(contentList) == 0 {
		return nil, fmt.Errorf("md_content or content_list not found in task result")
	}

	return &UnlimitedOCRTaskResult{
		Markdown:    content,
		ContentList: contentList,
	}, nil
}
