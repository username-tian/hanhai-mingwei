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

// A document made by what really lays one out and renders it: the document
// service where it listens. The model side is the real model gateway over a
// vendor that answers what the POC's models really answered, chosen by the
// document service's own prompt set that the pipeline sent. The register and
// the object storage are the test's own.
//
// The test is skipped unless the service is named:
//
//	DOCUMENT_SERVICE_E2E_URL      where the document service listens
//	DOCUMENT_SERVICE_E2E_TOKEN    its shared secret, when it asks for one

package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/docgen/clientsvc"
	"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/gatewaytest"
	"hanhai-mingwei/internal/service/file"
	"hanhai-mingwei/internal/storage"
)

// gatewayModel is the team's chat model, saved as one that reads images.
const gatewayModel = "923456789abcdef0123456789abcdef"

var catalog struct {
	sync.Once
	err error
}

// modelGateway opens the model gateway over the test's register, with the
// team's chat model saved for the team and the vendor behind it, and points
// this process's gateway client at it. Both are put back when the test ends.
func modelGateway(t *testing.T, db *gorm.DB, vendor *gatewaytest.Vendor) {
	t.Helper()
	t.Setenv(common.EnvAllowAnyHost, "true")
	catalog.Do(func() { catalog.err = models.InitProviderManager(filepath.Join("..", "..", "..", "conf", "models")) })
	if catalog.err != nil {
		t.Fatalf("InitProviderManager: %v", catalog.err)
	}
	if err := db.AutoMigrate(&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatalf("migrate the models: %v", err)
	}
	gatewaytest.Migrate(t, db)
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "provider-gateway", UserID: owner, TenantID: team, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-gateway", ProviderID: "provider-gateway", InstanceName: "default", APIKey: "stored-key", Status: "active",
			Extra: `{"base_url":"` + vendor.URL() + `"}`},
		&entity.TenantModel{ID: gatewayModel, ProviderID: "provider-gateway", InstanceID: "instance-gateway", ModelName: "writer",
			ModelType: int(entity.ModelTypeChat), Status: "active", Extra: `{"max_tokens":128000,"vision":"true"}`},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	gatewaytest.Start(t, db)
}

// completion is one completion as the OpenAI-compatible vendor writes it.
func completion(w http.ResponseWriter, model, content string, completionTokens int) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "chatcmpl-vendor", "object": "chat.completion", "model": model,
		"choices": []any{map[string]any{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": content}}},
		"usage":   map[string]any{"prompt_tokens": 11, "completion_tokens": completionTokens, "total_tokens": 11 + completionTokens},
	})
}

// poc is one of the POC's real model answers, kept word for word under
// testdata.
func poc(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", name))
	if err != nil {
		t.Fatalf("read the POC's answer %s: %v", name, err)
	}
	return string(raw)
}

// spoken is the document service with what it answered kept for the test: what
// it said of each content it laid out, and what it measured of the last
// document it rendered.
type spoken struct {
	docgen.Service
	warnings [][]string
	pages    []clientsvc.PageHealth
}

func (s *spoken) Compose(ctx context.Context, request clientsvc.ComposeRequest) (*clientsvc.ComposeResult, error) {
	result, err := s.Service.Compose(ctx, request)
	if err == nil {
		s.warnings = append(s.warnings, result.Warnings)
	}
	return result, err
}

func (s *spoken) Render(ctx context.Context, request clientsvc.RenderRequest) (*clientsvc.RenderResult, error) {
	result, err := s.Service.Render(ctx, request)
	if err == nil {
		s.pages = result.Manifest.Pages
	}
	return result, err
}

// titled fails the test when a page the document service laid out has no
// title: its table of contents, its manifest and the exported file name pages
// by it.
func titled(t *testing.T, pages []clientsvc.PageHealth) {
	t.Helper()
	if len(pages) == 0 {
		t.Fatalf("the document service laid out no page")
	}
	for _, page := range pages {
		if strings.TrimSpace(page.Title) == "" {
			t.Errorf("page %d, laid out as %s, has no title", page.Index, page.Layout)
		}
	}
}

