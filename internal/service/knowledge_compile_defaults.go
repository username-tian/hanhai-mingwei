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

package service

// KnowledgeCompileDefaultsService keeps one team's default arrangement for the
// four knowledge-compile pages (工单 K2: 管理员配置一次模板映射). One slot per
// canonical compile kind: a compilation template of THIS team, or an explicit
// off. A kind left unconfigured simply has no automatic arrangement — the
// status API shows what is missing instead of pretending a run happened.
//
// The write path validates every template against the CURRENT team
// (GetTemplate is strictly tenant-scoped, so a file name or another team's id
// is rejected, never silently accepted), bumps the plan revision so scheduled
// jobs keep the plan they were resolved under, re-validates the team's blocked
// jobs, and writes the change as an audit event.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hanhai-mingwei/internal/ingestion/knowledge_compile/templates"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/dao"
	"hanhai-mingwei/internal/engine/types"
	"hanhai-mingwei/internal/entity"
	knowledgecompile "hanhai-mingwei/internal/ingestion/knowledge_compile"
	"hanhai-mingwei/internal/permission"
)

// ErrCompileDefaultsInvalid marks a payload or template problem the caller
// must fix (the handler maps it to HTTP 400).
var ErrCompileWake = errors.New("configuration saved but task recovery is pending")

var ErrCompileDefaultsInvalid = errors.New("knowledge compile defaults are invalid")

// CompileDefaultSlotView is one kind's configured slot as the API returns it.
type CompileDefaultSlotView struct {
	TemplateID   string `json:"template_id,omitempty"`
	TemplateKind string `json:"template_kind,omitempty"`
	Disabled     bool   `json:"disabled,omitempty"`
}

// CompileDefaultsView is the GET response body of one team's arrangement.
type CompileDefaultsView struct {
	Builtins     map[string]string                  `json:"builtins"`
	TenantID     string                             `json:"tenant_id"`
	Defaults     map[string]*CompileDefaultSlotView `json:"defaults"`
	PlanRevision int64                              `json:"plan_revision"`
}

// KnowledgeCompileDefaultsService reads and writes the team defaults.
type KnowledgeCompileDefaultsService struct {
	db *gorm.DB
}

// NewKnowledgeCompileDefaultsService creates the service. A nil db selects the
// metadata database.
func NewKnowledgeCompileDefaultsService(db *gorm.DB) *KnowledgeCompileDefaultsService {
	if db == nil {
		db = dao.DB
	}
	return &KnowledgeCompileDefaultsService{db: db}
}

// Get returns the team's effective arrangement including initial defaults. A stored payload that no longer parses surfaces the error:
// the administrator must see why nothing is arranged.
func (s *KnowledgeCompileDefaultsService) Get(ctx context.Context, tenantID string) (*CompileDefaultsView, error) {
	view := &CompileDefaultsView{
		TenantID: tenantID,
		Defaults: map[string]*CompileDefaultSlotView{},
	}
	view.Builtins = map[string]string{}
	for _, kind := range entity.CompileKinds {
		view.Builtins[kind] = templates.ID(tenantID, kind)
	}
	record, err := dao.NewTenantKnowledgeCompileDefaultDAO().Effective(ctx, s.db, tenantID)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return view, nil
	}
	view.PlanRevision = record.PlanRevision
	slots, err := entity.ParseCompileDefaultsPayload(record.Defaults)
	if err != nil {
		return nil, err
	}
	for _, kind := range entity.CompileKinds {
		slot, has := slots[kind]
		if !has {
			continue
		}
		item := &CompileDefaultSlotView{Disabled: slot.Disabled}
		if !slot.Disabled {
			item.TemplateID = slot.TemplateID
			if template, terr := dao.NewCompilationTemplateDAO().GetTemplate(ctx, s.db, tenantID, slot.TemplateID); terr == nil && template != nil {
				item.TemplateKind = template.Kind
			}
		}
		view.Defaults[kind] = item
	}
	return view, nil
}

// Set replaces the team's arrangement. Only the team owner may (same rule as
// the module matrix). Every named template must resolve in this team and
// compile the kind it is configured for.
func (s *KnowledgeCompileDefaultsService) Set(ctx context.Context, tenantID string, slots map[string]json.RawMessage) error {
	if len(slots) == 0 {
		return fmt.Errorf("%w: defaults payload is empty", ErrCompileDefaultsInvalid)
	}
	encoded, err := json.Marshal(slots)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCompileDefaultsInvalid, err)
	}
	parsed, err := entity.ParseCompileDefaultsPayload(string(encoded))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCompileDefaultsInvalid, err)
	}
	// Resolve every configured template in the CURRENT team before saving.
	// This is where a template id stops being trusted text and becomes a
	// checked reference: another team's template (or a file name) does not
	// resolve here and the save is rejected.
	for _, kind := range entity.CompileKinds {
		slot, has := parsed[kind]
		if !has || slot.Disabled {
			continue
		}
		template, terr := dao.NewCompilationTemplateDAO().GetTemplate(ctx, s.db, tenantID, slot.TemplateID)
		if terr != nil {
			return fmt.Errorf("%w: kind %s: template %s is not available in this team", ErrCompileDefaultsInvalid, kind, slot.TemplateID)
		}
		templateKind := template.Kind
		if configured, ok := template.Config["kind"].(string); ok && configured != "" {
			templateKind = configured
		}
		if types.CanonicalCompilationKind(templateKind) != kind {
			return fmt.Errorf("%w: kind %s: template %s compiles %q", ErrCompileDefaultsInvalid, kind, template.ID, templateKind)
		}
	}
	if err := permission.NewDatabaseChecker(s.db).CheckTenant(ctx, tenantID, permission.TenantOwner); err != nil {
		return err
	}
	before, _ := s.Get(ctx, tenantID)
	// 工单 F03 问题一: 相同配置不升版（done 任务不因重复保存失效）；
	// 无论配置是否变化，都重新校验被阻塞的项——修复缺失模板即解锁条件。
	_, _, err = dao.NewTenantKnowledgeCompileDefaultDAO().Save(ctx, s.db, tenantID, string(encoded))
	if err != nil {
		return err
	}
	after, _ := s.Get(ctx, tenantID)
	recordDefaultsChange(ctx, tenantID, before, after)

	// 重新校验被阻塞的项: an admin fixing the configuration is exactly the
	// unblock condition a blocked job waits for. Re-queue the team's blocked
	// jobs and wake their datasets; transiently failed jobs keep their
	// backoff — only blocked ones were waiting for this. A follow-up failure
	// never fails the save (defaults are persisted; the next save or the
	// backfill API can repeat the requeue).
	if _, err := requeueAndWakeBlocked(ctx, s.db, tenantID); err != nil {
		return ErrCompileWake
	}
	return nil
}

