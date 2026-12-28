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
//

package config

import "hanhai-mingwei/internal/common"

type Config struct {
	serverNames             map[string]string
	general                 GeneralConfig
	generalStorageEngineSet bool
	database                DatabaseConfig
	docEngine               DocEngineConfig
	storageEngine           StorageConfig
	cacheEngine             CacheEngineConfig
	queueEngine             QueueEngineConfig
	analyticEngine          AnalyticEngineConfig
	oTel                    OpenTelemetryConfig

	admin     AdminConfig
	apiServer APIServerConfig
	syncer    SyncerConfig
	ingestor  IngestorConfig
	deepdoc   DeepDocConfig
	gateway   GatewayConfig

	log  LogConfig
	smtp common.SMTPConfig

	// From environments
	environments Environments

	// For EE
	defaultModels DefaultModelsConfig
	billing       BillingConfig
	oAuth         OAuthConfig
	audit         AuditConfig
	auditRecord   AuditRecordConfig
	ingestLog     IngestLogConfig
	// documentService is where documents are laid out and rendered, and
	// generatedDocument what this process keeps of the result.
	documentService  DocumentServiceConfig
	generatedDocument GeneratedDocumentConfig
}

func (c *Config) InitDefaults() {
	c.serverNames["admin"] = "hanhai-mingwei-admin"
	c.serverNames["api"] = "hanhai-mingwei-api"
	c.serverNames["ingestor"] = "hanhai-mingwei-ingestor"
	c.serverNames["syncer"] = "hanhai-mingwei-syncer"
	c.serverNames["chatter"] = "hanhai-mingwei-chatter"
	c.serverNames["deepdoc"] = "hanhai-mingwei-deepdoc"
	c.serverNames["gateway"] = "hanhai-mingwei-gateway"
}
