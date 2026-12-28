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
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/entity"
)

// errOCRModelNotUsable is how a document's progress is told that the OCR model
// its setup selected cannot be had. The gateway's own reason is kept for the
// server's log alone: it says what became of the reference, which for a
// document of another team tells of records that are not the reader's to know.
var errOCRModelNotUsable = errors.New("the selected OCR model was not found or cannot be used")

// extractSelectedImageOCR accepts an enrolled tenant-model ID or a gp- model
// group reference, not an engine alias or catalog-only composite. An explicit
// selection never substitutes the tenant default, another instance or local
// DeepDoc. The model is had from the model gateway, which finds the address of
// its instance the way the provider's driver does; a local instance that saved
// none is served at the deployment's own address for the provider.
func extractSelectedImageOCR(ctx context.Context, db *gorm.DB, tenantID, modelID string, binary []byte) (string, error) {
	if strings.TrimSpace(tenantID) == "" || db == nil {
		return "", fmt.Errorf("selected image OCR requires a tenant and database")
	}
	// Group failover: resolution and endpoint setup run once per attempt and
	// their errors are terminal; only the OCRFile invocation failure flips a
	// gp- reference's current member inactive and replays once.
	resolveTarget := func(ctx context.Context) (*gatewayModel, error) {
		driver, err := gatewayDriver(ctx, tenantID, entity.ModelTypeOCR, modelID)
		if err != nil {
			if gatewayDenied(err) {
				common.WarnCtx(ctx, "selected image OCR model was refused",
					zap.String("tenant_id", tenantID), zap.String("model_id", modelID), zap.Error(err))
				return nil, errOCRModelNotUsable
			}
			return nil, fmt.Errorf("selected image OCR model: %w", err)
		}
		target := gatewayModelOf(driver)
		if !isPaddleOCRDriver(target.driver) {
			return nil, fmt.Errorf("selected image OCR requires a PaddleOCR model")
		}
		return target, nil
	}

	var text string
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeOCR, modelID,
		resolveTarget, nil,
		func(ctx context.Context, target *gatewayModel) error {
			response, invErr := target.driver.OCRFile(ctx, target.name(), binary, nil, nil, nil, nil)
			if invErr != nil {
				return fmt.Errorf("selected image OCR: %w", invErr)
			}
			if response == nil || response.Text == nil {
				return fmt.Errorf("selected image OCR returned no text (%w)", errOCRResultNoText)
			}
			text = strings.TrimSpace(*response.Text)
			return nil
		}, func(t *gatewayModel) string { return t.modelID }, ocrFailoverCanRetry)
	if err != nil {
		return "", err
	}
	return text, nil
}
