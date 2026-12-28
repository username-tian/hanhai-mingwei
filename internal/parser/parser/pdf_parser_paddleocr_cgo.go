//go:build cgo

package parser

import (
	"context"

	"hanhai-mingwei/internal/deepdoc/parser/pdf/pdfium"
	"hanhai-mingwei/internal/entity/models"
)

func paddleOCRPageSizes(ctx context.Context, data []byte, pages []models.OCRPage) (map[int][2]float64, int, error) {
	indexes := make([]int, 0, len(pages))
	for _, page := range pages {
		if len(page.Blocks) > 0 {
			indexes = append(indexes, page.Index)
		}
	}
	return pdfium.PageSizes(ctx, data, indexes)
}
