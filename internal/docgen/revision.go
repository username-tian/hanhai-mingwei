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
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// What a revision and a critique say, read out of the model's answer.

// revisionKeys and critiqueKeys are what a revision and a critique have at
// their top.
var (
	revisionKeys = map[string]bool{
		"changes": true, "question": true, "pages": true, "deck": true,
		"document": true, "doc": true, "slides": true, "html": true,
		"workbook": true, "sheets": true, "edits": true,
	}
	// wholeKeys name the whole of a document in a revision: where one is
	// written, the blocks it also lists give way to it.
	wholeKeys    = map[string]bool{"deck": true, "document": true, "doc": true, "workbook": true}
	critiqueKeys = map[string]bool{"issues": true, "problems": true, "suggestions": true, "direction": true}
	// locateKeys are what the first round of a long revision's answer has at
	// its top.
	locateKeys = map[string]bool{"pieces": true, "blocks": true, "indexes": true, "indices": true, "question": true}
)

// prepareRevision reads a model's revision of a document: the whole of it
// again, the pages or the blocks that changed, or a question to the user.
func prepareRevision(text string, format Format, kind Kind) (*Spec, error) {
	value, notes, err := extractJSON(text, func(value any) bool { return namesTop(value, revisionKeys) })
	if err != nil {
		return nil, err
	}
	object, _ := value.(map[string]any)
	if inner, wrapped := Unwrap(object); wrapped && !hasKey(object, revisionKeys) {
		object = inner
	}
	spec := &Spec{}
	// A revision may change the style with or without the whole content.
	spec.Theme = ThemeID(firstOf(object, "theme", "style"))
	if items, ok := value.([]any); ok && partialShape(items) {
		// The changed pages as a list, with nothing around them.
		if spec.Changed, err = changedPages(items, &notes); err != nil {
			return nil, err
		}
		return spec, nil
	}
	if question, ok := objectOf(object["question"]); ok {
		spec.Question = newEitherOr(question)
	}
	spec.Changes = newChanges(object["changes"])

	// Only the pages that changed, each saying which page it replaces.
	if items, ok := arrayOf(object["pages"]); ok && partialShape(items) {
		if spec.Changed, err = changedPages(items, &notes); err != nil {
			return nil, err
		}
		if len(spec.Changes) == 0 {
			return nil, redo("the revision does not say what it changed")
		}
		return spec, nil
	}

	// Only what changed of a text document: the blocks it holds, each saying
	// which block it replaces; for one written as markup, the pieces of its
	// pages, each saying what it replaces or, by its number, which piece it
	// replaces. A small change is a small answer, where the whole document again
	// is cut off or miswritten.
	if items, ok := arrayOf(object["edits"]); ok && !hasKey(object, wholeKeys) {
		blocks, pieces, replacements, err := changedEdits(items, &notes)
		if err != nil {
			return nil, err
		}
		if len(blocks)+len(pieces)+len(replacements) == 0 {
			return nil, redo("the revision does not say what it changed")
		}
		spec.Edited, spec.Pieces, spec.Replaced, spec.Heading = blocks, pieces, replacements, headingOf(object)
		if len(spec.Changes) == 0 {
			// What was changed is read off the edits where it was not said.
			if len(pieces)+len(replacements) == 0 {
				indexes := make([]int, len(blocks))
				for i, edit := range blocks {
					indexes[i] = edit.Index
				}
				spec.Changes = []Change{{What: "修改了第 " + joinPages(indexes) + " 块"}}
			} else {
				spec.Changes = []Change{{What: "改了 " + strconv.Itoa(len(blocks)+len(pieces)+len(replacements)) + " 处"}}
			}
		}
		spec.Notes = notes
		return spec, nil
	}

	whole := object
	if inner, ok := objectOf(firstOf(object, "deck", "document", "doc", "workbook")); ok {
		// The theme may stand next to what it styles.
		if _, has := inner["theme"]; !has {
			if theme, has := object["theme"]; has {
				inner["theme"] = theme
			}
		}
		// So may the deck's own name: a revision is asked for {theme, changes,
		// deck}, and a deck written without it keeps the name given beside it.
		for _, key := range []string{"title", "subtitle", "meta"} {
			if value, has := object[key]; has {
				if _, written := inner[key]; !written {
					inner[key] = value
				}
			}
		}
		whole = inner
	}
	answerSource := any(whole)
	if whole == nil && format.IsSheet() {
		// A spreadsheet may answer its sheets as a list, with nothing around them.
		answerSource = value
	}
	answer, err := specFromAnswer(answerSource, notes, format, kind, keyOrder(text))
	if err != nil {
		// A question is a revision too: the model asked instead of guessing.
		if spec.Question != nil {
			return spec, nil
		}
		return nil, err
	}
	if len(spec.Changes) == 0 {
		return nil, redo("the revision does not say what it changed")
	}
	// It asked and answered at once: the answer is what the user gets.
	spec.Question = nil
	spec.Content, spec.Notes = answer.Content, answer.Notes
	return spec, nil
}

