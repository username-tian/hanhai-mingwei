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
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// The look of a document as the document service takes it: the colours, the
// theme, the density and the type a request or a feedback names. A look the
// user asked for goes with the content of the document, so that its next
// version is made in it too.

// brands are the colours a request names for a document, as the brand the
// document service applies: a primary colour and, with it, an accent. Blue is
// not among them: it is what the themes are themselves.
var brands = []struct {
	words           []string
	primary, accent string
	name            string
}{
	{[]string{"中国红", "红色", "大红"}, "#B91C1C", "#F59E0B", "红色"},
	{[]string{"环保绿", "墨绿", "深绿", "绿色"}, "#0F766E", "#F59E0B", "绿色"},
	{[]string{"橙色", "橘色"}, "#EA580C", "#1D4ED8", "橙色"},
	{[]string{"紫色"}, "#6D28D9", "#EA580C", "紫色"},
	{[]string{"金色", "土豪金"}, "#B45309", "#0F766E", "金色"},
	{[]string{"青色", "青绿", "蓝绿"}, "#0E7499", "#F59E0B", "青色"},
	{[]string{"棕色", "咖啡色", "褐色"}, "#78350F", "#0F766E", "棕色"},
}

// brandOfWords is the brand named in what was said of a document's look, and
// its name in words; nil where no colour is named. A colour written out is the
// document's own, over the colours named by name.
func brandOfWords(said string) (*clientsvc.Brand, string) {
	if brand := brandOfColours(said); brand != nil {
		return brand, "色值 " + brand.Primary
	}
	// A colour named by name is the document's where it is said first and not
	// refused: "不要红色，换成绿色" names green alone.
	for _, at := range colourNamed.FindAllStringIndex(said, -1) {
		if lookRefused.MatchString(beforeWord(said, at[0], 6)) {
			continue
		}
		for _, brand := range brands {
			if slices.Contains(brand.words, said[at[0]:at[1]]) {
				return &clientsvc.Brand{Primary: brand.primary, Accent: brand.accent}, brand.name
			}
		}
	}
	return nil, ""
}

// colourNamed are the colours named by name, as one pattern: it finds each
// where it is said in a text, in the order they were said.
var colourNamed = regexp.MustCompile(func() string {
	words := make([]string, 0, 24)
	for _, brand := range brands {
		words = append(words, brand.words...)
	}
	return strings.Join(words, "|")
}())

var (
	// colourValue is a colour written out where a colour of the document is
	// spoken of: #RRGGBB, a few words after 色 or logo. A number behind a #
	// elsewhere, such as a ticket's, names no colour.
	colourValue = regexp.MustCompile(`(?i)(?:色|logo)[^，。；,;\n#]{0,8}#\s?([0-9a-f]{6})`)
	// accentSaid is what stands before a colour said to be the one that goes
	// with the primary.
	accentSaid = regexp.MustCompile(`强调|辅助|点缀|辅|第二`)
	// notBrand is a colour of the document that is not its own colour.
	notBrand = regexp.MustCompile(`背景|底色|字色|文字色`)
	// lookRefused is a word of refusal shortly before something of the look, as
	// "不要用红色 #FF0000" refuses that colour and "不要深色主题" that theme.
	lookRefused = regexp.MustCompile(`(?:不要|不用|无需|不需|不必|没必要|不想|别|不是|而非|不喜欢)[^，。；,;\n]{0,6}$`)
	// themeAsk is one of the looks the document service has, named for a
	// document in so many words: said to be its style, its theme or its look.
	// "深色主题" and "风格清新" name one; "夜间经济" and "深色模式调研" speak of
	// what the document is about.
	techStyle = regexp.MustCompile(`(深蓝色?|浅色|亮色)(?:科技商务|商务科技|商务|科技)风(?:格)?`)
	themeAsk  = regexp.MustCompile(`(?:风格|主题|样式|基调|配色|换成|改为|改成)[^，。；,;\n]{0,3}?(深色|暗色|暗黑|清新|浅色|亮色|商务蓝|深蓝商务)|(深色|暗色|暗黑|清新|浅色|亮色|商务蓝|深蓝商务)[^，。；,;\n]{0,3}?(?:风格|主题|样式)`)
	// serifAsk and sansAsk name a type the document service sets a document in.
	serifAsk = regexp.MustCompile(`衬线|宋体|楷体`)
	sansAsk  = regexp.MustCompile(`无衬线|黑体`)
)

