//go:build !cgo

package parser

import (
	deepdoctype "hanhai-mingwei/internal/deepdoc/parser/type"
)

func pdfOutlinesFromData([]byte) []deepdoctype.Outline { return nil }
