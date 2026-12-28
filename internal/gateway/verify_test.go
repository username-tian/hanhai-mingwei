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
	"image/png"
	"testing"
)

// OCR services decode the verification image before recognizing anything, so
// an image that fails to decode fails verification of a working model.
func TestMinimalPNGDecodes(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(minimalPNG()))
	if err != nil {
		t.Fatalf("decode verification image: %v", err)
	}
	if bounds := img.Bounds(); bounds.Dx() != 1 || bounds.Dy() != 1 {
		t.Fatalf("verification image bounds = %v, want 1x1", bounds)
	}
	if r, g, b, _ := img.At(0, 0).RGBA(); r != 0xffff || g != 0xffff || b != 0xffff {
		t.Fatalf("verification image pixel = %v, want white", img.At(0, 0))
	}
}
