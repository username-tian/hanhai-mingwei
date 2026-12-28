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
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// What a model delivers as content, in the shape the document service lays
// out. Whatever else the model wrote is coerced into these: a number stays a
// number, text stays text, and data that was put in the wrong place is turned
// into something that reads, never shown as the JSON it came as.

// The layouts a slide can ask for. One the model did not name, or named and
// did not supply the data for, is chosen by the document service from the
// shape of the content. A document's flowing page is the document service's
// own.
const (
	LayoutCover        = "cover"
	LayoutBullets      = "bullets"
	LayoutTwoColumn    = "two-column"
	LayoutTable        = "table"
	LayoutChart        = "chart"
	LayoutImageText    = "image-text"
	LayoutStats        = "stats"
	LayoutProcess      = "process"
	LayoutTimeline     = "timeline"
	LayoutArchitecture = "architecture"
	LayoutCompare      = "compare"
	LayoutFlow         = "flow"
)

// Limits of coerced content.
const (
	maxTextRunes  = 4000
	maxSlides     = 300
	maxImageBytes = 4 << 20
)

// Deck is a set of slides on the template path: the model supplies the
// content of each slide, and the document service lays it out. Title,
// Subtitle and Meta are the deck's own, for a model that wrote them around
// the slides: the document service names the deck by the title and makes a
// cover of the three when no slide is one.
type Deck struct {
	Theme    string  `json:"theme,omitempty"`
	Title    string  `json:"title,omitempty"`
	Subtitle string  `json:"subtitle,omitempty"`
	Meta     string  `json:"meta,omitempty"`
	Slides   []Slide `json:"slides"`
}

// Slide is one slide's content. Only the fields the slide uses are set.
type Slide struct {
	Layout  string   `json:"layout,omitempty"`
	Kicker  string   `json:"kicker,omitempty"`
	Title   string   `json:"title,omitempty"`
	Lead    string   `json:"lead,omitempty"`
	Meta    string   `json:"meta,omitempty"`
	Callout string   `json:"callout,omitempty"`
	Bullets []string `json:"bullets,omitempty"`
	Columns []Column `json:"columns,omitempty"`
	Table   *Table   `json:"table,omitempty"`
	Chart   *Chart   `json:"chart,omitempty"`
	Stats   []Stat   `json:"stats,omitempty"`
	Image   string   `json:"image,omitempty"`
	// Steps are the steps of a process, or of a timeline when each step says
	// the time or the phase it falls in; Layers are the layers of an
	// architecture.
	Steps  []Step  `json:"steps,omitempty"`
	Layers []Layer `json:"layers,omitempty"`
}

// Column is one column of a two-column slide. Icon is the icon the model named
// for the column, as the document service carries it.
type Column struct {
	Heading string   `json:"heading"`
	Points  []string `json:"points"`
	Icon    string   `json:"icon,omitempty"`
}

// Step is one step of a process or of a timeline: what is done, and the time or
// the phase it falls in, which is what makes the steps a timeline.
type Step struct {
	Label string `json:"label,omitempty"`
	Title string `json:"title"`
	Desc  string `json:"desc,omitempty"`
	Icon  string `json:"icon,omitempty"`
}

// Layer is one layer of an architecture: what it is called and what it holds.
type Layer struct {
	Name  string   `json:"name"`
	Items []string `json:"items,omitempty"`
	Icon  string   `json:"icon,omitempty"`
}

// Table is a table: a header row and body rows.
type Table struct {
	Header []string   `json:"header"`
	Rows   [][]string `json:"rows"`
}

// Chart is a bar chart of values that can be compared directly: they all
// carry the same unit, or none.
type Chart struct {
	Items []ChartItem `json:"items"`
}

// ChartItem is one bar.
type ChartItem struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

// Stat is one big-number card: a value that carries its own unit, which is
// why it is not in a chart with the others.
type Stat struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
	Icon  string `json:"icon,omitempty"`
}

// FreeDeck is a set of slides on the free path: the model wrote the HTML of
// each page itself, in the document service's design system.
type FreeDeck struct {
	Theme string `json:"theme,omitempty"`
	Pages []Page `json:"pages"`
}

// Document is a text document: a title and a sequence of blocks.
type Document struct {
	Title    string  `json:"title"`
	Subtitle string  `json:"subtitle,omitempty"`
	Meta     string  `json:"meta,omitempty"`
	Blocks   []Block `json:"blocks"`
}