// namesTop says a JSON value is a list, or an object that names what a
// revision or a critique holds, or one key wrapped around either.
func namesTop(value any, keys map[string]bool) bool {
	switch typed := value.(type) {
	case []any:
		return true
	case map[string]any:
		if hasKey(typed, keys) {
			return true
		}
		inner, wrapped := Unwrap(typed)
		return wrapped && hasKey(inner, keys)
	}
	return false
}

func hasKey(object map[string]any, keys map[string]bool) bool {
	for key := range object {
		if keys[key] {
			return true
		}
	}
	return false
}

// prepareLocate reads which pieces of a long document the model names to
// change, from the outline it read: a list of numbers, each at least 1. What is
// no number, or not positive, is dropped; where nothing is left, or where the
// model asked the user instead, that is what comes back.
func prepareLocate(text string) (*Spec, error) {
	value, _, err := extractJSON(text, func(value any) bool { return namesTop(value, locateKeys) })
	if err != nil {
		return nil, err
	}
	object, _ := value.(map[string]any)
	if inner, wrapped := Unwrap(object); wrapped && !hasKey(object, locateKeys) {
		object = inner
	}
	spec := &Spec{}
	if question, ok := objectOf(object["question"]); ok {
		spec.Question = newEitherOr(question)
		if spec.Question != nil {
			return spec, nil
		}
	}
	items, _ := arrayOf(firstOf(object, "pieces", "blocks", "indexes", "indices"))
	if object == nil {
		// The numbers as a list, with nothing around them.
		items, _ = value.([]any)
	}
	for _, item := range items {
		if named, ok := item.(map[string]any); ok {
			item = firstOf(named, "index", "number", "no", "序号")
		}
		if number := pageNumber(item); number >= 1 && !slices.Contains(spec.Named, number) {
			spec.Named = append(spec.Named, number)
		}
	}
	if len(spec.Named) == 0 {
		return nil, redo("name at least one piece of the document to change, by its index")
	}
	slices.Sort(spec.Named)
	return spec, nil
}

// keepDeckName carries a deck's own name over to its revised version. The name
// of the deck is asked for beside its slides, so an answer that writes the
// slides alone says nothing about it: what it had, it keeps. Without it the
// revised deck would have no name while the first version had one: no cover
// made for it, and no running header above its pages.
func keepDeckName(previous, revised *Content) {
	if previous == nil || revised == nil || previous.Deck == nil || revised.Deck == nil {
		return
	}
	if revised.Deck.Title == "" {
		revised.Deck.Title = previous.Deck.Title
	}
	if revised.Deck.Subtitle == "" {
		revised.Deck.Subtitle = previous.Deck.Subtitle
	}
	if revised.Deck.Meta == "" {
		revised.Deck.Meta = previous.Deck.Meta
	}
}

// within says every piece a locate names is one of the count pieces of the
// document.
func (s *Spec) within(count int) error {
	for _, piece := range s.Named {
		if piece > count {
			return redo(fmt.Sprintf("piece %d does not exist: the document has %d pieces", piece, count))
		}
	}
	return nil
}

