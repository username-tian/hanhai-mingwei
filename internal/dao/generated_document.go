//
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

package dao

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hanhai-mingwei/internal/entity"
)

// SavingTo is what saved_to says while the saving of a document goes on,
// followed by the saving's own name: where the file was put is written over it
// when the saving finishes, and it is what a saving that did not happen is
// held to.
const SavingTo = "saving:"

// Saving says whether where a document was saved to is only the saying that
// its saving began.
func Saving(savedTo string) bool {
	return strings.HasPrefix(savedTo, SavingTo)
}

// GeneratedDocumentDAO is the data access object for generated documents.
type GeneratedDocumentDAO struct{}

// NewGeneratedDocumentDAO create the generated document DAO.
func NewGeneratedDocumentDAO() *GeneratedDocumentDAO {
	return &GeneratedDocumentDAO{}
}

// Create stores a new generated document.
func (dao *GeneratedDocumentDAO) Create(ctx context.Context, db *gorm.DB, document *entity.GeneratedDocument) error {
	return db.WithContext(ctx).Create(document).Error
}

// GetByID returns the document with the id, or gorm.ErrRecordNotFound.
func (dao *GeneratedDocumentDAO) GetByID(ctx context.Context, db *gorm.DB, id string) (*entity.GeneratedDocument, error) {
	var document entity.GeneratedDocument
	if err := db.WithContext(ctx).Where("id = ?", id).Take(&document).Error; err != nil {
		return nil, err
	}
	return &document, nil
}

// Update changes the named columns of a document.
func (dao *GeneratedDocumentDAO) Update(ctx context.Context, db *gorm.DB, id string, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	return db.WithContext(ctx).Model(&entity.GeneratedDocument{}).Where("id = ?", id).Updates(updates).Error
}

// UpdateIfMaking changes the named columns of a document that is still pending
// or running, and says whether it did. It is the fence of a making: of a
// pending or running document its maker is the only one that finishes it, and
// nothing brings a document back to pending or running once it has left them.
// A making whose document was interrupted, expired or finished meanwhile
// changes nothing of it.
func (dao *GeneratedDocumentDAO) UpdateIfMaking(ctx context.Context, db *gorm.DB, id string, updates map[string]any) (bool, error) {
	if len(updates) == 0 {
		return false, nil
	}
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND status IN ?", id, []string{entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning}).
		Updates(updates)
	return changed.RowsAffected == 1, changed.Error
}

// mostTaskTries is how many times the document of a task is stored again
// while other callers take the same failed task over at the same moment.
const mostTaskTries = 5

// Start marks a pending document running, with the first heartbeat of its
// maker, and says whether it did. A document that is not pending is left as it
// is, so of two consumers of one document only the first makes it.
func (dao *GeneratedDocumentDAO) Start(ctx context.Context, db *gorm.DB, id string, at time.Time) (bool, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND status = ?", id, entity.GeneratedDocumentStatusPending).
		Updates(map[string]any{"status": entity.GeneratedDocumentStatusRunning, "beat_at": at})
	return changed.RowsAffected == 1, changed.Error
}

// Beat writes the heartbeat of a document's making: its maker is still there. A
// document that is no longer being made is left as it is.
func (dao *GeneratedDocumentDAO) Beat(ctx context.Context, db *gorm.DB, id string, at time.Time) error {
	return db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND status = ?", id, entity.GeneratedDocumentStatusRunning).
		Update("beat_at", at).Error
}

// CutOff says a document's making was cut off and nothing will finish it: its
// maker wrote a heartbeat and none came since beatBefore; or it wrote none, as
// a version before heartbeats did and as a document that was never started,
// and it was registered before staleBefore. A document that is neither pending
// nor running is never one.
func CutOff(document *entity.GeneratedDocument, staleBefore, beatBefore time.Time) bool {
	switch document.Status {
	case entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning:
	default:
		return false
	}
	if document.BeatAt != nil {
		return document.BeatAt.Before(beatBefore)
	}
	return document.CreatedAt.Before(staleBefore)
}