// deckObject is the JSON object inside a model's answer that holds a deck.
func deckObject(t *testing.T, answer string) map[string]any {
	t.Helper()
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	var object map[string]any
	if start < 0 || end < start || json.Unmarshal([]byte(answer[start:end+1]), &object) != nil {
		t.Fatalf("the answer holds no deck: %s", answer[:min(len(answer), 80)])
	}
	return object
}

// asks is what the vendor's model was asked, kept for the test to read: each
// revision's user message.
type asks struct{ revisions []string }

// What a model answers where the POC asked none: a report in each of the two
// shapes the document service's prompt sets ask for, and what it says when it
// revises each kind of document.
const (
	reportAnswer = `{"title":"企业知识库三个月试点总结","subtitle":"2024年3月—5月","meta":"数字化转型项目组","blocks":[
 {"type":"h2","text":"试点背景"},
 {"type":"p","text":"跨部门信息散落在邮件、网盘和个人电脑中，检索耗时，重复劳动普遍。为验证统一知识平台的价值，公司在研发、市场、客服三个部门开展了三个月的试点。"},
 {"type":"h2","text":"实施路径"},
 {"type":"ul","items":["第一阶段完成平台选型、部署与权限体系搭建","第二阶段迁移项目文档、SOP 与 FAQ 共 1,800 篇","每周运营复盘，收集反馈并迭代功能配置"]},
 {"type":"h2","text":"核心成果"},
 {"type":"table","header":["指标","试点前","试点后"],"rows":[["平均检索耗时","25 分钟","14 分钟"],["员工月活率","58%","87%"],["沉淀知识文档","0","1,820 篇"]],"caption":"试点前后对比"},
 {"type":"quote","text":"小步快跑，先解决高频痛点，再追求大而全。"},
 {"type":"h2","text":"下一步"},
 {"type":"ol","items":["分两批推广至全公司六个部门","成立常设知识运营小组"]}]}`
	reportRevised = `{"changes":"下一步补充了风险提示","document":{"title":"企业知识库三个月试点总结","blocks":[
 {"type":"h2","text":"试点背景"},{"type":"p","text":"三个月的试点验证了统一知识平台的价值。"},
 {"type":"h2","text":"下一步"},{"type":"p","text":"分两批推广至全公司六个部门。"},{"type":"quote","text":"推广前需完成内容治理机制的建立。"}]}}`
	chapters = `<section class="page" data-theme="navy" data-layout="flow" data-title="试点背景"><h2>试点背景</h2><p>跨部门信息分散，检索耗时；三个部门开展了三个月的试点。</p></section>
--page--
<section class="page" data-theme="navy" data-layout="flow" data-title="实施路径"><h2>实施路径</h2><ul class="bullets"><li>先完成平台部署与权限搭建</li><li>再迁移文档 1,800 篇</li></ul></section>
--page--
<section class="page" data-theme="navy" data-layout="flow" data-title="下一步计划"><h2>下一步计划</h2><p>分两批推广至全公司六个部门，并成立知识运营小组。</p></section>`
	chaptersRevised = `{"theme":"navy","changes":"下一步计划补充了风险提示","pages":[` +
		`"<section class=\"page\" data-theme=\"navy\" data-layout=\"flow\" data-title=\"试点背景\"><h2>试点背景</h2><p>三个部门开展了三个月的试点。</p></section>",` +
		`"<section class=\"page\" data-theme=\"navy\" data-layout=\"flow\" data-title=\"下一步计划\"><h2>下一步计划</h2><p>分两批推广，推广前完成内容治理。</p></section>"]}`
)

// answers is every answer the vendor's model gives, read before the first
// ask: the POC's answers are read from disk here, on the test's own goroutine.
type answers struct{ critique, deck, untitled, retitled, pages, deckAgain, pagesAgain string }

