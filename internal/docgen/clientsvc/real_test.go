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

//go:build integration

// The client against the real document service, where it is listening. What
// is read here is what it answers, not what a test made it answer.
//
// The test is skipped unless the service is named:
//
//	DOCUMENT_SERVICE_E2E_URL
//	    where the service listens, such as http://127.0.0.1:3987
//	DOCUMENT_SERVICE_E2E_TOKEN
//	    the DOCUMENT_SERVICE_TOKEN it was started with

package clientsvc_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/docgen/clientsvc"
)

// realService is a client of the document service the environment names, and
// where it listens.
func realService(t *testing.T) (string, *clientsvc.Client) {
	t.Helper()
	url, token := os.Getenv("DOCUMENT_SERVICE_E2E_URL"), os.Getenv("DOCUMENT_SERVICE_E2E_TOKEN")
	if url == "" || token == "" {
		t.Skip("the document service is not named; see the test's comment")
	}
	return url, clientsvc.New(clientsvc.Options{BaseURL: url, Token: token})
}

// deck is a deck a model could answer to the service's own prompt: a cover,
// a page of each layout the prompt shows, and a list long enough to be split.
var deck = json.RawMessage(`{"theme":"navy","slides":[
 {"layout":"cover","kicker":"栏目标签","title":"企业知识库三个月试点总结","lead":"副标题","meta":"汇报人 · 日期"},
 {"title":"页标题","kicker":"01 栏目","bullets":["要点一","要点二","要点三"],"callout":"一句话结论"},
 {"title":"数据","chart":{"items":[{"label":"4 月","value":120},{"label":"5 月","value":150}]},"callout":"一句话结论"},
 {"title":"指标","stats":[{"value":"40分钟","label":"查找耗时","note":"试点前"},{"value":"5 倍","label":"月活跃用户","note":"试点后"}]},
 {"title":"表格","table":{"header":["列1","列2"],"rows":[["值","值"],["值","值"]]}},
 {"title":"长要点","bullets":["完成了知识库的选型与部署，接入三个业务系统","整理并入库了试点期间的制度、流程与案例文档","培训了两批共四十名一线人员，覆盖全部试点岗位","建立了文档入库与更新责任到人的管理制度","检索命中率从不足一半提升到八成以上","平均查找耗时由四十分钟降到五分钟以内","沉淀了三十条常见问题与标准答复","下一步推广到其余五个部门并接入统一身份认证"]}
]}`)

// document is a document a model could answer to the service's own prompt.
var document = json.RawMessage(`{"title":"试点总结报告","subtitle":"副标题","meta":"部门 · 日期","blocks":[
 {"type":"h2","text":"背景与目标"},
 {"type":"p","text":"第一章的正文，讲清一件事。"},
 {"type":"ul","items":["要点一","要点二"]},
 {"type":"h2","text":"做了什么"},
 {"type":"ol","items":["步骤一","步骤二"]},
 {"type":"table","header":["列1","列2"],"rows":[["值","值"]],"caption":"表题"},
 {"type":"quote","text":"引用或提示"},
 {"type":"h3","text":"小节标题"},
 {"type":"p","text":"第二章小节的正文。"}
]}`)

// pages is what a model answers to the service's free-path prompt: a page
// section per page, the first a cover, separated by the page marker.
var pages = `<section class="page cover" data-theme="navy" data-layout="cover" data-title="试点总结">
<div class="kicker">栏目标标签</div><h1>企业知识库三个月试点总结</h1><p class="lead">副标题</p><div class="rule"></div><p class="meta">汇报人 · 日期</p>
</section>
--page--
<section class="page" data-theme="navy" data-layout="bullets" data-title="页标题">
<div class="kicker">01 栏目</div><h2>页标题</h2><div class="rule"></div><ul class="bullets"><li>完成了知识库的选型与部署，接入三个业务系统</li><li>整理并入库了试点期间的制度、流程与案例文档</li></ul><div class="callout">一句话结论</div>
</section>
--page--
<section class="page" data-theme="navy" data-layout="stats" data-title="指标">
<div class="kicker">02 栏目</div><h2>指标</h2><div class="rule"></div><div class="stats"><div class="stat"><b>720 人</b><span>月活跃用户</span><small>增长 5 倍</small></div></div>
</section>`

// everyFormat is a render asked for all four files.
var everyFormat = []string{clientsvc.FormatPPTX, clientsvc.FormatPPTXImages, clientsvc.FormatDOCX, clientsvc.FormatPDF}

