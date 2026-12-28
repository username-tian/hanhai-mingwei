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
	"encoding/json"
	"strings"
)

// Limits of reading a model's JSON. The repair is bounded: past these, the
// answer is given up and the model is asked again.
const (
	maxAnswerBytes  = 8 << 20
	maxRepairEdits  = 4000
	maxCandidates   = 64
	maxRepairPasses = 3
)

const reasonNothingUsable = "no JSON value with the required structure found in the model answer"

// extractJSON reads the first JSON value out of a model's answer, which may
// wrap it in prose and a code fence and may get its brackets wrong.
//
// What is repaired, in one pass over the text: closing brackets of the wrong
// type, a closing bracket that is missing before the next element, a stray
// closing bracket, a string that was cut by a missing quote or by a line
// break, quotes inside strings, line breaks inside strings, single quotes
// around strings, unquoted keys, and commas before a closing bracket. Nothing
// else is guessed at.
//
// What is never done: an answer whose JSON does not close is not closed up.
// It was cut off, and closing it would pass half a document off as a whole
// one. Nor is an inner object ever taken for the answer: a value that parses
// but is not of the required shape is refused, and the search goes on only
// past it, never into it.
//
// accept decides whether a parsed value has the shape the caller needs. notes
// says what was repaired, for the caller to pass on.
func extractJSON(text string, accept func(any) bool) (value any, notes []string, err error) {
	if len(text) > maxAnswerBytes {
		return nil, nil, redo("the model answer is longer than what is read")
	}
	body := answerBody(text)
	from := 0
	for range maxCandidates {
		start := indexStart(body, from)
		if start < 0 {
			break
		}
		repaired, end, edits, state := repairJSON(body, start)
		switch state {
		case repairOpen:
			// The value never closes as the model wrote it: the output was
			// cut off, and closing it would pass part of a document off as a
			// whole one.
			return nil, notes, trunc("the JSON in the model answer never closes: the output is truncated")
		case repairOverrun:
			return nil, notes, redo("the JSON in the model answer is too damaged to repair")
		}
		if edits > 0 {
			notes = append(notes, "the model's JSON was repaired")
		}
		value, parseErr := parseRepaired(repaired, accept)
		if parseErr == nil {
			// More elements right after the value mean the value was closed
			// early by a stray bracket: taking it would take part of the
			// document for the whole.
			if continuesStructurally(body, end) {
				return nil, notes, redo("the JSON in the model answer is followed by more elements: brackets are mismatched")
			}
			return value, notes, nil
		}
		if end <= start {
			end = start + 1
		}
		from = end
	}
	return nil, notes, redo(reasonNothingUsable)
}

// parseRepaired reads a repaired value, and says whether it is of the
// required shape. A value that reads but is not of the shape is a failure
// like one that does not read.
func parseRepaired(repaired string, accept func(any) bool) (any, error) {
	text := repaired
	for range maxRepairPasses {
		value, err := parseJSON(text)
		if err == nil {
			if accept != nil && !accept(value) {
				return nil, redo(reasonNothingUsable)
			}
			return value, nil
		}
		// What the first pass closed may have exposed damage it could not
		// see: read the repaired text again.
		again, _, _, state := repairJSON(text, indexStart(text, 0))
		if state != repairClosed || again == text {
			break
		}
		text = again
	}
	return nil, redo(reasonNothingUsable)
}

// parseJSON reads one JSON value, which is an object or an array. Numbers
// stay as written.
func parseJSON(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	switch value.(type) {
	case map[string]any, []any:
		return value, nil
	default:
		return nil, redo(reasonNothingUsable)
	}
}