// Block is one block of a document. Type is one of h1, h2, h3, h4, p, ul, ol,
// table, image and quote; only the fields the block uses are set.
type Block struct {
	Type    string     `json:"type"`
	Text    string     `json:"text,omitempty"`
	Items   []string   `json:"items,omitempty"`
	Header  []string   `json:"header,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
	Src     string     `json:"src,omitempty"`
	Caption string     `json:"caption,omitempty"`
}

// Theme is a style a document can be rendered in, as a model names it.
type Theme struct {
	ID    string
	Label string
}

// Themes are the styles the content prompt offers. The document service owns
// their look; this is only the name a model writes and the words it is told.
var Themes = []Theme{
	{ID: "navy", Label: "深蓝商务"},
	{ID: "dark", Label: "深色科技"},
	{ID: "fresh", Label: "浅色清新"},
}

// ThemeID is the theme a model named, or "" when it named none or one that
// does not exist: the document service then uses its default.
func ThemeID(value any) string {
	name := strings.ToLower(strings.TrimSpace(Text(value)))
	for _, theme := range Themes {
		if theme.ID == name {
			return name
		}
	}
	return ""
}

// Text turns whatever a model put in a text slot into readable text. A string
// is itself; a number is written; an array is its items; and an object, which
// is what a model writes when it puts the data of one layout into another,
// reads as its value and what the value is, never as the JSON it came as.
func Text(value any) string {
	var text string
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		text = typed
	case json.Number:
		text = typed.String()
	case float64:
		text = strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		text = strconv.FormatBool(typed)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if part := Text(item); part != "" {
				parts = append(parts, part)
			}
		}
		text = strings.Join(parts, " ")
	case map[string]any:
		text = objectText(typed)
	default:
		return ""
	}
	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > maxTextRunes {
		text = string(runes[:maxTextRunes])
	}
	return text
}

// objectText is an object as a sentence. A value with its label reads as
// "label：value（note）"; anything else reads as its text fields in a fixed
// order, each once.
func objectText(object map[string]any) string {
	label, hasLabel := object["label"]
	value, hasValue := object["value"]
	if hasLabel && hasValue {
		text := Text(label) + "：" + Text(value)
		if note := firstText(object, "note", "notes", "description"); note != "" {
			text += "（" + note + "）"
		}
		if label, value := Text(label), Text(value); label != "" || value != "" {
			return text
		}
	}
	var parts []string
	seen := map[string]bool{}
	add := func(part string) {
		if part != "" && !seen[part] {
			seen[part] = true
			parts = append(parts, part)
		}
	}
	for _, key := range []string{"title", "heading", "name", "text", "value", "label", "note"} {
		add(Text(object[key]))
	}
	if len(parts) == 0 {
		// A shape that is none of the known ones: its values, in order of
		// their keys.
		keys := make([]string, 0, len(object))
		for key := range object {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			add(Text(object[key]))
		}
	}
	return strings.Join(parts, " ")
}

// firstText is the first of the keys that holds text.
func firstText(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if text := Text(object[key]); text != "" {
			return text
		}
	}
	return ""
}

var (
	listMarker = regexp.MustCompile(`^(?:[-*•·]+|\d+[.、)])\s+`)
	emphasis   = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__|\*([^*\s][^*]*?)\*`)
)

// plain is a line of text without the marks a model writes around it: a list
// marker in front, and emphasis around words.
func plain(line string) string {
	return strings.TrimSpace(emphasis.ReplaceAllString(listMarker.ReplaceAllString(strings.TrimSpace(line), ""), "$1$2$3"))
}

// listText is a list of text: an array is read item by item, a string line by
// line, and an object, which is a column or a card put where a list goes, as
// its points, or as the one line it says.
func listText(value any) []string {
	var items []string
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			if text := plain(Text(item)); text != "" {
				items = append(items, text)
			}
		}
	case string:
		for _, line := range strings.Split(typed, "\n") {
			if text := plain(line); text != "" {
				items = append(items, text)
			}
		}
	case map[string]any:
		if inner := firstOf(typed, "points", "items", "bullets", "lines"); inner != nil {
			return listText(inner)
		}
		if text := plain(Text(typed)); text != "" {
			items = append(items, text)
		}
	}
	return items
}

func objectOf(value any) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	return object, ok
}

