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

package gateway

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strings"

	modelModule "hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/modelconfig"
)

// The verifications: the call each model type is tried with before it is
// saved, as the provider's form makes it. Each talks to the driver directly,
// with no configuration of its own, and asks for as little as the provider
// will answer. What a call returns is not kept: a verification says
// everything by succeeding, and fails with the provider's own error or with
// one that says the model answered nothing usable.

// verifyChat completes a one-word message and wants an answer back: a model
// that answers nothing usable is not verified. Thinking is switched off, as
// the chat model a call site builds switches it off by default.
func verifyChat(ctx context.Context, target *modelconfig.Target) error {
	messages := []modelModule.Message{{Role: "user", Content: "Hi"}}
	config := &modelModule.ChatConfig{Thinking: new(false)}
	response, err := target.Driver.ChatWithMessages(ctx, target.ModelName, messages, target.APIConfig, config, nil)
	if err != nil {
		return err
	}
	if response == nil || response.Answer == nil || strings.TrimSpace(*response.Answer) == "" {
		return fmt.Errorf("chat model %s returned no answer", target.ModelName)
	}
	return nil
}

// verifyEmbedding embeds one word and wants one vector back: a model that
// returns no vector, an empty one, or one carrying a number that is not
// finite is not verified.
func verifyEmbedding(ctx context.Context, target *modelconfig.Target) error {
	vectors, err := target.Driver.Embed(ctx, &target.ModelName, modelModule.EmbedRequest{Texts: []string{"test"}}, target.APIConfig, nil, nil)
	if err != nil {
		return err
	}
	if len(vectors) != 1 {
		return fmt.Errorf("embedding model %s returned %d vectors for one text, want 1", target.ModelName, len(vectors))
	}
	if len(vectors[0].Embedding) == 0 {
		return fmt.Errorf("embedding model %s returned an empty vector", target.ModelName)
	}
	for _, value := range vectors[0].Embedding {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("embedding model %s returned a vector with a number that is not finite", target.ModelName)
		}
	}
	return nil
}

// verifyRerank scores one document against a query and wants the score back:
// a model that returns no result, or no score that is a number, is not
// verified.
func verifyRerank(ctx context.Context, target *modelconfig.Target) error {
	request := modelModule.RerankRequest{Query: "test", Documents: []string{"test"}}
	response, err := target.Driver.Rerank(ctx, &target.ModelName, request, target.APIConfig, &modelModule.RerankConfig{}, nil)
	if err != nil {
		return err
	}
	if response == nil || len(response.Data) == 0 {
		return fmt.Errorf("rerank model %s returned no result", target.ModelName)
	}
	for _, result := range response.Data {
		if !math.IsNaN(result.RelevanceScore) && !math.IsInf(result.RelevanceScore, 0) {
			return nil
		}
	}
	return fmt.Errorf("rerank model %s returned no score", target.ModelName)
}

// verifySpeech speaks one word.
func verifySpeech(ctx context.Context, target *modelconfig.Target) error {
	content := "hello"
	_, err := target.Driver.AudioSpeech(ctx, &target.ModelName, &content, target.APIConfig, nil, nil)
	return err
}

// verifyASR transcribes half a second of silence, and wants a transcription
// back: a model that answers nothing is not verified.
func verifyASR(ctx context.Context, target *modelconfig.Target) (err error) {
	file, err := os.CreateTemp("", "hanhai-mingwei-asr-verify-*.wav")
	if err != nil {
		return fmt.Errorf("failed to create temp WAV for ASR verification: %w", err)
	}
	path := file.Name()
	defer func() {
		_ = file.Close()
		_ = os.Remove(path)
	}()
	if _, err = file.Write(testWAV()); err != nil {
		return fmt.Errorf("failed to write test WAV: %w", err)
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("failed to write test WAV: %w", err)
	}
	response, err := target.Driver.TranscribeAudio(ctx, &target.ModelName, &path, target.APIConfig, nil, nil)
	if err != nil {
		return err
	}
	if response == nil {
		return fmt.Errorf("ASR model %s returned no transcription", target.ModelName)
	}
	return nil
}

