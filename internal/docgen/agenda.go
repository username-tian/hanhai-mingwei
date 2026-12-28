package docgen

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	onePerPage = regexp.MustCompile(`(?:每页|一页|每一页)(?:突出|聚焦|围绕|只讲|讲|只写|展示)?一个(?:主题|话题|要点)|每个(?:主题|要点)(?:各|占|单独)?一页`)
	topicList  = regexp.MustCompile(`(?:包含|包括|涵盖|依次为|主题为)[：: ]*([^，。；;,\n]+)`)
	listEnd    = regexp.MustCompile(`以及|和|及`)
	diagramAsk = regexp.MustCompile(`架构图`)
)

// Only reserve all slots for content when the user actually paired one
// distinct topic with each page. A loose list of examples isn't a page plan.
func (b brief) slideTopics() []string {
	if b.pages < 3 || b.rule != pagesExact || (b.cover != nil && *b.cover) || (b.toc != nil && *b.toc) || !askedTurn(b.original, onePerPage) {
		return nil
	}
	matches := topicList.FindAllStringSubmatchIndex(b.original, 2)
	if len(matches) != 1 || turnRefused.MatchString(beforeWord(b.original, matches[0][0], 12)) {
		return nil
	}
	topics := strings.Split(b.original[matches[0][2]:matches[0][3]], "、")
	if len(topics) == b.pages-1 {
		last := len(topics) - 1
		topics = append(topics[:last], listEnd.Split(topics[last], -1)...)
	}
	if len(topics) != b.pages {
		return nil
	}
	seen := map[string]bool{}
	for i, topic := range topics {
		topic = strings.TrimSpace(topic)
		if topic == "" || utf8.RuneCountInString(topic) > 24 || seen[topic] || topic == "封面" || topic == "目录" {
			return nil
		}
		seen[topic], topics[i] = true, topic
	}
	return topics
}

func (b brief) slideInstructions(path Path) string {
	var text strings.Builder
	if topics := b.slideTopics(); len(topics) > 0 {
		text.WriteString("总标题与页标题分开。按下面顺序每页只讲对应主题，页标题包含该主题，不另设封面或目录。")
		for i, topic := range topics {
			fmt.Fprintf(&text, "\n第%d页：%s", i+1, topic)
		}
	}
	if path != PathFree && askedTurn(b.original, diagramAsk) {
		text.WriteString("\n架构图用 architecture 和 layers 数组，每层有 name 和具体组件 items，至少两层，说明层间关系，不用文字表格代替。")
	}
	return strings.TrimSpace(text.String())
}

// Ask the writer to correct a displaced topic instead of merely relabelling
// unrelated content. The normal generation retry budget applies.
func (a *ask) checkAgenda(deck *Deck) error {
	if deck == nil {
		return nil
	}
	topics := a.asked.slideTopics()
	if len(topics) == 0 {
		return nil
	}
	if len(deck.Slides) != len(topics) {
		return redo(fmt.Sprintf("需要 %d 页内容，每个主题一页，不加封面或目录。", len(topics)))
	}
	seen := map[string]bool{}
	for i, slide := range deck.Slides {
		title := strings.TrimSpace(slide.Title)
		if slide.Layout == LayoutCover || seen[title] || !strings.Contains(title, topics[i]) {
			return redo(fmt.Sprintf("第 %d 页应专讲“%s”，标题包含该主题，不能重复其他页标题。", i+1, topics[i]))
		}
		seen[title] = true
		if strings.Contains(topics[i], "架构") && askedTurn(a.asked.original, diagramAsk) {
			layers := 0
			for _, layer := range slide.Layers {
				if strings.TrimSpace(layer.Name) != "" && len(layer.Items) > 0 {
					layers++
				}
			}
			if slide.Layout != LayoutArchitecture || layers < 2 {
				return redo(fmt.Sprintf("第 %d 页需要 architecture 版式，layers 中至少两层，每层写明 name 和具体组件 items。", i+1))
			}
		}
	}
	return nil
}