func arrayOf(value any) ([]any, bool) {
	array, ok := value.([]any)
	return array, ok
}

// firstOf is the first of the keys an object holds.
func firstOf(object map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, ok := object[key]; ok && value != nil {
			return value
		}
	}
	return nil
}

// innerImage keeps an image only when it is embedded: nothing is fetched
// from the network to render a document.
func innerImage(value any) string {
	image, _ := value.(string)
	image = strings.TrimSpace(image)
	if strings.HasPrefix(image, "data:image/") && len(image) <= maxImageBytes {
		return image
	}
	return ""
}

var quantityPattern = regexp.MustCompile(`^([+-]?\d+(?:\.\d+)?)\s*(.*)$`)

// quantity reads a value that may carry a unit: 120, "1,286", "85%", "40分钟".
// It reports the number and the unit, which is "" when there is none.
func quantity(value any) (number float64, unit string, ok bool) {
	var text string
	switch typed := value.(type) {
	case json.Number:
		text = typed.String()
	case float64:
		text = strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		text = strconv.Itoa(typed)
	case string:
		text = typed
	default:
		return 0, "", false
	}
	text = strings.TrimSpace(text)
	// Thousands separators between digits: 1,286 and 1 286.
	if len(text) > 2 && strings.ContainsAny(text, ", \u00a0") {
		var digits strings.Builder
		runes := []rune(text)
		for i, r := range runes {
			if (r == ',' || r == ' ' || r == '\u00a0') && i > 0 && i+1 < len(runes) &&
				isDigit(runes[i-1]) && isDigit(runes[i+1]) {
				continue
			}
			digits.WriteRune(r)
		}
		text = digits.String()
	}
	match := quantityPattern.FindStringSubmatch(text)
	if match == nil {
		return 0, "", false
	}
	number, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, "", false
	}
	return number, strings.TrimSpace(match[2]), true
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// NewDeck coerces what a model answered into a deck. What cannot be made to
// read is dropped: a slide with a title and nothing else, an image that is
// not embedded. notes collects what was changed, for the caller to pass on.
func NewDeck(raw any, notes *[]string) *Deck {
	deck := &Deck{}
	top, ok := objectOf(raw)
	if !ok {
		// Slides without the object around them.
		slides, _ := arrayOf(raw)
		if slides == nil {
			return deck
		}
		top = map[string]any{"slides": slides}
	}
	theme := firstOf(top, "theme", "style")
	source, _ := arrayOf(firstOf(top, "slides", "pages"))
	switch inner := top["deck"].(type) {
	case map[string]any:
		if theme == nil {
			theme = firstOf(inner, "theme", "style")
		}
		if source == nil {
			source, _ = arrayOf(firstOf(inner, "slides", "pages"))
		}
	case []any:
		if source == nil {
			source = inner
		}
	}
	deck.Theme = ThemeID(theme)
	// What a model wrote around the slides is kept: the document service reads
	// it the same way.
	deck.Title = Text(firstOf(top, "title", "heading"))
	deck.Subtitle = Text(firstOf(top, "subtitle", "sub_title", "description"))
	deck.Meta = Text(firstOf(top, "meta", "author"))
	if len(source) > maxSlides {
		source = source[:maxSlides]
	}
	dropped := 0
	for i, item := range source {
		slide, kept := newSlide(item, notes)
		if !kept && i == 0 && slide.Layout == "" && slide.Title != "" && (slide.Lead != "" || slide.Meta != "") {
			// A leading page with a title and a subtitle but no body is kept:
			// to the document service it reads as a cover. The layout is left
			// to the service, because a page that merely reads as a cover is
			// the deck's cover under the name of the deck where the deck
			// declares one, and its own heading is not that name.
			kept = true
		}
		if kept {
			deck.Slides = append(deck.Slides, slide)
		} else {
			dropped++
		}
	}
	if dropped > 0 {
		*notes = append(*notes, "有 "+strconv.Itoa(dropped)+" 页只有标题没有正文，已丢弃")
	}
	return deck
}

