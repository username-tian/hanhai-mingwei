package sharing

import (
	"context"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
)

// Serialize permission changes with an ownership handover. Resolve the
// caller's authority after taking the dataset lock, not before it.
func datasetWrite[T any](ctx context.Context, s *Service, kind, id string, write func(*Service) (*T, error)) (*T, error) {
	if strings.TrimSpace(kind) != string(permission.ResourceKindDataset) {
		return write(s)
	}
	var result *T
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var kb entity.Knowledgebase
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", strings.TrimSpace(id)).Take(&kb).Error; err != nil {
			return err
		}
		var err error
		result, err = write(NewService(tx))
		return err
	})
	return result, err
}

func (s *Service) activeEditor(ctx context.Context, team, user string) error {
	var member entity.UserTenant
	active := s.db.Model(&entity.User{}).Select("id").Where("id = ? AND is_active = ?", user, "1")
	err := s.db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND user_id IN (?) AND status = ? AND role IN ?", team, active, string(entity.StatusValid),
			[]string{string(permission.RoleNormal), string(permission.RoleAdmin), string(permission.RoleOwner)}).Take(&member).Error
	if err == gorm.ErrRecordNotFound {
		return ErrFrozenGrant
	}
	return err
}

// Transfer only records managed by this library. A file imported from a
// personal folder or linked into another library retains its own owner.
func transferDatasetContents(db *gorm.DB, team, id, current, next string) error {
	const owned = "COALESCE(NULLIF(TRIM(user_id), ''), TRIM(created_by)) = ?"
	documents := db.Model(&entity.Document{}).Where("kb_id = ? AND "+owned, id, current)
	mirrors := db.Model(&entity.File2Document{}).Select("file_id").
		Where("document_id IN (?)", documents.Select("id"))
	// A shared, missing or ambiguous link is not an exclusive mirror.
	external := db.Table("file2document AS mapping").Select("1").
		Joins("LEFT JOIN document AS doc ON doc.id = mapping.document_id").
		Where("mapping.file_id = file.id AND (doc.id IS NULL OR doc.kb_id <> ? OR COALESCE(NULLIF(TRIM(doc.user_id), ''), TRIM(doc.created_by), '') <> ?)", id, current)
	if err := db.Model(&entity.File{}).
		Where("tenant_id = ? AND source_type = ? AND "+owned, team, string(entity.FileSourceKnowledgebase), current).
		Where("id IN (?) AND NOT EXISTS (?)", mirrors, external).
		UpdateColumn("user_id", next).Error; err != nil {
		return err
	}
	return db.Model(&entity.Document{}).Where("kb_id = ? AND "+owned, id, current).UpdateColumn("user_id", next).Error
}

// TransferDataset changes the responsible user only. Attribution, storage,
// existing publications, other collaborators and the source team stay intact.
func (s *Service) TransferDataset(ctx context.Context, kind, id, next string) error {
	next = strings.TrimSpace(next)
	id = strings.TrimSpace(id)
	current := permission.UserIDFromContext(ctx)
	if kind != string(permission.ResourceKindDataset) || current == "" || next == "" || next == current {
		return ErrInvalidInput
	}
	_, err := datasetWrite(ctx, s, kind, id, func(locked *Service) (*Review, error) {
		r, err := locked.load(ctx, permission.ResourceKindDataset, id)
		if err != nil {
			return nil, err
		}
		if r.access.Source != permission.AccessSourceOwner {
			return nil, ErrNotManager
		}
		if err := locked.activeEditor(ctx, r.tenantID, next); err != nil {
			return nil, err
		}
		p, err := locked.publicationFor(ctx, r.ref)
		if err != nil {
			return nil, err
		}
		if p != nil && entity.PublicationPending(p.Status) {
			return nil, ErrTransfer
		}
		grant := locked.db.Where("resource_kind = ? AND resource_id = ? AND grantee_type = ? AND grantee_id = ? AND permission = ?",
			kind, id, entity.GranteeTypeUser, next, entity.GrantPermissionCollaborate).Delete(&entity.ResourceGrant{})
		if grant.Error != nil {
			return nil, grant.Error
		}
		if grant.RowsAffected != 1 {
			return nil, ErrTransfer
		}
		updated := locked.db.Model(&entity.Knowledgebase{}).
			Where("id = ? AND tenant_id = ? AND COALESCE(NULLIF(TRIM(user_id), ''), created_by) = ?", id, r.tenantID, current).
			Update("user_id", next)
		if updated.Error != nil {
			return nil, updated.Error
		}
		if updated.RowsAffected != 1 {
			return nil, ErrTransfer
		}
		return nil, transferDatasetContents(locked.db.WithContext(ctx), r.tenantID, id, current, next)
	})
	if err == nil {
		recordChange(ctx, "dataset.transfer", kind, id, map[string]any{"from": current, "to": next})
	}
	return err
}
