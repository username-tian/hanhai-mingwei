package docgen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	paragraphRef = regexp.MustCompile(`第\s*([0-9零一二三四五六七八九十两]+)\s*(?:自然)?段`)
	// Capture the entire token before validating it. A partial match on
	// either side of a separator can turn 1,200 into 1 or 200.
	numberRegex = regexp.MustCompile(`[+−－-]?[0-9]+(?:[.,，．][0-9]+)*`)
	validNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)(?:\.[0-9]+)?$`)
	changeVerb  = regexp.MustCompile(`修改为|改成|改为|换成|调整为|替换为|变更为|改到|调到|调至|调整到|调整至|变为|改至|设为|提高到|降至`)
	// Do not interpret an incidental "为" as a change request.
	shortChange   = regexp.MustCompile(`([0-9](?:万元|亿元|元|%|％|人|天|万)?)\s*为\s*([+−－-]?[0-9])`)
	uncertainEdit = regexp.MustCompile(`不要|请勿|不用|无需|不必|不想|别动|不动|别把|别将|别改|勿改|禁止|不能|不改|不应|不可|不准|不得|保持原样|原值保持不变|原文保持不变|先不|是否|能否|可以吗|合适|如果|假如|假设|怎么样|如何|建议吗|要不要|还是|或者|[?？]`)
	// A paragraph can have several quantities with the same unit. An
	// explicit field name must agree with the label nearest the old value.
	metricLabel  = regexp.MustCompile(`租金|押金|定金|订金|尾款|预算|备用金|利润|收入|营收|支出|成本|单价|总价|税率|合格率|完成率|增长率|工期|人数`)
	fieldLead    = regexp.MustCompile(`^(?:(?:请|麻烦|帮我|只|把|将|修改|更改|调整|改|的|里|中|从|原文|原来的|原来|数值|金额|数字|为|由|[，,：:。\s]))+`)
	fieldEnd     = regexp.MustCompile(`(?:从|由|为|的|数值|数字|金额|[：:\s])+$`)
	detachedSign = regexp.MustCompile(`[负正+−－-]\s*$`)
	editSuffix   = regexp.MustCompile(`^[，,。；;！!\s]*(?:(?:其他|其它|其余)(?:内容|部分|段落)?(?:保持)?不变[。！!\s]*)?$`)
	// keptRest says of a feedback that everything but the edit stays as it is.
	// That bounds the edit; it is not doubt about it, so it is taken out before
	// the feedback is read for uncertainty.
	keptRest           = regexp.MustCompile(`[，,。；;！!\s]*(?:其他|其它|其余|别的|剩下的?)(?:地方|处|内容|部分|段落|的)?(?:都|均|全部|也)?(?:什么)?(?:不要|不用|不许|别|无需|不必)?(?:动|改|碰|调整|变动|改动|变)(?:吗|哦|哈|啊)?|(?:其他|其它|其余)(?:内容|部分|段落)?(?:都|均)?(?:保持)?(?:不变|不动|照旧|保留)|保持(?:原样|不变|原貌)|(?:正文|内容|事实|数据)(?:都)?(?:保持)?(?:不变|不要动|不动)|(?:不要|不用|不许|别|无需|不必)(?:再|去)?(?:动|改|碰|调整|改动|变)(?:其他|其它|其余|别的)(?:地方|处|内容|部分|段落)?(?:吗|哦|哈|啊)?|(?:其他|其它|其余|别的)[^，。；,;\n]{0,8}?(?:保持)?(?:不变|不动|照旧)`)
	chineseValue       = regexp.MustCompile(`[正负零〇一二两三四五六七八九十百千万亿壹贰叁肆伍陆柒捌玖拾佰仟点]+(?:万?元|亿元|人|天|个?月|[%％])`)
	numericPunctuation = strings.NewReplacer("，", ",", "．", ".", "−", "-", "－", "-")
)

func feedbackNumbers(s string) []string { return numberRegex.FindAllString(s, -1) }

type numberAndUnit struct {
	value, unit string
	start, end  int
}

// Comparison is exact, including for amounts beyond floating point precision.
func canonicalNumber(value string) string {
	raw := numericPunctuation.Replace(value)
	if !validNumber.MatchString(raw) {
		return ""
	}
	raw = strings.ReplaceAll(strings.TrimPrefix(raw, "+"), ",", "")
	if strings.Contains(raw, ".") {
		raw = strings.TrimSuffix(strings.TrimRight(raw, "0"), ".")
	}
	return raw
}

func numbersWithUnits(text string) []numberAndUnit {
	var out []numberAndUnit
	for _, span := range numberRegex.FindAllStringIndex(text, -1) {
		out = append(out, numberAndUnit{value: text[span[0]:span[1]], unit: unitAfter(text, span[1]), start: span[0], end: span[1]})
	}
	return out
}

func matchesMetric(instruction, prefix string) bool {
	// With no named field a single unambiguous value is enough. When
	// a field was supplied, also match names outside our known list.
	if loc := numberRegex.FindStringIndex(instruction); loc != nil {
		instruction = instruction[:loc[0]]
	}
	field := fieldEnd.ReplaceAllString(fieldLead.ReplaceAllString(instruction, ""), "")
	if field == "" {
		return true
	}
	if i := strings.LastIndexAny(prefix, "，,；;。！？\n0123456789"); i >= 0 {
		prefix = prefix[i:]
	}
	label := fieldEnd.ReplaceAllString(prefix, "")
	return strings.HasSuffix(label, field)
}

func unitAfter(text string, end int) string {
	rest := strings.TrimSpace(text[end:])
	for _, u := range []string{"万元", "亿元", "万人次", "万人", "万美元", "元", "％", "%", "个月", "月", "人次", "人数", "人", "天", "万"} {
		if strings.HasPrefix(rest, u) {
			if u == "万" && len(rest) > len(u) && !strings.ContainsRune(",.;! \n，。；！、", []rune(rest[len(u):])[0]) {
				return ""
			}
			return u
		}
	}
	return ""
}

func sameUnit(a, b string) bool {
	return a == b || (a == "％" && b == "%") || (a == "%" && b == "％")
}

func ordinal(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	s = strings.ReplaceAll(s, "两", "二")
	digit := func(v string) int {
		if len([]rune(v)) != 1 {
			return -1
		}
		pos := strings.Index("零一二三四五六七八九", v)
		if pos < 0 {
			return -1
		}
		return pos / len("零")
	}
	left, right, tens := strings.Cut(s, "十")
	if !tens {
		return digit(s)
	}
	if left == "" {
		left = "一"
	}
	if right == "" {
		right = "零"
	}
	if digit(left) <= 0 || digit(right) < 0 {
		return 0
	}
	return 10*digit(left) + digit(right)
}

// Only separate an unambiguous, fully recognized style clause. Never strip
// extra instructions, negations, alternative amounts or a second edit.
var separateColour = regexp.MustCompile(`[，,；;]\s*(?:配色|主色|主色调|颜色)(?:改为|换成|用|改成|调整为)(?:绿色|蓝色|红色|橙色|紫色)[。！!\s]*$`)

// scopedWordEdit makes a bounded numeric edit of a Word document from what
// the user said. The returns are the block that changes, the edit itself and
// a refusal: a non-nil error asks the user a question and keeps the draft as
// it is — the original is never silently rewritten beyond what was asked.
// Paragraph ordinals count body paragraphs, not headings or tables. A zero
// block means this is not a scoped edit and the model revises as usual.
func scopedWordEdit(previous *Content, feedback string) (int, *revision, error) {
	if previous.Document == nil || previous.Format != FormatDOCX {
		return 0, nil, nil
	}
	refs := paragraphRef.FindAllStringSubmatch(feedback, -1)
	// The ordinal belongs to the selector, never to the old amount.
	instruction := paragraphRef.ReplaceAllString(feedback, "")
	kept := keptRest.MatchString(instruction)
	instruction = keptRest.ReplaceAllString(instruction, "")
	if strings.Contains(instruction, "改") || strings.Contains(instruction, "调整") {
		instruction = shortChange.ReplaceAllString(instruction, "${1}改为${2}")
	}
	verbs := changeVerb.FindAllStringIndex(instruction, -1)
	bounded := kept || strings.Contains(feedback, "只") || strings.Contains(feedback, "其他不变") || strings.Contains(feedback, "其余不变")
	numeric := false
	if len(verbs) > 0 {
		right := strings.TrimSpace(instruction[verbs[0][1]:])
		numeric = numberRegex.MatchString(right) || chineseValue.MatchString(right)
	}
	if !numeric && len(refs) > 0 && (uncertainEdit.MatchString(instruction) ||
		(metricLabel.MatchString(instruction) && (strings.Contains(instruction, "改") || strings.Contains(instruction, "调"))) ||
		numberRegex.MatchString(instruction) || chineseValue.MatchString(instruction)) {
		return 0, nil, fmt.Errorf("请明确要修改的指标、新值和单位，原稿未动")
	}
	if !numeric && !bounded {
		return 0, nil, nil
	}
	if numeric && (len(verbs) != 1 || uncertainEdit.MatchString(instruction)) {
		return 0, nil, fmt.Errorf("请确认是否修改，并指定唯一的新值，原稿未动")
	}
	if len(refs) > 1 {
		return 0, nil, fmt.Errorf("一次只改一个段落，请分开说或引用原句，原稿未动")
	}
	target := 0
	if len(refs) == 1 {
		n := ordinal(refs[0][1])
		for i, b := range previous.Document.Blocks {
			if b.Type == "p" {
				n--
				if n == 0 {
					target = i + 1
					break
				}
			}
		}
		if target == 0 {
			return 0, nil, fmt.Errorf("找不到指定的正文段落，请核对段落序号或引用原句，原稿未动")
		}
	}
	if !numeric {
		return target, nil, nil
	}
	left := strings.TrimSpace(instruction[:verbs[0][0]])
	right := strings.TrimSpace(instruction[verbs[0][1]:])
	from, to := numbersWithUnits(left), numbersWithUnits(right)
	if len(to) != 1 || to[0].start != 0 || canonicalNumber(to[0].value) == "" || len(from) > 1 {
		return 0, nil, fmt.Errorf("请用完整的阿拉伯数字和单位说明一处修改，原稿未动")
	}
	replacement := to[0]
	tail := strings.TrimPrefix(strings.TrimSpace(right[replacement.end:]), replacement.unit)
	if !editSuffix.MatchString(tail) {
		return 0, nil, fmt.Errorf("请单独说明目标数值和完整单位，原稿未动")
	}
	if len(from) == 0 {
		if target == 0 || chineseValue.MatchString(left) {
			return 0, nil, fmt.Errorf("请指定段落并核对原值，原稿未动")
		}
	} else {
		cited := from[0]
		if detachedSign.MatchString(left[:cited.start]) || canonicalNumber(cited.value) == "" || strings.TrimSpace(left[cited.end:]) != cited.unit {
			return 0, nil, fmt.Errorf("请确认原文中的数值和单位，原稿未动")
		}
	}
	var match int
	var original numberAndUnit
	for i, b := range previous.Document.Blocks {
		if b.Type != "p" || (target != 0 && target != i+1) {
			continue
		}
		for _, span := range numbersWithUnits(b.Text) {
			if len(from) == 1 {
				cited := from[0]
				if canonicalNumber(span.value) != canonicalNumber(cited.value) || (cited.unit != "" && !sameUnit(cited.unit, span.unit)) {
					continue
				}
			}
			if match != 0 {
				return 0, nil, fmt.Errorf("原文中有多处数字，请指定段落和原值，原稿未动")
			}
			match, original = i+1, span
		}
	}
	if match == 0 || canonicalNumber(original.value) == "" {
		return 0, nil, fmt.Errorf("未找到匹配的原值，请核对原文，原稿未动")
	}
	// A missing unit is not a wildcard. In particular, a code, date or
	// unsupported unit must never be treated as a budget.
	if original.unit == "" || !sameUnit(replacement.unit, original.unit) {
		return 0, nil, fmt.Errorf("原文与新值的单位不一致或不明确，请确认要改的数据和单位，原稿未动")
	}
	prefix := previous.Document.Blocks[match-1].Text[:original.start]
	if strings.Contains(left, "保持不变") || !matchesMetric(left, prefix) {
		return 0, nil, fmt.Errorf("指定的指标与原文不一致，请引用要修改的原句，原稿未动")
	}
	if detachedSign.MatchString(prefix) {
		return 0, nil, fmt.Errorf("请明确负数的符号和修改后的完整数值，原稿未动")
	}
	if canonicalNumber(original.value) == canonicalNumber(replacement.value) {
		return 0, nil, fmt.Errorf("该处已经是%s%s，未生成新版本", original.value, original.unit)
	}
	next := *previous
	d := *previous.Document
	d.Blocks = append([]Block(nil), d.Blocks...)
	b := &d.Blocks[match-1]
	b.Text = b.Text[:original.start] + replacement.value + b.Text[original.end:]
	// Check the rendered token in context, including its unit, before
	// returning a version. Do not accept a prefix of a larger number.
	verified := false
	for _, span := range numbersWithUnits(b.Text) {
		if span.start == original.start && span.value == replacement.value && span.unit == original.unit {
			verified = true
			break
		}
	}
	if !verified {
		return 0, nil, fmt.Errorf("无法核对修改后的数值和单位，原稿未动")
	}
	next.Document = &d
	summary := original.value + original.unit + " → " + replacement.value + original.unit
	return match, &revision{content: &next, changes: []Change{{What: summary}}}, nil
}