// newSlide coerces one slide. The second return says whether it has content.
// Each field is read under every name the document service reads it under: a
// title is a title, whatever a model called it, and is never dropped here.
func newSlide(item any, notes *[]string) (Slide, bool) {
	object, ok := objectOf(item)
	if !ok {
		return Slide{}, false
	}
	slide := Slide{
		Kicker:  Text(firstOf(object, "kicker", "section", "tag", "eyebrow")),
		Title:   Text(firstOf(object, "title", "heading", "name")),
		Lead:    Text(firstOf(object, "lead", "subtitle")),
		Meta:    Text(firstOf(object, "meta", "author", "presenter", "date")),
		Callout: Text(firstOf(object, "callout", "conclusion", "summary")),
		Bullets: listText(firstOf(object, "bullets", "points")),
		Image:   innerImage(firstOf(object, "image", "src")),
		Columns: newColumns(object["columns"]),
		Table:   newTable(object["table"]),
		Stats:   newStats(object["stats"]),
		Steps:   newSteps(firstOf(object, "steps", "process", "flow", "roadmap", "phases", "stages")),
		Layers:  newLayers(firstOf(object, "layers", "architecture", "arch")),
	}
	if object["image"] != nil && slide.Image == "" {
		*notes = append(*notes, "图片不是内嵌图片，已去掉（不引用外部网址）")
	}
	if named := Text(object["layout"]); named != "" {
		switch {
		case isLayout(named):
			slide.Layout = named
		default:
			*notes = append(*notes, "版式 "+named+" 不存在，已交给系统排版")
		}
	}
	slide.Chart, slide.Stats = coerceChart(object["chart"], slide.Stats, notes)
	fitLayout(&slide)
	return slide, slideHasBody(slide)
}

func isLayout(name string) bool {
	switch name {
	case LayoutCover, LayoutBullets, LayoutTwoColumn, LayoutTable, LayoutChart, LayoutImageText, LayoutStats,
		LayoutProcess, LayoutTimeline, LayoutArchitecture, LayoutCompare:
		return true
	}
	return false
}

// slideHasBody says whether a slide has content. A cover needs only a title;
// any other slide needs a body, and one with a title and nothing else is
// dropped rather than rendered as a nearly empty page.
func slideHasBody(slide Slide) bool {
	if len(slide.Bullets) > 0 || len(slide.Columns) > 0 || len(slide.Stats) > 0 || slide.Image != "" ||
		len(slide.Steps) > 0 || len(slide.Layers) > 0 ||
		slide.Table != nil && len(slide.Table.Rows) > 0 || slide.Chart != nil && len(slide.Chart.Items) > 0 {
		return true
	}
	return slide.Layout == LayoutCover && (slide.Title != "" || slide.Lead != "")
}

// newColumns coerces the columns of a two-column slide. A column is an object
// with a heading and points, or just its points.
func newColumns(value any) []Column {
	items, ok := arrayOf(value)
	if !ok {
		return nil
	}
	var columns []Column
	for _, item := range items {
		column := Column{}
		if object, ok := objectOf(item); ok {
			column.Heading = Text(firstOf(object, "heading", "title", "label"))
			column.Points = listText(firstOf(object, "points", "bullets", "items"))
			column.Icon = iconName(object["icon"])
		} else {
			column.Points = listText(item)
		}
		if column.Heading != "" || len(column.Points) > 0 {
			columns = append(columns, column)
		}
	}
	return columns
}

// newStats coerces big-number cards.
func newStats(value any) []Stat {
	items, ok := arrayOf(value)
	if !ok {
		return nil
	}
	var stats []Stat
	for _, item := range items {
		object, _ := objectOf(item)
		stat := Stat{
			Value: Text(firstOf(object, "value", "number")),
			Label: Text(firstOf(object, "label", "name", "title")),
			Note:  Text(firstOf(object, "note", "notes", "description")),
			Icon:  iconName(object["icon"]),
		}
		if stat.Value == "" && stat.Label == "" {
			continue
		}
		if stat.Value == "" {
			stat.Value, stat.Label = stat.Label, ""
		}
		stats = append(stats, stat)
	}
	return stats
}

// newSteps coerces the steps of a process or of a timeline. A step is an
// object with a title and what is done in it, or just its title; the time or
// the phase it falls in is its label. Each field is read under every name the
// document service reads it under.
func newSteps(value any) []Step {
	items, ok := arrayOf(value)
	if !ok {
		return nil
	}
	var steps []Step
	for _, item := range items {
		step := Step{}
		if object, ok := objectOf(item); ok {
			step.Label = Text(firstOf(object, "label", "time", "phase", "stage", "period", "when"))
			step.Title = Text(firstOf(object, "title", "name", "heading", "step"))
			step.Desc = Text(firstOf(object, "desc", "description", "detail", "content", "points", "text", "note"))
			step.Icon = iconName(object["icon"])
		} else {
			step.Title = Text(item)
		}
		if step.Title == "" && step.Desc != "" {
			step.Title, step.Desc = step.Desc, ""
		}
		if step.Title != "" {
			steps = append(steps, step)
		}
	}
	return steps
}

