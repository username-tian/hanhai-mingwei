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

import (
	"time"

	"hanhai-mingwei/internal/entity/models"
)

// ASRConfig configures a transcription. It is the wire form of
// models.ASRConfig.
type ASRConfig struct {
	// Params are the provider-specific fields of the transcription, such as
	// the language.
	Params map[string]any `json:"params"`
}

// ASRConfigOf is the wire form of a transcription's configuration. A nil
// configuration stays nil.
func ASRConfigOf(config *models.ASRConfig) *ASRConfig {
	if config == nil {
		return nil
	}
	return &ASRConfig{Params: config.Params}
}

// Model is the in-process form of a transcription's configuration. A nil wire
// form stays nil.
func (c *ASRConfig) Model() *models.ASRConfig {
	if c == nil {
		return nil
	}
	return &models.ASRConfig{Params: c.Params}
}

// ASRRequest is what a transcription asks of the model.
type ASRRequest struct {
	// Audio is the recording's bytes.
	Audio []byte `json:"audio"`
	// FileName is what the recording is called where the caller keeps it. The
	// gateway gives its own copy of the audio the same name, because a
	// provider reads the recording's format off the name it is sent under.
	FileName string `json:"file_name"`
}

// ASRRequestOf is the wire form of what a transcription asks. A driver takes
// the recording as a path, so fileName is the base name of that path.
func ASRRequestOf(audio []byte, fileName string) *ASRRequest {
	return &ASRRequest{Audio: audio, FileName: fileName}
}

// TTSConfig configures speech synthesis. It is the wire form of
// models.TTSConfig.
type TTSConfig struct {
	// Format is the audio format asked for, such as "mp3".
	Format string `json:"format"`
	// Params are the provider-specific fields of the synthesis, such as the
	// voice.
	Params map[string]any `json:"params"`
}

// TTSConfigOf is the wire form of a speech synthesis's configuration. A nil
// configuration stays nil.
func TTSConfigOf(config *models.TTSConfig) *TTSConfig {
	if config == nil {
		return nil
	}
	return &TTSConfig{Format: config.Format, Params: config.Params}
}

// Model is the in-process form of a speech synthesis's configuration. A nil
// wire form stays nil.
func (c *TTSConfig) Model() *models.TTSConfig {
	if c == nil {
		return nil
	}
	return &models.TTSConfig{Format: c.Format, Params: c.Params}
}

// TTSRequest is what a speech synthesis asks of the model.
type TTSRequest struct {
	// AudioContent is the text to speak.
	AudioContent *string `json:"audio_content"`
}

// TTSRequestOf is the wire form of what a speech synthesis asks.
func TTSRequestOf(audioContent *string) *TTSRequest {
	return &TTSRequest{AudioContent: audioContent}
}

// OCRConfig configures reading a document. It is the wire form of
// models.OCRConfig.
type OCRConfig struct {
	// Pages restricts the call to these 1-indexed inclusive [from, to] ranges.
	// Empty reads the whole document.
	Pages [][]int `json:"pages"`
	// Timeout bounds the whole call, in nanoseconds. Zero keeps the driver's
	// default.
	Timeout int64 `json:"timeout_ns"`
}

// OCRConfigOf is the wire form of a document read's configuration. A nil
// configuration stays nil.
func OCRConfigOf(config *models.OCRConfig) *OCRConfig {
	if config == nil {
		return nil
	}
	return &OCRConfig{Pages: config.Pages, Timeout: int64(config.Timeout)}
}

// Model is the in-process form of a document read's configuration. A nil wire
// form stays nil.
func (c *OCRConfig) Model() *models.OCRConfig {
	if c == nil {
		return nil
	}
	return &models.OCRConfig{Pages: c.Pages, Timeout: time.Duration(c.Timeout)}
}

// DocumentRequest is what reading or parsing a document asks of the model:
// the document itself, or where the provider can fetch it.
type DocumentRequest struct {
	// Content is the document's bytes.
	Content []byte `json:"content"`
	// URL is where the provider can fetch the document, for a driver that
	// takes one.
	URL *string `json:"url"`
}

// DocumentRequestOf is the wire form of what reading or parsing a document
// asks.
func DocumentRequestOf(content []byte, url *string) *DocumentRequest {
	return &DocumentRequest{Content: content, URL: url}
}

// Page is one page of a document that was read: its size and what was found
// where. It is the wire form of models.OCRPage.
type Page struct {
	// Index is the page's zero-based place in the document.
	Index int `json:"index"`
	// Width and Height are the page's size in the source image's pixels.
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	// Normalized says the boxes are fractions of the page, from 0 to 1,
	// rather than pixels.
	Normalized bool `json:"normalized,omitempty"`
	// Blocks are the text and the tables of the page, in reading order.
	Blocks []Block `json:"blocks"`
	// KeepPagePosition keeps a page-only position for text or a table that has
	// no region.
	KeepPagePosition bool `json:"keep_page_position,omitempty"`
}

