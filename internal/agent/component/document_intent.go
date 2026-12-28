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
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// What a turn says about a file, as far as words can tell. The model decides
// whether a document is asked for; a turn that says none is is read here, so
// that nothing is made of it when the tool is called all the same.

// The reasons a turn gives for no file.
const (
	// turnGreets is a greeting, a thanks or a farewell, and nothing else.
	turnGreets = iota
	// turnRefusesFile says that no file is to be made.
	turnRefusesFile
	// turnWantsText wants what is written in the conversation, not in a file.
	turnWantsText
	// turnAsksHow asks how a document is made, and asks for none.
	turnAsksHow
)

// The words a file is refused in. 表格 is no file here: it is as often a table
// in a document as a spreadsheet.
const (
	fileFormatWords = `(?:\b(?:pptx|powerpoint|ppt|word|docx|excel|xlsx|pdf)\b|幻灯片|演示文稿|电子表格)`
	// fileNegWords is how a file is refused. 别 is a refusal only at the start
	// of a turn or after a pause, an address or a particle: in "分别" and
	// "特别" it is another word.
	fileNegWords = `(?:不要|不用|不需要|不必|无需|无须|没必要|用不着|不打算|不想要|不想|不再|(?:^|[^\p{Han}]|你|您|就|都|也|先|那|这|可|烦|好|量|万|得|是|们|吧|啊|呢|嘛|哈|嘿|哦|嗯)别)`
	// fileMidWords is what may stand between the refusal and what is refused.
	fileMidWords = `(?:再|先|暂时|现在|这[次轮]|都|也|你|帮我|给我|替我|为我)*`
	// fileThingWords is a file, as the thing not wanted.
	fileThingWords = `(?:任何|什么|别的|其他)*(?:(?:` + fileFormatWords + `)?(?:文件|文档)|附件|报告|` + fileFormatWords + `)`
	// fileEndWords is where what is refused ends: what follows is another
	// matter, as the cover of a document is in "不要封面".
	fileEndWords = `(?:[了啊呢吧呀]|出来|版|格式|形式|就行|即可|就好|给我|发我|发给我|[，。！？；,.!?;:]|\s|$)`
	// fileNegEN and fileThingWordsEN are the same in English.
	fileNegEN        = `\b(?:do not|don'?t|dont|never|no need to|need not|without)\s+(?:me\s+|us\s+|to\s+)?`
	fileThingWordsEN = `(?:any |a |an |the |another |new |more )?(?:files?|documents?|docs?|attachments?|reports?|pptx?|powerpoint|word|excel|xlsx|pdf|decks?|slides?)\b`
)