// changesOnly says a revision changes nothing but the pieces it was shown, each
// by its index: not the document as a whole, not a page, and not text it
// quotes. The second round of a long revision keeps to what it read.
func (s *Spec) changesOnly(shown []int) error {
	if s.Document != nil || len(s.Changed) > 0 {
		return redo("change only the pieces you were shown, each by its index: not the whole document and not a page")
	}
	if len(s.Replaced) > 0 {
		return redo("do not change a page by quoting its text: change only the pieces you were shown, each by its index")
	}
	allowed := make(map[int]bool, len(shown))
	for _, piece := range shown {
		allowed[piece] = true
	}
	for _, edit := range s.Edited {
		if !allowed[edit.Index] {
			return redo(fmt.Sprintf("piece %d was not shown to be changed; change only the pieces you were shown", edit.Index))
		}
	}
	for _, piece := range s.Pieces {
		if !allowed[piece.Index] {
			return redo(fmt.Sprintf("piece %d was not shown to be changed; change only the pieces you were shown", piece.Index))
		}
	}
	return nil
}

// newEitherOr reads the question a revision asks: two directions, and why it
// could not decide. It is nil unless there are two.
func newEitherOr(value any) *EitherOr {
	question, ok := objectOf(value)
	if !ok {
		return nil
	}
	either := EitherOr{
		A:   Text(firstOf(question, "a", "left", "option_a", "optionA", "方向一")),
		B:   Text(firstOf(question, "b", "right", "option_b", "optionB", "方向二")),
		Why: Text(firstOf(question, "why", "reason", "为什么")),
	}
	if either.A == "" || either.B == "" {
		return nil
	}
	return &either
}

var (
	// changeClause separates what a revision lists as changed.
	changeClause = regexp.MustCompile(`[；;\n]+`)
	// changeSentence ends a change when the revision wrote one sentence.
	changeSentence = regexp.MustCompile(`。`)
	// changeBecause joins what was changed to why.
	changeBecause = regexp.MustCompile(`(?:，|,)?\s*(?:因为|是为了|目的是|以便于|以便|从而|这样)`)
	// digits find a page number a model wrote in words.
	digits = regexp.MustCompile(`\d+`)
)

// newChanges reads what a revision says it changed: a list of what and why,
// a list of lines, or a sentence or two, as the model wrote them.
func newChanges(value any) []Change {
	var changes []Change
	switch typed := value.(type) {
	case string:
		clauses := changeClause.Split(typed, -1)
		if len(clauses) == 1 {
			clauses = changeSentence.Split(typed, -1)
		}
		for _, clause := range clauses {
			if clause = strings.TrimSpace(clause); clause != "" {
				changes = append(changes, splitChange(clause))
			}
		}
	case []any:
		for _, item := range typed {
			switch entry := item.(type) {
			case string:
				if entry = strings.TrimSpace(entry); entry != "" {
					changes = append(changes, splitChange(entry))
				}
			case map[string]any:
				if change, ok := changeOf(entry); ok {
					changes = append(changes, change)
				}
			}
		}
	case map[string]any:
		if change, ok := changeOf(typed); ok {
			changes = append(changes, change)
		}
	}
	return changes
}

// splitChange is one change written as a sentence: what, and why where the
// sentence says.
func splitChange(sentence string) Change {
	parts := changeBecause.Split(sentence, 2)
	change := Change{What: strings.TrimSpace(parts[0])}
	if len(parts) == 2 {
		change.Why = strings.TrimSpace(parts[1])
	}
	return change
}

// changeOf reads a change written as an object: what and why under their
// names, or one pair of which the key is what and the value is why.
func changeOf(object map[string]any) (Change, bool) {
	change := Change{
		What: Text(firstOf(object, "what", "change", "changed", "description", "改了什么")),
		Why:  Text(firstOf(object, "why", "reason", "because", "为什么")),
	}
	if change.What == "" && len(object) == 1 {
		for what, why := range object {
			change.What, change.Why = what, Text(why)
		}
	}
	return change, change.What != ""
}