// Block is one region of a page that was read.
type Block struct {
	// Text is what the region says.
	Text string `json:"text"`
	// Label is what kind of region it is, such as "text" or "table".
	Label string `json:"label,omitempty"`
	// BBox is [left, top, right, bottom]. An absent box is a region without a
	// place on the page.
	BBox []float64 `json:"bbox,omitempty"`
}

// OCRResult is what reading a document returned. It is the wire form of
// models.OCRFileResponse with the parts that type keeps off its own JSON: the
// layout of each page, which document parsing reads, and the warnings of a
// read that only partly succeeded.
type OCRResult struct {
	// Text is what was read.
	Text *string `json:"text"`
	// Pages is the reading-order layout of each page.
	Pages []Page `json:"pages"`
	// Warnings report parts of the document that could not be read.
	Warnings []string `json:"warnings"`
}

// OCRResultOf is the wire form of what reading a document returned. A nil
// result stays nil.
func OCRResultOf(result *models.OCRFileResponse) *OCRResult {
	if result == nil {
		return nil
	}
	return &OCRResult{Text: result.Text, Pages: PagesOf(result.Pages), Warnings: result.Warnings}
}

// Model is the in-process form of what reading a document returned. A nil
// wire form stays nil.
func (r *OCRResult) Model() *models.OCRFileResponse {
	if r == nil {
		return nil
	}
	return &models.OCRFileResponse{Text: r.Text, Pages: pagesModel(r.Pages), Warnings: r.Warnings}
}

// PagesOf is the wire form of the pages a document read returned. No pages
// stay no pages, not an empty list.
func PagesOf(pages []models.OCRPage) []Page {
	if pages == nil {
		return nil
	}
	result := make([]Page, len(pages))
	for i, page := range pages {
		var blocks []Block
		if page.Blocks != nil {
			blocks = make([]Block, len(page.Blocks))
			for j, block := range page.Blocks {
				blocks[j] = Block{Text: block.Text, Label: block.Label, BBox: block.BBox}
			}
		}
		result[i] = Page{
			Index: page.Index, Width: page.Width, Height: page.Height, Normalized: page.Normalized,
			Blocks: blocks, KeepPagePosition: page.KeepPagePosition,
		}
	}
	return result
}

// pagesModel is the in-process form of the pages a document read returned.
func pagesModel(pages []Page) []models.OCRPage {
	if pages == nil {
		return nil
	}
	result := make([]models.OCRPage, len(pages))
	for i, page := range pages {
		var blocks []models.OCRBlock
		if page.Blocks != nil {
			blocks = make([]models.OCRBlock, len(page.Blocks))
			for j, block := range page.Blocks {
				blocks[j] = models.OCRBlock{Text: block.Text, Label: block.Label, BBox: block.BBox}
			}
		}
		result[i] = models.OCRPage{
			Index: page.Index, Width: page.Width, Height: page.Height, Normalized: page.Normalized,
			Blocks: blocks, KeepPagePosition: page.KeepPagePosition,
		}
	}
	return result
}

// ParseFileConfig configures parsing a document. It is the wire form of
// models.ParseFileConfig.
type ParseFileConfig struct {
	ParseMethod       string `json:"parse_method"`
	Backend           string `json:"backend"`
	ServerURL         string `json:"server_url"`
	CropMode          string `json:"crop_mode,omitempty"`
	NoRepeatNgramSize int    `json:"no_repeat_ngram_size,omitempty"`
	PageGuard         *bool  `json:"page_guard,omitempty"`
}

// ParseFileConfigOf is the wire form of a document parse's configuration. A
// nil configuration stays nil.
func ParseFileConfigOf(config *models.ParseFileConfig) *ParseFileConfig {
	if config == nil {
		return nil
	}
	return &ParseFileConfig{
		ParseMethod: config.ParseMethod, Backend: config.Backend, ServerURL: config.ServerURL,
		CropMode: config.CropMode, NoRepeatNgramSize: config.NoRepeatNgramSize, PageGuard: config.PageGuard,
	}
}

// Model is the in-process form of a document parse's configuration. A nil
// wire form stays nil.
func (c *ParseFileConfig) Model() *models.ParseFileConfig {
	if c == nil {
		return nil
	}
	return &models.ParseFileConfig{
		ParseMethod: c.ParseMethod, Backend: c.Backend, ServerURL: c.ServerURL,
		CropMode: c.CropMode, NoRepeatNgramSize: c.NoRepeatNgramSize, PageGuard: c.PageGuard,
	}
}