// answerBody is an answer without its reasoning and without the code fence
// around its JSON.
func answerBody(text string) string {
	// A reasoning block has no place in an answer. One that was closed is
	// dropped with what came before it; one that was never closed means the
	// answer is still reasoning, and was cut off there.
	if index := strings.LastIndex(strings.ToLower(text), "</think>"); index >= 0 {
		text = text[index+len("</think>"):]
	} else if strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "<think>") {
		return ""
	}
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			kept = append(kept, "")
			continue
		}
		kept = append(kept, line)
	}
	body := strings.Join(kept, "\n")
	// JSON in single backticks: `{...}`.
	trimmed := strings.TrimSpace(body)
	if strings.HasPrefix(trimmed, "`") && strings.HasSuffix(trimmed, "`") && len(trimmed) > 1 {
		trimmed = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
	}
	return trimmed
}

// indexStart is where the next JSON value begins, at a brace or bracket.
func indexStart(text string, from int) int {
	brace, bracket := strings.IndexByte(text[from:], '{'), strings.IndexByte(text[from:], '[')
	switch {
	case brace < 0:
		if bracket < 0 {
			return -1
		}
		return from + bracket
	case bracket < 0 || brace < bracket:
		return from + brace
	default:
		return from + bracket
	}
}

// continuesStructurally reports whether more JSON elements follow a closed
// value at once: a comma and then an object, an array or a string. Prose does
// not continue that way.
func continuesStructurally(text string, end int) bool {
	next := skipSpace(text, end)
	if next >= len(text) || text[next] != ',' {
		return false
	}
	next = skipSpace(text, next+1)
	return next < len(text) && (text[next] == '{' || text[next] == '[' || text[next] == '"')
}

func skipSpace(text string, index int) int {
	for index < len(text) {
		switch text[index] {
		case ' ', '\t', '\n', '\r':
			index++
		default:
			return index
		}
	}
	return index
}

// How a pass of the repair ended.
type repairState int

const (
	repairClosed  repairState = iota // the value closed
	repairOpen                       // the text ended inside the value
	repairOverrun                    // more damage than is repaired
)

// repairJSON rewrites the value that starts at start of text. It returns the
// value as rewritten, where it ended in text, how many things were changed,
// and how the pass ended.
func repairJSON(text string, start int) (value string, end int, edits int, state repairState) {
	r := rewriter{stack: make([]byte, 0, 32)}
	state = r.run(text, start)
	return r.out.String(), r.end, r.edits, state
}

// rewriter is one pass over a JSON value.
type rewriter struct {
	out   strings.Builder
	stack []byte
	// quote is the quote character of the string being read.
	quote byte
	inStr bool
	// justClosed says the last thing written was the end of a value: what
	// starts next needs a comma before it.
	justClosed bool
	// expectKey says a key may start here, inside an object.
	expectKey bool
	edits     int
	end       int
}

func (r *rewriter) put(text string) { r.out.WriteString(text) }

// putByte writes one byte of the text as it is. A byte of a character in
// UTF-8 is not a character: writing it as one would turn the text into
// something else.
func (r *rewriter) putByte(ch byte) { r.out.WriteByte(ch) }

func (r *rewriter) pop() byte {
	last := r.stack[len(r.stack)-1]
	r.stack = r.stack[:len(r.stack)-1]
	return last
}

func (r *rewriter) top() byte {
	if len(r.stack) == 0 {
		return 0
	}
	return r.stack[len(r.stack)-1]
}

// edit counts one change, and says when there have been too many.
func (r *rewriter) edit() bool {
	r.edits++
	return r.edits > maxRepairEdits
}

func closerOf(opener byte) byte {
	if opener == '{' {
		return '}'
	}
	return ']'
}

func openerOf(closer byte) byte {
	if closer == '}' {
		return '{'
	}
	return '['
}

func isStructural(ch byte) bool {
	return ch == ',' || ch == '}' || ch == ']' || ch == ':'
}

