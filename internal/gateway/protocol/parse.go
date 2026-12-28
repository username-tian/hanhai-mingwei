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

package protocol

// ParseDocument is a document for the gateway to have a provider parse whole,
// with what the caller's own settings say of how.
//
// It is for a provider whose document parser is not one request but a decision
// its address and its credential settle: which of its APIs to ask, and how a
// request is proved there. The caller hands the document and its settings and
// keeps neither the address nor the credential, so it cannot make that
// decision: the gateway makes it, makes every request of the parse, and
// answers with what the provider produced.
type ParseDocument struct {
	// FileName is the document's name, which a provider reads its format off.
	FileName string `json:"file_name"`
	// Content is the document.
	Content []byte `json:"content"`
	// Backend is the engine a self-hosted provider is asked to run, as the
	// caller's document settings name it, and ServerURL is where the provider
	// finds that engine's model server. Either is completed by the provider's
	// own saved settings when the caller names none.
	Backend   string `json:"backend,omitempty"`
	ServerURL string `json:"server_url,omitempty"`
	// ParseMethod is "auto", "txt" or "ocr". Anything else is "auto".
	ParseMethod string `json:"parse_method,omitempty"`
	// Language is the language the text is read in, as the provider's own code
	// for it.
	Language string `json:"language,omitempty"`
	// FormulaEnable and TableEnable say whether formulas and tables are to be
	// extracted. An API that cannot leave one out refuses the request that
	// asks it to.
	FormulaEnable bool `json:"formula_enable"`
	TableEnable   bool `json:"table_enable"`
	// TimeoutSeconds bounds the whole parse. Zero is the provider's own
	// default.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// ParseDocumentRequest asks the gateway to parse a document with the model the
// target names.
type ParseDocumentRequest struct {
	Caller Caller `json:"caller"`
	Target Target `json:"target"`
	ParseDocument
}

// The APIs a provider is asked, as a parsed document says of itself.
const (
	// ParseModeCloud: the provider's hosted site, which answers a submitted
	// document from its own storage.
	ParseModeCloud = "cloud"
	// ParseModeV1: MinerU 4's upload and job API.
	ParseModeV1 = "v1"
	// ParseModeFileParse: MinerU 3's /file_parse, which answers with an
	// archive.
	ParseModeFileParse = "file_parse"
)

// ParsedDocument is what a provider parsed a document into: whichever of its
// APIs it was asked, the document as text when the provider gives it, and the
// provider's archive when it gives one.
type ParsedDocument struct {
	// Mode is one of the ParseMode names.
	Mode     string `json:"mode"`
	Markdown string `json:"markdown,omitempty"`
	Zip      []byte `json:"zip,omitempty"`
}