// verifyOCR is the check of an OCR model. A driver that has a connection
// check of its own is asked that and nothing more; the others are sent a
// minimal PNG through the reading pipeline. Most OCR providers return an
// error or empty text for so small an image, and any answer that is not an
// error says the model is reachable.
func verifyOCR(ctx context.Context, target *modelconfig.Target) error {
	if verifier, ok := target.Driver.(interface {
		VerifyOCRConnection(context.Context, *modelModule.APIConfig) error
	}); ok {
		return verifier.VerifyOCRConnection(ctx, target.APIConfig)
	}
	_, err := target.Driver.OCRFile(ctx, &target.ModelName, minimalPNG(), nil, target.APIConfig, nil, nil)
	return err
}

// decisionProbeQuestionID names the single question verification sends, whose
// answer is discarded: Decide requires at least one question, and verification
// asks nothing else.
const decisionProbeQuestionID = "verification"

// verifyDecision asks the decision endpoint the verification question.
//
// It goes through Decide rather than CheckConnection: CheckConnection is the
// models list, which the picker already called to offer this model, so reusing
// it here would verify nothing that has not been verified. Decide exercises the
// endpoint the product will call.
//
// The request mirrors what the judge sends (decision_judge.go — same state key,
// same question type) so verification exercises the shape the product sends,
// and so a deployment that answers verification answers the real thing too.
// Only the instructions are synthetic, and deliberately so: no calibration
// depends on them, which keeps the request cheap and independent of the
// judge's phrasing.
func verifyDecision(ctx context.Context, target *modelconfig.Target) error {
	request := &modelModule.DecideRequest{
		State: map[string]string{"passage": ""},
		Questions: map[string]modelModule.Question{
			decisionProbeQuestionID: modelModule.Noul{Instructions: "Is this passage relevant to the query?"},
		},
	}
	response, err := target.Driver.Decide(ctx, &target.ModelName, request, target.APIConfig, nil)
	if err != nil {
		return err
	}
	if response == nil {
		return fmt.Errorf("decision model returned no response")
	}
	answer, ok := response.Answers[decisionProbeQuestionID]
	if !ok || answer.Type != "noul" || answer.Noul == nil || math.IsNaN(*answer.Noul) || math.IsInf(*answer.Noul, 0) || *answer.Noul < 0 || *answer.Noul > 1 {
		return fmt.Errorf("decision model returned no valid verification probability")
	}
	return nil
}

// testWAV is a minimal silent WAV (16-bit mono PCM, 0.5 second, 16000 Hz
// sample rate): pure stdlib, no dependencies.
func testWAV() []byte {
	const (
		sampleRate      = 16000
		durationSeconds = 0.5
		numChannels     = 1
		bitsPerSample   = 16
	)
	numSamples := int(sampleRate * durationSeconds)
	dataSize := numSamples * numChannels * (bitsPerSample / 8)

	var buf []byte

	// RIFF header
	buf = append(buf, []byte("RIFF")...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(36+dataSize))
	buf = append(buf, []byte("WAVE")...)

	// fmt sub-chunk
	buf = append(buf, []byte("fmt ")...)
	buf = binary.LittleEndian.AppendUint32(buf, 16)                                             // sub-chunk size
	buf = binary.LittleEndian.AppendUint16(buf, 1)                                              // PCM
	buf = binary.LittleEndian.AppendUint16(buf, uint16(numChannels))                            // mono
	buf = binary.LittleEndian.AppendUint32(buf, uint32(sampleRate))                             // sample rate
	buf = binary.LittleEndian.AppendUint32(buf, uint32(sampleRate*numChannels*bitsPerSample/8)) // byte rate
	buf = binary.LittleEndian.AppendUint16(buf, uint16(numChannels*bitsPerSample/8))            // block align
	buf = binary.LittleEndian.AppendUint16(buf, uint16(bitsPerSample))

	// data sub-chunk
	buf = append(buf, []byte("data")...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(dataSize))
	buf = append(buf, make([]byte, dataSize)...) // silence

	return buf
}

// minimalPNG is a 1×1 white PNG for OCR verification. OCR services decode it
// before recognizing anything, so it has to be a well-formed image.
func minimalPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	// Encoding an in-memory image into a bytes.Buffer cannot fail.
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