var (
	// turnSmallTalk is a turn that greets, thanks or takes leave, and says
	// nothing else.
	turnSmallTalk = regexp.MustCompile(`(?i)^[\s!！?？。．.~～，,]*(?:(?:你好|您好|哈[喽啰]|嗨|在吗|在不在|有人吗|谢谢|多谢|感谢|辛苦[了啦]|再见|拜拜|晚安|早安|早上好|下午好|晚上好|hi|hello|hey|yo|thanks|thank you|thx|bye|goodbye|good (?:morning|afternoon|evening))[\s!！?？。．.~～，,]*)+$`)
	// turnRefusesMade refuses the making of a file. A verb that only ever makes
	// a file may stand alone, but only whole: "不用生成封面" refuses a cover.
	turnRefusesMade = regexp.MustCompile(`(?i)` + fileNegWords + fileMidWords +
		`(?:生成|导出|下载)(?:成|为|出来)?(?:一?[份个套张])?(?:` + fileThingWords + fileEndWords + `|[了啊呢吧呀]|[，。！？；,.!?;:]|\s|$)`)
	// turnRefusesGiven refuses a file as it is made of something, or given.
	turnRefusesGiven = regexp.MustCompile(`(?i)` + fileNegWords + fileMidWords +
		`(?:做|搞|弄|写|发|给|来|出|存|保存|转|整理|交付|贴|打包)(?:成|为|出来|好)?(?:一?[份个套张])?` + fileThingWords + fileEndWords)
	// turnRefusesHad refuses the file itself, and turnRefusesIt a file spoken
	// of before: "这份文件不要了".
	turnRefusesHad = regexp.MustCompile(`(?i)` + fileNegWords + `(?:再|先|要|以|用)*` + fileThingWords + fileEndWords)
	turnRefusesIt  = regexp.MustCompile(`(?i)(?:这|那)?(?:一?[份个套张])?` + fileThingWords + `(?:都|也|就)?(?:不要|不用|不需要|不必)(?:了|啦)?` + fileEndWords)
	// The same in English.
	turnRefusesMadeEN  = regexp.MustCompile(`(?i)` + fileNegEN + `(?:generate|generating|create|creating|export|exporting|download|downloading|save|saving)(?:\s+` + fileThingWordsEN + `(?:\s+for (?:me|us))?(?:[,.!?;:]|\s|$)|[,.!?;:]|$)`)
	turnRefusesGivenEN = regexp.MustCompile(`(?i)` + fileNegEN + `(?:make|making|write|writing|send|sending|give|giving|attach|attaching|build|building)\s+(?:me\s+|us\s+)?` + fileThingWordsEN)
	turnRefusesHadEN   = regexp.MustCompile(`(?i)\b(?:no|without(?: any)?)\s+` + fileThingWordsEN)
	// fileAfterRefusedEN says a file is there and not wanted, as in "no file
	// was uploaded": that is not a file refused.
	fileAfterRefusedEN = regexp.MustCompile(`(?i)^\s+(?:was|is|were|are|to|has been|have been|attached|uploaded|given|provided|here|named|called|available|selected)\b`)
	// turnTextHere, turnTextOnly and turnTextShown ask for what is written to
	// be in the conversation: first, only, or as it is.
	turnTextHere = regexp.MustCompile(
		`(?:先|直接|只)(?:在|发到|发在|贴到|写到|放到|发|贴|写|放|列|回)?(?:我|我们|大家)?` +
			`(?:聊天(?:框|窗口|记录)?(?:里|中|内|上|面)|对话(?:框|窗口|记录)?(?:里|中|内|上|面)|回答(?:里|中|内|上|面)|消息(?:里|中|内|上|面)|这里|这边)` +
			`(?:给我|发我|给我们|给大家)?(?:看看|看一下|看下|瞅瞅|瞧瞧|过目|看|给|发|贴|展示|显示|输出|回复|回答|写|说|讲|列出来|列出|给出来|发出来|贴出来|写出来|展示出来|说下|说一下)?`)
	turnTextOnly = regexp.MustCompile(
		`(?:在(?:聊天|对话|回答|这里|这边)(?:里|中|内)?(?:直接|就)?(?:回答|回复|说|给|发|贴|输出|展示|告诉)|` +
			`(?:直接|就)用?(?:文字|纯文字|文本|正文)(?:回答|回复|给|发|说|告诉|输出|展示)|` +
			`(?:文字|纯文字|文本)(?:回答|回复|给|发))` +
			`(?:给?我|发我|给我们)?(?:就行|即可|就好|就可以|再说)`)
	turnTextShown = regexp.MustCompile(
		`(?:正文|内容|文案|稿子|草稿)(?:直接|就|先)(?:发|贴|给|写|输出|展示|说)(?:出来|到这里|到这里来|在(?:聊天|对话|这里|这边)|到(?:聊天|对话))`)
	turnTextHereEN = regexp.MustCompile(
		`(?i)\b(?:(?:just|only|directly|right here|here) in (?:the |your |this |our )?chat|in (?:the |your |this |our )?chat (?:only|first|instead)|(?:answer|reply|respond|show|paste|post|write|put)(?: it| them| the text)? (?:here|in (?:the |your |this )?chat)|paste (?:it|them|the text) here|just (?:the |plain )?text)\b`)
	// turnNegLead is a refusal right before such words: "不用先在这里写"
	// asks for the opposite.
	turnNegLead = regexp.MustCompile(`(?i)(?:不要|不用|不需要|不必|别|无需|没必要|不打算|不想|not|never|don'?t|dont)\s*$`)
	// turnHowMade asks how a document is made; a turn that asks it, asks it
	// only, and asks no document ("怎么做PPT？") asks about the work, not for
	// it. turnAsksIt asks for the document itself, beside asking how.
	// A conversational how-to often has no question mark. Only infer it
	// for a single question, not a second clause requesting an actual file.
	turnHowOnly   = regexp.MustCompile(`(?i)^(?:请问|想请教一下|教我|告诉我)?\s*(?:(?:PPTX?|PDF|Word|文档|报告|通知|幻灯片|演示文稿)\s*(?:应该|该|要)?\s*)?(?:怎么|怎样|如何|咋|how\b)[^，,。；;？！?!\n]*[。.!！]*$`)
	turnHowMade   = regexp.MustCompile(`(?:怎么|怎样|如何|咋)(?:才能|才可以|能|可以|会|去|来|把|又|才)?(?:做|制作|生成|写|起草|导出|弄|搞)`)
	turnHowMadeEN = regexp.MustCompile(`(?i)\bhow (?:do|can|to|should|would) (?:i|you|we|one)?\s*(?:make|create|generate|write|build|export|do|produce)\b`)
	turnAsksIt    = regexp.MustCompile(`帮我|给我|替我|为我|帮忙|麻烦你|请你|请您|请帮|请直接|请生成|请做|请制作|请写|请导出|请给我|我要|我想要|我需要|我们需要|能不能|可不可以|能否|可以帮|能帮|(?:做|生成|写|导出|来|出|弄|搞|给)(?:一?[份个套张][^，。？?]{0,12})?吗`)
	turnAsksItEN  = regexp.MustCompile(`(?i)\b(?:for me|for us|please|pls|make me|create me|i want|i need|i'd like|give me|can you|could you|would you)\b`)

	fileFormatIn  = regexp.MustCompile(`(?i)` + fileFormatWords)
	fileFormatEnd = regexp.MustCompile(`(?i)` + fileFormatWords + `$`)
	fileThing     = regexp.MustCompile(`(?i)` + fileThingWords)
	fileThingEN   = regexp.MustCompile(`(?i)` + fileThingWordsEN)
	// fileLeadAlone is what may be said before a verb of making that stands
	// alone as refused ("不用生成了"): nothing, a particle, a file, or that
	// something else is enough. A part of a document before it ("表格不用
	// 生成") has that part refused, and not the file.
	fileLeadAlone = regexp.MustCompile(`(?i)^(?:(?:那|这|就|都|也|还|还是|但是|可是|不过|所以|然后|另外|先|暂时|现在|本次|这次|本轮|咱们|我们|你|您|好的|嗯|行|可以|算了|这样|那样|的话|请|麻烦|仍然|依然|是)*|(?:这|那|该|此)?(?:一?[份个套张篇])?` +
		fileThingWords + `(?:都|也|就|还|先|暂时|现在|这次|本轮|算了)*|(?:.*(?:就行|即可|就好|就可以)[^，,]{0,6}))$`)
	// fileReadBefore says a format named is the one read or made from, and not
	// the one asked for; fileAskedBefore and fileAskedAfter say it is asked for.
	fileReadBefore  = regexp.MustCompile(`(?:这|那|该|此|哪)(?:一)?[份个篇张本套]?[的]?$|(?:把|将|拿|从|根据|按照|依据|基于|参考|参照|读了?|分析|解析|总结|看完?|看了?|上传的?|提供的?|给的?|附[上下带]?|里面|之中|中的|里的|现有的?|已有的?|之前的?|原来的?|用户的?)$|(?i:\b(?:this|that|these|those|my|your|our|their|uploaded|attached|given|provided|based on|from|after reading|read|analyze|analyse)\s*)$`)
	fileAskedBefore = regexp.MustCompile(`给我|帮我|替我|为我|要|生成|做|制作|写|导出|输出|弄|整|来|出|存|保存|转|换成|改成|改为|(?i:\b(?:make|create|generate|export|write|build|give|produce|want|need|as|into)\b)`)
	fileAskedAfter  = regexp.MustCompile(`^(?:版|文件|文档|表格)?(?:就行|即可|就好|就可以|就够了|好了)`)
	// turnAsksAnother asks for a file to be made beside what is refused.
	turnAsksAnother = regexp.MustCompile(`(?:重新|重|再|另|新)(?:做|生成|来|写|导出|弄|整|给|出一?[份个套张版])|换(?:一?[份个套张版]|成)|(?:来|做|生成|出|导出|给我|帮我)(?:一?[份个套张版])|(?i:\b(?:make|create|generate|regenerate|another|a new|one more|again)\b)`)
	// filePause is the last pause of a text, with all before it.
	filePause = regexp.MustCompile(`.*[，,。！？!?.；;：:\n]`)
)

