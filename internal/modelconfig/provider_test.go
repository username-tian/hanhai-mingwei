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

package modelconfig

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"hanhai-mingwei/internal/entity"
)

func TestParseProviderRef(t *testing.T) {
	for ref, want := range map[string]string{
		"provider:MinerU":      "MinerU",
		" provider:PaddleOCR ": "PaddleOCR",
	} {
		if provider, ok := ParseProviderRef(ref); !ok || provider != want {
			t.Errorf("ParseProviderRef(%q) = (%q, %v), want (%q, true)", ref, provider, ok, want)
		}
	}
	for _, ref := range []string{"", "provider:", "provider: ", "model-1", "MinerU", "gp-1"} {
		if provider, ok := ParseProviderRef(ref); ok {
			t.Errorf("ParseProviderRef(%q) = (%q, %v), want no provider", ref, provider, ok)
		}
	}
	if got := ProviderRef(" MinerU "); got != "provider:MinerU" {
		t.Errorf("ProviderRef = %q, want provider:MinerU", got)
	}
}

// A provider reference is the first of the team's active models of the
// requested type under the provider. The provider is found under any of its
// aliases, the models that are not active and the ones of another type are
// passed over, and the model it names is resolved as the saved row it is.
func TestProviderRefNamesTheTeamsFirstActiveModelOfTheType(t *testing.T) {
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "ut-owner", UserID: "owner-p", TenantID: "team-p", Role: "owner", Status: &joined},
		&entity.UserTenant{ID: "ut-member", UserID: "member-p", TenantID: "team-p", Role: "normal", Status: &joined},
		// The team registered the local spelling only.
		&entity.TenantModelProvider{ID: "provider-paddle", UserID: "owner-p", TenantID: "team-p", ProviderName: "PaddleOCR.local"},
		&entity.TenantModelInstance{ID: "instance-paddle-1", ProviderID: "provider-paddle", InstanceName: "first", APIKey: "sk-paddle", Status: "active", Extra: "{}"},
		&entity.TenantModelInstance{ID: "instance-paddle-2", ProviderID: "provider-paddle", InstanceName: "second", APIKey: "sk-paddle", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-retired", ProviderID: "provider-paddle", InstanceID: "instance-paddle-1", ModelName: "paddle-old", ModelType: int(entity.ModelTypeOCR), Status: "inactive"},
		&entity.TenantModel{ID: "model-chat", ProviderID: "provider-paddle", InstanceID: "instance-paddle-1", ModelName: "paddle-chat", ModelType: int(entity.ModelTypeChat), Status: "active"},
		&entity.TenantModel{ID: "model-ocr-1", ProviderID: "provider-paddle", InstanceID: "instance-paddle-1", ModelName: "paddle-ocr", ModelType: int(entity.ModelTypeOCR), Status: "active"},
		&entity.TenantModel{ID: "model-ocr-2", ProviderID: "provider-paddle", InstanceID: "instance-paddle-2", ModelName: "paddle-ocr", ModelType: int(entity.ModelTypeOCR), Status: "active"},
	)
	// Which of the active models of the type comes first is the store's
	// order; that it is one of them, and never the retired or the chat one,
	// is what the reference says.
	active := []string{"model-ocr-1", "model-ocr-2"}

	target, err := Resolve(t.Context(), db, Caller{TenantID: "team-p"}, entity.ModelTypeOCR, "provider:PaddleOCR")
	if err != nil {
		t.Fatalf("Resolve(provider:PaddleOCR): %v", err)
	}
	if !slices.Contains(active, target.ModelID) {
		t.Fatalf("the provider reference resolved to %q/%q, want one of %v: the retired and the chat model are passed over", target.ModelID, target.ModelName, active)
	}
	if target.ModelName != "paddle-ocr" {
		t.Errorf("the model = %q, want paddle-ocr", target.ModelName)
	}
	if target.ProviderName != "PaddleOCR.local" || target.GroupID != "" || target.TenantID != "team-p" {
		t.Errorf("the target = provider %q, group %q, team %q, want the local spelling, no group and the team", target.ProviderName, target.GroupID, target.TenantID)
	}
	if target.Driver == nil || target.Driver.Name() != "paddleocr.local" {
		t.Errorf("the driver = %v, want the PaddleOCR.local one built for the instance", target.Driver)
	}

	// Asked for a type the provider has no active model of, it names none.
	if _, err := Resolve(t.Context(), db, Caller{TenantID: "team-p"}, entity.ModelTypeSpeech2Text, "provider:PaddleOCR"); !errors.Is(err, ErrConfigUnavailable) {
		t.Errorf("Resolve(provider:PaddleOCR) as a speech model = %v, want ErrConfigUnavailable", err)
	}
	// A provider reference names no one model, so it is resolved for a type.
	if _, err := Resolve(t.Context(), db, Caller{TenantID: "team-p"}, 0, "provider:PaddleOCR"); !errors.Is(err, ErrConfigUnavailable) {
		t.Errorf("Resolve(provider:PaddleOCR) for no type = %v, want ErrConfigUnavailable", err)
	}
}

