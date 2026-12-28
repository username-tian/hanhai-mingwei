//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.

package entity

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Canonical knowledge-compile kinds a planned (post-parse) job can target.
// They mirror engine/types.CanonicalCompilationKind so the consumer can match
// job rows against persisted compile_kwd values directly. The four UI pages
// map onto them as: 知识专题=wiki, 文档目录=tree+page_index, 关系图谱=graph,
// 思维导图=mind_map.
const (
	CompileKindWiki      = "wiki"
	CompileKindTree      = "tree"
	CompileKindPageIndex = "page_index"
	CompileKindGraph     = "graph"
	CompileKindMindMap   = "mind_map"
)

// CompileKinds lists the canonical kinds in stable display order.
var CompileKinds = []string{CompileKindWiki, CompileKindTree, CompileKindPageIndex, CompileKindGraph, CompileKindMindMap}

// ValidCompileKind reports whether kind is one of the canonical job kinds.
func ValidCompileKind(kind string) bool {
	for _, k := range CompileKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// Job lifecycle states for planned document-level compilation. done with
// result_count=0 means "compiled and genuinely empty" — the distinction that
// keeps the consumer from re-running an empty result forever, and the status
// API from reading "no rows" as "never ran".
const (
	CompileJobPending   = "pending"   // scheduled, not picked up yet
	CompileJobRunning   = "running"   // a worker holds the lease
	CompileJobDone      = "done"      // products written (result_count may be 0)
	CompileJobFailed    = "failed"    // retriable failure; next_retry_at set
	CompileJobBlocked   = "blocked"   // missing config/permission/format; no auto retry
	CompileJobCancelled = "cancelled" // document deleted/disabled before execution
)

// KnowledgeCompileJob is the durable execution record for one planned
// document-level compile. The MySQL backlog queue stays the transport; this row
// is what makes execution idempotent: the unique key
// (tenant, dataset, document, source_revision, kind, plan_revision) collapses
// double clicks, redeliveries and restarts into one billable run, and
// state=done pins "this source revision was compiled" even when the compile
// produced zero rows.
type KnowledgeCompileJob struct {
	ID         string `gorm:"column:id;primaryKey;size:32" json:"id"`
	TenantID   string `gorm:"column:tenant_id;size:32;not null;uniqueIndex:uniq_compile_job,priority:1" json:"tenant_id"`
	DatasetID  string `gorm:"column:dataset_id;size:32;not null;uniqueIndex:uniq_compile_job,priority:2" json:"dataset_id"`
	DocumentID string `gorm:"column:document_id;size:32;not null;uniqueIndex:uniq_compile_job,priority:3" json:"document_id"`
	// SourceRevision pins the parsed source this job compiles: the document's
	// content hash (CE builds keep no dataset-version history, so a hash is
	// the revision that survives everywhere). Same content re-parsed keeps the
	// revision — its done jobs are never re-billed; changed content takes a
	// new hash and new jobs.
	SourceRevision string `gorm:"column:source_revision;size:64;not null;default:'';uniqueIndex:uniq_compile_job,priority:4" json:"source_revision"`
	Kind           string `gorm:"column:kind;size:32;not null;uniqueIndex:uniq_compile_job,priority:5" json:"kind"`
	// PlanRevision pins the team-defaults revision the template was resolved
	// under, so an admin change invalidates superseded plans without touching
	// jobs already done for an older revision.
	PlanRevision int64 `gorm:"column:plan_revision;not null;default:1;uniqueIndex:uniq_compile_job,priority:6" json:"plan_revision"`
	// TemplateID is the compilation template resolved at publish time (this
	// team's, never another team's). Empty only for blocked jobs whose
	// configuration was missing.
	TemplateID string `gorm:"column:template_id;size:32;not null;default:''" json:"template_id"`
	State      string `gorm:"column:state;size:16;not null;default:'pending';index" json:"state"`
	Attempt    int    `gorm:"column:attempt;not null;default:0" json:"attempt"`
	// NextRetryAt gates failed jobs: due jobs may be re-enqueued, future ones
	// wait (30s / 2min / 10min backoff).
	NextRetryAt *time.Time `gorm:"column:next_retry_at;default:null" json:"next_retry_at"`
	// LeaseOwner/LeaseUntil implement the execution lease: an expired lease can
	// be retaken, and an executor whose lease expired may not submit results.
	LeaseOwner string     `gorm:"column:lease_owner;size:64;not null;default:''" json:"lease_owner"`
	LeaseUntil *time.Time `gorm:"column:lease_until;default:null" json:"lease_until"`
	// LastErrorCode is a stable machine-readable classification
	// (missing_template, llm_unavailable, storage_error, ...); LastErrorMsg is
	// the human-readable complement. Neither is ever an upstream error dump.
	LastErrorCode string `gorm:"column:last_error_code;size:64;not null;default:''" json:"last_error_code"`
	LastErrorMsg  string `gorm:"column:last_error_msg;type:text;not null" json:"last_error_msg"`
	// ResultRevision records the source revision the persisted products
	// correspond to (the same content hash as SourceRevision — CE builds keep
	// no dataset-version history); ResultCount counts the doc-level rows
	// persisted (0 = genuinely empty result). MergedAt is set only after the
	// dataset-level merge that consumed the products succeeded.
	ResultRevision string     `gorm:"column:result_revision;size:64;not null;default:''" json:"result_revision"`
	ResultCount    int        `gorm:"column:result_count;not null;default:0" json:"result_count"`
	MergedAt       *time.Time `gorm:"column:merged_at;default:null" json:"merged_at"`
	BaseModel
}

// TableName pins the job table name.
func (KnowledgeCompileJob) TableName() string { return "knowledge_compile_jobs" }

// TenantKnowledgeCompileDefault is one team's default arrangement for the four
// knowledge-compile pages (per kind: a compilation template id in THIS team, or
// an explicit off marker). PlanRevision increments on every save so scheduled
// jobs can pin the plan they were resolved under. Modeled on
// TenantModuleAccess: one row per team, JSON payload, owner-only write.
type TenantKnowledgeCompileDefault struct {
	TenantID string `gorm:"column:tenant_id;size:32;primaryKey" json:"tenant_id"`
	// Defaults JSON: {"wiki":"<template_id>"|{"disabled":true}, ...}; a kind
	// absent from the object inherits nothing (no plan for it).
	Defaults string `gorm:"column:defaults;type:text;not null" json:"defaults"`
	// PlanRevision bumps on every accepted save; jobs resolved under an older
	// revision keep executing (their template stays valid) but new work resolves
	// under the newest one.
	PlanRevision int64 `gorm:"column:plan_revision;not null;default:1" json:"plan_revision"`
	BaseModel
}

// TableName pins the team defaults table name.
func (TenantKnowledgeCompileDefault) TableName() string {
	return "tenant_knowledge_compile_defaults"
}

// CompileDefaultSlot is one kind's entry in a team's defaults payload: either
// an explicit off, or the id of a compilation template in the same team.
type CompileDefaultSlot struct {
	TemplateID string `json:"template_id"`
	Disabled   bool   `json:"disabled"`
}

// ParseCompileDefaultsPayload decodes and validates the shape of a team's
// defaults payload (a JSON object keyed by canonical compile kind). Unknown
// JSON keys are rejected so a typo can never silently arrange nothing; a kind
// whose value is neither a template id nor a disabled marker fails the parse.
// Shared by the team-settings API (write path) and the plan resolver (read
// path) so both sides accept exactly the same payload.
func ParseCompileDefaultsPayload(raw string) (map[string]CompileDefaultSlot, error) {
	out := map[string]CompileDefaultSlot{}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out, nil
	}
	var slots map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &slots); err != nil {
		return nil, fmt.Errorf("knowledge compile defaults: %w", err)
	}
	for kind, rawSlot := range slots {
		if !ValidCompileKind(kind) {
			return nil, fmt.Errorf("knowledge compile defaults: unknown kind %q", kind)
		}
		var slot CompileDefaultSlot
		if err := json.Unmarshal(rawSlot, &slot); err != nil {
			return nil, fmt.Errorf("knowledge compile defaults: kind %q: %w", kind, err)
		}
		if !slot.Disabled && strings.TrimSpace(slot.TemplateID) == "" {
			return nil, fmt.Errorf("knowledge compile defaults: kind %q needs template_id or disabled", kind)
		}
		out[kind] = slot
	}
	return out, nil
}

// CompileSourceRevision identifies the parsed input for a planned compilation.
func CompileSourceRevision(doc *Document) string {
	if doc == nil {
		return ""
	}
	if doc.ContentHash != nil {
		h := strings.ToLower(strings.TrimSpace(*doc.ContentHash))
		if len(h) > 13 {
			h = h[:13]
		}
		if h != "" {
			return h
		}
	}
	if doc.TokenNum > 0 || doc.ChunkNum > 0 {
		return fmt.Sprintf("n%d-c%d", doc.TokenNum, doc.ChunkNum)
	}
	return ""
}