// fileRefusal is a file refused in a turn: where, and whether it may be one
// format chosen against another, which is no refusal of a file.
type fileRefusal struct {
	at     []int
	choice bool
}

// whyNoFile is what the user's own words of a turn say against a file being
// made of it: the reason and the words that say it, or none where a file may
// be asked for. A greeting is read only in a conversation, where the turn is
// what the user typed; elsewhere it may be what a canvas was started with. A
// turn that only says no ("不要") is not read: it may be the answer to whether
// a cover is wanted.
func whyNoFile(turn string, conversational bool) (int, string) {
	turn = strings.TrimSpace(turn)
	if turn == "" {
		return 0, ""
	}
	if conversational && turnSmallTalk.MatchString(turn) {
		return turnGreets, turn
	}
	refusals := refusedFiles(turn)
	for i, refusal := range refusals {
		if refusedFile(turn, refusal, refusals, i) {
			return turnRefusesFile, turn[refusal.at[0]:refusal.at[1]]
		}
	}
	for _, cue := range []*regexp.Regexp{turnTextHere, turnTextOnly, turnTextShown, turnTextHereEN} {
		for _, at := range cue.FindAllStringIndex(turn, -1) {
			if !turnNegLead.MatchString(turn[:at[0]]) {
				return turnWantsText, turn[at[0]:at[1]]
			}
		}
	}
	if strings.HasSuffix(turn, "？") || strings.HasSuffix(turn, "?") || (conversational && turnHowOnly.MatchString(turn)) {
		if !turnAsksIt.MatchString(turn) && !turnAsksItEN.MatchString(turn) {
			for _, how := range []*regexp.Regexp{turnHowMade, turnHowMadeEN} {
				if cue := how.FindString(turn); cue != "" {
					return turnAsksHow, cue
				}
			}
		}
	}
	return 0, ""
}

