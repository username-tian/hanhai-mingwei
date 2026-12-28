//go:build !ee

package structure

import "hanhai-mingwei/internal/ingestion/component/knowledge_compiler/common"

func isChainKind(kind Type) bool {
	return kind == TypeList
}

func postprocessAdditionalKind(_ Type, rows []common.Product) []common.Product {
	return rows
}
