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
	"encoding/json"
	"testing"
)

// What the provider received of each shape of a component's model call, as
// the call was made with the provider's driver built in this process on the
// instance's credential. Recorded by TestModelCallsReachTheProviderAsTheyDid
// before that way of making a call was taken out. A call made through the
// model gateway is held to send exactly this.
//
// Each is a list of requests: the method, the path with its query, the
// credential, the content type without its parameters, and the body with a
// JSON document's keys in order and a form's fields in order.

// A completion of a chat model, not streamed, with a temperature, a top_p, a
// token limit and a stop set.
const goldenChat = `[{"method":"POST","path":"/v1/chat/completions","authorization":"Bearer sk-testfixture-fc1cb357480ac0373028abc6","content_type":"application/json","body":"{\"max_tokens\":64,\"messages\":[{\"content\":\"You read documents.\",\"role\":\"system\"},{\"content\":[{\"text\":\"Describe the table.\",\"type\":\"text\"}],\"role\":\"user\"}],\"model\":\"vendor-chat\",\"stop\":[\"\\n\\n\"],\"stream\":false,\"temperature\":0.3,\"thinking\":{\"type\":\"disabled\"},\"top_p\":0.9}"}]`

// A completion of a vision model, sent an image.
const goldenChatWithImage = `[{"method":"POST","path":"/v1/chat/completions","authorization":"Bearer sk-testfixture-fc1cb357480ac0373028abc6","content_type":"application/json","body":"{\"max_tokens\":64,\"messages\":[{\"content\":\"You read documents.\",\"role\":\"system\"},{\"content\":[{\"text\":\"Describe the table.\",\"type\":\"text\"},{\"image_url\":{\"url\":\"data:image/png;base64,cGFyaXR5\"},\"type\":\"image_url\"}],\"role\":\"user\"}],\"model\":\"vendor-vlm\",\"stop\":[\"\\n\\n\"],\"stream\":false,\"temperature\":0.3,\"thinking\":{\"type\":\"disabled\"},\"top_p\":0.9}"}]`

// A completion of the caller's default chat model.
const goldenDefaultChat = `[{"method":"POST","path":"/v1/chat/completions","authorization":"Bearer sk-testfixture-fc1cb357480ac0373028abc6","content_type":"application/json","body":"{\"max_tokens\":64,\"messages\":[{\"content\":\"You read documents.\",\"role\":\"system\"},{\"content\":[{\"text\":\"Describe the table.\",\"type\":\"text\"}],\"role\":\"user\"}],\"model\":\"vendor-chat\",\"stop\":[\"\\n\\n\"],\"stream\":false,\"temperature\":0.3,\"thinking\":{\"type\":\"disabled\"},\"top_p\":0.9}"}]`

// A recording transcribed: the recording as a file under the name it was
// sent with.
const goldenTranscription = `[{"method":"POST","path":"/v1/audio/transcriptions","authorization":"Bearer sk-testfixture-fc1cb357480ac0373028abc6","content_type":"multipart/form-data","body":"model=vendor-asr\nfile:parity.wav=RIFF....WAVEparity"}]`

// A document read by Mistral's OCR model, with three pages asked for.
const goldenDocumentRead = `[{"method":"POST","path":"/v1/ocr","authorization":"Bearer parity-mistral-not-a-key-that-opens-anything","content_type":"application/json","body":"{\"document\":{\"document_url\":\"data:application/pdf;base64,JVBERi0xLjQKIHBhcml0eSAKJSVFT0YK\",\"type\":\"document_url\"},\"include_blocks\":true,\"include_image_base64\":false,\"model\":\"mistral-ocr-latest\",\"pages\":[0,1,2],\"table_format\":\"html\"}"}]`

// A document sent to MinerU's /file_parse: the form with the document, the
// engine, the method, the language and every switch.
const goldenMinerUFileParse = `[{"method":"POST","path":"/file_parse","authorization":"Bearer parity-mineru-not-a-token-that-opens-anything","content_type":"multipart/form-data","body":"backend=pipeline\nend_page_id=99999\nformula_enable=true\nlang_list=ch\nparse_method=ocr\nresponse_format_zip=true\nreturn_content_list=true\nreturn_images=true\nreturn_md=true\nreturn_middle_json=true\nreturn_model_output=true\nstart_page_id=0\ntable_enable=true\nfiles:document.pdf=%PDF-1.4\n parity \n%%EOF\n"}]`

// A document submitted to SoMark and its task asked for once: the key is a
// field of the form and of the query both times.
const goldenSoMarkSubmit = `[{"method":"POST","path":"/parse/async","authorization":"","content_type":"multipart/form-data","body":"api_key=parity-somark-not-a-key-that-opens-anything\nelement_formats={\"cs\":\"image\",\"formula\":\"latex\",\"image\":\"url\",\"table\":\"html\"}\nfeature_config={\"enable_image_understanding\":true,\"enable_inline_image\":true,\"enable_table_cross_page\":false,\"enable_table_image\":true,\"enable_text_cross_page\":false,\"enable_title_level_recognition\":false,\"keep_header_footer\":false}\noutput_formats=json\nfile:document.pdf=%PDF-1.4\n parity \n%%EOF\n"},{"method":"POST","path":"/parse/async_check","authorization":"","content_type":"application/x-www-form-urlencoded","body":"api_key=parity-somark-not-a-key-that-opens-anything\ntask_id=task-parity"}]`

// parityRecorded reads a shape's recording.
func parityRecorded(t *testing.T, golden string) []parityRequest {
	t.Helper()
	var requests []parityRequest
	if err := json.Unmarshal([]byte(golden), &requests); err != nil {
		t.Fatalf("read the recording of a call: %v", err)
	}
	if len(requests) == 0 {
		t.Fatal("nothing was recorded of this call")
	}
	return requests
}
