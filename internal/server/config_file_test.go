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

package server

import (
	"path/filepath"
	"runtime"
	"testing"
)

// TestTheShippedConfigStartsWithNoDocumentServiceOrRemoteGateway verifies that
// the checked-in conf/service_conf.yaml loads without any environment variable
// set: the document service is not configured and the gateway runs in this
// process. The file is read as written, so an uncommented ${VAR:-default}
// would be taken as the value and refuse to start the server.
func TestTheShippedConfigStartsWithNoDocumentServiceOrRemoteGateway(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate this test")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "conf", "service_conf.yaml")
	t.Setenv("HANHAI_MINGWEI_DOCUMENT_SERVICE_URL", "")
	t.Setenv("HANHAI_MINGWEI_DOCUMENT_SERVICE_TOKEN", "")
	t.Setenv("HANHAI_MINGWEI_GATEWAY_URL", "")
	if err := Init(path); err != nil {
		t.Fatalf("the shipped config failed to load: %v", err)
	}
	if url := globalConfig.GetDocumentServiceConfig().URL; url != "" {
		t.Fatalf("document_service.url = %q with no environment set, want empty", url)
	}
	if url := globalConfig.GetGatewayConfig().URL; url != "" {
		t.Fatalf("gateway.url = %q with no environment set, want empty (in-process gateway)", url)
	}
}