// newLayers coerces the layers of an architecture: each is an object with a
// name and what it holds, or just its name.
func newLayers(value any) []Layer {
	items, ok := arrayOf(value)
	if !ok {
		return nil
	}
	var layers []Layer
	for _, item := range items {
		layer := Layer{}
		if object, ok := objectOf(item); ok {
			layer.Name = Text(firstOf(object, "name", "title", "layer", "heading", "label"))
			layer.Items = listText(firstOf(object, "items", "components", "modules", "points", "services", "text"))
			layer.Icon = iconName(object["icon"])
		} else {
			layer.Name = Text(item)
		}
		if layer.Name != "" || len(layer.Items) > 0 {
			layers = append(layers, layer)
		}
	}
	return layers
}

// maxIconRunes is how long the name of an icon may be.
const maxIconRunes = 24

// iconLetters is the name of an icon as the class of one is written.
var iconLetters = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// iconName is the icon a model named for a card, a column, a step or a layer,
// or "" for anything else. Which names exist is the document service's to say;
// one it does not carry draws nothing there.
func iconName(value any) string {
	name := strings.ToLower(strings.TrimSpace(Text(value)))
	if len(name) > maxIconRunes || !iconLetters.MatchString(name) {
		return ""
	}
	return name
}

// coerceChart reads a chart, next to the cards the slide already has. A chart
// is only for numbers that compare directly. If the values carry different
// units, or some carry one and others none, or one is not a number, the chart
// becomes big-number cards, where each number keeps its own unit. That is the
// mistake a model makes with minutes, percentages and head counts, and it is
// not left to show up as a meaningless bar chart.
func coerceChart(value any, stats []Stat, notes *[]string) (*Chart, []Stat) {
	chart, ok := objectOf(value)
	if !ok {
		return nil, stats
	}
	items, ok := arrayOf(firstOf(chart, "items", "data", "values", "series"))
	if !ok || len(items) == 0 {
		return nil, stats
	}
	units := map[string]bool{}
	unreadable := false
	for _, item := range items {
		object, _ := objectOf(item)
		_, unit, ok := quantity(firstOf(object, "value", "y", "number"))
		if !ok {
			unreadable = true
			break
		}
		units[unit] = true
	}
	// Comparable is every value reading as a quantity and all carrying one
	// unit, which may be none. A unit some carry and others do not is two
	// units: the numbers do not compare.
	if unreadable || len(units) != 1 {
		*notes = append(*notes, "图表里的数字单位不同或不是数字，已改成大数字卡片分开呈现")
		return nil, append(stats, statsFromChart(items)...)
	}
	result := &Chart{Items: make([]ChartItem, 0, len(items))}
	for _, item := range items {
		object, _ := objectOf(item)
		number, _, _ := quantity(firstOf(object, "value", "y", "number"))
		result.Items = append(result.Items, ChartItem{Label: Text(firstOf(object, "label", "name", "month")), Value: number})
	}
	return result, stats
}

// statsFromChart turns a chart into big-number cards, each value keeping its
// own unit as it was written.
func statsFromChart(items []any) []Stat {
	stats := make([]Stat, 0, len(items))
	for _, item := range items {
		object, _ := objectOf(item)
		stats = append(stats, Stat{
			Value: Text(firstOf(object, "value", "number")),
			Label: Text(firstOf(object, "label", "name", "month")),
		})
	}
	return stats
}

// newTable coerces a table. A header row is optional; rows that are objects
// are read with their keys as the header.
func newTable(value any) *Table {
	object, ok := objectOf(value)
	if !ok {
		return nil
	}
	rows, _ := arrayOf(firstOf(object, "rows", "body", "data"))
	if len(rows) == 0 {
		return nil
	}
	return tableFromRows(rows, listText(firstOf(object, "header", "head", "columns")))
}

