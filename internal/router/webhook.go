package router

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// maxWebhookBody is the largest payload GitHub sends.
const maxWebhookBody = 25 << 20

// githubWebhook calls onPush when GitHub reports a push to the entry repository. It ignores the
// payload: onPush makes the server read the repository itself. onPush must not block, because
// GitHub gives up after 10 seconds.
func githubWebhook(secret string, onPush func()) gin.HandlerFunc {
	return func(c *gin.Context) {
		signature, ok := strings.CutPrefix(c.GetHeader("X-Hub-Signature-256"), "sha256=")
		want, err := hex.DecodeString(signature)
		if !ok || err != nil {
			c.String(http.StatusUnauthorized, "invalid signature")
			return
		}
		// Hash the body as it arrives: anyone can send one, so it is not kept in memory
		mac := hmac.New(sha256.New, []byte(secret))
		if _, err := io.Copy(mac, http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBody)); err != nil {
			c.String(http.StatusBadRequest, "failed to read body")
			return
		}
		if !hmac.Equal(mac.Sum(nil), want) {
			slog.Warn("rejected a GitHub webhook with a wrong signature")
			c.String(http.StatusUnauthorized, "invalid signature")
			return
		}
		if c.GetHeader("X-GitHub-Event") == "push" {
			onPush()
		}
		c.Status(http.StatusNoContent)
	}
}
