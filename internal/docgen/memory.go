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
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

// The design memory: what a user rejected before, so that the next document
// does not go there again.

// Rejection is a direction a user rejected, and why.
type Rejection struct {
	// Direction is the look that was rejected, as it can be named to a model.
	Direction string `json:"direction"`
	// Reason is what the user said against it.
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Memory keeps a user's rejections.
type Memory interface {
	// Rejected lists what the user rejected, oldest first, and names the
	// memory they were kept in. The name is empty when the user has none.
	Rejected(ctx context.Context, userID string) (memoryID string, rejected []Rejection, err error)
	// Reject records that the user rejected a direction.
	Reject(ctx context.Context, userID string, rejection Rejection) error
}

// vagueWords say a feedback is about the look without saying what is wrong
// with it.
var vagueWords = []string{"不好看", "难看", "不满意", "换个风格", "换一种风格", "换风格", "太丑", "丑"}

// rejectedLookWords say a feedback is against the look of the document itself,
// not against one colour of it: what it rejects is a look to stay away from.
// Naming a colour, a type or a layout is asking for another one, and praising
// one is no rejection at all; neither is kept against the document's theme.
var rejectedLookWords = []string{"不喜欢", "不要这种", "太素", "太花", "太暗", "太亮", "版式", "布局"}

// isVague says a feedback does not say what is wrong: the user only said it is
// not good. Such a revision asks the vision model first, changes the style,
// and offers tags.
func isVague(feedback string) bool {
	if utf8.RuneCountInString(feedback) > 24 {
		return false
	}
	return saysAny(feedback, vagueWords)
}

// rejectsLook says a feedback is against the look of the document: what it
// rejected is worth remembering.
func rejectsLook(feedback string) bool {
	return isVague(feedback) || saysAny(feedback, rejectedLookWords)
}

func saysAny(feedback string, words []string) bool {
	for _, word := range words {
		if strings.Contains(feedback, word) {
			return true
		}
	}
	return false
}

// RejectionOf is the look of a document as it is remembered when the user
// rejects it: its theme in words. feedback is what the user said.
func RejectionOf(content *Content, feedback string, at time.Time) Rejection {
	direction := "系统默认风格"
	if content != nil && content.Theme != "" {
		direction = content.Theme
		for _, theme := range Themes {
			if theme.ID == content.Theme {
				direction = theme.Label + "（" + theme.ID + "）"
			}
		}
	}
	if said := utf8.RuneCountInString(feedback); said > 200 {
		feedback = string([]rune(feedback)[:200])
	}
	return Rejection{Direction: direction, Reason: feedback, At: at}
}
