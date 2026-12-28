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

package entity

import "time"

// AuditChain is the single row that holds the end of the audit hash chain:
// the number of the last event written and its hash. A writer takes the next
// numbers and the previous hash from it inside one transaction, so events from
// several processes still form one chain.
type AuditChain struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement:false" json:"id"`
	LastSeq  uint64 `gorm:"column:last_seq;not null;default:0" json:"last_seq"`
	LastHash string `gorm:"column:last_hash;size:64;not null;default:''" json:"last_hash"`
	BaseModel
}

// TableName specify table name
func (AuditChain) TableName() string {
	return "audit_chain"
}

// AuditEventSeq records the chain number given to each event. It makes
// numbering exact once: an event delivered twice by the queue keeps the number
// it was first given. Like every audit table it is only ever appended to.
type AuditEventSeq struct {
	EventID string `gorm:"column:event_id;size:36;not null;primaryKey" json:"event_id"`
	Seq     uint64 `gorm:"column:seq;not null;uniqueIndex:idx_audit_event_seq" json:"seq"`
	BaseModel
}

// TableName specify table name
func (AuditEventSeq) TableName() string {
	return "audit_event_seq"
}

// AuditArchive is one month of events copied to object storage. The copy is
// the long-term record; the column store is the fast query layer.
type AuditArchive struct {
	Month      string    `gorm:"column:month;size:7;not null;primaryKey" json:"month"`
	ObjectKey  string    `gorm:"column:object_key;size:512;not null" json:"object_key"`
	FirstSeq   uint64    `gorm:"column:first_seq;not null" json:"first_seq"`
	LastSeq    uint64    `gorm:"column:last_seq;not null" json:"last_seq"`
	EventCount uint64    `gorm:"column:event_count;not null" json:"event_count"`
	ContentSHA string    `gorm:"column:content_sha256;size:64;not null" json:"content_sha256"`
	LastHash   string    `gorm:"column:last_hash;size:64;not null" json:"last_hash"`
	ArchivedAt time.Time `gorm:"column:archived_at;not null" json:"archived_at"`
	BaseModel
}

// TableName specify table name
func (AuditArchive) TableName() string {
	return "audit_archive"
}
