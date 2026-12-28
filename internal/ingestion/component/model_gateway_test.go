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

package component

import (
	"errors"
	"fmt"
	"testing"

	"hanhai-mingwei/internal/dao"
	deepdoctype "hanhai-mingwei/internal/deepdoc/parser/type"
	"hanhai-mingwei/internal/entity"
	models "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/ingestion/component/schema"
	"hanhai-mingwei/internal/parser/parser"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/utility"
)

func TestConfiguredAudioModelID(t *testing.T) {
	tests := []struct {
		name  string
		setup schema.ParserSetup
		want  string
	}{
		{
			name:  "audio uses vlm.llm_id",
			setup: schema.ParserSetup{"vlm": map[string]any{"llm_id": "whisper@openai"}},
			want:  "whisper@openai",
		},
		{
			name:  "empty setup",
			setup: schema.ParserSetup{},
			want:  "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := configuredAudioModelID(tc.setup); got != tc.want {
				t.Fatalf("configuredAudioModelID() = %q, want %q", got, tc.want)
			}
		})
	}
}

// A parser's selector that names no model asks for the team's first model of
// the provider, under any of the spellings the provider is registered as: the
// cloud one and the local one, the remote MinerU site and the local service.
func TestOCRDriverOfFindsTheTeamsModelUnderEitherSpelling(t *testing.T) {
	b := newBench(t)
	b.addProvider(benchProvider{name: "MinerU.Net"}, benchModel{name: "MinerU-model", types: entity.ModelTypeOCR})
	b.addProvider(benchProvider{name: "PaddleOCR.local"}, benchModel{name: "PP-OCRv5", types: entity.ModelTypeOCR})

	for _, tc := range []struct{ asked, driver string }{
		{"MinerU", "mineru.net"},
		{"PaddleOCR", "paddleocr.local"},
	} {
		driver, err := ocrDriverOf(t.Context(), benchTenant, "", tc.asked)
		if err != nil {
			t.Fatalf("ocrDriverOf(%q): %v", tc.asked, err)
		}
		if driver.Name() != tc.driver {
			t.Errorf("ocrDriverOf(%q) handed the %q driver, want %q", tc.asked, driver.Name(), tc.driver)
		}
		if model := gatewayModelOf(driver); model.modelID == "" {
			t.Errorf("ocrDriverOf(%q) named no saved model", tc.asked)
		}
	}

	// A team that has no model of the provider is told so. Nothing of another
	// provider's is put in its place.
	if _, err := ocrDriverOf(t.Context(), benchTenant, "", "SoMark"); err == nil {
		t.Fatal("ocrDriverOf(SoMark) found a model for a team that has none")
	}
}

// A member of the team whom the model's allow list does not name is refused, by
// the gateway's own refusal, and nothing reaches the provider. The model is
// described to them as to anyone; the refusal is the call's. The gateway's
// tests hold what it refuses; this holds that a component is told.
func TestAMemberNotOnTheAllowListIsRefused(t *testing.T) {
	b := newBench(t)
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"}, benchModel{id: "chat", name: "vendor-chat"})
	b.create(&entity.ModelAllowedUser{ID: "allow-1", ModelID: "chat", UserID: "someone-else"})
	b.answer(chatAnswer("Hello from the vendor"))

	member := b.member("member-bench")
	model, err := resolveGatewayModel(member, benchTenant, entity.ModelTypeChat, "chat", "test")
	if err != nil {
		t.Fatalf("resolve the team's chat model for a member: %v", err)
	}
	_, err = model.chat().ChatWithMessages(member, benchHello(), nil, nil)
	if !errors.Is(err, gateway.ErrModelNotAllowed) {
		t.Fatalf("a member off the allow list got %v, want gateway.ErrModelNotAllowed", err)
	}
	if requests := b.vendor.requests(); len(requests) != 0 {
		t.Fatalf("the provider was asked %d request(s) for a model the member may not use", len(requests))
	}

	// A run for the document of a team is made as the team, by nobody in
	// particular: access to the document was settled before the model was.
	service := permission.WithIdentity(t.Context(), "someone-elsewhere", "tenant-elsewhere")
	model, err = resolveGatewayModel(service, benchTenant, entity.ModelTypeChat, "chat", "test")
	if err != nil {
		t.Fatalf("the team's model was not handed to a run of the team: %v", err)
	}
	answer, err := model.chat().ChatWithMessages(service, benchHello(), nil, nil)
	if err != nil || answer == nil || answer.Answer == nil || *answer.Answer != "Hello from the vendor" {
		t.Fatalf("the run's completion = (%+v, %v), want the vendor's answer", answer, err)
	}
}

