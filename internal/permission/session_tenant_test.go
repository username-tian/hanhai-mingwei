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

//go:build !ee

package permission

import (
	"context"
	"testing"
)

// A session names the team a request starts in. The models of a resource keep
// belonging to the tenant of that resource: the first tenant a resource names
// is taken and kept for the rest of the request, exactly as it was before a
// session could name a team.
func TestASessionTeamIsWhereARequestStarts(t *testing.T) {
	inTeam := WithSession(context.Background(), "member", "team-a")
	if UserIDFromContext(inTeam) != "member" || TenantIDFromContext(inTeam) != "team-a" {
		t.Fatalf("session = (%q, %q), want member in team-a", UserIDFromContext(inTeam), TenantIDFromContext(inTeam))
	}

	own := WithTenantID(inTeam, "member")
	if TenantIDFromContext(own) != "member" {
		t.Fatalf("tenant of the member's own resource = %q, want member", TenantIDFromContext(own))
	}
	if TenantIDFromContext(WithTenantID(own, "team-b")) != "member" {
		t.Fatal("a later resource moved the request to another tenant")
	}
	if TenantIDFromContext(inTeam) != "team-a" {
		t.Fatal("a resource changed the team of the session itself")
	}

	// A resource of the team keeps the team, and with it the request is bound.
	ofTeam := WithTenantID(inTeam, "team-a")
	if TenantIDFromContext(WithTenantID(ofTeam, "member")) != "team-a" {
		t.Fatal("a later resource moved the request away from the team's resource")
	}

	// The personal workspace and a request without a session are as they were.
	personal := WithSession(context.Background(), "member", "")
	if TenantIDFromContext(WithTenantID(personal, "member")) != "member" {
		t.Fatal("the personal workspace lost its own tenant")
	}
	if TenantIDFromContext(WithTenantID(context.Background(), "member")) != "member" {
		t.Fatal("a request without a session lost its first tenant")
	}

	// An identity given to work is kept as it was.
	given := WithIdentity(inTeam, "member", "team-b")
	if TenantIDFromContext(WithTenantID(given, "member")) != "team-b" {
		t.Fatal("an identity given to work was moved")
	}
}
