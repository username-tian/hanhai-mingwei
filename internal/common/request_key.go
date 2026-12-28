package common

import "strings"

// NormalizeRequestKey accepts the same client idempotency keys for chat,
// direct file requests and persisted revision retries. Empty means unkeyed.
func NormalizeRequestKey(raw string) string {
	key := strings.TrimSpace(raw)
	if len(key) < 8 || len(key) > 64 {
		return ""
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return ""
		}
	}
	return key
}