// run rewrites from start to the end of the value.
func (r *rewriter) run(text string, start int) repairState {
	i := start
	for i < len(text) {
		ch := text[i]
		if r.inStr {
			i = r.inString(text, i)
			if r.edits > maxRepairEdits {
				return repairOverrun
			}
			continue
		}
		switch ch {
		case '"', '\'':
			// A string right after a value: the comma between them is missing.
			if r.justClosed {
				if r.edit() {
					return repairOverrun
				}
				r.put(",")
			}
			r.inStr, r.quote = true, ch
			r.put(`"`)
			if ch == '\'' {
				if r.edit() {
					return repairOverrun
				}
			}
			i++
		case '{', '[':
			if r.justClosed {
				if r.edit() {
					return repairOverrun
				}
				r.put(",")
			}
			r.stack = append(r.stack, ch)
			r.putByte(ch)
			r.justClosed, r.expectKey = false, ch == '{'
			i++
		case '}', ']':
			if len(r.stack) == 0 {
				// A bracket that closes nothing.
				if r.edit() {
					return repairOverrun
				}
				i++
				continue
			}
			if r.top() != openerOf(ch) {
				if r.spuriousCloser(text, i, ch) {
					if r.edit() {
						return repairOverrun
					}
					i++
					continue
				}
				if !r.hasOpener(openerOf(ch)) {
					if r.edit() {
						return repairOverrun
					}
					i++
					continue
				}
				// The bracket the model wrote belongs to a container further
				// out: what is open in between is closed first, each with the
				// bracket of its own kind.
				for r.top() != openerOf(ch) {
					if r.edit() {
						return repairOverrun
					}
					r.putByte(closerOf(r.pop()))
				}
			}
			r.pop()
			r.putByte(ch)
			i++
			if len(r.stack) == 0 {
				r.end = i
				return repairClosed
			}
			r.justClosed, r.expectKey = true, r.top() == '{'
		case ',':
			next := skipSpace(text, i+1)
			if next >= len(text) {
				r.put(",")
				i++
				continue
			}
			// A comma before a closing bracket.
			if text[next] == '}' || text[next] == ']' {
				if r.edit() {
					return repairOverrun
				}
				i++
				continue
			}
			// A comma followed by an object or an array can only continue an
			// array, so an object still open here is missing its brace.
			if text[next] == '{' || text[next] == '[' {
				for r.top() == '{' {
					if r.edit() {
						return repairOverrun
					}
					r.put("}")
					r.pop()
				}
				if len(r.stack) == 0 {
					// That closed the value itself: what follows the comma
					// is not part of it.
					r.end = i
					return repairClosed
				}
			}
			r.put(",")
			r.justClosed, r.expectKey = false, r.top() == '{'
			i++
		case ':':
			r.put(":")
			r.justClosed, r.expectKey = false, false
			i++
		default:
			// A key written without quotes: {theme: "navy"}.
			if r.expectKey && isNameStart(ch) {
				after := scanName(text, i)
				if colon := skipSpace(text, after); colon < len(text) && text[colon] == ':' {
					if r.edit() {
						return repairOverrun
					}
					r.put(`"` + text[i:after] + `"`)
					i = after
					continue
				}
			}
			r.putByte(ch)
			i++
		}
	}
	// The text ended inside the value.
	return repairOpen
}

// spuriousCloser reports whether the bracket at index, which does not match
// what is open, only stands in the way: an element of the open array follows
// it. The bracket is the model confusing } with ]; dropping it keeps every
// element of the array.
func (r *rewriter) spuriousCloser(text string, index int, closer byte) bool {
	next := skipSpace(text, index+1)
	if next >= len(text) || text[next] != ',' {
		return false
	}
	next = skipSpace(text, next+1)
	return next < len(text) && (text[next] == '{' || text[next] == '[')
}

// hasOpener says whether an opener is open somewhere, below the top.
func (r *rewriter) hasOpener(opener byte) bool {
	for i := len(r.stack) - 1; i >= 0; i-- {
		if r.stack[i] == opener {
			return true
		}
	}
	return false
}

