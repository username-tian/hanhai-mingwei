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

package handler

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/permission"
	dataset "hanhai-mingwei/internal/service/dataset"
	"hanhai-mingwei/internal/service/datasetartifact"
)

// callArtifactHandler answers one request of the artifact handler as userID in
// their own workspace.
func callArtifactHandler(t *testing.T, userID string, params gin.Params, call func(*gin.Context)) artifactGraphResponse {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("DELETE", "/", nil)
	c, _ := gin.CreateTestContext(w)
	c.Request = req.WithContext(permission.WithIdentity(req.Context(), userID, userID))
	c.Set("user", &entity.User{ID: userID})
	c.Params = params
	call(c)
	var body artifactGraphResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, w.Body.String())
	}
	return body
}

// Changing what a dataset holds (a wiki page, its skills, the structure graph
// of one of its documents) takes more than being allowed to read it. Whoever
// may only read it, or has nothing to do with it, is refused before anything is
// touched; their reading is untouched, and the user of the dataset is let
// through to the service.
func TestDatasetArtifactWritesNeedChangeAccess(t *testing.T) {
	db := setupArtifactGraphDB(t)
	if err := db.AutoMigrate(&entity.Document{}, &entity.ResourceGrant{}, &entity.ResourcePublication{}); err != nil {
		t.Fatalf("migrate documents and sharing: %v", err)
	}
	const (
		kbID  = "33333333333343338333333333333333"
		docID = "doc-1"
	)
	insertArtifactGraphKB(t, db, kbID, "owner-1")
	status := string(entity.StatusValid)
	documentName := "guide.pdf"
	for _, row := range []interface{}{
		&entity.Document{ID: docID, KbID: kbID, UserID: "owner-1", ParserID: string(entity.ParserTypeNaive), ParserConfig: entity.JSONMap{}, CreatedBy: "owner-1", Name: &documentName, Suffix: "pdf", Status: &status},
		&entity.ResourceGrant{ID: "grant-viewer", ResourceKind: string(permission.ResourceKindDataset), ResourceID: kbID, GranteeType: entity.GranteeTypeUser, GranteeID: "viewer-1", Permission: entity.GrantPermissionView, GrantedBy: "owner-1"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	h := &DatasetArtifactHandler{svc: datasetartifact.NewDatasetArtifactService(), datasetSvc: dataset.NewDatasetService()}

	skills := gin.Params{{Key: "dataset_id", Value: kbID}}
	page := gin.Params{{Key: "dataset_id", Value: kbID}, {Key: "page_type", Value: "entity"}, {Key: "slug", Value: "place"}}
	skill := gin.Params{{Key: "dataset_id", Value: kbID}, {Key: "skill_kwd", Value: "skill"}}
	graph := gin.Params{{Key: "dataset_id", Value: kbID}, {Key: "document_id", Value: docID}}

	refused := []struct {
		name   string
		userID string
		params gin.Params
		call   func(*gin.Context)
	}{
		{"a viewer edited a wiki page", "viewer-1", page, h.UpdateArtifact},
		{"a viewer deleted the skills", "viewer-1", skills, h.DeleteSkills},
		{"a viewer deleted a skill", "viewer-1", skill, h.DeleteSkill},
		{"a viewer deleted the graph of a document", "viewer-1", graph, h.DeleteDocumentGraph},
		{"an outsider edited a wiki page", "outsider-1", page, h.UpdateArtifact},
		{"an outsider deleted the skills", "outsider-1", skills, h.DeleteSkills},
		{"an outsider deleted a skill", "outsider-1", skill, h.DeleteSkill},
		{"an outsider deleted the graph of a document", "outsider-1", graph, h.DeleteDocumentGraph},
	}
	for _, attempt := range refused {
		answer := callArtifactHandler(t, attempt.userID, attempt.params, attempt.call)
		if answer.Code != int(common.CodeForbidden) || answer.Message != "Permission denied" {
			t.Fatalf("%s: answer = (%d, %q), want permission denied", attempt.name, answer.Code, answer.Message)
		}
	}

	// Without a document engine the service reports CodeDataError, which is
	// how a request that got past the permission gate shows itself here.
	reached := func(name, userID string, params gin.Params, call func(*gin.Context)) {
		t.Helper()
		answer := callArtifactHandler(t, userID, params, call)
		if answer.Code != int(common.CodeDataError) {
			t.Fatalf("%s: answer = (%d, %q), want the request to reach the service", name, answer.Code, answer.Message)
		}
	}
	reached("a viewer read a wiki page", "viewer-1", page, h.GetArtifact)
	reached("a viewer read the skill tree", "viewer-1", skills, h.GetSkillTree)
	reached("a viewer read the graph of a document", "viewer-1", graph, h.GetDocumentGraph)
	reached("the user of the dataset edited a wiki page", "owner-1", page, h.UpdateArtifact)
	reached("the user of the dataset deleted the graph of a document", "owner-1", graph, h.DeleteDocumentGraph)

	answer := callArtifactHandler(t, "owner-1", gin.Params{{Key: "dataset_id", Value: kbID}, {Key: "document_id", Value: "doc-missing"}}, h.DeleteDocumentGraph)
	if answer.Code != int(common.CodeNotFound) || answer.Message != "Resource not found" {
		t.Fatalf("the graph of a document that is not there: answer = (%d, %q), want resource not found", answer.Code, answer.Message)
	}
}
