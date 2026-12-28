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

package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"hanhai-mingwei/internal/common"
)

// MarshalJSON writes a frame with the fields that are set, and only those.
//
// A delta is written as text when it is text. A driver that streams bytes a
// caller is meant to hear rather than read, the audio of a speech synthesis,
// hands them over in the same string: JSON cannot carry such a string as
// text, because it only holds well-formed UTF-8, so the frame carries it
// base64-encoded under its own name and it arrives byte for byte.
func (f StreamFrame) MarshalJSON() ([]byte, error) {
	fields := map[string]json.RawMessage{}
	set := func(name string, value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode the %s of a stream frame: %w", name, err)
		}
		fields[name] = raw
		return nil
	}
	for name, delta := range map[string]*string{"answer": f.Answer, "reason": f.Reason} {
		if delta == nil {
			continue
		}
		if utf8.ValidString(*delta) {
			if err := set(name, *delta); err != nil {
				return nil, err
			}
			continue
		}
		if err := set(name+"_b64", base64.StdEncoding.EncodeToString([]byte(*delta))); err != nil {
			return nil, err
		}
	}
	if f.Usage != nil {
		if err := set("usage", *f.Usage); err != nil {
			return nil, err
		}
	}
	if len(f.ToolCalls) > 0 {
		if err := set("tool_calls", f.ToolCalls); err != nil {
			return nil, err
		}
	}
	if f.Error != nil {
		if err := set("error", *f.Error); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("encode a stream frame: %w", err)
	}
	return raw, nil
}

// Delta is a frame as the reader of a stream receives it.
type Delta struct {
	// Answer and Reason are what the model produced since the frame before,
	// each nil when it produced none.
	Answer *string
	Reason *string
	// Usage is the usage of the whole call. It is set on the last frame of a
	// call that ran to its end.
	Usage *common.ModelUsage
	// ToolCalls is the tool calls the model made during the stream. It is set
	// on the last frame when it made any.
	ToolCalls []map[string]any
	// Error is why the stream ended early. It is set on the last frame of a
	// call that failed.
	Error *Error
}

// End says whether this is the last frame of the stream.
func (d Delta) End() bool {
	return d.Usage != nil || d.Error != nil
}

type deltaFields struct {
	Answer    *string            `json:"answer"`
	AnswerB64 []byte             `json:"answer_b64"`
	Reason    *string            `json:"reason"`
	ReasonB64 []byte             `json:"reason_b64"`
	Usage     *common.ModelUsage `json:"usage"`
	ToolCalls []map[string]any   `json:"tool_calls"`
	Error     *Error             `json:"error"`
}

// DecodeFrame reads one frame of a stream. A frame that is not an object, or
// names no field, is not a frame the gateway sends.
func DecodeFrame(raw []byte) (Delta, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return Delta{}, fmt.Errorf("a stream frame is not an object: %.200q", raw)
	}
	var fields deltaFields
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Delta{}, fmt.Errorf("read a stream frame: %w", err)
	}
	delta := Delta{Answer: fields.Answer, Reason: fields.Reason, Usage: fields.Usage, ToolCalls: fields.ToolCalls, Error: fields.Error}
	if len(fields.AnswerB64) > 0 {
		answer := string(fields.AnswerB64)
		delta.Answer = &answer
	}
	if len(fields.ReasonB64) > 0 {
		reason := string(fields.ReasonB64)
		delta.Reason = &reason
	}
	return delta, nil
}
