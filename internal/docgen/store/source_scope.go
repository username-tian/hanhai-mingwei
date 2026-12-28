package store

import (
	"context"
	"encoding/json"
	"strings"

	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/docgen"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// storedSourceScope distinguishes legacy unscoped rows, a valid trusted scope,
// and malformed options. An explicit null/empty scope never becomes unscoped.
func storedSourceScope(row *entity.GeneratedDocument) ([]permission.ResourceRef, error) {
	if row.Options == nil || strings.TrimSpace(*row.Options) == "" {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(*row.Options), &fields) != nil || fields == nil {
		return nil, docgen.ErrForbidden
	}
	raw, ok := fields["source_document_ids"]
	if !ok {
		return nil, nil
	}
	var ids []string
	if json.Unmarshal(raw, &ids) != nil || len(ids) == 0 || len(ids) > 64 {
		return nil, docgen.ErrForbidden
	}
	seen := make(map[string]bool, len(ids))
	var refs []permission.ResourceRef
	for _, id := range ids {
		if !validStoredSourceID(id) {
			return nil, docgen.ErrForbidden
		}
		if !seen[id] {
			seen[id] = true
			refs = append(refs, permission.ResourceRef{Kind: permission.ResourceKindDocument, ID: id})
		}
	}
	return refs, nil
}

func validStoredSourceID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, ch := range id {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

func (s *Store) sourceChecker() permission.ResourceChecker {
	if s.sourcePermissions != nil {
		return s.sourcePermissions
	}
	if dao.DB == nil {
		return nil
	}
	return permission.NewDatabaseChecker(dao.DB)
}

func (s *Store) checkSourceAccess(ctx context.Context, row *entity.GeneratedDocument) error {
	refs, err := storedSourceScope(row)
	if err != nil || len(refs) == 0 {
		return err
	}
	userID, tenantID := identity(ctx)
	checker := s.sourceChecker()
	if userID == "" || tenantID != row.TenantID || checker == nil || permission.CheckResources(ctx, checker, refs, permission.OperationRead) != nil {
		return docgen.ErrForbidden
	}
	return nil
}

// For one bounded history page, batch-check the union before exposing titles
// or other metadata. Permission service errors hide scoped rows, not legacy ones.
func (s *Store) filterScopedDocuments(ctx context.Context, rows []*entity.GeneratedDocument) []*entity.GeneratedDocument {
	owners := make([][]permission.ResourceRef, len(rows))
	valid := make([]bool, len(rows))
	union := make([]permission.ResourceRef, 0)
	seen := make(map[permission.ResourceRef]bool)
	userID, tenantID := identity(ctx)
	for i, row := range rows {
		refs, err := storedSourceScope(row)
		if err != nil || userID == "" || userID != row.UserID || tenantID != row.TenantID {
			continue
		}
		owners[i], valid[i] = refs, true
		for _, ref := range refs {
			if !seen[ref] {
				seen[ref] = true
				union = append(union, ref)
			}
		}
	}
	allowed := make(map[permission.ResourceRef]bool)
	if len(union) > 0 {
		if checker := s.sourceChecker(); checker != nil {
			if refs, err := checker.FilterResources(ctx, union, permission.OperationRead); err == nil {
				for _, ref := range refs {
					allowed[ref] = true
				}
			}
		}
	}
	var out []*entity.GeneratedDocument
	for i, row := range rows {
		if !valid[i] {
			continue
		}
		ok := true
		for _, ref := range owners[i] {
			if !allowed[ref] {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, row)
		}
	}
	return out
}