// partialShape says a list holds the pages of a partial revision: every one
// of them says which page it replaces.
func partialShape(items []any) bool {
	if len(items) == 0 {
		return false
	}
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok || pageNumber(pageNamed(object)) < 1 {
			return false
		}
	}
	return true
}

// pageNamed is what a changed page says its page number is.
func pageNamed(object map[string]any) any {
	if number := firstOf(object, "page", "index", "number", "no", "页码"); number != nil {
		return number
	}
	// "slide" is the page's new content, unless it is the page's number.
	switch object["slide"].(type) {
	case json.Number, string:
		return object["slide"]
	}
	return nil
}

// pageNumber reads a page number wherever a model wrote one: a number, or a
// number in words. It is 0 when there is none.
func pageNumber(value any) int {
	switch typed := value.(type) {
	case json.Number:
		number, _ := typed.Int64()
		return int(number)
	case string:
		if number, err := json.Number(digits.FindString(typed)).Int64(); err == nil {
			return int(number)
		}
	}
	return 0
}

// changedPages reads the pages a partial revision replaces.
func changedPages(items []any, notes *[]string) ([]ChangedPage, error) {
	changed := make([]ChangedPage, 0, len(items))
	for _, item := range items {
		object, _ := item.(map[string]any)
		page := ChangedPage{Page: pageNumber(pageNamed(object))}
		if page.Page < 1 {
			return nil, redo("a changed page does not say which page it is")
		}
		content := firstOf(object, "html", "content")
		if html, ok := content.(string); ok && object["slide"] == nil {
			pages, err := markupPages(sanitizeHTML(html), "")
			if err != nil {
				return nil, err
			}
			if len(pages) != 1 {
				return nil, redo(fmt.Sprintf("page %d is replaced by %d pages; one page replaces one", page.Page, len(pages)))
			}
			page.Section = &pages[0]
		} else {
			source := object["slide"]
			if source == nil {
				// The page number sits inside the slide itself.
				source = object
			}
			deck := NewDeck(map[string]any{"slides": []any{source}}, notes)
			if len(deck.Slides) != 1 {
				return nil, redo(fmt.Sprintf("page %d has a title and nothing else", page.Page))
			}
			page.Slide = &deck.Slides[0]
		}
		changed = append(changed, page)
	}
	return changed, nil
}

// changedEdits reads what a partial revision of a text document replaces: its
// blocks; for one written as markup, pieces of its pages, by the text they
// replace or by their number. An edit that quotes the text it replaces is read
// so; what also says what stands in a block's place is a block, whatever else
// it says of the text.
func changedEdits(items []any, notes *[]string) ([]ChangedBlock, []ChangedPiece, []PageReplacement, error) {
	var blocks []ChangedBlock
	var pieces []ChangedPiece
	var replacements []PageReplacement
	for _, item := range items {
		object, _ := item.(map[string]any)
		switch {
		case firstOf(object, "find", "old", "search", "原文") != nil && firstOf(object, "blocks", "content", "block") == nil:
			replacement, err := pageReplacement(object)
			if err != nil {
				return nil, nil, nil, err
			}
			replacements = append(replacements, replacement)
		case firstOf(object, "html", "replace") != nil && firstOf(object, "blocks", "content", "block") == nil:
			piece, err := changedPiece(object)
			if err != nil {
				return nil, nil, nil, err
			}
			pieces = append(pieces, piece)
		default:
			edit, err := changedBlock(object, notes)
			if err != nil {
				return nil, nil, nil, err
			}
			blocks = append(blocks, edit)
		}
	}
	return blocks, pieces, replacements, nil
}

