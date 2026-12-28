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

package gateway

import (
	"strings"

	"hanhai-mingwei/internal/modelconfig"
)

// ThinkingParams returns the request fields that switch a model's thinking on
// or off in a dialect, and whether the dialect is one the gateway knows. The
// fields go into ChatConfig.ExtraBody, which the OpenAI-compatible drivers
// merge into the request body after their own defaults.
//
// The empty dialect adds nothing and reports true: the driver's own mapping
// for the provider decides. An unknown dialect adds nothing either and
// reports false, so a caller can tell a mistagged model from an untagged one.
func ThinkingParams(dialect string, enabled bool) (map[string]any, bool) {
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case "":
		return nil, true
	case modelconfig.DialectZhipu:
		state := "disabled"
		if enabled {
			state = "enabled"
		}
		return map[string]any{"thinking": map[string]any{"type": state}}, true
	case modelconfig.DialectQwen:
		return map[string]any{
			"enable_thinking":      enabled,
			"chat_template_kwargs": map[string]any{"enable_thinking": enabled},
		}, true
	case modelconfig.DialectOpenRouter:
		return map[string]any{"reasoning": map[string]any{"enabled": enabled}}, true
	default:
		return nil, false
	}
}
