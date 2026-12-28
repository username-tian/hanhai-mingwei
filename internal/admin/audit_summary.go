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

package admin

// 工单 P0-1: 列表、详情和导出共用的摘要投影。历史事件在源头停用内容采集
// 之前可能带着请求体/问题/回答的原文——展示与导出一律先经过这里：复制事件
// （不改存储里的原事件，校验链不受影响），Detail 只留白名单字段，其余一律
// 丢弃（默认拒绝）。导出在文件头注明脱敏，不声称是可验证的完整原始链。

import (
	"encoding/json"

	"hanhai-mingwei/internal/audit"
)

// summaryDetailKeys are the detail keys the summary projection keeps.
// Everything else — request bodies, questions, answers, provider messages,
// anything a historical producer stuffed into Detail — is dropped.
var summaryDetailKeys = map[string]struct{}{
	// Model-call whitelist (gateway audit).
	"model_name": {}, "provider_name": {}, "model_type": {},
	"prompt_tokens": {}, "completion_tokens": {}, "total_tokens": {},
	"elapsed_ms": {}, "succeeded": {}, "poll": {},
	"thinking": {}, "thinking_supported": {},
}

// summarizeEvent copies one event and replaces its Detail with the summary
// projection. The stored event is never touched.
func summarizeEvent(event audit.Event) audit.Event {
	out := event
	// Legacy events may carry free-form provider responses in either field.
	out.Error = ""
	if event.StatusCode >= 400 || event.Error != "" {
		out.Error = "operation_failed"
		if event.Category == audit.CategoryModel {
			out.Error = "model_call_failed"
		}
	}
	if len(event.Detail) == 0 {
		return out
	}
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(event.Detail, &detail); err != nil {
		// A Detail that does not parse is not shown at all.
		out.Detail = audit.DetailOf(map[string]any{"summarized": true})
		return out
	}
	kept := make(map[string]json.RawMessage, len(detail))
	for key, value := range detail {
		if _, ok := summaryDetailKeys[key]; ok && event.Category == audit.CategoryModel {
			kept[key] = value
		}
	}
	kept["summarized"] = json.RawMessage(`true`)
	out.Detail = audit.DetailOf(kept)
	return out
}

// summarizeEvents projects a page of events.
func summarizeEvents(events []audit.Event) []audit.Event {
	out := make([]audit.Event, 0, len(events))
	for _, event := range events {
		out = append(out, summarizeEvent(event))
	}
	return out
}

// auditExportNote is the first line of every export: the file is a SUMMARY
// projection, not the verifiable original chain.
const auditExportNote = `{"export_note":"本导出为脱敏摘要投影：请求体、问题与回答原文已移除；完整性以审计链校验接口为准，本文件不能替代原始链。"}`