// changedPiece is one piece of a page set's markup a partial revision replaces
// by its number. It says which piece it replaces, and what stands in its place,
// which is nothing where the piece is removed.
func changedPiece(object map[string]any) (ChangedPiece, error) {
	piece := ChangedPiece{
		Index: pageNumber(firstOf(object, "index", "number", "no", "序号")),
		HTML:  markupOf(firstOf(object, "html", "replace")),
	}
	if piece.Index < 1 {
		return piece, redo("a changed piece does not say which piece it is")
	}
	return piece, nil
}

// pageReplacement reads one piece of a page a partial revision replaces: what
// stands in the page, and what stands in its place, which is nothing where it is
// removed. The page may be left out where the text stands on one page only.
func pageReplacement(object map[string]any) (PageReplacement, error) {
	replacement := PageReplacement{
		Page:    pageNumber(firstOf(object, "page", "number", "no", "页码")),
		Find:    markupOf(firstOf(object, "find", "old", "search", "原文")),
		Replace: markupOf(firstOf(object, "replace", "new", "replacement", "replace_with", "改后")),
	}
	if strings.TrimSpace(replacement.Find) == "" || replacement.Page < 0 {
		return replacement, redo("an edit says neither the text it replaces nor a page that exists")
	}
	return replacement, nil
}

// markupOf is what a model put where a piece of markup is asked for: a string
// as it is, however long, and a list of strings as its lines.
func markupOf(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if part, ok := item.(string); ok {
				parts = append(parts, part)
			}
		}
		return strings.Join(parts, "\n")
	}
	return Text(value)
}

// changedBlock is one block a partial revision of a text document replaces. It
// says by its index which block it replaces, and what stands in the block's
// place: a list of blocks, one block, the block written next to its index, or
// nothing, which removes it.
func changedBlock(object map[string]any, notes *[]string) (ChangedBlock, error) {
	edit := ChangedBlock{Index: pageNumber(firstOf(object, "index", "number", "no", "序号"))}
	if edit.Index < 1 {
		return edit, redo("a changed block does not say which block it is")
	}
	switch typed := firstOf(object, "blocks", "content", "block").(type) {
	case []any:
		edit.Blocks = coercedBlocks(typed, notes)
	case map[string]any, string:
		// One block where the list of them was asked for.
		edit.Blocks = coercedBlocks([]any{typed}, notes)
	default:
		// The block itself, as the model wrote it next to its index, or
		// nothing where the block is removed.
		if block, ok := newBlock(object); ok {
			edit.Blocks = []Block{block}
		}
	}
	return edit, nil
}

// replacedPages is the pages of a document after a partial revision: each edit
// replaces a piece of a page's markup with what stands in its place. The piece
// is found as it was quoted, and where the page lays its whitespace out
// differently, as the same markup. A piece that is not on the page it was said
// to be on is refused, and the model is asked again.
func replacedPages(pages []Page, replaced []PageReplacement) ([]Page, error) {
	pages = append([]Page(nil), pages...)
	for _, replacement := range replaced {
		found, err := locateMarkup(pages, replacement)
		if err != nil {
			return nil, err
		}
		pages[found.page].HTML = pages[found.page].HTML[:found.start] + strings.TrimSpace(replacement.Replace) + pages[found.page].HTML[found.end:]
	}
	return pages, nil
}

// swappedPages is the pages of a page set after a partial revision replaced
// pieces of their markup by number: each edit takes out one piece and puts
// what it wrote in its place. reworked are the pages the same revision replaced
// whole. A piece that is not there, one that two edits name, and one on a page
// replaced whole are refused, and the model is asked again.
func swappedPages(pages []Page, reworked []int, pieces []ChangedPiece) ([]Page, error) {
	if len(pieces) == 0 {
		return pages, nil
	}
	all := pagePieces(pages)
	pieces = append([]ChangedPiece(nil), pieces...)
	// From the last piece to the first, so that what is put in place of one
	// moves no piece another edit names.
	slices.SortFunc(pieces, func(a, b ChangedPiece) int { return b.Index - a.Index })
	named := make(map[int]bool, len(pieces))
	for _, piece := range pieces {
		if piece.Index > len(all) {
			return nil, redo(fmt.Sprintf("piece %d does not exist: the page set has %d pieces", piece.Index, len(all)))
		}
		if named[piece.Index] {
			return nil, redo(fmt.Sprintf("piece %d is replaced twice", piece.Index))
		}
		named[piece.Index] = true
		if at := all[piece.Index-1]; slices.Contains(reworked, at.page) {
			return nil, redo(fmt.Sprintf("page %d is replaced whole, and piece %d on it with it: replace the page or its pieces", at.page, piece.Index))
		}
	}
	for _, piece := range pieces {
		at := all[piece.Index-1]
		page := &pages[at.page-1]
		page.HTML = page.HTML[:at.start] + strings.TrimSpace(piece.HTML) + page.HTML[at.end:]
	}
	return pages, nil
}

