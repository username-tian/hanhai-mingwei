//go:build cgo

package parser

import (
	"hanhai-mingwei/internal/deepdoc/parser/pdf/pdfium"
	deepdoctype "hanhai-mingwei/internal/deepdoc/parser/type"
)

func pdfOutlinesFromData(data []byte) []deepdoctype.Outline {
	return pdfium.ExtractOutlines(data)
}