// modelAnsweringAsThePOCDid is the vendor's model: it answers by what it was
// asked. The document service's prompt set that the pipeline sent opens the
// system message and names the document wanted, so the answer is the one a
// model gave the POC for it; a revision is told by its own instructions. Asked
// for a deck with no title on any page, it writes the POC's deck with every
// title taken out, and asked to revise for what the document service said of
// it, it puts them back. Asked to plan a document before a word of it is
// written, which the POC was not, it plans as it is asked to.
func modelAnsweringAsThePOCDid(t *testing.T, seen *asks) gatewaytest.Script {
	t.Helper()
	have := answers{critique: poc(t, "revise-critique.json"), deck: poc(t, "deck-fenced.txt"), pages: poc(t, "free-sections.txt"), deckAgain: poc(t, "revise-wrong-closer.txt")}
	// The POC's free deck as a model hands it back on a revision: the same
	// pages in another theme, each as the page section it learned to write,
	// inside the JSON a revision answers with.
	pages := strings.Split(strings.TrimSpace(have.pages), "\n--page--\n")
	for i, page := range pages {
		pages[i] = strings.ReplaceAll(strings.TrimSpace(page), `data-theme="navy"`, `data-theme="dark"`)
	}
	if len(pages) != 10 || strings.Contains(pages[9], "--page--") || !strings.Contains(pages[0], `data-theme="dark"`) {
		t.Fatalf("the POC's pages did not come apart at the page marker: %d pages", len(pages))
	}
	encoded, _ := json.Marshal(map[string]any{"theme": "dark", "changes": "换成深色科技风，留白更充足", "slides": pages})
	have.pagesAgain = string(encoded)
	// The POC's deck with no title on any page, and the same deck, titled
	// again, as a revision answers it.
	bare := deckObject(t, have.deck)
	for _, slide := range bare["slides"].([]any) {
		object := slide.(map[string]any)
		delete(object, "title")
		delete(object, "kicker")
	}
	if encoded, _ = json.Marshal(bare); encoded == nil {
		t.Fatalf("the POC's deck without its titles does not encode")
	}
	have.untitled = string(encoded)
	titledAgain, _ := json.Marshal(map[string]any{"theme": "navy", "changes": "每一页都补上了标题", "deck": deckObject(t, have.deck)})
	have.retitled = string(titledAgain)
	return func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		messages, _ := body["messages"].([]any)
		name, _ := body["model"].(string)
		first, second := messages[0].(map[string]any), map[string]any{}
		if len(messages) > 1 {
			second, _ = messages[1].(map[string]any)
		}
		system, _ := first["content"].(string)
		user, _ := second["content"].(string)
		// The ask as the pipeline hands one to a model: by it a planning ask is
		// told from the writing.
		asked := []models.Message{{Role: "system", Content: system}, {Role: "user", Content: user}}
		var answer string
		switch {
		case clientsvctest.PlanAsked(asked):
			// The pipeline has the document planned before it is written; the
			// plan has the count the ask names and the cover first.
			answer = clientsvctest.PlannedAsAsked(asked)
		case system == "":
			// The pages are shown to the model: the message is text and images.
			answer = have.critique
		case !strings.Contains(system, "这次是修改一份已有的文档"):
			switch {
			case strings.HasPrefix(system, "你是汇报材料撰写助手") && strings.Contains(user, "不要写标题"):
				answer = have.untitled
			case strings.HasPrefix(system, "你是汇报材料撰写助手"):
				answer = have.deck
			case strings.HasPrefix(system, "你是资深演示文稿设计师"):
				answer = have.pages
			case strings.HasPrefix(system, "你是报告撰写助手"):
				answer = reportAnswer
			case strings.HasPrefix(system, "你是报告排版设计师"):
				answer = chapters
			}
		default:
			seen.revisions = append(seen.revisions, user)
			switch {
			case strings.Contains(system, `"deck":{`) && strings.Contains(user, "文档服务排版时提示"):
				answer = have.retitled
			case strings.Contains(system, `"deck":{`):
				answer = have.deckAgain
			case strings.Contains(system, `"slides":["`):
				answer = have.pagesAgain
			case strings.Contains(system, `"pages":[`):
				answer = chaptersRevised
			default:
				answer = reportRevised
			}
		}
		if answer == "" {
			t.Errorf("the model was asked for what the test wrote no answer: %q", system[:min(len(system), 160)])
			w.WriteHeader(http.StatusNotAcceptable)
			return
		}
		completion(w, name, answer, len(answer)/2)
	}
}