// markupSpot is where a piece of markup stands: the page, and where on it.
type markupSpot struct {
	page, start, end int
}

// locateMarkup is where the piece an edit replaces stands in the pages: on the
// page it names, or where it names none, on the one page that holds it.
func locateMarkup(pages []Page, replacement PageReplacement) (markupSpot, error) {
	if replacement.Page > len(pages) {
		return markupSpot{}, redo(fmt.Sprintf("page %d does not exist: the document has %d pages", replacement.Page, len(pages)))
	}
	var found markupSpot
	holds := 0
	for i, page := range pages {
		if replacement.Page > 0 && i != replacement.Page-1 {
			continue
		}
		if start, end, ok := markupIndex(page.HTML, replacement.Find); ok {
			found, holds = markupSpot{page: i, start: start, end: end}, holds+1
		}
	}
	switch {
	case holds > 1:
		return markupSpot{}, redo("the text to replace stands on more than one page; say which page")
	case holds == 1:
		return found, nil
	case replacement.Page > 0:
		return markupSpot{}, redo(fmt.Sprintf("page %d does not hold the text to replace; quote it as it stands in the original", replacement.Page))
	}
	return markupSpot{}, redo("no page holds the text to replace; quote it as it stands in the original")
}

// markupIndex is where a piece of markup stands in a page: as it was quoted,
// and where it is not, as the same markup with its whitespace laid out
// differently. start and end are where it begins and ends.
func markupIndex(markup, find string) (start, end int, found bool) {
	find = strings.TrimSpace(find)
	if find == "" {
		return 0, 0, false
	}
	if at := strings.Index(markup, find); at >= 0 {
		return at, at + len(find), true
	}
	return indexIgnoringSpace(markup, find)
}

// indexIgnoringSpace is where find stands in markup where every run of
// whitespace may be another run: what is written on one line is found where it
// is written on several. Where only one of them has whitespace, it is not found.
func indexIgnoringSpace(markup, find string) (int, int, bool) {
	isSpace := func(r byte) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }
	for start := 0; start < len(markup); start++ {
		i, j := start, 0
		for j < len(find) && i < len(markup) {
			spaceMarkup, spaceFind := isSpace(markup[i]), isSpace(find[j])
			if spaceMarkup != spaceFind || (markup[i] != find[j] && !spaceMarkup) {
				break
			}
			if spaceMarkup {
				for i < len(markup) && isSpace(markup[i]) {
					i++
				}
				for j < len(find) && isSpace(find[j]) {
					j++
				}
				continue
			}
			i, j = i+1, j+1
		}
		if j == len(find) {
			return start, i, true
		}
	}
	return 0, 0, false
}

// coercedBlocks is a list of blocks as the document service reads them. A
// heading with nothing under it stays here: what stands under it may be a block
// that was already in the document.
func coercedBlocks(items []any, notes *[]string) []Block {
	blocks := make([]Block, 0, len(items))
	dropped := 0
	for _, item := range items {
		if block, ok := newBlock(item); ok {
			blocks = append(blocks, block)
		} else {
			dropped++
		}
	}
	if dropped > 0 {
		*notes = append(*notes, "有 "+strconv.Itoa(dropped)+" 个读不出来的段落，已丢弃")
	}
	return blocks
}