// tableFromRows reads body rows, with a header if the model gave one.
func tableFromRows(rows []any, header []string) *Table {
	table := &Table{Header: header}
	width := len(header)
	for _, row := range rows {
		var cells []string
		if object, ok := objectOf(row); ok {
			// A row written as an object: its keys name the columns.
			if len(table.Header) == 0 {
				for key := range object {
					table.Header = append(table.Header, key)
				}
				sort.Strings(table.Header)
			}
			for _, key := range table.Header {
				cells = append(cells, Text(object[key]))
			}
		} else {
			cells = listText(row)
		}
		if len(cells) == 0 {
			continue
		}
		width = max(width, len(cells))
		table.Rows = append(table.Rows, cells)
	}
	if len(table.Rows) == 0 {
		return nil
	}
	width = max(width, len(table.Header))
	for len(table.Header) < width {
		table.Header = append(table.Header, "")
	}
	for i := range table.Rows {
		for len(table.Rows[i]) < width {
			table.Rows[i] = append(table.Rows[i], "")
		}
	}
	return table
}

// fitLayout makes a slide's layout and its data agree. The model names a
// layout and supplies another's data: the data is converted where that loses
// nothing, and otherwise the layout is left to the document service to choose
// from the data. A layout with no data behind it is never sent.
func fitLayout(slide *Slide) {
	switch slide.Layout {
	case "":
		return
	case LayoutCover:
		if slide.Title == "" && slide.Lead == "" {
			slide.Layout = ""
		}
	case LayoutTwoColumn:
		if len(slide.Columns) == 0 {
			if len(slide.Bullets) > 0 {
				slide.Columns = []Column{{Points: slide.Bullets}}
			} else {
				slide.Layout = ""
			}
		}
	case LayoutBullets:
		if len(slide.Bullets) == 0 {
			switch {
			case len(slide.Columns) > 0:
				for _, column := range slide.Columns {
					slide.Bullets = append(slide.Bullets, column.Points...)
				}
				slide.Columns = nil
			case len(slide.Stats) > 0:
				for _, stat := range slide.Stats {
					slide.Bullets = append(slide.Bullets, Text(map[string]any{"label": stat.Label, "value": stat.Value}))
				}
			default:
				slide.Layout = ""
			}
		}
	case LayoutTable:
		if slide.Table == nil {
			switch {
			case len(slide.Stats) > 0:
				slide.Table = &Table{Header: []string{"指标", "数值", "说明"}}
				for _, stat := range slide.Stats {
					slide.Table.Rows = append(slide.Table.Rows, []string{stat.Label, stat.Value, stat.Note})
				}
				slide.Stats = nil
			case slide.Chart != nil:
				slide.Table = &Table{Header: []string{"", "数值"}}
				for _, item := range slide.Chart.Items {
					slide.Table.Rows = append(slide.Table.Rows, []string{item.Label, strconv.FormatFloat(item.Value, 'f', -1, 64)})
				}
				slide.Chart = nil
			default:
				slide.Layout = ""
			}
		}
	case LayoutChart:
		if slide.Chart == nil {
			slide.Layout = ""
		}
	case LayoutStats:
		if len(slide.Stats) == 0 {
			if slide.Chart != nil {
				for _, item := range slide.Chart.Items {
					slide.Stats = append(slide.Stats, Stat{Value: strconv.FormatFloat(item.Value, 'f', -1, 64), Label: item.Label})
				}
				slide.Chart = nil
			} else {
				slide.Layout = ""
			}
		}
	case LayoutImageText:
		if slide.Image == "" {
			slide.Layout = ""
		}
	case LayoutProcess, LayoutTimeline:
		// The document service reads points, groups and a table of what is done
		// in each step as the steps of a slide named a process; a slide that
		// holds none of them is laid out from what it holds.
		if len(slide.Steps) == 0 && len(slide.Bullets) == 0 && len(slide.Columns) == 0 && slide.Table == nil {
			slide.Layout = ""
		}
	case LayoutArchitecture:
		// So is a two-column table, groups and points that name a layer each
		// read as the layers of a slide named an architecture.
		if len(slide.Layers) == 0 && len(slide.Bullets) == 0 && len(slide.Columns) == 0 && slide.Table == nil {
			slide.Layout = ""
		}
	case LayoutCompare:
		if slide.Table == nil {
			slide.Layout = ""
		}
	}
}

