package router_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal"
	"github.com/tokuhirom/blog4/internal/testutil"
)

const webhookSecret = "webhook-secret"

func sendWebhook(app http.Handler, event, secret string) int {
	body := `{"ref":"refs/heads/main"}`
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w.Code
}

func TestGitHubWebhook(t *testing.T) {
	app, db := testutil.NewApp(t, func(cfg *internal.Config) { cfg.EntriesGitHubWebhookSecret = webhookSecret })
	go db.Store.Run(t.Context())

	entryStatus := func() int {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/entry/pushed", nil))
		return w.Code
	}
	db.Repo.Push("entries/pushed.md", "---\ntitle: Pushed\nvisibility: public\npublished_at: 2026-12-30T12:00:00+09:00\n---\n\nHello\n")

	assert.Equal(t, http.StatusUnauthorized, sendWebhook(app, "push", "wrong"))
	assert.Equal(t, http.StatusNoContent, sendWebhook(app, "ping", webhookSecret))
	unsigned := httptest.NewRecorder()
	app.ServeHTTP(unsigned, httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader("{}")))
	assert.Equal(t, http.StatusUnauthorized, unsigned.Code)
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, http.StatusNotFound, entryStatus(), "only a signed push starts a sync")

	require.Equal(t, http.StatusNoContent, sendWebhook(app, "push", webhookSecret))
	require.Eventually(t, func() bool { return entryStatus() == http.StatusOK }, 3*time.Second, 20*time.Millisecond)
}

func TestGitHubWebhookIsOffWithoutSecret(t *testing.T) {
	app, _ := testutil.NewApp(t, nil)
	assert.Equal(t, http.StatusNotFound, sendWebhook(app, "push", ""))
}