// What a component's model call spends is recorded by the gateway, under the
// team that owns the model and for nobody in particular where the run was made
// for a document of the team.
func TestAModelCallIsRecordedUnderTheTeamThatOwnsTheModel(t *testing.T) {
	b := newBench(t)
	b.addProvider(benchProvider{name: "OpenAI-API-Compatible"}, benchModel{id: "chat", name: "vendor-chat"})
	b.answer(chatAnswer("Hello from the vendor"))

	run := permission.WithIdentity(t.Context(), "user-elsewhere", "tenant-elsewhere")
	model, err := resolveGatewayModel(run, benchTenant, entity.ModelTypeChat, "chat", "test")
	if err != nil {
		t.Fatalf("resolve the team's chat model: %v", err)
	}
	if _, err := model.chat().ChatWithMessages(run, benchHello(), nil, nil); err != nil {
		t.Fatalf("the completion: %v", err)
	}

	// The provider was asked once, and proved with the instance's credential,
	// which the component was never handed.
	requests := b.vendor.requests()
	if len(requests) != 1 {
		t.Fatalf("the provider was asked %d request(s), want one", len(requests))
	}
	if got := requests[0].Header.Get("Authorization"); got != "Bearer "+benchKey {
		t.Errorf("the provider was proved with %q, want the instance's credential", got)
	}

	var usage []entity.ModelUsage
	if err := b.db.Where("model_id = ?", "chat").Find(&usage).Error; err != nil {
		t.Fatalf("read the model's usage: %v", err)
	}
	if len(usage) != 1 {
		t.Fatalf("%d usage rows were written for the model, want one", len(usage))
	}
	if row := usage[0]; row.TenantID != benchTenant || row.UserID != "" || row.Calls != 1 || !row.Succeeded {
		t.Errorf("the usage row = team %q, user %q, calls %d, succeeded %t; want the team that owns the model, no user, one call that succeeded",
			row.TenantID, row.UserID, row.Calls, row.Succeeded)
	}
}

// The document parser built into this process is named like a model where an
// OCR model is expected. It is run here, and nothing is asked of the gateway:
// the gateway describes it and refuses a call to it.
func TestTheBuiltInDocumentParserIsRunHereAndAsksTheGatewayForNothing(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })

	b := newBench(t)
	setups := defaultSetups()
	delete(setups["image"], "parse_method")
	setups["image"]["ocr_enabled"] = true
	setups["image"]["ocr_model_id"] = "deepdoc@default@infiniflow"

	result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), dao.DB,
		utility.FileTypeVISUAL, "photo.png", picturePNG(t), b.inputs(nil), setups, false, visionSettings{})
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "OCR text" {
		t.Fatalf("the image was not read here: handled = %t, items = %+v", handled, result.JSON)
	}
	if asks := b.asked(); len(asks) != 0 {
		t.Fatalf("the gateway was asked for the built-in parser: %+v", asks)
	}

	// Named with a model's reference in the same breath as the parser's own,
	// the selection is still the parser's.
	if !builtInDeepDoc(" DeepDoc@default@infiniflow ") || builtInDeepDoc("deepdoc") || builtInDeepDoc("") || builtInDeepDoc("PP-OCRv5@default@PaddleOCR") {
		t.Fatal("the built-in parser is told by its own reference and by nothing else")
	}
}

// A refusal of the gateway is read for what it is: what the gateway itself
// refused is not retried on another member, and nothing is refused that a
// provider answered.
func TestWhatTheGatewayRefusedIsNotRetriedOnAnotherMember(t *testing.T) {
	refusal := fmt.Errorf("parser: MinerU: %w", &client.Error{Code: protocol.CodeBadRequest, Message: "the path of a relay is required"})
	if !gatewayRefused(refusal) {
		t.Fatal("the gateway's own refusal was not read as one")
	}
	for _, err := range []error{
		nil,
		errors.New("the provider is down"),
		&client.Error{Code: protocol.CodeProviderError, Message: "HTTP 500", Status: 500},
		&client.Error{Code: protocol.CodeNotFound, Message: "no such model"},
	} {
		if gatewayRefused(err) {
			t.Errorf("%v was read as the gateway's refusal", err)
		}
	}
	if ocrFailoverCanRetry(refusal) || groupModelFailoverCanRetry(refusal) {
		t.Fatal("a call the gateway refused would have flipped a member")
	}
	down := errors.New("the provider is down")
	if !ocrFailoverCanRetry(down) || !groupModelFailoverCanRetry(down) {
		t.Fatal("a call a provider failed would not have been retried on another member")
	}
}

func benchHello() []models.Message {
	return []models.Message{{Role: "user", Content: "hello"}}
}
