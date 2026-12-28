package component

import (
	"regexp"
	"strings"
	"unicode"
)

// A turn that asks for a file to be made or changed says what, in a noun for
// a file, and asks it, in a verb of making or changing. A question about
// files that asks none of them ("how do I download a file?") is not one.
var (
	fileNouns    = regexp.MustCompile(`(?i)文档|文件|表格|幻灯片|演示文稿|报表|版本|word|ppt|pdf|excel|docx|xlsx|pptx|\bdocument\b|\bfile\b|\bslides?\b|\breport\b|\bversion\b`)
	makeVerbs    = regexp.MustCompile(`(?i)生成|制作|做成|做一|导出|输出|给我|帮我|修改|改一|改成|改为|调整|重新|排版|整理成|\bgenerate\b|\bcreate\b|\bmake\b|\bexport\b|\brevise\b|\bmodify\b|\bchange\b`)
	madeClaims   = regexp.MustCompile(`(?i)附件卡片|点击.{0,16}下载|可以下载|即可下载|可下载|下载链接|已(为您|为你|经)?生成|已(导出|产出|输出)|生成了|创建成功|(click|see|find).{0,40}(download|attachment|card)|download (it|the file|below)|has been (generated|created|exported)|(generated|created|exported) (the|a|your|new)`)
	madeDenials  = regexp.MustCompile(`(?i)无法(执行|生成|修改|完成|导出)|不能(生成|修改|执行)|没有.{0,10}(生成|文档处理)能力|我看不到|生成失败|无法下载|(can'?t|cannot|unable to|could not|failed to) (generate|create|edit|revise|make|modify)`)
	noteNoFile   = "\n\n> 系统提示：本次并没有生成或修改文件（没有产生新的附件），上面“已生成”的说法不准确。请重试一次，或直接点已有文件卡片上的“修改”按钮。"
	noteHasFile  = "\n\n> 系统提示：文件其实已经生成，附件卡片就在下方，可以直接下载。"
	noteNoFileEN = "\n\n> System note: no file was generated or changed this time (there is no new attachment), so the answer above is wrong about that. Try again, or use the \"修改\" (Revise) button on an existing file card."
	noteHasFileEN = "\n\n> System note: the file was generated after all; its card is right below and can be downloaded."
)

// fileClaimNote is what is said after an answer that is wrong about a file:
// one that says a file was made where the run made none, or that none could
// be made where the run made one. It is nothing when the user asked for no
// file, or when the answer and the run agree. What the run made is the
// count of downloads it collected.
func fileClaimNote(content string, downloads int, question string) string {
	if !fileNouns.MatchString(question) || !makeVerbs.MatchString(question) || strings.TrimSpace(content) == "" {
		return ""
	}
	english := true
	for _, r := range content {
		if unicode.Is(unicode.Han, r) {
			english = false
			break
		}
	}
	claims, denies := madeClaims.MatchString(content), madeDenials.MatchString(content)
	switch {
	case downloads == 0 && claims && !denies:
		if english {
			return noteNoFileEN
		}
		return noteNoFile
	case downloads > 0 && denies && !claims:
		if english {
			return noteHasFileEN
		}
		return noteHasFile
	}
	return ""
}