// refusedFiles is where a turn refuses a file, before it is said whether it is
// a file that is refused.
func refusedFiles(turn string) []fileRefusal {
	var refusals []fileRefusal
	add := func(cue *regexp.Regexp, choice bool) {
		for _, at := range cue.FindAllStringIndex(turn, -1) {
			refusals = append(refusals, fileRefusal{at: at, choice: choice})
		}
	}
	add(turnRefusesMade, false)
	add(turnRefusesGiven, true)
	add(turnRefusesHad, true)
	add(turnRefusesIt, true)
	for _, at := range turnRefusesHadEN.FindAllStringIndex(turn, -1) {
		if !fileAfterRefusedEN.MatchString(turn[at[1]:]) {
			refusals = append(refusals, fileRefusal{at: at, choice: true})
		}
	}
	add(turnRefusesMadeEN, false)
	add(turnRefusesGivenEN, true)
	slices.SortFunc(refusals, func(a, b fileRefusal) int {
		return cmp.Or(cmp.Compare(a.at[0], b.at[0]), cmp.Compare(a.at[1], b.at[1]))
	})
	return refusals
}

// refusedFile says whether a refusal in a turn is the turn's refusal of a
// file. A verb of making that stands alone is one only where nothing before it
// names a part of a document. What is refused is one file against another, and
// no refusal of a file, where the same turn asks for another ("给我PPT，不要
// Word", "这份不要了，重新生成一份").
func refusedFile(turn string, refusal fileRefusal, refusals []fileRefusal, which int) bool {
	said := turn[refusal.at[0]:refusal.at[1]]
	kept := formatsIn(said)
	before := afterPause(turn[:refusal.at[0]])
	if !fileThing.MatchString(said) && !fileThingEN.MatchString(said) && !fileLeadAlone.MatchString(before) {
		return false
	}
	if lead := fileFormatEnd.FindString(lastRunes(before, 16)); lead != "" {
		kept[formatFamily(lead)] = true
	}
	// A report is one kind of document beside others.
	if len(kept) == 0 && !refusal.choice && !strings.Contains(said, "报告") {
		return true
	}
	rest := turn
	for i := len(refusals) - 1; i >= 0; i-- {
		if i != which {
			rest = rest[:refusals[i].at[0]] + rest[refusals[i].at[1]:]
		}
	}
	return !turnAsksAnother.MatchString(rest) && !asksOtherFormat(rest, kept)
}

