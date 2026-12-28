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

//go:build cgo

package officetemplate

import (
	"fmt"
	"os"
	"path/filepath"

	officeOxide "github.com/yfedoseev/office_oxide/go"
)

// ConvertLegacyOffice converts a legacy binary Office document (.doc/.xls) to
// OOXML. office_oxide reads the legacy format and writes the modern one; using
// it instead of editing the binary keeps tables, merges and styles intact.
func ConvertLegacyOffice(data []byte, sourceFormat, targetExt string) ([]byte, error) {
	doc, err := officeOxide.OpenFromBytes(data, sourceFormat)
	if err != nil {
		return nil, fmt.Errorf("office_oxide open %s: %w", sourceFormat, err)
	}
	defer doc.Close()

	dir, err := os.MkdirTemp("", "hanhai-office-*")
	if err != nil {
		return nil, fmt.Errorf("legacy office temp dir: %w", err)
	}
	defer os.RemoveAll(dir)
	target := filepath.Join(dir, "converted."+targetExt)
	if err := doc.SaveAs(target); err != nil {
		return nil, fmt.Errorf("office_oxide save %s: %w", targetExt, err)
	}
	out, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("legacy office read %s: %w", targetExt, err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("legacy office %s conversion produced an empty file", targetExt)
	}
	return out, nil
}
