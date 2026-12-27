package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestNoCacheMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(NoCacheMiddleware())
	r.GET("/*path", func(c *gin.Context) { c.Status(http.StatusOK) })

	tests := []struct {
		path string
		want string
	}{
		{"/admin/static/admin.css", "no-cache"},
		{"/admin/manifest.webmanifest", ""},
		{"/admin/entries/search", "no-cache, no-store, must-revalidate"},
		{"/admin/api/entries", "no-cache, no-store, must-revalidate"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if got := w.Header().Get("Cache-Control"); got != tt.want {
				t.Errorf("Cache-Control = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGinSessionMiddlewareWithoutSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinSessionMiddleware(nil))
	unreachable := func(c *gin.Context) { t.Error("handler must not run without a session") }
	r.PUT("/admin/api/entries/body", unreachable)
	r.GET("/admin/entries/edit", unreachable)

	t.Run("API returns 401 as JSON", func(t *testing.T) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/admin/api/entries/body", nil))
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.JSONEq(t, `{"ok":false,"error":"ログインの有効期限が切れています。"}`, w.Body.String())
	})

	t.Run("page redirects to login", func(t *testing.T) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/entries/edit", nil))
		assert.Equal(t, http.StatusFound, w.Code)
		assert.Equal(t, "/admin/login", w.Header().Get("Location"))
	})
}