// NewFreeDeck coerces what a model answered on the free path: the HTML of
// each page. The answer is either an object with a theme and the pages, or
// the pages as HTML with no object around them. The HTML is untrusted and is
// stripped here of what must never render; the document service sanitizes it
// again before rendering.
func NewFreeDeck(raw any, notes *[]string) *FreeDeck {
	deck := &FreeDeck{}
	var source []any
	switch typed := raw.(type) {
	case string:
		deck.Pages = pagesOfHTML(sanitizeHTML(typed))
		return deck
	case []any:
		source = typed
	case map[string]any:
		deck.Theme = ThemeID(firstOf(typed, "theme", "style"))
		// A page is an object with its HTML, or just the HTML.
		source, _ = arrayOf(firstOf(typed, "slides", "pages"))
		if source == nil {
			if html, ok := typed["html"].(string); ok {
				source = []any{html}
			}
		}
	default:
		return deck
	}
	if len(source) > maxSlides {
		source = source[:maxSlides]
	}
	dropped := 0
	for _, item := range source {
		var html string
		cover := false
		switch typed := item.(type) {
		case map[string]any:
			html, _ = firstOf(typed, "html", "content", "body").(string)
			cover = strings.Contains(strings.ToLower(Text(firstOf(typed, "cls", "class", "layout"))), LayoutCover)
		default:
			html, _ = item.(string)
		}
		pages := pagesOfHTML(sanitizeHTML(html))
		if len(pages) == 0 {
			dropped++
			continue
		}
		pages[0].Cover = pages[0].Cover || cover
		deck.Pages = append(deck.Pages, pages...)
	}
	if len(deck.Pages) > maxSlides {
		deck.Pages = deck.Pages[:maxSlides]
	}
	if deck.Theme == "" {
		deck.Theme = themeOf(deck.Pages)
	}
	if dropped > 0 {
		*notes = append(*notes, "有 "+strconv.Itoa(dropped)+" 页是空页，已丢弃")
	}
	return deck
}

// What never renders in model-written HTML: scripts, style sheets, frames,
// plugins, forms, media, event handlers, and any address that would be
// fetched. Only an embedded image is kept.
var (
	blockedElement   = regexp.MustCompile(`(?is)<(script|style|iframe|object|noscript|template)\b[^>]*>.*?</(?:script|style|iframe|object|noscript|template)\s*>`)
	blockedTag       = regexp.MustCompile(`(?i)</?(?:script|style|iframe|object|embed|link|meta|form|input|button|textarea|select|option|video|audio|source|track|base|svg|math)\b[^>]*?>`)
	eventAttribute   = regexp.MustCompile(`(?i)\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	addressAttribute = regexp.MustCompile(`(?i)\s+(src|href|poster|srcset|action)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
)

// sanitizeHTML takes what must never render out of model-written HTML.
func sanitizeHTML(html string) string {
	html = blockedElement.ReplaceAllString(html, "")
	html = blockedTag.ReplaceAllString(html, "")
	html = eventAttribute.ReplaceAllString(html, "")
	html = addressAttribute.ReplaceAllStringFunc(html, func(attribute string) string {
		value := strings.TrimSpace(addressAttribute.FindStringSubmatch(attribute)[2])
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
			value = value[1 : len(value)-1]
		}
		// Only an image that is in the page is kept: any other address would
		// be fetched, and a javascript: address would run.
		if !strings.HasPrefix(strings.ToLower(value), "data:image/") {
			return ""
		}
		return attribute
	})
	return strings.TrimSpace(html)
}

// NewDocument coerces what a model answered into a document. A heading with
// nothing under it is dropped, as a page with only a title is.
func NewDocument(raw any, notes *[]string) *Document {
	document := &Document{}
	top, ok := objectOf(raw)
	if !ok {
		return document
	}
	document.Title = Text(firstOf(top, "title", "heading"))
	document.Subtitle = Text(firstOf(top, "subtitle", "sub_title"))
	document.Meta = Text(firstOf(top, "meta", "author"))
	blocks, _ := arrayOf(firstOf(top, "blocks", "content", "body", "paragraphs"))
	document.Blocks = newBlocks(blocks, notes)
	if len(document.Blocks) == 0 {
		if sections, ok := arrayOf(top["sections"]); ok {
			document.Blocks = blocksFromSections(sections, notes)
		}
	}
	return document
}

func isHeading(kind string) bool {
	return kind == "h1" || kind == "h2" || kind == "h3" || kind == "h4"
}