// headingOf is what a partial revision of a text document changes of its title,
// subtitle and meta. It is nil where it says none of them.
func headingOf(object map[string]any) *Document {
	heading := Document{
		Title:    Text(object["title"]),
		Subtitle: Text(firstOf(object, "subtitle", "sub_title")),
		Meta:     Text(firstOf(object, "meta", "author")),
	}
	if heading.Title == "" && heading.Subtitle == "" && heading.Meta == "" {
		return nil
	}
	return &heading
}

// revisedBlocks is the blocks of a text document after a partial revision: each
// edit replaces the block at its index with zero or more blocks. An index that
// does not exist, one that two edits name, and a revision that leaves nothing
// are refused, and the model is asked again.
func revisedBlocks(blocks []Block, edited []ChangedBlock) ([]Block, error) {
	if len(edited) == 0 {
		return nil, redo("a text document is revised block by block or as a whole, not page by page")
	}
	named := make(map[int]bool, len(edited))
	for _, edit := range edited {
		if edit.Index < 1 || edit.Index > len(blocks) {
			return nil, redo(fmt.Sprintf("block %d does not exist: the document has %d blocks", edit.Index, len(blocks)))
		}
		if named[edit.Index] {
			return nil, redo(fmt.Sprintf("block %d is replaced twice", edit.Index))
		}
		named[edit.Index] = true
	}
	// From the last block to the first, so that what is put in place of one
	// moves no block another edit names.
	slices.SortFunc(edited, func(a, b ChangedBlock) int { return b.Index - a.Index })
	for _, edit := range edited {
		blocks = slices.Concat(blocks[:edit.Index-1], edit.Blocks, blocks[edit.Index:])
	}
	if len(blocks) == 0 {
		return nil, redo("the revision leaves the document with nothing in it")
	}
	return blocks, nil
}

// reheaded is the document with what a partial revision says of its title,
// subtitle and meta; what it leaves empty stays.
func reheaded(document Document, heading *Document) Document {
	if heading != nil {
		document.Title = cmp.Or(strings.TrimSpace(heading.Title), document.Title)
		document.Subtitle = cmp.Or(strings.TrimSpace(heading.Subtitle), document.Subtitle)
		document.Meta = cmp.Or(strings.TrimSpace(heading.Meta), document.Meta)
	}
	return document
}

