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
	"encoding/json"
	"fmt"
	"reflect"

	"hanhai-mingwei/internal/entity/models"
)

// ResultOf is what a driver returned for a call of kind in the form that
// travels: the driver's own value, whose JSON is complete, or its mirror
// where the driver's type keeps fields off its JSON.
func ResultOf(kind Kind, result any) any {
	if kind == KindOCR {
		response, _ := result.(*models.OCRFileResponse)
		return OCRResultOf(response)
	}
	return result
}

// DecodeResult reads the result of a call of kind into out, a pointer to the
// value the driver returns for that kind: a *models.ChatResponse, a
// *[]models.EmbeddingData, a *models.OCRFileResponse and so on.
func DecodeResult(kind Kind, raw json.RawMessage, out any) error {
	if kind != KindOCR {
		return json.Unmarshal(raw, out)
	}
	var wire *OCRResult
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	target, ok := out.(**models.OCRFileResponse)
	if !ok {
		return fmt.Errorf("the result of an ocr call is read into a *models.OCRFileResponse, not a %T", out)
	}
	*target = wire.Model()
	return nil
}

// Encode writes a call's configuration or request for the wire. A nil value,
// a configuration a kind does not have, is left out rather than sent as null.
func Encode(value any) (json.RawMessage, error) {
	if value == nil || reflect.ValueOf(value).Kind() == reflect.Pointer && reflect.ValueOf(value).IsNil() {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return raw, nil
}
