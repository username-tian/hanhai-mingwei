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
	"slices"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
)

// The look of a document as its user asked for it: what the user's own words
// name is the document's, over what a caller hands over; and it goes with the
// document, so that its next version is made in it too.

// styleAsked is the style of the last layout the document service of a test
// was asked for; nil where none was.
func styleAsked(t *testing.T, service *clientsvctest.Service) map[string]any {
	t.Helper()
	style, _ := lastRequest(t, service, "/v1/compose").JSON(t)["style"].(map[string]any)
	return style
}

// lookSaid is a style as the service was asked for it, part by part.
func lookSaid(style map[string]any) string {
	var parts []string
	if theme, _ := style["theme"].(string); theme != "" {
		parts = append(parts, "theme "+theme)
	}
	if brand, _ := style["brand"].(map[string]any); brand != nil {
		primary, _ := brand["primary"].(string)
		accent, _ := brand["accent"].(string)
		parts = append(parts, "brand "+primary+"/"+accent)
	}
	if density, _ := style["density"].(string); density != "" {
		parts = append(parts, "density "+density)
	}
	if fonts, _ := style["fonts"].(string); fonts != "" {
		parts = append(parts, "fonts "+fonts)
	}
	return strings.Join(parts, "; ")
}

// asServed is an ask after the document service said of itself which themes it
// has, as it does before anything is laid out.
func asServed(made *ask) *ask {
	made.Themes = []string{"navy", "dark", "fresh"}
	return made
}

// brandOf is the brand of a style as it was asked for; nil where none was.
func brandOf(style *clientsvc.Style) *clientsvc.Brand {
	if style == nil {
		return nil
	}
	return style.Brand
}

// sameDesign says two designs are the same look.
func sameDesign(a, b *Design) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Theme == b.Theme && a.Density == b.Density && a.Fonts == b.Fonts && (a.Brand == nil) == (b.Brand == nil) && (a.Brand == nil || *a.Brand == *b.Brand)
}

func TestAColourWrittenOutIsTheDocumentsBrand(t *testing.T) {
	for ask, brand := range map[string]*clientsvc.Brand{
		"做一份汇报PPT，主色 #1F5C99":                {Primary: "#1F5C99", Accent: "#F59E0B"},
		"做一份汇报PPT，主色 #1f5c99，强调色 #E8A33D":          {Primary: "#1F5C99", Accent: "#E8A33D"},
		"品牌色是 #0B3C6E，辅助色 #F2C14E，做一份总结":        {Primary: "#0B3C6E", Accent: "#F2C14E"},
		"做一份汇报PPT，logo 色 #EA580C":              {Primary: "#EA580C", Accent: "#1D4ED8"},
		"主色 #1F5C99，搭配色 #2A7FFF，做一份汇报PPT":      {Primary: "#1F5C99", Accent: "#2A7FFF"},
		"工单 #123456 的进展汇报PPT":                  nil,
		"预算 123456 元的汇报PPT":                   nil,
		"不要用红色 #FF0000，做一份汇报PPT":             nil,
		"背景色 #FFFFFF 的汇报PPT":                 nil,
	} {
		made, err := plan(Request{Text: ask})
		if err != nil {
			t.Fatalf("%q: %v", ask, err)
		}
		if got, want := brandOf(asServed(made).style()), brand; (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%q: brand %+v, want %+v", ask, got, want)
		}
	}

	// A colour named by name is the document's where it is said first and not
	// refused; one written out is the document's over it.
	for ask, primary := range map[string]string{
		"做一份汇报PPT，主色用红色":              "#B91C1C",
		"不要红色，换成绿色，做一份汇报PPT":         "#0F766E",
		"做一份红色的汇报PPT，不要绿色":           "#B91C1C",
		"主色用红色，色值 #1F5C99，做一份汇报PPT": "#1F5C99",
	} {
		made, err := plan(Request{Text: ask})
		if err != nil || made.Look == nil || made.Look.Brand == nil || made.Look.Brand.Primary != primary {
			t.Errorf("%q: brand %+v, %v", ask, made.Look, err)
		}
	}

	// What the user's own words name is the document's over what the caller
	// hands over.
	own, err := plan(Request{UserText: "做一份汇报PPT，用绿色", Style: "红色"})
	if err != nil || brandOf(asServed(own).style()) == nil || brandOf(own.style()).Primary != "#0F766E" {
		t.Fatalf("the user's green over the caller's red: %+v, %v", own.Look, err)
	}
	// Where the words of the turn only went ahead, what was agreed is the
	// document's.
	agreed, err := plan(Request{UserText: "好的，开始生成吧", Text: "做一份汇报PPT，主色 #1F5C99"})
	if err != nil || agreed.Look == nil || agreed.Look.Brand == nil || agreed.Look.Brand.Primary != "#1F5C99" {
		t.Fatalf("the colour that was agreed: %+v, %v", agreed.Look, err)
	}
	// What the caller hands over is the document's where the user named no
	// colour.
	handed, err := plan(Request{UserText: "做一份汇报PPT", Style: "主色 #1F5C99"})
	if err != nil || handed.Look == nil || handed.Look.Brand == nil || handed.Look.Brand.Primary != "#1F5C99" {
		t.Fatalf("the colour the caller handed over: %+v, %v", handed.Look, err)
	}
}