// Apply makes the content a revision leaves: the new content when the whole
// document was revised, or the previous content with the changed pages, the
// changed pieces of a page's markup, or the changed blocks of a text document,
// replaced. A page, a piece or a block that is not there is refused, and the
// model is asked again.
func Apply(previous *Content, revision *Spec) (*Content, error) {
	content := new(Content)
	if len(revision.Changed) == 0 && len(revision.Edited) == 0 && len(revision.Replaced) == 0 && len(revision.Pieces) == 0 {
		*content = revision.Content
	} else {
		*content = *previous
		switch {
		case len(revision.Pieces) > 0 && len(previous.Pages) == 0:
			return nil, redo(`this document has no markup to replace a piece of: a text document is revised block by block, with "blocks"`)
		case previous.Document == nil && len(revision.Edited) > 0:
			return nil, redo("this document is revised page by page, not block by block")
		case previous.Deck != nil && len(revision.Replaced) > 0:
			return nil, redo("this document's pages are slides of content, not markup: replace the page that changes")
		case previous.Deck != nil:
			deck := *previous.Deck
			deck.Slides = append([]Slide(nil), previous.Deck.Slides...)
			for _, change := range revision.Changed {
				if change.Slide == nil {
					return nil, redo("this document's pages are slides of content, not HTML")
				}
				if change.Page > len(deck.Slides) {
					return nil, redo(fmt.Sprintf("page %d does not exist: the deck has %d pages", change.Page, len(deck.Slides)))
				}
				deck.Slides[change.Page-1] = *change.Slide
			}
			content.Deck = &deck
		case len(previous.Pages) > 0:
			pages := append([]Page(nil), previous.Pages...)
			for _, change := range revision.Changed {
				if change.Section == nil {
					return nil, redo("this document's pages are HTML, not slides of content")
				}
				if change.Page > len(pages) {
					return nil, redo(fmt.Sprintf("page %d does not exist: the deck has %d pages", change.Page, len(pages)))
				}
				pages[change.Page-1] = *change.Section
			}
			revised, err := replacedPages(pages, revision.Replaced)
			if err != nil {
				return nil, err
			}
			if len(revision.Replaced) > 0 && len(revision.Pieces) > 0 {
				// What the quoted text left in its place moves the pieces the
				// numbers were read off.
				return nil, redo("replace the pieces by their numbers or by quoting them, not both")
			}
			reworked := make([]int, 0, len(revision.Changed))
			for _, change := range revision.Changed {
				reworked = append(reworked, change.Page)
			}
			if revised, err = swappedPages(revised, reworked, revision.Pieces); err != nil {
				return nil, err
			}
			content.Pages = revised
		case previous.Document != nil:
			blocks, err := revisedBlocks(previous.Document.Blocks, revision.Edited)
			if err != nil {
				return nil, err
			}
			document := reheaded(*previous.Document, revision.Heading)
			document.Blocks = blocks
			content.Document = &document
		default:
			return nil, redo("a text document is revised as a whole, not page by page")
		}
	}
	keepDeckName(previous, content)
	// A revision never changes the file the document is delivered as.
	content.Format = previous.Format
	// A few pieces of a page replaced leave the look of the document as it was.
	if (len(revision.Replaced) > 0 || len(revision.Pieces) > 0) && len(revision.Changed) == 0 {
		return content, nil
	}
	if revision.Theme != "" {
		if len(content.Pages) > 0 && revision.Theme != previous.Theme {
			// Another theme is the look of the whole document from now on. A
			// page may say its own, and one written before says the old one.
			content.Pages = append([]Page(nil), content.Pages...)
			for i := range content.Pages {
				content.Pages[i].Theme = revision.Theme
			}
		}
		if content.Deck != nil {
			deck := *content.Deck
			deck.Theme = revision.Theme
			content.Deck = &deck
		}
		content.Theme = revision.Theme
	}
	return content, nil
}

// prepareCritique reads what a vision model said of a rendered document: a
// direction to take, and the problems it saw page by page.
func prepareCritique(text string) (*Spec, error) {
	value, _, err := extractJSON(text, func(value any) bool { return namesTop(value, critiqueKeys) })
	if err != nil {
		return nil, err
	}
	critique := &Critique{}
	var items []any
	if object, ok := value.(map[string]any); ok {
		if inner, wrapped := Unwrap(object); wrapped && !hasKey(object, critiqueKeys) {
			object = inner
		}
		critique.Direction = Text(firstOf(object, "direction", "overall", "summary", "建议方向"))
		items, _ = arrayOf(firstOf(object, "issues", "problems", "suggestions"))
	} else {
		items, _ = value.([]any)
	}
	for _, item := range items {
		switch typed := item.(type) {
		case string:
			critique.Issues = append(critique.Issues, CritiqueIssue{Problem: strings.TrimSpace(typed)})
		case map[string]any:
			page := pageNumber(firstOf(typed, "slide", "page", "页码"))
			if problem := Text(firstOf(typed, "problem", "issue", "问题")); problem != "" {
				critique.Issues = append(critique.Issues, CritiqueIssue{
					Page: page, Problem: problem, Fix: Text(firstOf(typed, "fix", "suggestion", "advice", "改法")),
				})
			}
			// Problems grouped under the page they are on.
			if grouped, ok := arrayOf(firstOf(typed, "problems", "issues")); ok {
				for _, problem := range grouped {
					if said := Text(problem); said != "" {
						critique.Issues = append(critique.Issues, CritiqueIssue{Page: page, Problem: said})
					}
				}
			}
		}
	}
	if critique.Direction == "" && len(critique.Issues) == 0 {
		return nil, redo("the critique says nothing")
	}
	return &Spec{Critique: critique}, nil
}
