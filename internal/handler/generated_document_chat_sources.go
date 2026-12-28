package handler

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/permission"
	"hanhai-mingwei/internal/service"
)

var chatWordSourceMarker = regexp.MustCompile(`\[ID:(0|[1-9][0-9]*)\]`)
var errChatWordSources = errors.New("report sources unavailable")

func chatWordReferences(req chatWordRequest, session *service.ChatSessionPayload) ([]service.FormattedChunk, error) {
	for _, message := range session.Messages {
		if message["id"] != req.MessageID || message["role"] != "assistant" {
			continue
		}
		raw := message["reference"]
		if raw == nil {
			return nil, nil
		}
		ref, ok := raw.(map[string]any)
		if !ok {
			return nil, errChatWordSources
		}
		if len(ref) == 0 {
			return nil, nil
		}
		rawChunks, ok := ref["chunks"]
		if !ok {
			return nil, errChatWordSources
		}
		if rawChunks == nil { // nil is valid only if no summary advertises a source.
			if aggs, exists := ref["doc_aggs"]; exists && aggs != nil {
				records, ok := aggs.([]any)
				if !ok || len(records) > 0 {
					return nil, errChatWordSources
				}
			}
			return nil, nil
		}
		chunks, ok := rawChunks.([]any)
		if !ok || len(chunks) > 256 {
			return nil, errChatWordSources
		}
		if len(chunks) == 0 {
			if aggs, exists := ref["doc_aggs"]; exists && aggs != nil {
				records, ok := aggs.([]any)
				if !ok || len(records) > 0 {
					return nil, errChatWordSources
				}
			}
		}
		out := make([]service.FormattedChunk, 0, len(chunks))
		for _, item := range chunks {
			chunk, ok := item.(map[string]any)
			if !ok {
				return nil, errChatWordSources
			}
			id, _ := chunk["document_id"].(string)
			if id == "" {
				id, _ = chunk["doc_id"].(string)
			}
			if !validChatWordID(id) {
				return nil, errChatWordSources
			}
			out = append(out, service.FormattedChunk{DocumentID: id})
		}
		return out, nil
	}
	return nil, errChatWordSources
}

type chatWordNameResolver func(context.Context, []string) (map[string]string, error)

// Source metadata comes from the saved chat answer. Re-authorize the documents
// as the caller and resolve names from current records, never from client input.
func resolveChatWordSourceNames(ctx context.Context, ids []string) (map[string]string, error) {
	if dao.DB == nil {
		return nil, errChatWordSources
	}
	checker := permission.NewDatabaseChecker(dao.DB)
	refs := make([]permission.ResourceRef, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: id})
	}
	if err := permission.CheckResources(ctx, checker, refs, permission.OperationRead); err != nil {
		return nil, errChatWordSources
	}
	docs, err := dao.NewDocumentDAO().GetByIDs(ctx, dao.DB, ids)
	if err != nil {
		return nil, errChatWordSources
	}
	names := make(map[string]string, len(docs))
	for _, doc := range docs {
		if doc != nil && doc.Name != nil {
			names[doc.ID] = *doc.Name
		}
	}
	return names, nil
}

func verifiedChatWordSources(ctx context.Context, answer string, chunks []service.FormattedChunk, resolve chatWordNameResolver) (string, error) {
	const maxChars = 64 << 10
	if len(answer) > maxChars || len(chunks) > 256 {
		return "", errChatWordSources
	}
	// Some answers have retrieved background without explicit inline citations.
	// Re-authorize it too before transferring the answer to a durable file.
	unique := make(map[string]bool)
	var ids []string
	for _, ch := range chunks {
		if !validChatWordID(ch.DocumentID) {
			return "", errChatWordSources
		}
		if !unique[ch.DocumentID] {
			unique[ch.DocumentID] = true
			ids = append(ids, ch.DocumentID)
		}
	}
	if len(ids) > 64 || (len(ids) > 0 && resolve == nil) {
		return "", errChatWordSources
	}
	var names map[string]string
	if len(ids) > 0 {
		var err error
		names, err = resolve(ctx, ids)
		if err != nil {
			return "", errChatWordSources
		}
		for _, id := range ids {
			if _, ok := names[id]; !ok {
				return "", errChatWordSources
			}
		}
	}

	var b strings.Builder
	var order []string
	labelOf := make(map[string]int)
	last := 0
	for _, match := range chatWordSourceMarker.FindAllStringSubmatchIndex(answer, -1) {
		index, err := strconv.Atoi(answer[match[2]:match[3]])
		if err != nil || index >= len(chunks) {
			return "", errChatWordSources
		}
		id := chunks[index].DocumentID
		if labelOf[id] == 0 {
			order = append(order, id)
			labelOf[id] = len(order)
		}
		b.WriteString(answer[last:match[0]])
		fmt.Fprintf(&b, "[Source %d]", labelOf[id])
		last = match[1]
	}
	b.WriteString(answer[last:])
	if strings.Contains(b.String(), "[ID:") {
		return "", errChatWordSources
	}
	if len(order) > 0 {
		b.WriteString("\n\n资料来源 / Sources:\n")
		for k, id := range order {
			fmt.Fprintf(&b, "[Source %d] %s\n", k+1, chatWordSourceName(names[id]))
		}
	}
	if b.Len() > maxChars {
		return "", errChatWordSources
	}
	return b.String(), nil
}

func chatWordSourceName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		case strings.ContainsRune("[]()<>", r):
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if strings.Contains(s, "://") || s == "" {
		return "（未命名文件）"
	}
	if len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "")
	}
	return s
}