// asksOtherFormat says whether a text asks for a format that is not among
// those refused: one that is asked for, and not one read or made from.
func asksOtherFormat(text string, refused map[string]bool) bool {
	for _, at := range fileFormatIn.FindAllStringIndex(text, -1) {
		family := formatFamily(text[at[0]:at[1]])
		if refused[family] {
			continue
		}
		before := afterPause(text[:at[0]])
		if fileReadBefore.MatchString(before) {
			continue
		}
		if before == "" || fileAskedBefore.MatchString(before) || fileAskedAfter.MatchString(text[at[1]:]) {
			return true
		}
	}
	return false
}

// formatsIn are the formats a text names, each as its family.
func formatsIn(text string) map[string]bool {
	kept := map[string]bool{}
	for _, name := range fileFormatIn.FindAllString(text, -1) {
		kept[formatFamily(name)] = true
	}
	return kept
}

// formatFamily is the family a format name is of.
func formatFamily(name string) string {
	switch strings.ToLower(name) {
	case "pptx", "powerpoint", "ppt", "幻灯片", "演示文稿":
		return "slides"
	case "word", "docx":
		return "word"
	case "excel", "xlsx", "电子表格":
		return "sheet"
	}
	return "pdf"
}

// afterPause is what a text says after its last pause.
func afterPause(text string) string {
	return strings.TrimSpace(text[len(filePause.FindString(text)):])
}

// lastRunes are the last n runes of a text.
func lastRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) > n {
		return string(runes[len(runes)-n:])
	}
	return text
}

// noFileSaid is what the model is told when no document was made for what the
// user said in the turn. The words that said it are named, for the model to
// see why, and no file is offered.
func noFileSaid(kind int, cue string) string {
	said := "（“" + cue + "”）"
	switch kind {
	case turnGreets:
		return "用户这轮只是打招呼或客套" + said + "，没有要求生成文件，所以没有生成任何文档。请直接回应用户，不要调用生成或修改文档的工具。"
	case turnWantsText:
		return "用户这轮要的是先在对话里看到文字" + said + "，所以没有生成文件。请把内容直接写在回答里，不要调用生成或修改文档的工具；用户看过并明确要文件后再生成。"
	case turnAsksHow:
		return "用户这轮是在问怎么做" + said + "，不是在要一份文件，所以没有生成文档。请在回答里解释做法，不要调用生成或修改文档的工具；用户明确要你做时再生成。"
	}
	return "用户这轮明确不要文件" + said + "，所以没有生成任何文档。请直接在回答里给出用户要的内容，不要调用生成或修改文档的工具。"
}

// In chat a model-supplied variant is not an instruction to create more
// files. The user can ask for several deliveries; a new turn is already a
// new task. Canvas runs without a user turn retain their explicit variants.
var singleDelivery = regexp.MustCompile(`(?:只|仅)(?:需要|要|做|生成|交付|保留|输出|给我)?\s*(?:一|1)\s*(?:份|版|套|个文件)|(?i:\bonly one (?:file|version|document|presentation)\b)`)
var multipleDeliveries = regexp.MustCompile(
	`(?:^|[^0-9第])(?:[两二三四五六七八九十几多]|[2-9]|[1-9][0-9])\s*(?:种不同的?|个不同的?|种|个)?\s*(?:份|套|版本|版(?:[，。；、\s]|$)|风格|改法|方案)` +
		`|(?:各|分别)(?:做|生成|出|来|给我|提供)?\s*(?:一|1)\s*(?:份|版|套)|一份[^。！？\n]*[，、,]一份|一版[^。！？\n]*[，、,]一版` +
		`|(?i:\b(?:two|three|four|several|multiple|[2-9]|[1-9][0-9]+)\s+(?:different\s+)?(?:versions|variants|copies|files|decks|presentations|styles|documents)\b)`)

func requestedVariant(turn, variant string, conversational bool) string {
	turn = strings.TrimSpace(turn)
	if conversational && turn != "" && (singleDelivery.MatchString(turn) || !multipleDeliveries.MatchString(turn)) {
		return ""
	}
	return strings.TrimSpace(variant)
}
