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

package config

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/viper"
)

// DefaultGeneratedDocumentRetentionDays is how long an unsaved generated
// document is kept when no retention is configured. A document is work a
// user made and may come back for: seven days had it gone before they did,
// with nothing left to download. A year keeps it findable while what was
// never saved is still cleaned up in the end.
const DefaultGeneratedDocumentRetentionDays = 365

// DocumentServiceConfig says where the document service is for this process.
// The service lays content out, renders it in a headless browser and converts
// it to PPTX, DOCX and PDF; this process sends it content over HTTP and holds
// the shared secret it is opened with.
//
// An empty URL means no document service was configured. Nothing else in the
// process depends on it: a document generation fails with an error that says
// so, and the rest of the server runs as usual.
type DocumentServiceConfig struct {
	// URL is the address of the document service, such as
	// "http://document-service:9387".
	URL string `mapstructure:"url"`
	// Token is the shared secret every request to the service carries
	// (DOCUMENT_SERVICE_TOKEN on the service's side).
	Token string `mapstructure:"token"`
}

// ParseDocumentServiceConfig reads the document_service section. Each setting
// is read by its full dotted key from the root viper, so a lone environment
// variable, such as HANHAI_MINGWEI_DOCUMENT_SERVICE_URL, is honoured with no
// section in the file.
func (c *Config) ParseDocumentServiceConfig(v *viper.Viper) error {
	c.documentService = DocumentServiceConfig{}
	if v.IsSet("document_service.url") {
		address, err := serviceAddress(v.GetString("document_service.url"))
		if err != nil {
			return fmt.Errorf("document_service.%w", err)
		}
		c.documentService.URL = address
	}
	if v.IsSet("document_service.token") {
		c.documentService.Token = strings.TrimSpace(v.GetString("document_service.token"))
	}
	return nil
}

// serviceAddress reads the address of an internal service. It is an http or
// https address and nothing more: the routes are the service's to name. The
// address is not repeated in a refusal, because an address can carry a
// credential.
func serviceAddress(raw string) (string, error) {
	address := strings.TrimRight(strings.TrimSpace(raw), "/")
	// A setting that is present but empty, as a deployment template renders
	// for an unset variable, says the same as no setting: no document
	// service was configured.
	if address == "" {
		return "", nil
	}
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", fmt.Errorf("url must be the http or https address of the service and nothing more, such as http://127.0.0.1:9387")
	}
	return address, nil
}

// GetDocumentServiceConfig returns a copy of the document service settings.
func (c *Config) GetDocumentServiceConfig() DocumentServiceConfig {
	return c.documentService
}

// GeneratedDocumentConfig is what this process decides about the documents it
// generates. The rendering itself is the document service's.
type GeneratedDocumentConfig struct {
	// RetentionDays is how many days an unsaved generated document is kept.
	// After that its file and content data are deleted.
	RetentionDays int `mapstructure:"retention_days"`
}

// ParseGeneratedDocumentConfig reads the generated_document section, and
// leaves the default retention when nothing is configured.
func (c *Config) ParseGeneratedDocumentConfig(v *viper.Viper) error {
	c.generatedDocument = GeneratedDocumentConfig{RetentionDays: DefaultGeneratedDocumentRetentionDays}
	if v.IsSet("generated_document.retention_days") {
		days := v.GetInt("generated_document.retention_days")
		if days < 1 || days > 3650 {
			return fmt.Errorf("generated_document.retention_days must be in [1, 3650], not %d", days)
		}
		c.generatedDocument.RetentionDays = days
	}
	return nil
}

// GetGeneratedDocumentConfig returns a copy of the generated document
// settings.
func (c *Config) GetGeneratedDocumentConfig() GeneratedDocumentConfig {
	return c.generatedDocument
}