// A provider of another team is not seen through a provider reference, and a
// provider the team does not have names no model at all.
func TestProviderRefSeesOnlyTheCallersTeamsProviders(t *testing.T) {
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "ut-a", UserID: "owner-a", TenantID: "team-a", Role: "owner", Status: &joined},
		&entity.UserTenant{ID: "ut-b", UserID: "owner-b", TenantID: "team-b", Role: "owner", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-b", UserID: "owner-b", TenantID: "team-b", ProviderName: "MinerU"},
		&entity.TenantModelInstance{ID: "instance-b", ProviderID: "provider-b", InstanceName: "default", APIKey: "sk-b", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-b", ProviderID: "provider-b", InstanceID: "instance-b", ModelName: "MinerU-model", ModelType: int(entity.ModelTypeOCR), Status: "active"},
	)
	if _, err := Resolve(t.Context(), db, Caller{TenantID: "team-a"}, entity.ModelTypeOCR, "provider:MinerU"); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("team-a resolved team-b's MinerU provider: %v, want ErrConfigUnavailable", err)
	}
	if _, err := Resolve(t.Context(), db, Caller{UserID: "owner-a", TenantID: "team-a"}, entity.ModelTypeOCR, "provider:MinerU"); !errors.Is(err, ErrConfigUnavailable) {
		t.Fatalf("team-a's owner resolved team-b's MinerU provider: %v, want ErrConfigUnavailable", err)
	}
	target, err := Resolve(t.Context(), db, Caller{TenantID: "team-b"}, entity.ModelTypeOCR, "provider:MinerU")
	if err != nil || target.ModelID != "model-b" {
		t.Fatalf("team-b's Resolve(provider:MinerU) = (%+v, %v), want model-b", target, err)
	}
}

// The model a provider reference names is held to everything a saved model
// is: its allow list is read, and an instance that is disabled is not passed
// over for the next model but refuses the reference.
func TestProviderRefIsHeldToWhatACallIs(t *testing.T) {
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "ut-owner", UserID: "owner-m", TenantID: "team-m", Role: "owner", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-m", UserID: "owner-m", TenantID: "team-m", ProviderName: "MinerU"},
		&entity.TenantModelInstance{ID: "instance-m-off", ProviderID: "provider-m", InstanceName: "off", APIKey: "sk-m", Status: "disabled", Extra: "{}"},
		&entity.TenantModelInstance{ID: "instance-m-on", ProviderID: "provider-m", InstanceName: "on", APIKey: "sk-m", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-m-off", ProviderID: "provider-m", InstanceID: "instance-m-off", ModelName: "MinerU-model", ModelType: int(entity.ModelTypeOCR), Status: "active"},
		&entity.TenantModel{ID: "model-m-on", ProviderID: "provider-m", InstanceID: "instance-m-on", ModelName: "MinerU-model", ModelType: int(entity.ModelTypeOCR), Status: "active"},
		&entity.ModelAllowedUser{ID: "allow-m", ModelID: "model-m-off", UserID: "owner-m"},
	)
	target, err := Resolve(t.Context(), db, Caller{TenantID: "team-m"}, entity.ModelTypeOCR, "provider:MinerU")
	if err != nil {
		t.Fatalf("Resolve(provider:MinerU): %v", err)
	}
	// The store's order put one of the two first; whichever it is, the
	// reference names it and reads its allow list rather than going on.
	if !slices.Contains([]string{"model-m-off", "model-m-on"}, target.ModelID) {
		t.Fatalf("the provider reference resolved to %q, want one of the team's MinerU models", target.ModelID)
	}
	if target.ModelID == "model-m-off" && !slices.Equal(target.AllowUsers, []string{"owner-m"}) {
		t.Errorf("the allow list = %q, want the owner alone", target.AllowUsers)
	}
}

