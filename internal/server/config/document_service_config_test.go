//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseDocumentServiceConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		want DocumentServiceConfig
	}{
		{name: "nothing configured is no document service", want: DocumentServiceConfig{}},
		{
			// A deployment template renders the empty string for an unset variable.
			name: "an address left empty is no document service",
			yaml: "document_service:\n  url: ''\n",
			want: DocumentServiceConfig{},
		},
		{
			name: "an address and the shared secret",
			yaml: "document_service:\n  url: 'http://document-service:9387/'\n  token: ' shared-secret '\n",
			want: DocumentServiceConfig{URL: "http://document-service:9387", Token: "shared-secret"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{}
			if err := c.ParseDocumentServiceConfig(gatewayViper(t, tc.yaml)); err != nil {
				t.Fatalf("ParseDocumentServiceConfig: %v", err)
			}
			if got := c.GetDocumentServiceConfig(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("the document service settings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseDocumentServiceConfigReadsTheEnvironment(t *testing.T) {
	// A lone environment variable, with no section in the file, is honoured.
	t.Setenv("HANHAI_MINGWEI_DOCUMENT_SERVICE_URL", "http://127.0.0.1:9387")
	t.Setenv("HANHAI_MINGWEI_DOCUMENT_SERVICE_TOKEN", "from-the-environment")
	c := &Config{}
	if err := c.ParseDocumentServiceConfig(gatewayViper(t, "")); err != nil {
		t.Fatalf("ParseDocumentServiceConfig: %v", err)
	}
	want := DocumentServiceConfig{URL: "http://127.0.0.1:9387", Token: "from-the-environment"}
	if got := c.GetDocumentServiceConfig(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the document service settings = %+v, want %+v", got, want)
	}
}

func TestParseDocumentServiceConfigRefusesWhatItCannotUse(t *testing.T) {
	for name, yaml := range map[string]string{
		"an address of another scheme": "document_service:\n  url: 'ftp://document-service:9387'\n",
		"an address with no host":      "document_service:\n  url: 'http://'\n",
		"an address with a route":      "document_service:\n  url: 'http://document-service:9387/v1'\n",
	} {
		t.Run(name, func(t *testing.T) {
			err := (&Config{}).ParseDocumentServiceConfig(gatewayViper(t, yaml))
			if err == nil || !strings.Contains(err.Error(), "document_service.url") {
				t.Fatalf("ParseDocumentServiceConfig = %v, want a refusal that names document_service.url", err)
			}
		})
	}
}

func TestParseGeneratedDocumentConfig(t *testing.T) {
	// Nothing configured keeps the default retention.
	c := &Config{}
	if err := c.ParseGeneratedDocumentConfig(gatewayViper(t, "")); err != nil {
		t.Fatalf("ParseGeneratedDocumentConfig: %v", err)
	}
	if got := c.GetGeneratedDocumentConfig().RetentionDays; got != 365 {
		t.Fatalf("the default retention is %d days, want 365", got)
	}

	c = &Config{}
	if err := c.ParseGeneratedDocumentConfig(gatewayViper(t, "generated_document:\n  retention_days: 30\n")); err != nil {
		t.Fatalf("ParseGeneratedDocumentConfig: %v", err)
	}
	if got := c.GetGeneratedDocumentConfig().RetentionDays; got != 30 {
		t.Fatalf("the retention is %d days, want the configured 30", got)
	}

	// A retention of zero would delete a document as soon as it is made.
	for _, yaml := range []string{"generated_document:\n  retention_days: 0\n", "generated_document:\n  retention_days: 5000\n"} {
		if err := (&Config{}).ParseGeneratedDocumentConfig(gatewayViper(t, yaml)); err == nil {
			t.Fatalf("ParseGeneratedDocumentConfig accepted %q, want a refusal", yaml)
		}
	}
}

func TestParseGeneratedDocumentConfigReadsTheEnvironment(t *testing.T) {
	// A lone environment variable overrides the file.
	t.Setenv("HANHAI_MINGWEI_GENERATED_DOCUMENT_RETENTION_DAYS", "1")
	c := &Config{}
	if err := c.ParseGeneratedDocumentConfig(gatewayViper(t, "generated_document:\n  retention_days: 30\n")); err != nil {
		t.Fatalf("ParseGeneratedDocumentConfig: %v", err)
	}
	if got := c.GetGeneratedDocumentConfig().RetentionDays; got != 1 {
		t.Fatalf("the retention is %d days, want the 1 of the environment", got)
	}
}
