package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"hanhai-mingwei/internal/permission"

	"github.com/gin-gonic/gin"
)

func TestAdminModelTenantUsesVerifiedScope(t *testing.T) {
	for _, tc := range []struct {
		name, userID, tenantID string
		allowed                bool
		want                   int
	}{
		{"no authenticated user", "", "team-a", true, http.StatusForbidden},
		{"community login uses own workspace", "alice", "", true, http.StatusNoContent},
		{"regular workspace member", "alice", "team-a", false, http.StatusForbidden},
		{"workspace administrator", "alice", "team-a", true, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set("user_id", tc.userID)
				c.Set("tenant_id", tc.tenantID)
				c.Next()
			})
			wantWorkspace := tc.tenantID
			if wantWorkspace == "" {
				wantWorkspace = tc.userID
			}
			r.GET("/settings", adminModelTenant(func(ctx context.Context, id string) error {
				if id != wantWorkspace || permission.TenantIDFromContext(ctx) != id || permission.UserIDFromContext(ctx) != "alice" {
					t.Fatal("authorization used a tenant or user other than the signed-in identity")
				}
				if !tc.allowed {
					return errors.New("not a workspace administrator")
				}
				return nil
			}), func(c *gin.Context) {
				if permission.TenantIDFromContext(c.Request.Context()) != wantWorkspace {
					t.Fatal("configuration used the untrusted tenant override")
				}
				c.Status(http.StatusNoContent)
			})
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/settings?tenant_id=team-b", nil)
			req.Header.Set("X-Tenant-ID", "team-b")
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d", w.Code, tc.want)
			}
		})
	}
}

func TestAdminModelWriteRejectsStaleWorkspace(t *testing.T) {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", "alice")
		c.Set("tenant_id", "team-a")
		c.Next()
	})
	r.POST("/settings", adminModelTenant(func(context.Context, string) error { return nil }), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	for _, tc := range []struct {
		expected string
		want     int
	}{
		{"", http.StatusConflict},
		{"team-b", http.StatusConflict},
		{"team-a", http.StatusNoContent},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/settings", nil)
		req.Header.Set("X-Expected-Model-Workspace", tc.expected)
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("workspace %q: status = %d, want %d", tc.expected, w.Code, tc.want)
		}
	}
}