// What a model's configuration holds that is not a secret is described with
// it, and nothing else of it is: a field is read when it is named as a
// setting of a parser, and never under a name that opens anything.
func TestTargetOptionsHoldOnlyWhatIsNamed(t *testing.T) {
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "ut-owner", UserID: "owner-o", TenantID: "team-o", Role: "owner", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-o", UserID: "owner-o", TenantID: "team-o", ProviderName: "MinerU"},
		&entity.TenantModelInstance{ID: "instance-o", ProviderID: "provider-o", InstanceName: "default", Status: "active", Extra: "{}",
			APIKey: `{"mineru_api_token":"a-token-that-must-stay","mineru_backend":"vlm-engine","mineru_server_url":"http://engine:8000","MINERU_TIMEOUT_SECONDS":"90","mineru_output_dir":"/tmp/x","unlisted":"not-read"}`},
		&entity.TenantModel{ID: "model-o", ProviderID: "provider-o", InstanceID: "instance-o", ModelName: "MinerU-model", ModelType: int(entity.ModelTypeOCR), Status: "active",
			Extra: `{"somark_image_format":"png","somark_api_key":"a-key-that-must-stay","max_tokens":8192}`},
	)
	target, err := Resolve(t.Context(), db, Caller{TenantID: "team-o"}, entity.ModelTypeOCR, "model-o")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := map[string]string{
		"mineru_backend": "vlm-engine", "mineru_server_url": "http://engine:8000", "mineru_timeout_seconds": "90",
		"somark_image_format": "png",
	}
	if len(target.Options) != len(want) {
		t.Fatalf("the options = %v, want exactly %v", target.Options, want)
	}
	for name, value := range want {
		if target.Options[name] != value {
			t.Errorf("the option %s = %q, want %q", name, target.Options[name], value)
		}
	}
	for _, secret := range []string{"a-token-that-must-stay", "a-key-that-must-stay", "mineru_api_token", "somark_api_key", "mineru_output_dir", "unlisted"} {
		for name, value := range target.Options {
			if name == secret || value == secret {
				t.Errorf("the option %s = %q is not one a parser sets", name, value)
			}
		}
	}

	// A plain key holds no settings. What is described with it is the path of
	// the provider's own address, and nothing else.
	plain := openTestDB(t)
	createRows(t, plain,
		&entity.UserTenant{ID: "ut-plain", UserID: "owner-plain", TenantID: "team-plain", Role: "owner", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-plain", UserID: "owner-plain", TenantID: "team-plain", ProviderName: "OpenAI"},
		&entity.TenantModelInstance{ID: "instance-plain", ProviderID: "provider-plain", InstanceName: "default", APIKey: "sk-plain", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-plain", ProviderID: "provider-plain", InstanceID: "instance-plain", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
	)
	target, err = Resolve(t.Context(), plain, Caller{TenantID: "team-plain"}, entity.ModelTypeChat, "model-plain")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(target.Options) != 1 || target.Options[basePathOption] != "/v1" {
		t.Fatalf("the options = %v, want the provider's path alone", target.Options)
	}
}

// The path of the address a call to a model's instance is made at is described
// with the model, and nothing else of the address is: a caller that makes the
// provider's request itself needs the path to say where on the instance its
// request goes, and has no use for the host, which it cannot change, or for
// whatever else was written with the address.
func TestTargetOptionsHoldThePathOfTheInstancesAddress(t *testing.T) {
	joined := entity.TenantMembershipStatusJoined
	seed := func(t *testing.T, provider, extra string) *Target {
		t.Helper()
		db := openTestDB(t)
		createRows(t, db,
			&entity.UserTenant{ID: "ut-owner", UserID: "owner-b", TenantID: "team-b", Role: "owner", Status: &joined},
			&entity.TenantModelProvider{ID: "provider-b", UserID: "owner-b", TenantID: "team-b", ProviderName: provider},
			&entity.TenantModelInstance{ID: "instance-b", ProviderID: "provider-b", InstanceName: "default", Status: "active", Extra: extra},
			&entity.TenantModel{ID: "model-b", ProviderID: "provider-b", InstanceID: "instance-b", ModelName: "gpt-test", ModelType: int(entity.ModelTypeChat), Status: "active", Extra: "{}"},
		)
		target, err := Resolve(t.Context(), db, Caller{TenantID: "team-b"}, entity.ModelTypeChat, "model-b")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		return target
	}
	for name, tc := range map[string]struct{ address, want string }{
		"a path, kept as it was saved": {"https://a-user:a-password@api.x.com/api/v1/?key=a-query-key#a-fragment", "/api/v1/"},
		"no path":                      {"https://api.x.com", ""},
		"a path of one segment":        {"http://127.0.0.1:8000/mineru", "/mineru"},
		"a path with an escaped slash": {"https://api.x.com/a%2Fb", "/a%2Fb"},
	} {
		t.Run(name, func(t *testing.T) {
			target := seed(t, "OpenAI-API-Compatible", `{"base_url":"`+tc.address+`"}`)
			got, has := target.Options[basePathOption]
			if !has || got != tc.want {
				t.Fatalf("base_path = (%q, %v), want (%q, true); the options are %v", got, has, tc.want, target.Options)
			}
			if len(target.Options) != 1 {
				t.Errorf("the options = %v, want the path alone: no credential and no setting was saved", target.Options)
			}
		})
	}

	// An instance that saved no address is called at the provider's own, and
	// the path of that one is told.
	target := seed(t, "OpenAI", "{}")
	if got := target.Options[basePathOption]; got != "/v1" {
		t.Errorf("base_path = %q for an OpenAI instance that saved no address, want /v1, the path of the provider's own address", got)
	}

	// A model that runs in this process has no address to be called at.
	db := openTestDB(t)
	local, err := Resolve(t.Context(), db, personalOwner, entity.ModelTypeEmbedding, "BAAI/bge-small-en-v1.5@Builtin")
	if err != nil {
		t.Fatalf("Resolve a built-in model: %v", err)
	}
	if _, has := local.Options[basePathOption]; has || local.ProviderName != "Builtin" {
		t.Errorf("a built-in model is described with base_path: %v", local.Options)
	}
}

// What a scoring model can be asked is read off its settings and described
// with it, as a flag's text: a canvas node needs to know whether a model reads
// an image or gives a kind of answer before it asks. Only the flags that say
// so are, and each reads the same as it does off the row, however it was saved.
func TestTargetOptionsHoldWhatAScoringModelCanAnswer(t *testing.T) {
	db := openTestDB(t)
	joined := entity.TenantMembershipStatusJoined
	createRows(t, db,
		&entity.UserTenant{ID: "ut-owner", UserID: "owner-s", TenantID: "team-s", Role: "owner", Status: &joined},
		&entity.TenantModelProvider{ID: "provider-s", UserID: "owner-s", TenantID: "team-s", ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "instance-s", ProviderID: "provider-s", InstanceName: "default", APIKey: "sk-s", Status: "active", Extra: "{}"},
		&entity.TenantModel{ID: "model-s", ProviderID: "provider-s", InstanceID: "instance-s", ModelName: "scorer", ModelType: int(entity.ModelTypeScoring), Status: "active",
			Extra: `{"supports_image":true,"supports_box":"1","supports_noul":0.5,"supports_score":false,"supports_fields":"yes",` +
				`"supports_field_text":null,"supports_field_list":0,"supports_field_forecast":true,` +
				`"supports_anything":"not-named","api_key":"a-key-that-must-stay","max_tokens":8192}`},
	)
	target, err := Resolve(t.Context(), db, Caller{TenantID: "team-s"}, entity.ModelTypeScoring, "model-s")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := map[string]string{
		"supports_image": "true", "supports_box": "1", "supports_noul": "1", "supports_score": "false",
		"supports_fields": "yes", "supports_field_list": "0", "supports_field_forecast": "true",
	}
	if len(target.Options) != len(want) {
		t.Fatalf("the options = %v, want exactly %v", target.Options, want)
	}
	for name, value := range want {
		if target.Options[name] != value {
			t.Errorf("the option %s = %q, want %q", name, target.Options[name], value)
		}
	}
	for name, value := range target.Options {
		if strings.Contains(name, "anything") || strings.Contains(name, "key") || strings.Contains(value, "must-stay") || value == "8192" {
			t.Errorf("the option %s = %q is not one that says what the model can answer", name, value)
		}
	}
}