func TestWhatTheWordsSayOfTheThemeAndTheTypeIsTheLook(t *testing.T) {
	for ask, theme := range map[string]string{
		"做一份深色主题的汇报PPT":    "dark",
		"做一份风格清新的产品介绍PPT": "fresh",
		"主题是浅色的总结":        "fresh",
		"做一份深蓝商务风格的汇报PPT":  "navy",
		"夜间经济调研报告PPT":      "",
		"深色模式调研报告":         "",
		"不要深色主题的汇报PPT":      "",
	} {
		named := ""
		if made, err := plan(Request{Text: ask}); err != nil {
			t.Errorf("%q: %v", ask, err)
		} else if made.Look != nil {
			named = made.Look.Theme
		}
		if named != theme {
			t.Errorf("%q: theme %q, want %q", ask, named, theme)
		}
	}
	for ask, fonts := range map[string]string{
		"写一份 Word 总结，正文用宋体": "serif",
		"做一份汇报PPT，字体用黑体":    "sans",
		"标题用黑体、正文用宋体的总结":    "",
		"写一份总结，不要用宋体":       "",
		"写一份总结报告":            "",
	} {
		named := ""
		if made, err := plan(Request{Text: ask}); err != nil {
			t.Errorf("%q: %v", ask, err)
		} else if made.Look != nil {
			named = made.Look.Fonts
		}
		if named != fonts {
			t.Errorf("%q: type %q, want %q", ask, named, fonts)
		}
	}
	// What the caller hands over is the document's where the words named no
	// part of it, and gives way to what they named, part by part.
	green, err := plan(Request{UserText: "做一份汇报PPT，用绿色", Style: "dark"})
	if err != nil {
		t.Fatalf("%v", err)
	}
	if asked := asServed(green).style(); asked == nil || asked.Theme != "dark" || asked.Brand == nil || asked.Brand.Primary != "#0F766E" {
		t.Fatalf("the user's colour and the caller's theme: %+v", asked)
	}
	light, err := plan(Request{UserText: "做一份浅色风格的汇报PPT", Style: "dark"})
	if err != nil {
		t.Fatalf("%v", err)
	}
	if asked := asServed(light).style(); asked == nil || asked.Theme != "fresh" {
		t.Fatalf("the user's theme over the caller's: %+v", asked)
	}
	typed, err := plan(Request{UserText: "做一份汇报PPT", Style: "衬线"})
	if err != nil {
		t.Fatalf("%v", err)
	}
	if asked := asServed(typed).style(); asked == nil || asked.Fonts != "serif" {
		t.Fatalf("the type the caller handed over: %+v", asked)
	}
	// Nothing said of the look: nothing is asked of the service.
	plain, err := plan(Request{Text: noCountAsked})
	if err != nil || plain.Look != nil || asServed(plain).style() != nil {
		t.Fatalf("a look was asked for: %+v, %v", plain.Look, err)
	}
}