// openedFile is a kept document's file, opened as the Office zip it is, with
// every part of it read.
func openedFile(t *testing.T, ctx context.Context, b *bench, view *View) map[string]string {
	t.Helper()
	_, content, err := b.store.File(ctx, view.ID)
	if err != nil || int64(len(content)) != view.Size {
		t.Fatalf("the file of %s: %d bytes, %v", view.Filename, len(content), err)
	}
	archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("%s is not an Office file: %v", view.Filename, err)
	}
	parts := map[string]string{}
	for _, entry := range archive.File {
		opened, err := entry.Open()
		if err != nil {
			t.Fatalf("open %s in %s: %v", entry.Name, view.Filename, err)
		}
		var text bytes.Buffer
		_, _ = text.ReadFrom(opened)
		_ = opened.Close()
		parts[entry.Name] = text.String()
	}
	if !strings.HasPrefix(parts["[Content_Types].xml"], "<?xml") {
		t.Fatalf("%s is not an Office package: %v", view.Filename, parts)
	}
	return parts
}

// xmlText is an Office XML part with its markup taken out: what a reader reads.
func xmlText(part string) string {
	var out strings.Builder
	for {
		at := strings.IndexByte(part, '<')
		if at < 0 {
			out.WriteString(part)
			break
		}
		out.WriteString(part[:at])
		end := strings.IndexByte(part[at:], '>')
		if end < 0 {
			break
		}
		part = part[at+end+1:]
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

// about is a measured size within a pixel of another: the service measures in
// fractions of a pixel and the picture has whole ones.
func about(measured, taken int) bool {
	return measured-taken <= 1 && taken-measured <= 1
}

// A deck is written from the document service's prompt set and laid out by
// it; a second is written page by page by the model; a report is laid out as
// a document from its content and from its chapters; a message is exported.
// Every file is opened and read, every page comes back from the service with a
// title, a deck no page of which carries one is revised once for what the
// service said of it, the deck is revised from a tag the user may click, the
// revision is saved, and what was not saved is cleaned up when its retention
// is over.
func TestDocumentsAreMadeByTheRealDocumentService(t *testing.T) {
	serviceURL, serviceToken := os.Getenv("DOCUMENT_SERVICE_E2E_URL"), os.Getenv("DOCUMENT_SERVICE_E2E_TOKEN")
	if serviceURL == "" {
		t.Skip("DOCUMENT_SERVICE_E2E_URL does not name the document service; see the test's comment")
	}
	clientsvc.Configure(serviceURL, serviceToken)
	t.Cleanup(clientsvc.Reset)
	// The service is reached before a model is asked: unreachable, nothing
	// below would say why.
	probe, probeCancel := context.WithTimeout(t.Context(), 30*time.Second)
	status, err := clientsvc.Default().Health(probe)
	probeCancel()
	if err != nil {
		t.Fatalf("the document service is not reached: %v", err)
	}
	t.Logf("document service version %s", status.Version)

	seen := &asks{}
	vendor := gatewaytest.NewVendor(t)
	vendor.Script(modelAnsweringAsThePOCDid(t, seen))
	// The service as the store talks to it, keeping what it answered.
	service := &spoken{Service: clientsvc.Default()}
	b := opened(t, service, docgen.Gateway{Vision: func(context.Context) ([]string, error) {
		return []string{gatewayModel}, nil
	}})
	modelGateway(t, b.db, vendor)
	// Saving a document goes through the upload, which keeps what it is given
	// in the process's object storage.
	if err := b.db.AutoMigrate(&entity.File{}, &entity.File2Document{}); err != nil {
		t.Fatalf("migrate the files: %v", err)
	}
	factory := storage.GetStorageFactory()
	previousStorage := factory.GetStorage()
	factory.SetStorage(b.objects)
	t.Cleanup(func() { factory.SetStorage(previousStorage) })
	// A short retention: what is not saved goes an hour after it was made.
	b.store.retention = time.Hour
	ctx, cancel := context.WithTimeout(asOf(t, owner), 10*time.Minute)
	defer cancel()
	ready := func(view *View, err error, what string) *View {
		t.Helper()
		if err != nil {
			t.Fatalf("generate %s: %v", what, err)
		}
		if view.Status != entity.GeneratedDocumentStatusReady || view.Size == 0 || len(view.Pages) == 0 {
			t.Fatalf("%s: %+v", what, view)
		}
		t.Logf("%s %s (%s, %s): %d pages, %d self-revision rounds, issues %v, notes %v", what, view.Filename, view.Path, view.Format, len(view.Pages), view.Rounds, view.Issues, view.Notes)
		// Every page the document service laid out came back named.
		titled(t, service.pages)
		return view
	}
	asked := docgen.Request{Text: "做一份企业知识库三个月试点的汇报PPT，给管理层看，10页左右", Model: gatewayModel}
	conversation := Conversation{SessionID: "session-1"}

	// A deck of content, laid out by the service, delivered as an editable
	// PowerPoint: its first slide carries the cover's title.
	view, err := b.store.Generate(ctx, asked, conversation)
	deck := ready(view, err, "the template deck")
	if deck.Path != string(docgen.PathTemplate) || docgen.Format(deck.Format) != docgen.FormatPPTX || len(deck.Pages) < 10 {
		t.Fatalf("the template deck: path %q, format %q, %d pages", deck.Path, deck.Format, len(deck.Pages))
	}
	slides := openedFile(t, ctx, b, deck)
	if said := xmlText(slides["ppt/slides/slide1.xml"]); !strings.Contains(said, "企业知识库平台三个月试点总结") {
		t.Fatalf("the deck's first slide does not carry the cover's title: %q", said)
	}
	// Each page is the picture of a slide, 1280 by 720 as the service laid it
	// out.
	for _, page := range deck.Pages {
		if !about(page.Width, 1280) || !about(page.Height, 720) {
			t.Fatalf("page %d is %d by %d, want the 1280 by 720 of a slide", page.Index, page.Width, page.Height)
		}
		image, err := b.store.Page(ctx, deck.ID, page.Index)
		if err != nil {
			t.Fatalf("page %d: %v", page.Index, err)
		}
		picture, err := png.Decode(bytes.NewReader(image))
		if err != nil || !about(picture.Bounds().Dx(), page.Width) || !about(picture.Bounds().Dy(), page.Height) {
			t.Fatalf("page %d is not the picture the service measured: %v", page.Index, err)
		}
	}

	// The same deck written page by page by the model, delivered as a
	// PowerPoint of page pictures: one picture per page.
	view, err = b.store.Generate(ctx, docgen.Request{Text: asked.Text, Format: docgen.FormatPPTXImages, Path: docgen.PathFree, Model: gatewayModel}, conversation)
	pictures := ready(view, err, "the free deck")
	if pictures.Kind != string(docgen.KindSlides) || pictures.Path != string(docgen.PathFree) || docgen.Format(pictures.Format) != docgen.FormatPPTXImages || len(pictures.Pages) < 10 {
		t.Fatalf("the free deck: kind %q, path %q, format %q, %d pages", pictures.Kind, pictures.Path, pictures.Format, len(pictures.Pages))
	}
	shown := 0
	for name, picture := range openedFile(t, ctx, b, pictures) {
		if strings.HasPrefix(name, "ppt/media/image-") {
			shown++
			if !bytes.HasPrefix([]byte(picture[:min(8, len(picture))]), []byte("\x89PNG")) {
				t.Fatalf("%s is not a picture", name)
			}
		}
	}
	if shown != len(pictures.Pages) {
		t.Fatalf("%d pictures in the PowerPoint for %d pages", shown, len(pictures.Pages))
	}

	// A model that gave no page a title: the document service makes no contents
	// page and says so in its answer. The model is asked once, with the
	// service's own words, and what comes back has a title on every page and a
	// contents page listing them.
	saidSoFar := len(service.warnings)
	view, err = b.store.Generate(ctx, docgen.Request{Text: "做一份企业知识库三个月试点的汇报PPT，给管理层看，10页左右，每一页都不要写标题", Model: gatewayModel}, conversation)
	retitled := ready(view, err, "the deck that had no titles")
	saidOfIt := service.warnings[saidSoFar:]
	if len(saidOfIt) != 2 || len(saidOfIt[0]) == 0 || len(saidOfIt[1]) != 0 {
		t.Fatalf("what the document service said of the two versions: %v", saidOfIt)
	}
	if retitled.Rounds != 1 || len(retitled.Changes) == 0 || len(retitled.Notes) != 0 || service.pages[1].Layout != "toc" {
		t.Fatalf("rounds %d, changes %+v, notes %v, page 2 laid out as %q", retitled.Rounds, retitled.Changes, retitled.Notes, service.pages[1].Layout)
	}
	if len(seen.revisions) != 1 {
		t.Fatalf("the model was asked for %d revisions, want one", len(seen.revisions))
	}
	for _, want := range []string{"文档服务排版时提示：" + strings.Join(saidOfIt[0], "；"), "没有标题，请补上：每一页都要写 title"} {
		if !strings.Contains(seen.revisions[0], want) {
			t.Errorf("the revision was not asked with %q: %s", want, seen.revisions[0][:min(len(seen.revisions[0]), 700)])
		}
	}

	// A report laid out as a document, from the content the model wrote and
	// from the chapters it wrote itself, each delivered as Word: what the model
	// wrote is what the file says.
	for _, made := range []struct {
		path docgen.Path
		text string
		want []string
	}{
		{docgen.PathTemplate, "写一份企业知识库三个月试点总结的文档，分5章", []string{"企业知识库三个月试点总结", "试点背景", "试点前后对比", "下一步"}},
		{docgen.PathFree, "写一份试点总结", []string{"试点背景", "实施路径", "下一步计划"}},
	} {
		view, err := b.store.Generate(ctx, docgen.Request{Text: made.text, Format: docgen.FormatDOCX, Path: made.path, Model: gatewayModel}, conversation)
		report := ready(view, err, "the "+string(made.path)+" report")
		if report.Kind != string(docgen.KindDocument) || report.Path != string(made.path) || !about(report.Pages[0].Width, 794) || !about(report.Pages[0].Height, 1123) {
			t.Fatalf("the %s report: kind %q, path %q, pages %+v", made.path, report.Kind, report.Path, report.Pages)
		}
		said := xmlText(openedFile(t, ctx, b, report)["word/document.xml"])
		for _, want := range made.want {
			if !strings.Contains(said, want) {
				t.Errorf("the %s report does not say %q: %q", made.path, want, said[:min(len(said), 300)])
			}
		}
	}

	// A message of a conversation exported as a PDF.
	exported, err := b.store.Export(ctx, "# 周报\n\n- 完成试点\n- 下周推广", docgen.FormatPDF, conversation)
	if err != nil || exported.Kind != KindMessageExport || exported.Filename != "周报.pdf" {
		t.Fatalf("the export: %+v, %v", exported, err)
	}
	if _, printed, err := b.store.File(ctx, exported.ID); err != nil || !bytes.HasPrefix(printed, []byte("%PDF-")) {
		t.Fatalf("the export is not a PDF: %v", err)
	}
	titled(t, service.pages)

	// The user picks the tag the deck was offered with: the pages are shown to
	// a model that reads images, and the deck is written again in another
	// style, as a version of its own that says what changed.
	feedback, err := b.store.Feedback(ctx, deck.ID, []string{"换个风格"}, "")
	if err != nil {
		t.Fatalf("Feedback: %v", err)
	}
	second, err := b.store.Revise(ctx, deck.ID, feedback)
	if err != nil {
		t.Fatalf("Revise: %v", err)
	}
	if second.ParentID != deck.ID || second.Status != entity.GeneratedDocumentStatusReady || len(second.Changes) == 0 || second.ID == deck.ID {
		t.Fatalf("the revision: %+v", second)
	}
	row, err := b.store.dao.GetByID(ctx, dao.DB, second.ID)
	if err != nil {
		t.Fatalf("the revision's row: %v", err)
	}
	content, err := contentOf(row)
	if err != nil || content.Theme != "fresh" || content.Deck == nil || len(content.Deck.Slides) == 0 {
		t.Fatalf("the revision's content: %+v, %v", content, err)
	}
	if said := xmlText(openedFile(t, ctx, b, second)["ppt/slides/slide1.xml"]); !strings.Contains(said, "企业知识库平台三个月试点总结") {
		t.Fatalf("the revision's first slide: %q", said)
	}
	if vendor.Hits() < 2 || vendor.Authorizations()[0] != "Bearer stored-key" {
		t.Fatalf("the models were reached %d times, with %v", vendor.Hits(), vendor.Authorizations())
	}

	// 转存: the revision's file is copied to the caller's files through the
	// upload, and the document is kept for good.
	_, revised, err := b.store.File(ctx, second.ID)
	if err != nil {
		t.Fatalf("the revision's file: %v", err)
	}
	saved, err := file.NewFileService(nil).UploadBytes(ctx, "", second.Filename, revised)
	if err != nil {
		t.Fatalf("save the file: %v", err)
	}
	fileID, _ := saved["id"].(string)
	if fileID == "" || saved["name"] != second.Filename {
		t.Fatalf("the saved file: %v", saved)
	}
	kept, err := b.store.MarkSaved(ctx, second.ID, "file:"+fileID)
	if err != nil || !kept.Saved || kept.SavedTo != "file:"+fileID {
		t.Fatalf("MarkSaved: %+v, %v", kept, err)
	}

	// An hour later everything that was not saved has its file and its pages
	// deleted; the saved revision stays, file and pages alike.
	mine, total, err := b.store.List(ctx, "", 1, 20)
	unsaved := 0
	for _, mine := range mine {
		if !mine.Saved {
			unsaved++
		}
	}
	if err != nil || total < 6 || unsaved != int(total)-1 {
		t.Fatalf("my documents: %d, %d of them unsaved, %v", total, unsaved, err)
	}
	b.clock = b.clock.Add(2 * time.Hour)
	expired, err := b.store.Expire(ctx)
	if err != nil || expired != unsaved {
		t.Fatalf("expired %d, want the %d unsaved documents, %v", expired, unsaved, err)
	}
	gone, err := b.store.Get(ctx, deck.ID)
	if err != nil || !gone.Expired || gone.DownloadURL != "" || len(gone.Pages) != 0 {
		t.Fatalf("the expired deck: %+v, %v", gone, err)
	}
	if keys := b.keys(t); len(keys) == 0 {
		t.Fatalf("nothing is left of the saved revision")
	} else {
		for _, key := range keys {
			if !strings.HasPrefix(key, second.ID+"/") {
				t.Fatalf("an unsaved document's file is still there: %s", key)
			}
		}
	}
	if stayed, err := b.store.Get(ctx, second.ID); err != nil || stayed.Expired || !stayed.Saved {
		t.Fatalf("the saved revision expired: %+v, %v", stayed, err)
	}
	if _, err := b.store.Page(ctx, second.ID, 1); err != nil {
		t.Fatalf("a page of the saved revision: %v", err)
	}
	done := strings.Join(b.events.operations(), ";")
	for _, want := range []string{"document.generate", "document.export", "document.preview", "document.download", "document.revise", "document.save", "document.cleanup"} {
		if !strings.Contains(done, want) {
			t.Errorf("%s is not on the record: %s", want, done)
		}
	}
}