func headingLevel(kind string) int {
	switch kind {
	case "h1":
		return 1
	case "h2":
		return 2
	case "h3":
		return 3
	case "h4":
		return 4
	}
	return 0
}

// newBlocks coerces the blocks of a document.
func newBlocks(items []any, notes *[]string) []Block {
	blocks := make([]Block, 0, len(items))
	dropped := 0
	for _, item := range items {
		if block, ok := newBlock(item); ok {
			blocks = append(blocks, block)
		} else {
			dropped++
		}
	}
	// A heading with no text under it: one followed by a heading of the same
	// or a higher level, or the last block. A heading followed by a lower
	// heading is the title of what comes under that one, and stays.
	kept := make([]Block, 0, len(blocks))
	for i, block := range blocks {
		if isHeading(block.Type) && (i == len(blocks)-1 || isHeading(blocks[i+1].Type) && headingLevel(blocks[i+1].Type) <= headingLevel(block.Type)) {
			dropped++
			continue
		}
		kept = append(kept, block)
	}
	if dropped > 0 {
		*notes = append(*notes, "有 "+strconv.Itoa(dropped)+" 个没有正文的部分，已丢弃")
	}
	return kept
}

// newBlock coerces one block, by the type it names or by the fields it has.
func newBlock(item any) (Block, bool) {
	object, ok := objectOf(item)
	if !ok {
		if text := Text(item); text != "" {
			return Block{Type: "p", Text: text}, true
		}
		return Block{}, false
	}
	block := Block{Type: strings.ToLower(strings.TrimSpace(Text(object["type"])))}
	switch block.Type {
	case "h1", "heading1", "title":
		block.Type = "h1"
	case "h2", "heading2", "subtitle":
		block.Type = "h2"
	case "h3", "heading3":
		block.Type = "h3"
	case "h4", "heading4":
		block.Type = "h4"
	case "p", "paragraph", "text":
		block.Type = "p"
	case "ul", "list", "bullet", "bullets":
		block.Type = "ul"
	case "ol", "ordered", "steps", "numbered":
		block.Type = "ol"
	case "quote", "blockquote", "callout":
		block.Type = "quote"
	case "table", "image", "img", "figure":
		if block.Type != "table" {
			block.Type = "image"
		}
	default:
		// A type that is not one of the document's: read the block by its
		// fields.
		switch {
		case object["text"] != nil || object["content"] != nil:
			block.Type = "p"
		case firstOf(object, "items", "points", "bullets") != nil:
			block.Type = "ul"
		case firstOf(object, "rows", "header") != nil:
			block.Type = "table"
		case firstOf(object, "src", "image") != nil:
			block.Type = "image"
		default:
			return Block{}, false
		}
	}
	switch block.Type {
	case "h1", "h2", "h3", "h4", "p", "quote":
		block.Text = Text(firstOf(object, "text", "content"))
		return block, block.Text != ""
	case "ul", "ol":
		block.Items = listText(firstOf(object, "items", "points", "bullets", "content"))
		return block, len(block.Items) > 0
	case "table":
		table := newTable(object)
		if table == nil {
			return Block{}, false
		}
		block.Header, block.Rows, block.Caption = table.Header, table.Rows, Text(object["caption"])
		return block, true
	default:
		block.Src = innerImage(firstOf(object, "src", "image"))
		block.Caption = Text(object["caption"])
		return block, block.Src != ""
	}
}

// blocksFromSections reads a document a model wrote as sections, each with a
// heading and what is under it.
func blocksFromSections(sections []any, notes *[]string) []Block {
	items := make([]any, 0, len(sections)*2)
	for _, section := range sections {
		object, _ := objectOf(section)
		if heading := Text(firstOf(object, "heading", "title")); heading != "" {
			items = append(items, map[string]any{"type": "h2", "text": heading})
		}
		if paragraphs, ok := arrayOf(object["paragraphs"]); ok {
			items = append(items, paragraphs...)
		} else if text := Text(object["paragraphs"]); text != "" {
			items = append(items, map[string]any{"type": "p", "text": text})
		}
		if points := firstOf(object, "points", "bullets", "items"); points != nil {
			items = append(items, map[string]any{"type": "ul", "items": points})
		}
		if object["table"] != nil {
			items = append(items, map[string]any{"type": "table", "table": object["table"]})
		}
	}
	return newBlocks(items, notes)
}