// cutOff is what CutOff says, as the register asks it of its rows. Its
// arguments are beatBefore and then staleBefore.
const cutOff = "((beat_at IS NOT NULL AND beat_at < ?) OR (beat_at IS NULL AND created_at < ?))"

// InterruptIfCutOff marks one document that is still marked pending or running
// failed with why, where its making was cut off, and says whether it did: a
// heartbeat that came since the document was read keeps it as it was.
func (dao *GeneratedDocumentDAO) InterruptIfCutOff(ctx context.Context, db *gorm.DB, id string, staleBefore, beatBefore time.Time, why string) (bool, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND status IN ? AND "+cutOff, id,
			[]string{entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning}, beatBefore, staleBefore).
		Updates(map[string]any{"status": entity.GeneratedDocumentStatusFailed, "error": why})
	return changed.RowsAffected == 1, changed.Error
}

// GetByTaskKey returns the document that holds a user message's task, or
// gorm.ErrRecordNotFound.
func (dao *GeneratedDocumentDAO) GetByTaskKey(ctx context.Context, db *gorm.DB, key string) (*entity.GeneratedDocument, error) {
	var document entity.GeneratedDocument
	if err := db.WithContext(ctx).Where("task_key = ?", key).Take(&document).Error; err != nil {
		return nil, err
	}
	return &document, nil
}

// CreateTask stores document, the document a user message asked for. A task
// has one document: when the task already has one, that one is returned and
// nothing is stored, and callers that arrive together are settled by the
// key's unique index. The exception is a document of the task that failed,
// that expired, or whose making was cut off (pending or running while its
// maker stopped writing its heartbeat, or for an hour with no heartbeat at
// all): it gives the task up, and the new document is stored in its place and
// names it as its parent, the way a failed document is generated again. A
// revision names madeOf instead, the document it revises: it is a version of
// that one, not of the attempt that failed.
func (dao *GeneratedDocumentDAO) CreateTask(ctx context.Context, db *gorm.DB, document *entity.GeneratedDocument, staleBefore, beatBefore time.Time, interrupted, madeOf string) (held *entity.GeneratedDocument, err error) {
	key := *document.TaskKey
	for tries := 0; ; tries++ {
		err = dao.Create(ctx, db, document)
		if err == nil {
			return nil, nil
		}
		if tries == mostTaskTries {
			return nil, err
		}
		// The task is looked up whatever the failure says: which errors a
		// driver reports for a duplicate key is not what the task rests on.
		holder, lookup := dao.GetByTaskKey(ctx, db, key)
		if IsNotFoundErr(lookup) {
			if !IsDuplicateKeyErr(err) {
				return nil, err
			}
			// A document that just gave the task up had the key: store again.
			continue
		}
		if lookup != nil {
			return nil, err
		}
		if holder.ID == document.ID {
			// A replay of the same row is an observer, never a second maker.
			return holder, nil
		}
		switch holder.Status {
		case entity.GeneratedDocumentStatusReady, entity.GeneratedDocumentStatusClarify:
			return holder, nil
		case entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning:
			if !CutOff(holder, staleBefore, beatBefore) {
				return holder, nil
			}
		}
		// There must be no committed gap between releasing the key and
		// inserting its successor. Otherwise a concurrent fresh INSERT can
		// win the key without inheriting the previous version as parent.
		replacement := *document
		replacement.ParentID = holder.ID
		if madeOf != "" {
			replacement.ParentID = madeOf
		}
		var taken bool
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var releaseErr error
			taken, releaseErr = dao.ReleaseTask(ctx, tx, holder.ID, key, staleBefore, beatBefore, interrupted)
			if releaseErr != nil || !taken {
				return releaseErr
			}
			return dao.Create(ctx, tx, &replacement)
		})
		if err != nil {
			return nil, err
		}
		if taken {
			*document = replacement
			return nil, nil
		}
	}
}

