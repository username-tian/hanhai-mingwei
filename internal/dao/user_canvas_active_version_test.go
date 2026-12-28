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

package dao

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/entity"
)

// A server started on a database from before user_canvas.active_version_id
// adds the column itself, keeps what is stored, and adds nothing once the
// column is there.
func TestEnsureUserCanvasActiveVersionColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.Exec("CREATE TABLE user_canvas (id varchar(32) PRIMARY KEY, user_id varchar(255) NOT NULL, title varchar(255))").Error; err != nil {
		t.Fatalf("create the canvas table as it was: %v", err)
	}
	if err := db.Exec("INSERT INTO user_canvas (id, user_id, title) VALUES ('canvas-1', 'user-1', 'Mine')").Error; err != nil {
		t.Fatalf("create a canvas as it was: %v", err)
	}
	ctx := context.Background()

	for run := 1; run <= 2; run++ {
		if err := ensureUserCanvasActiveVersionColumn(ctx, db); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}
	if !db.Migrator().HasColumn(&entity.UserCanvas{}, "ActiveVersionID") {
		t.Fatal("user_canvas.active_version_id was not added")
	}

	var stored struct {
		ID              string
		UserID          string
		Title           string
		ActiveVersionID *string
	}
	if err := db.WithContext(ctx).Raw("SELECT id, user_id, title, active_version_id FROM user_canvas WHERE id = ?", "canvas-1").Scan(&stored).Error; err != nil {
		t.Fatalf("read the canvas once the column was added: %v", err)
	}
	if stored.ID != "canvas-1" || stored.UserID != "user-1" || stored.Title != "Mine" {
		t.Fatalf("the stored canvas changed: %+v", stored)
	}
	if stored.ActiveVersionID != nil {
		t.Fatalf("a canvas from before the column has active version %q, want none", *stored.ActiveVersionID)
	}

	// Where there is no canvas table yet there is nothing to add.
	fresh, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open an empty database: %v", err)
	}
	if err := ensureUserCanvasActiveVersionColumn(ctx, fresh); err != nil {
		t.Fatalf("ensure the column without the table: %v", err)
	}
	if fresh.Migrator().HasTable(&entity.UserCanvas{}) {
		t.Fatal("ensuring the column created the canvas table")
	}
}