func TestTheClientSpeaksTheRealDocumentService(t *testing.T) {
	url, client := realService(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	// /healthz needs no token.
	status, err := clientsvc.New(clientsvc.Options{BaseURL: url}).Health(ctx)
	if err != nil || !status.OK || status.Version == "" {
		t.Fatalf("Health = %+v, %v", status, err)
	}

	sets, err := client.PromptSets(ctx)
	if err != nil {
		t.Fatalf("PromptSets: %v", err)
	}
	if len(sets.Sets) != 4 || sets.ServiceVersion != status.Version || sets.PageMarker != "--page--" {
		t.Errorf("the prompt sets: version %q (healthz says %q), marker %q, sets %v", sets.ServiceVersion, status.Version, sets.PageMarker, setNames(sets))
	}
	for _, name := range []string{clientsvc.PromptTemplateSlides, clientsvc.PromptTemplateDocument, clientsvc.PromptFreeSlides, clientsvc.PromptFreeDocument} {
		set, ok := sets.Set(name)
		if !ok || len(set.Messages) != 2 || set.Messages[0].Role != "system" || set.Messages[1].Role != "user" || len(set.Placeholders) == 0 {
			t.Errorf("the set %s read as %+v", name, set)
			continue
		}
		for _, placeholder := range set.Placeholders {
			if !strings.Contains(set.Messages[1].Content, "{{"+placeholder+"}}") {
				t.Errorf("the user message of %s does not hold its placeholder %s", name, placeholder)
			}
		}
	}
	if themes := sets.DesignSystem.Themes; strings.Join(themes, ",") != "navy,dark,fresh" {
		t.Errorf("the design system's themes are %v", themes)
	}

	// The content object, and the string a model answered.
	composed, err := client.Compose(ctx, clientsvc.ComposeRequest{Content: deck, Kind: clientsvc.KindSlides, Style: &clientsvc.Style{Theme: "fresh"}})
	if err != nil {
		t.Fatalf("Compose of a deck: %v", err)
	}
	if !strings.Contains(composed.HTML, `<html lang="zh-CN" data-kind="slides"`) || !strings.Contains(composed.HTML, `data-theme="fresh"`) {
		t.Errorf("the deck was not composed as slides in the style asked for: %s", startOf(composed.HTML))
	}
	if len(composed.Pages) < 6 || composed.Pages[0].Layout != "cover" || composed.Pages[0].Index != 1 || composed.Pages[len(composed.Pages)-1].Index != len(composed.Pages) {
		t.Errorf("the deck's pages: %+v", composed.Pages)
	}
	if len(composed.Decisions) != len(composed.Pages) || composed.Recovered.Theme != "navy" || composed.Recovered.Changes != "" {
		t.Errorf("%d decisions for %d pages; recovered %+v", len(composed.Decisions), len(composed.Pages), composed.Recovered)
	}
	t.Logf("compose warnings: %v", composed.Warnings)

	answered, err := os.ReadFile("../testdata/deck-fenced.txt")
	if err != nil {
		t.Fatalf("read the prototype's answer: %v", err)
	}
	quoted, _ := json.Marshal(string(answered))
	asString, err := client.Compose(ctx, clientsvc.ComposeRequest{Content: quoted, Kind: clientsvc.KindSlides})
	if err != nil {
		t.Fatalf("Compose of a model's answer: %v", err)
	}
	if asString.Recovered.Theme != "navy" || len(asString.Pages) == 0 {
		t.Errorf("the prototype's answer composed as %+v", asString.Recovered)
	}

	written, err := client.Compose(ctx, clientsvc.ComposeRequest{Content: document, Kind: clientsvc.KindDocument})
	if err != nil {
		t.Fatalf("Compose of a document: %v", err)
	}
	if !strings.Contains(written.HTML, `data-kind="document"`) || len(written.Pages) < 3 || written.Pages[0].Layout != "cover" {
		t.Errorf("the document was composed as %+v", written.Pages)
	}

	// The free path: the pages a model wrote, as the service's prompt asks
	// for them.
	sanitized, err := client.Sanitize(ctx, pages)
	if err != nil {
		t.Fatalf("Sanitize: %v", err)
	}
	if sanitized.Pages != 3 || len(sanitized.Removed) != 0 || len(sanitized.Repaired) != 0 || !strings.Contains(sanitized.HTML, `data-kind="slides"`) {
		t.Errorf("sanitized to %d pages, removed %+v repaired %+v", sanitized.Pages, sanitized.Removed, sanitized.Repaired)
	}

	// Every file at once, with the screenshots.
	slides := render(t, ctx, client, composed.HTML, clientsvc.KindSlides, 1280, 720, 220, 14)
	if text := inside(t, slides.Files[clientsvc.FormatPPTX], "ppt/slides/slide1.xml"); !bytes.Contains(text, []byte("企业知识库三个月试点总结")) {
		t.Errorf("the first slide of the editable PPTX does not hold the deck's title: %s", startOf(string(text)))
	}
	if text := inside(t, slides.Files[clientsvc.FormatDOCX], "word/document.xml"); !bytes.Contains(text, []byte("企业知识库三个月试点总结")) {
		t.Errorf("the Word file does not hold the deck's title: %s", startOf(string(text)))
	}
	if picture := inside(t, slides.Files[clientsvc.FormatPPTXImages], "ppt/media/image-1-1.png"); !bytes.HasPrefix(picture, []byte("\x89PNG\r\n\x1a\n")) {
		t.Errorf("the image PPTX holds no picture of the first page")
	}

	report := render(t, ctx, client, written.HTML, clientsvc.KindDocument, 794, 1123, 1400, 10)
	if text := inside(t, report.Files[clientsvc.FormatDOCX], "word/document.xml"); !bytes.Contains(text, []byte("试点总结报告")) || !bytes.Contains(text, []byte("背景与目标")) {
		t.Errorf("the Word file does not hold the document's title and first chapter: %s", startOf(string(text)))
	}
	// What is wrong with the document is only ever on the contents page the
	// service made itself: a short one is reported as an empty page.
	for _, issue := range report.Manifest.Health.Issues {
		if issue.Severity == clientsvc.SeverityError && (issue.Code != clientsvc.IssueEmptyPage || issue.Page > len(report.Manifest.Pages) || report.Manifest.Pages[issue.Page-1].Layout != "toc") {
			t.Errorf("an error on a page that is not the contents page: %+v", issue)
		}
	}

	free := render(t, ctx, client, sanitized.HTML, clientsvc.KindSlides, 1280, 720, 220, 14)
	if text := inside(t, free.Files[clientsvc.FormatPPTX], "ppt/slides/slide1.xml"); !bytes.Contains(text, []byte("企业知识库三个月试点总结")) {
		t.Errorf("the first slide of the free path's PPTX does not hold the page's title: %s", startOf(string(text)))
	}

	// What the service refuses, and how it says it.
	_, err = client.Compose(ctx, clientsvc.ComposeRequest{Content: deck, Kind: "spreadsheet"})
	var refusal *clientsvc.Error
	if !errors.As(err, &refusal) || refusal.Status != http.StatusBadRequest || refusal.Code != "INVALID_KIND" || !strings.Contains(string(refusal.Detail), "spreadsheet") {
		t.Errorf("an unknown kind is (%v), want 400 INVALID_KIND with the kind in its detail", err)
	}
	_, err = client.Compose(ctx, clientsvc.ComposeRequest{Content: json.RawMessage(`""`), Kind: clientsvc.KindSlides})
	if !errors.As(err, &refusal) || refusal.Code != "EMPTY_CONTENT" || !errors.Is(err, clientsvc.ErrUnusable) {
		t.Errorf("empty content is (%v), want 422 EMPTY_CONTENT that matches ErrUnusable", err)
	}
	_, err = client.Render(ctx, clientsvc.RenderRequest{HTML: "<p>x</p>"})
	if !errors.As(err, &refusal) || refusal.Status != http.StatusBadRequest || refusal.Code != "INVALID_FORMATS" || !strings.Contains(string(refusal.Detail), "pptx-images") {
		t.Errorf("a render without formats is (%v), want 400 INVALID_FORMATS that names the allowed ones", err)
	}
	_, err = client.Sanitize(ctx, `<section class="page"><h2>never closed`)
	if !errors.As(err, &refusal) || refusal.Code != "TRUNCATED" || !errors.Is(err, clientsvc.ErrUnusable) {
		t.Errorf("markup cut off before the end is (%v), want 422 TRUNCATED that matches ErrUnusable", err)
	}
	_, err = clientsvc.New(clientsvc.Options{BaseURL: url, Token: "not-the-token"}).Compose(ctx, clientsvc.ComposeRequest{Content: deck, Kind: clientsvc.KindSlides})
	if !errors.As(err, &refusal) || refusal.Status != http.StatusUnauthorized || !errors.Is(err, clientsvc.ErrUnavailable) {
		t.Errorf("a wrong token is (%v), want 401 that matches ErrUnavailable", err)
	}
	_, err = client.Compose(ctx, clientsvc.ComposeRequest{Content: deck, Kind: clientsvc.KindSlides, Style: &clientsvc.Style{Theme: "navy", Density: "compact"}})
	if err != nil {
		t.Errorf("the style as an object is the contract's: %v", err)
	}
	_, err = client.Render(ctx, clientsvc.RenderRequest{HTML: "<p>x</p>"})
	if !errors.As(err, &refusal) || refusal.Status != http.StatusBadRequest || refusal.Code != "INVALID_FORMATS" {
		t.Errorf("a render without formats is (%v), want 400 INVALID_FORMATS", err)
	}
	_, err = client.Render(ctx, clientsvc.RenderRequest{HTML: "<p>x</p>", Formats: []string{"xlsx"}})
	if !errors.As(err, &refusal) || refusal.Code != "INVALID_FORMATS" || !strings.Contains(string(refusal.Detail), "pptx-images") {
		t.Errorf("a render with an unknown format is (%v), want 400 INVALID_FORMATS that names the allowed ones", err)
	}
}

// render renders html in every file and the screenshots, and reads the
// manifest as the contract writes it for a kind.
func render(t *testing.T, ctx context.Context, client *clientsvc.Client, html, kind string, width, height, charLimit, minFont int) *clientsvc.RenderResult {
	t.Helper()
	screenshot := true
	rendered, err := client.Render(ctx, clientsvc.RenderRequest{HTML: html, Formats: everyFormat, Screenshot: &screenshot})
	if err != nil {
		t.Fatalf("Render of the %s: %v", kind, err)
	}
	manifest := rendered.Manifest
	if manifest.Kind != kind || manifest.PageSize.Width != width || manifest.PageSize.Height != height ||
		manifest.Thresholds.CharLimit != charLimit || manifest.Thresholds.MinFontPx != minFont || manifest.Thresholds.EmptyPageChars != 20 || manifest.ServiceVersion == "" {
		t.Errorf("the manifest of the %s: kind %q, page size %+v, thresholds %+v, version %q", kind, manifest.Kind, manifest.PageSize, manifest.Thresholds, manifest.ServiceVersion)
	}
	if len(rendered.Pages) != len(manifest.Pages) || len(manifest.Pages) == 0 {
		t.Fatalf("the %s has %d pages and %d screenshots", kind, len(manifest.Pages), len(rendered.Pages))
	}
	for i, page := range manifest.Pages {
		if page.Index != i+1 || page.File == nil || *page.File != fmt.Sprintf("pages/%03d.png", i+1) {
			t.Errorf("page %d of the %s: %+v", i+1, kind, page)
		}
		image, err := png.Decode(bytes.NewReader(rendered.Pages[i]))
		if err != nil {
			t.Errorf("page %d of the %s is not a PNG: %v", i+1, kind, err)
			continue
		}
		// The screenshot is as large as the page box, rounded up to a pixel.
		if image.Bounds().Dx() < width || image.Bounds().Dx() > width+1 || image.Bounds().Dy() < height || image.Bounds().Dy() > height+1 {
			t.Errorf("page %d of the %s is %v, want %d by %d", i+1, kind, image.Bounds(), width, height)
		}
	}
	if !bytes.HasPrefix(rendered.Files[clientsvc.FormatPDF], []byte("%PDF")) {
		t.Errorf("the pdf file of the %s starts %q", kind, startOf(string(rendered.Files[clientsvc.FormatPDF])))
	}
	health, _ := json.Marshal(manifest.Health)
	t.Logf("%s: %d pages, layouts %v, health %s, timings %v", kind, len(manifest.Pages), layouts(manifest), health, manifest.TimingsMS)
	return rendered
}

func layouts(manifest clientsvc.Manifest) []string {
	var layouts []string
	for _, page := range manifest.Pages {
		layouts = append(layouts, page.Layout)
	}
	return layouts
}

// inside reads an entry of an Office file, which is a zip.
func inside(t *testing.T, file []byte, entry string) []byte {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatalf("a file of %d bytes is not an Office file: %v", len(file), err)
	}
	for _, candidate := range archive.File {
		if candidate.Name != entry {
			continue
		}
		opened, err := candidate.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer opened.Close()
		raw, err := io.ReadAll(opened)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var names []string
	for _, candidate := range archive.File {
		names = append(names, candidate.Name)
	}
	t.Fatalf("the Office file holds no %s; it holds %v", entry, names)
	return nil
}

func setNames(sets *clientsvc.PromptSets) []string {
	var names []string
	for name := range sets.Sets {
		names = append(names, name)
	}
	return names
}

// startOf is the start of a text, for a message.
func startOf(text string) string {
	raw := []byte(text)
	if len(raw) > 200 {
		return string(raw[:200]) + "…"
	}
	return text
}