// ReleaseTask has the document that holds a task give the task up, and says
// whether it did. Only a document that failed or expired gives the key up.
// One that still looks active but whose making was cut off is marked failed
// with why first, as the cleanup pass marks it.
func (dao *GeneratedDocumentDAO) ReleaseTask(ctx context.Context, db *gorm.DB, id, key string, staleBefore, beatBefore time.Time, interrupted string) (bool, error) {
	cut := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND task_key = ? AND status IN ? AND "+cutOff, id, key,
			[]string{entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning}, beatBefore, staleBefore).
		Updates(map[string]any{"status": entity.GeneratedDocumentStatusFailed, "error": interrupted})
	if cut.Error != nil {
		return false, cut.Error
	}
	released := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND task_key = ? AND status IN ?", id, key,
			[]string{entity.GeneratedDocumentStatusFailed, entity.GeneratedDocumentStatusExpired}).
		Update("task_key", nil)
	return released.RowsAffected == 1, released.Error
}

// ListByIDs returns the documents of a team that have one of the ids, whoever
// made them, including the scope required to read an ancestor.
func (dao *GeneratedDocumentDAO) ListByIDs(ctx context.Context, db *gorm.DB, tenantID string, ids []string) ([]*entity.GeneratedDocument, error) {
	var documents []*entity.GeneratedDocument
	if len(ids) == 0 {
		return documents, nil
	}
	err := db.WithContext(ctx).Select("id", "tenant_id", "user_id", "parent_id", "options").
		Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&documents).Error
	return documents, err
}

// ExpireIfUnsaved marks one document expired at the moment and deletes its
// content and result, unless it was saved in the meantime: a saved document is
// never cleaned up. It says whether the document was expired by this call.
func (dao *GeneratedDocumentDAO) ExpireIfUnsaved(ctx context.Context, db *gorm.DB, id string, at time.Time) (bool, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND saved_at IS NULL AND status <> ?", id, entity.GeneratedDocumentStatusExpired).
		Updates(map[string]any{
			"status":     entity.GeneratedDocumentStatusExpired,
			"content":    nil,
			"result":     nil,
			"expired_at": at,
		})
	return changed.RowsAffected == 1, changed.Error
}

// ClaimSave says that the saving of a finished document that was never saved
// began at, with saving as what the register tells of it until it is finished,
// and says whether this call's saving is the one that goes on: of the calls
// that arrive together, only the first claims the document. One saved already,
// whose saving began already, or that is not finished is left as it is.
func (dao *GeneratedDocumentDAO) ClaimSave(ctx context.Context, db *gorm.DB, id, saving string, at time.Time) (bool, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND status = ? AND saved_at IS NULL", id, entity.GeneratedDocumentStatusReady).
		Updates(map[string]any{"saved_at": at, "saved_to": saving})
	return changed.RowsAffected == 1, changed.Error
}

// FinishSave records that a document's file was saved elsewhere at, where to
// says, and says whether it did: only the saving the register tells of, the
// one that began with saving, finishes the document. A saving that was given
// back because nothing finished it in time finishes it still, where no other
// saving began meanwhile. A document saved already is left as it was saved.
func (dao *GeneratedDocumentDAO) FinishSave(ctx context.Context, db *gorm.DB, id, saving, to string, at time.Time) (bool, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND status = ? AND (saved_to = ? OR (saved_at IS NULL AND saved_to = ''))", id, entity.GeneratedDocumentStatusReady, saving).
		Updates(map[string]any{"saved_at": at, "saved_to": to})
	return changed.RowsAffected == 1, changed.Error
}

// ReleaseSave gives back the document whose saving began with saving, and says
// whether it did: the saving did not happen, and the document is one that was
// never saved again. One whose saving finished, or that another began, is left
// as it is.
func (dao *GeneratedDocumentDAO) ReleaseSave(ctx context.Context, db *gorm.DB, id, saving string) (bool, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("id = ? AND saved_to = ?", id, saving).
		Updates(map[string]any{"saved_at": nil, "saved_to": ""})
	return changed.RowsAffected == 1, changed.Error
}