// inString reads a string from wherever the previous iteration stopped, and
// returns where to go on.
func (r *rewriter) inString(text string, i int) int {
	ch := text[i]
	switch {
	case ch == '\\':
		if i+1 >= len(text) {
			r.put(`\\`)
			return i + 1
		}
		following := text[i+1]
		switch {
		case following == 'u' && i+5 < len(text) && isHex(text[i+2:i+6]):
			r.put(text[i : i+6])
			return i + 6
		case strings.IndexByte(`"\/bfnrt`, following) >= 0:
			r.put(text[i : i+2])
			return i + 2
		default:
			// An escape JSON does not have, such as \' or \x: the backslash
			// is a character of the text.
			if r.edit() {
				return i
			}
			r.put(`\\`)
			return i + 1
		}
	case ch == r.quote:
		after := skipSpace(text, i+1)
		if after < len(text) && text[after] == ':' {
			// The name of a field.
			r.put(`"`)
			r.inStr = false
			return i + 1
		}
		if after >= len(text) || isStructural(text[after]) {
			// The string ends here, and it is a value: what starts next
			// needs a comma before it.
			r.put(`"`)
			r.inStr = false
			r.justClosed = true
			return i + 1
		}
		// A quote inside the text.
		if r.edit() {
			return i
		}
		r.put(`\"`)
		return i + 1
	case ch == '\n' || ch == '\r':
		if stringCutHere(text, i) >= 0 {
			// The string was never closed and the next line goes on with the
			// structure: it ends here.
			if r.edit() {
				return i
			}
			r.put(`"`)
			r.inStr = false
			r.justClosed = true
			return i
		}
		if r.edit() {
			return i
		}
		if ch == '\r' && i+1 < len(text) && text[i+1] == '\n' {
			i++
		}
		// A line break the text of the string has: it is kept, escaped.
		r.put(`\n`)
		return i + 1
	case ch < 0x20 || ch == 0x7f:
		if r.edit() {
			return i
		}
		r.put(escapeControl(ch))
		return i + 1
	default:
		if r.quote == '\'' && ch == '"' {
			if r.edit() {
				return i
			}
			r.put(`\"`)
		} else {
			r.putByte(ch)
		}
		return i + 1
	}
}

// stringCutHere reports where a string that was never closed ends: at a line
// break after which a key or a bracket follows. It is -1 when the line break
// belongs to the text.
func stringCutHere(text string, index int) int {
	line := index + 1
	if line < len(text) && text[line] == '\n' {
		line++
	}
	for line < len(text) && (text[line] == ' ' || text[line] == '\t') {
		line++
	}
	if line >= len(text) {
		return -1
	}
	switch text[line] {
	case '{', '[', '}', ']':
		return index
	case '"':
		// "key": — the name of the next field.
		end := scanQuoted(text, line)
		colon := skipSpace(text, end)
		if colon < len(text) && text[colon] == ':' {
			return index
		}
	}
	return -1
}

// scanQuoted is where a double-quoted string that starts at index ends, just
// after its closing quote.
func scanQuoted(text string, index int) int {
	for i := index + 1; i < len(text); i++ {
		if text[i] == '\\' {
			i++
			continue
		}
		if text[i] == '"' {
			return i + 1
		}
	}
	return len(text)
}

// isNameStart says a byte can start a name written without quotes.
func isNameStart(ch byte) bool {
	return isNameByte(ch) && !(ch >= '0' && ch <= '9')
}

// isNameByte says a byte can be part of a name: a letter, a digit, an
// underscore, a dollar sign, or any byte of a multi-byte character.
func isNameByte(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '$' || ch >= 0x80
}

// scanName is where a name that starts at index ends.
func scanName(text string, index int) int {
	i := index
	for i < len(text) && isNameByte(text[i]) {
		i++
	}
	return i
}

// isHex says whether four hexadecimal digits follow.
func isHex(text string) bool {
	if len(text) != 4 {
		return false
	}
	for i := 0; i < len(text); i++ {
		if strings.IndexByte(hexDigits, text[i]) < 0 {
			return false
		}
	}
	return true
}

// hexDigits are the digits of a Unicode escape.
const hexDigits = "0123456789abcdefABCDEF"

func escapeControl(ch byte) string {
	switch ch {
	case '\t':
		return `\t`
	case 0x7f:
		return `\u007f`
	}
	return `\u00` + string(hexDigits[ch>>4]) + string(hexDigits[ch&0x0f])
}