// requeueAndWakeBlocked re-queues the team's blocked planned jobs and wakes
// each affected dataset/document so a waiting consumer picks them up. Returns
// the number of re-queued jobs.
func requeueAndWakeBlocked(ctx context.Context, db *gorm.DB, tenantID string) (int, error) {
	var rows []entity.KnowledgeCompileJob
	if err := db.WithContext(ctx).
		Where("tenant_id = ? AND state = ?", tenantID, entity.CompileJobBlocked).
		Find(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	defaults, err := NewKnowledgeCompileDefaultsService(db).Get(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	type pendingKey struct{ dataset, doc string }
	wakes := map[pendingKey][]string{}
	count := 0
	for _, old := range rows {
		slot := defaults.Defaults[old.Kind]
		if slot == nil || slot.Disabled || slot.TemplateID == "" || slot.TemplateKind == "" || old.PlanRevision > defaults.PlanRevision {
			continue
		}
		var doc entity.Document
		err := db.WithContext(ctx).Where("id = ? AND kb_id = ? AND status = ? AND chunk_num > 0", old.DocumentID, old.DatasetID, string(entity.StatusValid)).Take(&doc).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return count, err
		}
		if entity.CompileSourceRevision(&doc) != old.SourceRevision {
			continue
		}
		next := entity.KnowledgeCompileJob{TenantID: tenantID, DatasetID: old.DatasetID, DocumentID: old.DocumentID, Kind: old.Kind, TemplateID: slot.TemplateID, SourceRevision: old.SourceRevision, PlanRevision: defaults.PlanRevision}
		if old.PlanRevision == defaults.PlanRevision {
			update := db.WithContext(ctx).Model(&entity.KnowledgeCompileJob{}).Where("id = ? AND tenant_id = ? AND state = ?", old.ID, tenantID, entity.CompileJobBlocked).Updates(map[string]any{"state": entity.CompileJobPending, "template_id": slot.TemplateID, "attempt": 0, "lease_owner": "", "lease_until": nil, "last_error_code": "", "last_error_msg": "", "next_retry_at": nil})
			if update.Error != nil {
				return count, update.Error
			}
			if update.RowsAffected == 0 {
				continue
			}
		} else {
			queued, err := dao.NewKnowledgeCompileJobDAO().SchedulePending(ctx, db, []entity.KnowledgeCompileJob{next})
			if err != nil {
				return count, err
			}
			if len(queued) == 0 {
				continue
			}
		}
		key := pendingKey{old.DatasetID, old.DocumentID}
		if variant, err := compileKindToVariant(old.Kind); err == nil {
			wakes[key] = append(wakes[key], variant)
			count++
		}
	}
	var wakeErr error
	for key, variants := range wakes {
		if err := knowledgecompile.PublishCompleted(ctx, tenantID, key.dataset, key.doc, variants, nil); err != nil {
			wakeErr = err
			continue
		}
	}
	return count, wakeErr
}

// compileKindToVariant maps a canonical compile kind onto the compiler's
// execution variant (the same mapping the plan resolver and the planned
// executor use).
func compileKindToVariant(kind string) (string, error) {
	switch kind {
	case entity.CompileKindWiki:
		return "wiki", nil
	case entity.CompileKindTree:
		return "tree", nil
	case entity.CompileKindPageIndex, entity.CompileKindGraph:
		return "structure", nil
	case entity.CompileKindMindMap:
		return "mindmap", nil
	}
	return "", fmt.Errorf("knowledge compile: unknown kind %q", kind)
}

// recordDefaultsChange writes the arrangement change as an audit event with
// the before and after views.
func recordDefaultsChange(ctx context.Context, tenantID string, before, after *CompileDefaultsView) {
	audit.Record(audit.Event{
		Category:     audit.CategoryAuthorization,
		Operation:    "knowledge_compile_defaults.set",
		UserID:       permission.UserIDFromContext(ctx),
		TenantID:     tenantID,
		ResourceKind: "tenant",
		ResourceID:   tenantID,
		Detail:       audit.DetailOf(map[string]any{"before": before, "after": after}),
	})
}
