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

package component

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A retrieval that found nothing answers the model with "No results.", and a
// model that then writes from its own knowledge opens its answer by repeating
// that, in English, to a reader who asked in Chinese:
//
//	No results. Write generically.知识库中未检索到……
//
// The answer goes on to say the same thing in its own words, so the echo is
// dropped from the front. Only the echo: an answer that really is in English
// ("No results were found for ...") keeps its opening, which is why what
// follows the echo has to be text that is not Latin.
var retrievalEcho = regexp.MustCompile(
	`^\s*\**\s*No results?\.?\s*\**\s*(?:\**\s*Write (?:an? )?generic(?:ally)?(?: (?:answer|response|reply))?[.!。]?\s*\**\s*)?`,
)

// isLatin reports whether the first rune of text is a letter or digit written
// in the Latin alphabet.
func isLatin(text string) bool {
	r, _ := utf8.DecodeRuneInString(text)
	return r != utf8.RuneError && unicode.Is(unicode.Latin, r)
}

// stripRetrievalEcho removes the "No results." the model repeated from an
// empty retrieval from the front of an answer.
func stripRetrievalEcho(content string) string {
	loc := retrievalEcho.FindStringIndex(content)
	if loc == nil {
		return content
	}
	rest := strings.TrimLeftFunc(content[loc[1]:], unicode.IsSpace)
	if rest == "" || isLatin(rest) {
		return content
	}
	return rest
}
