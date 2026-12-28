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

package config

import (
	"github.com/spf13/viper"

	"hanhai-mingwei/internal/common"
)

// AuditRecordConfig configures the audit record: the append-only event record
// kept in the column store and archived to object storage.
type AuditRecordConfig struct {
	// ArchiveWindowDays is how long an event stays only in the column store
	// before it is copied to object storage as well. Nothing is ever deleted.
	ArchiveWindowDays int `mapstructure:"archive_window_days"`
	// SpoolDir is where events wait when the message queue is down. Empty
	// selects a directory under the system temporary directory.
	SpoolDir string `mapstructure:"spool_dir"`
}

// ParseAuditRecordConfig reads the `audit` section keys of the audit record.
func (c *Config) ParseAuditRecordConfig(v *viper.Viper) error {
	c.auditRecord.ArchiveWindowDays = 90
	sub := v.Sub("audit")
	if sub == nil {
		return nil
	}
	if sub.IsSet("archive_window_days") {
		days := sub.GetInt("archive_window_days")
		if days < 1 {
			return common.NewCodedError(common.CodeDataError, "audit.archive_window_days must be at least 1")
		}
		c.auditRecord.ArchiveWindowDays = days
	}
	c.auditRecord.SpoolDir = sub.GetString("spool_dir")
	return nil
}

// GetAuditRecordConfig returns the audit record settings.
func (c *Config) GetAuditRecordConfig() AuditRecordConfig {
	return c.auditRecord
}
