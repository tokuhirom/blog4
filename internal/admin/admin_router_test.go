package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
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