// ReleaseStaleSaves gives back every document whose saving began before
// staleBefore and was not finished: the process that began it may have stopped.
// A saving that finished is not one that began. It returns how many were given
// back.
func (dao *GeneratedDocumentDAO) ReleaseStaleSaves(ctx context.Context, db *gorm.DB, staleBefore time.Time) (int64, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("saved_to LIKE ? AND saved_at < ?", SavingTo+"%", staleBefore).
		Updates(map[string]any{"saved_at": nil, "saved_to": ""})
	return changed.RowsAffected, changed.Error
}

// ListByUser lists a user's documents, newest first, optionally only those of
// one conversation. sessionID may be empty. It also returns how many there are.
func (dao *GeneratedDocumentDAO) ListByUser(ctx context.Context, db *gorm.DB, tenantID, userID, sessionID string, page, pageSize int) ([]*entity.GeneratedDocument, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 30
	}
	query := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).Where("tenant_id = ? AND user_id = ?", tenantID, userID)
	if sessionID != "" {
		query = query.Where("session_id = ?", sessionID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var documents []*entity.GeneratedDocument
	err := query.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&documents).Error
	return documents, total, err
}

// ListVisibleByUser applies source permissions before pagination. Scan only
// scope metadata in bounded batches, then load bodies for the requested page.
// Ordering by ID breaks ties between versions created within one timestamp.
func (dao *GeneratedDocumentDAO) ListVisibleByUser(ctx context.Context, db *gorm.DB, tenantID, userID, sessionID string, page, size int, visible func(context.Context, []*entity.GeneratedDocument) []*entity.GeneratedDocument) ([]*entity.GeneratedDocument, int64, error) {
	if size < 1 || size > 100 {
		size = 30
	}
	page = max(page, 1)
	query := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).Where("tenant_id = ? AND user_id = ?", tenantID, userID)
	if sessionID != "" {
		query = query.Where("session_id = ?", sessionID)
	}
	query = query.Order("created_at DESC, id DESC").Session(&gorm.Session{})
	const batchSize = 100
	var total int64
	var ids []string
	var cursor *entity.GeneratedDocument
	for {
		var batch []*entity.GeneratedDocument
		q := query.Select("id", "tenant_id", "user_id", "created_at", "options").Limit(batchSize)
		if cursor != nil {
			q = q.Where("(created_at < ? OR (created_at = ? AND id < ?))", cursor.CreatedAt, cursor.CreatedAt, cursor.ID)
		}
		if err := q.Find(&batch).Error; err != nil {
			return nil, 0, err
		}
		for _, row := range visible(ctx, batch) {
			if total/int64(size) == int64(page-1) {
				ids = append(ids, row.ID)
			}
			total++
		}
		if len(batch) < batchSize {
			break
		}
		cursor = batch[len(batch)-1]
	}
	if len(ids) == 0 {
		return nil, total, nil
	}
	var rows []*entity.GeneratedDocument
	err := query.Where("id IN ?", ids).Find(&rows).Error
	return rows, total, err
}

// ListChildren returns the documents of a team that were made of one of the
// parents: the revisions and the remakes of each, oldest first.
func (dao *GeneratedDocumentDAO) ListChildren(ctx context.Context, db *gorm.DB, tenantID string, parents []string) ([]*entity.GeneratedDocument, error) {
	var documents []*entity.GeneratedDocument
	if len(parents) == 0 {
		return documents, nil
	}
	err := db.WithContext(ctx).Where("tenant_id = ? AND parent_id IN ?", tenantID, parents).Order("created_at ASC, id ASC").Find(&documents).Error
	return documents, err
}