// brandOfColours is the brand in the colours written out in what was said of a
// document's look. The colour the document is coloured by is the one not said
// to go with another; the accent is the one said to, or else the second
// colour. One colour alone is paired as the colours named by name are.
func brandOfColours(said string) *clientsvc.Brand {
	type swatch struct {
		hex    string
		accent bool
	}
	var swatches []swatch
	for _, at := range colourValue.FindAllStringSubmatchIndex(said, -1) {
		if at[1] < len(said) && hexDigit(said[at[1]]) {
			// More than six digits behind the #: not a colour written out.
			continue
		}
		lead := beforeWord(said, at[0], 6)
		if lookRefused.MatchString(lead) || notBrand.MatchString(lead) {
			continue
		}
		swatches = append(swatches, swatch{hex: "#" + strings.ToUpper(said[at[2]:at[3]]), accent: accentSaid.MatchString(beforeWord(said, at[0], 4))})
	}
	if len(swatches) == 0 {
		return nil
	}
	primary := ""
	for _, swatch := range swatches {
		if !swatch.accent {
			primary = swatch.hex
			break
		}
	}
	if primary == "" {
		// One colour said to be the accent is the document's colour all the same.
		primary = swatches[0].hex
	}
	accent := ""
	for _, swatch := range swatches {
		if swatch.hex != primary {
			accent = swatch.hex
			break
		}
	}
	return &clientsvc.Brand{Primary: primary, Accent: cmp.Or(accent, accentOf(primary))}
}

// hexDigit says a byte is a digit of a number written in hexadecimal.
func hexDigit(digit byte) bool {
	return digit >= '0' && digit <= '9' || digit >= 'a' && digit <= 'f' || digit >= 'A' && digit <= 'F'
}

// accentOf is the accent that goes with a colour named alone: amber on a dark
// colour and blue on a light one, as the colours named by name mostly are. A
// page document takes both colours of its brand from the caller.
func accentOf(primary string) string {
	if luminous(primary) <= 0.2 {
		return "#F59E0B"
	}
	return "#1D4ED8"
}