// A revision is made in the look of the version it revises, over what the
// request's words say of it, and in what the user asks to change over both.
// The look goes with the content: whoever may revise the document makes its
// next version in it, and nobody else can reach it.
func TestARevisionIsMadeInTheLookOfTheVersionItRevises(t *testing.T) {
	service := clientsvctest.Start(t)
	first, err := generator(&scripted{answers: []string{writtenDeck(4)}}, nil, nil).Generate(teamContext(t), Request{Text: "做一份汇报PPT，主色用红色，字体用宋体"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if said := lookSaid(styleAsked(t, service)); said != "brand #B91C1C/#F59E0B; fonts serif" {
		t.Fatalf("the layout was asked for %q", said)
	}
	if design := first.Content.Design; design == nil || design.Brand == nil || design.Brand.Primary != "#B91C1C" || design.Fonts != "serif" {
		t.Fatalf("the look was not kept with the content: %+v", design)
	}

	// A revision that says nothing of the look is made in it.
	g := generator(&scripted{answers: []string{revisedDeck(4)}}, nil, nil)
	g.Budget = time.Nanosecond
	second, err := g.Revise(teamContext(t), first, Request{Text: "做一份汇报PPT"}, "第二页文字少一点")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if said := lookSaid(styleAsked(t, service)); said != "brand #B91C1C/#F59E0B; fonts serif" {
		t.Fatalf("the revision was laid out in %q", said)
	}
	if !sameDesign(second.Content.Design, first.Content.Design) {
		t.Fatalf("the revision's look %+v, the version's before it %+v", second.Content.Design, first.Content.Design)
	}

	// A change of the look alone is made over it.
	third, err := generator(&scripted{}, nil, nil).Revise(teamContext(t), second, Request{Text: "做一份汇报PPT"}, "内容不要动，排版紧凑一点")
	if err != nil {
		t.Fatalf("Revise the look alone: %v", err)
	}
	if said := lookSaid(styleAsked(t, service)); said != "brand #B91C1C/#F59E0B; density compact; fonts serif" {
		t.Fatalf("the change of the look was laid out in %q", said)
	}

	// What the user asks to change is changed over it, in a revision that
	// changes what the document says as well.
	g = generator(&scripted{answers: []string{revisedDeck(4)}}, nil, nil)
	g.Budget = time.Nanosecond
	fourth, err := g.Revise(teamContext(t), third, Request{Text: "做一份汇报PPT"}, "配色换成绿色，第三页文字少一点")
	if err != nil {
		t.Fatalf("Revise the colour and a page: %v", err)
	}
	if said := lookSaid(styleAsked(t, service)); said != "brand #0F766E/#F59E0B; density compact; fonts serif" {
		t.Fatalf("the revision was laid out in %q", said)
	}
	if design := fourth.Content.Design; design == nil || design.Brand == nil || design.Brand.Primary != "#0F766E" || design.Density != "compact" || design.Fonts != "serif" {
		t.Fatalf("the revision's look: %+v", design)
	}
	// The versions before are the versions they were.
	if first.Content.Design.Brand.Primary != "#B91C1C" || third.Content.Design.Brand.Primary != "#B91C1C" || third.Content.Design.Density != "compact" {
		t.Fatalf("a version before was changed: %+v, %+v", first.Content.Design, third.Content.Design)
	}

	// The look is the content's: it is written with it and read back with it.
	encoded, err := json.Marshal(fourth.Content)
	if err != nil || !strings.Contains(string(encoded), `"design":{"brand":{"primary":"#0F766E","accent":"#F59E0B"},"density":"compact","fonts":"serif"}`) {
		t.Fatalf("the look was not written with the content: %s, %v", encoded, err)
	}
	var read Content
	if err := json.Unmarshal(encoded, &read); err != nil || !sameDesign(read.Design, fourth.Content.Design) {
		t.Fatalf("the look was not read back with the content: %+v, %v", read.Design, err)
	}

	// A document no look was asked for is revised with none.
	plain := &Result{Content: deckContent(t, 4), Checkup: Checkup{OK: true}}
	g = generator(&scripted{answers: []string{revisedDeck(4)}}, nil, nil)
	g.Budget = time.Nanosecond
	if _, err = g.Revise(teamContext(t), plain, Request{Text: noCountAsked}, "第二页文字少一点"); err != nil {
		t.Fatalf("Revise a document no look was asked for: %v", err)
	}
	if asked := styleAsked(t, service); asked != nil {
		t.Fatalf("a look was asked for: %v", asked)
	}
}

// A theme the request named is the document's, whatever theme the model writes
// after it, and a page set says it on every page.
func TestAThemeTheRequestNamedIsTheDocuments(t *testing.T) {
	service := clientsvctest.Start(t)
	themed, err := generator(&scripted{answers: []string{writtenDeck(4)}}, nil, nil).Generate(teamContext(t), Request{Text: "做一份深色主题的汇报PPT"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if themed.Content.Theme != "dark" || themed.Content.Design == nil || themed.Content.Design.Theme != "dark" {
		t.Fatalf("theme %q, look %+v", themed.Content.Theme, themed.Content.Design)
	}
	if said := lookSaid(styleAsked(t, service)); said != "theme dark" {
		t.Fatalf("the layout was asked for %q", said)
	}
	// The model writes another theme into its revision: the document's stays.
	g := generator(&scripted{answers: []string{revisedDeck(4)}}, nil, nil)
	g.Budget = time.Nanosecond
	kept, err := g.Revise(teamContext(t), themed, Request{Text: "做一份汇报PPT"}, "第二页文字少一点")
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	said := lookSaid(styleAsked(t, service))
	if kept.Content.Theme != "dark" || said != "theme dark" {
		t.Fatalf("theme %q, the revision was laid out in %q", kept.Content.Theme, said)
	}

	// A page set says the theme on every page, and the version before keeps
	// its own.
	pages := &Content{Path: PathFree, Kind: KindSlides, Theme: "navy", Pages: []Page{{Title: "一", Theme: "navy", HTML: "<h2>一</h2>"}, {Title: "二", Theme: "fresh", HTML: "<h2>二</h2>"}}}
	before := *pages
	(&ask{Look: &clientsvc.Style{Theme: "dark"}}).themed(pages)
	themes := []string{pages.Theme}
	for _, page := range pages.Pages {
		themes = append(themes, page.Theme)
	}
	if !slices.Equal(themes, []string{"dark", "dark", "dark"}) || before.Pages[0].Theme != "navy" || before.Pages[1].Theme != "fresh" {
		t.Fatalf("themes %v; the version before: %v", themes, before.Pages)
	}
	// Where no theme was named, nothing is written.
	bare := &Content{Pages: []Page{{Theme: "navy"}}}
	(&ask{}).themed(bare)
	if bare.Theme != "" || bare.Pages[0].Theme != "navy" {
		t.Fatalf("a theme was written where none was named: %+v", bare)
	}

	// What was named of the look in a revision that changes what the document
	// says too is the document's all the same.
	if look, _, only := restyleOf("配色换成绿色，第三页数据再核对一下", deckContent(t, 4)); only || look.Brand == nil || look.Brand.Primary != "#0F766E" {
		t.Fatalf("the colour a revision named was dropped: only %v, %+v", only, look)
	}
}