// FailStalled marks failed every document still pending or running whose
// making was cut off, with why: nothing finishes a generation a stop of the
// service cut off. It returns how many were marked.
func (dao *GeneratedDocumentDAO) FailStalled(ctx context.Context, db *gorm.DB, staleBefore, beatBefore time.Time, why string) (int64, error) {
	changed := db.WithContext(ctx).Model(&entity.GeneratedDocument{}).
		Where("status IN ? AND "+cutOff, []string{entity.GeneratedDocumentStatusPending, entity.GeneratedDocumentStatusRunning}, beatBefore, staleBefore).
		Updates(map[string]any{"status": entity.GeneratedDocumentStatusFailed, "error": why})
	return changed.RowsAffected, changed.Error
}

// ListExpired returns up to limit unsaved documents whose retention is over
// and that were not marked expired yet. A saved document is never returned.
func (dao *GeneratedDocumentDAO) ListExpired(ctx context.Context, db *gorm.DB, now time.Time, limit int) ([]*entity.GeneratedDocument, error) {
	var documents []*entity.GeneratedDocument
	err := db.WithContext(ctx).
		Where("expires_at <= ? AND saved_at IS NULL AND status <> ?", now, entity.GeneratedDocumentStatusExpired).
		Order("expires_at ASC").Limit(limit).Find(&documents).Error
	return documents, err
}

// GeneratedDesignMemoryDAO is the data access object for the design memory.
type GeneratedDesignMemoryDAO struct{}

// NewGeneratedDesignMemoryDAO create the design memory DAO.
func NewGeneratedDesignMemoryDAO() *GeneratedDesignMemoryDAO {
	return &GeneratedDesignMemoryDAO{}
}

// GetForUser returns a user's design memory, or gorm.ErrRecordNotFound.
func (dao *GeneratedDesignMemoryDAO) GetForUser(ctx context.Context, db *gorm.DB, tenantID, userID string) (*entity.GeneratedDesignMemory, error) {
	var memory entity.GeneratedDesignMemory
	if err := db.WithContext(ctx).Where("tenant_id = ? AND user_id = ?", tenantID, userID).Take(&memory).Error; err != nil {
		return nil, err
	}
	return &memory, nil
}

// Save writes a user's design memory, creating it when it does not exist.
func (dao *GeneratedDesignMemoryDAO) Save(ctx context.Context, db *gorm.DB, memory *entity.GeneratedDesignMemory) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing entity.GeneratedDesignMemory
		err := tx.Where("tenant_id = ? AND user_id = ?", memory.TenantID, memory.UserID).Take(&existing).Error
		if err != nil {
			if !IsNotFoundErr(err) {
				return err
			}
			return tx.Create(memory).Error
		}
		return tx.Model(&entity.GeneratedDesignMemory{}).Where("id = ?", existing.ID).Updates(map[string]any{"rejected": memory.Rejected}).Error
	})
}

func TeamDocumentDesign(ctx context.Context, db *gorm.DB, tenantID string) (*entity.TenantDocumentDesign, error) {
	row := &entity.TenantDocumentDesign{}
	err := db.WithContext(ctx).Where("tenant_id = ?", tenantID).Take(row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &entity.TenantDocumentDesign{TenantID: tenantID}, nil
	}
	return row, err
}

func PutTeamDocumentDesign(ctx context.Context, db *gorm.DB, row *entity.TenantDocumentDesign) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"theme", "fonts", "primary_color", "accent_color"}),
	}).Create(row).Error
}

// LatestReadyID locates a candidate only. The store must still check current
// ownership, expiry and source access before reading its design.
func (dao *GeneratedDocumentDAO) LatestReadyID(ctx context.Context, db *gorm.DB, tenantID, userID, sessionID, canvasID string) (string, error) {
	var found entity.GeneratedDocument
	err := db.WithContext(ctx).Select("id").
		Where("tenant_id = ? AND user_id = ? AND session_id = ? AND canvas_id = ? AND status = ?", tenantID, userID, sessionID, canvasID, entity.GeneratedDocumentStatusReady).
		Order("created_at DESC, id DESC").Take(&found).Error
	return found.ID, err
}