// luminous is how light a colour written as #RRGGBB is, 0 for black and 1 for
// white, read as the document service reads it.
func luminous(colour string) float64 {
	channel := func(at int) float64 {
		value, _ := strconv.ParseUint(colour[at:at+2], 16, 8)
		c := float64(value) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(1) + 0.7152*channel(3) + 0.0722*channel(5)
}

func techTheme(said string) string {
	for _, at := range techStyle.FindAllStringSubmatchIndex(said, -1) {
		if !lookRefused.MatchString(beforeWord(said, at[0], 12)) {
			if strings.HasPrefix(said[at[2]:at[3]], "深蓝") {
				return "navy"
			}
			return "fresh"
		}
	}
	return ""
}

// themeOfWords is the theme what was said names a document in, as the document
// service knows it; empty where none is named, or where it was refused.
func themeOfWords(said string) string {
	if theme := techTheme(said); theme != "" {
		return theme
	}
	for _, at := range themeAsk.FindAllStringSubmatchIndex(said, -1) {
		// Only one side of the alternation captures a theme. Unmatched
		// groups have offsets -1 and must never be sliced.
		start, end := at[2], at[3]
		if start < 0 {
			start, end = at[4], at[5]
		}
		if start < 0 || lookRefused.MatchString(beforeWord(said, start, 12)) {
			continue
		}
		switch said[start:end] {
		case "深色", "暗色", "暗黑":
			return "dark"
		case "商务蓝", "深蓝商务":
			return "navy"
		default:
			return "fresh"
		}
	}
	return ""
}

// fontsOfWords is the type what was said names a document in, as the document
// service sets it; empty where none is named, or where both are, or where it
// was refused.
func fontsOfWords(said string) string {
	serif, sans := askedTurn(strings.ReplaceAll(said, "无衬线", ""), serifAsk), askedTurn(said, sansAsk)
	if serif == sans {
		return ""
	}
	if serif {
		return "serif"
	}
	return "sans"
}

// Design is the look of a document as it was asked for, beyond what a model
// chose of it: a theme named in so many words, the brand colours, the density
// and the type. It goes with the content of a version, so that the next
// version is made in it too: a revision keeps the look of the version it
// revises, except for what the user asks to change. It says nothing of what
// the document tells, and is read only by whoever may read the document.
type Design struct {
	Theme   string           `json:"theme,omitempty"`
	Brand   *clientsvc.Brand `json:"brand,omitempty"`
	Density string           `json:"density,omitempty"`
	Fonts   string           `json:"fonts,omitempty"`
}

// designOf is a look as it goes with the content of the document made under
// it; nil where none of it was asked for.
func designOf(look *clientsvc.Style) *Design {
	if look == nil {
		return nil
	}
	design := Design{Theme: look.Theme, Brand: look.Brand, Density: look.Density, Fonts: look.Fonts}
	if design == (Design{}) {
		return nil
	}
	return &design
}

// look is the design as the document service takes it.
func (d *Design) look() clientsvc.Style {
	if d == nil {
		return clientsvc.Style{}
	}
	return clientsvc.Style{Theme: d.Theme, Brand: d.Brand, Density: d.Density, Fonts: d.Fonts}
}

// over makes what a look names the ask's own, part by part; what it names not
// stays. What is set over what was is the document's: the parts come in the
// order of what was asked last.
func (a *ask) over(look clientsvc.Style) {
	if look == (clientsvc.Style{}) {
		return
	}
	own := clientsvc.Style{}
	if a.Look != nil {
		own = *a.Look
	}
	own.Theme = cmp.Or(look.Theme, own.Theme)
	own.Brand = cmp.Or(look.Brand, own.Brand)
	own.Density, own.Fonts = cmp.Or(look.Density, own.Density), cmp.Or(look.Fonts, own.Fonts)
	a.Look = &own
}

// dress reads what was said of the look of a document and makes it the ask's
// own: the colour, the theme and the type.
func (a *ask) dress(said string) {
	brand, _ := brandOfWords(said)
	a.over(clientsvc.Style{Theme: themeOfWords(said), Brand: brand, Fonts: fontsOfWords(said)})
}

// themed writes the theme the look names on a content, as a change of the
// look does: a page set says it on every page, and the document service lays
// a template-path document out in it. The pages are the content's own from
// then on: the version before keeps its own.
func (a *ask) themed(content *Content) {
	if a.Look == nil || content == nil {
		return
	}
	theme := ThemeID(a.Look.Theme)
	if theme == "" {
		return
	}
	content.Theme = theme
	if len(content.Pages) > 0 {
		pages := append([]Page(nil), content.Pages...)
		for i := range pages {
			pages[i].Theme = theme
		}
		content.Pages = pages
	}
}

// What a feedback says of the look of a document, and what it says of what is
// to be kept as it is.
var (
	darkWords    = regexp.MustCompile(`深色|暗色|暗黑|黑色背景|深色背景|夜间`)
	lightWords   = regexp.MustCompile(`浅色|亮色|白色背景|浅色背景|明亮`)
	freshWords   = regexp.MustCompile(`清新|(?i:fresh)`)
	navyWords    = regexp.MustCompile(`深蓝商务|商务蓝|(?i:navy)`)
	compactWords = regexp.MustCompile(`紧凑|密一点|密一些|排得紧|太松|太空|留白(?:太少|不足|过少)|稀一点|太稀`)
	roomyWords   = regexp.MustCompile(`宽松|松一点|松一些|排得松|留白(?:多|太多|过多)|太挤|太满|太密|挤一点`)
	serifWords   = regexp.MustCompile(`衬线|宋体|楷体|书卷`)
	sansWords    = regexp.MustCompile(`无衬线|黑体`)
	// Keep the rest of a document unchanged is not a request to keep all of it.
	keptOtherContent = regexp.MustCompile(`(?:其他|其它|其余|别的|剩下的?|其余的|其他的|其它的)(?:内容|数据|事实|文字)(?:保持)?(?:不变|不要动|不动|照旧|别动|不要改)`)
	// A numeric edit must never disappear behind an instruction about style.
	valueChange = regexp.MustCompile(`(?:` + changeVerb.String() + `)\s*[+−－-]?[0-9零一二两三四五六七八九十]`)
	keptContent = regexp.MustCompile(`内容(?:保持)?(?:不变|不要动|不动|照旧|别动|不要改)|事实不变|数据不变|文字不变|不要改(?:内容|文字|数据)|(?:只|仅)(?:改|换|调整)(?:样式|外观|风格|配色|颜色|版式|排版|字体|主题)`)
	// contentWords say that what the document says is in question too.
	contentWords = regexp.MustCompile(`内容|数据|事实|删|增加|补充|扩写|精简|改写|重写|错别字|错字|语气|措辞|术语|加一段`)
)

// nextTheme is a theme other than the one a document has: the next of the
// document service's, round and about.
func nextTheme(current string) string {
	for i, theme := range Themes {
		if theme.ID == current {
			return Themes[(i+1)%len(Themes)].ID
		}
	}
	return Themes[0].ID
}

// themeLabel is a theme's name in words, as a record names it.
func themeLabel(id string) string {
	for _, theme := range Themes {
		if theme.ID == id {
			return theme.Label + "（" + theme.ID + "）"
		}
	}
	return id
}

// restyleOf is a change of look a feedback asks for that leaves what the
// document says alone: a feedback that says the content is to be kept, or one
// that names a colour, a theme, a density or a type and nothing of the content.
// What comes back is the look as the document service takes it, what was
// changed in words, and whether the feedback is such a change at all. A
// feedback that only says the document is not good is not: what is wrong with
// the look is then for a model that sees the pages to say.
func restyleOf(feedback string, content *Content) (clientsvc.Style, string, bool) {
	said := strings.TrimSpace(feedback)
	if said == "" {
		return clientsvc.Style{}, "", false
	}
	current := ""
	if content != nil {
		current = content.Theme
	}
	var look clientsvc.Style
	var changed []string
	if brand, named := brandOfWords(said); brand != nil {
		look.Brand = brand
		changed = append(changed, "主色改为"+named)
	}
	switch {
	case techTheme(said) != "":
		look.Theme = techTheme(said)
	case askedTurn(said, darkWords):
		look.Theme = "dark"
	case askedTurn(said, freshWords):
		look.Theme = "fresh"
	case askedTurn(said, navyWords):
		look.Theme = "navy"
	case askedTurn(said, lightWords):
		// A lighter look than the one it has.
		look.Theme = "fresh"
		if current == "fresh" {
			look.Theme = "navy"
		}
	}
	if look.Theme != "" {
		changed = append(changed, "主题改为"+themeLabel(look.Theme))
	}
	if compactWords.MatchString(said) {
		look.Density = "compact"
		changed = append(changed, "排版改为紧凑")
	}
	if roomyWords.MatchString(said) {
		look.Density = "comfortable"
		changed = append(changed, "排版改为宽松")
	}
	if askedTurn(strings.ReplaceAll(said, "无衬线", ""), serifWords) {
		look.Fonts = "serif"
		changed = append(changed, "字体改为衬线")
	}
	if askedTurn(said, sansWords) {
		look.Fonts = "sans"
		changed = append(changed, "字体改为无衬线")
	}
	remainder := keptOtherContent.ReplaceAllString(said, "")
	kept := keptContent.MatchString(remainder)
	switch {
	case valueChange.MatchString(said) || shortChange.MatchString(said):
		return look, strings.Join(changed, "；"), false
	case len(changed) == 0 && !kept:
		return clientsvc.Style{}, "", false
	case len(changed) == 0:
		// Only that it looks different is asked for.
		look.Theme = nextTheme(current)
		changed = append(changed, "主题改为"+themeLabel(look.Theme))
	case !kept && contentWords.MatchString(remainder):
		// Something of what the document says is in question too: a model reads
		// it. What was named of the look is the document's all the same.
		return look, strings.Join(changed, "；"), false
	}
	return look, strings.Join(changed, "；"), true
}
