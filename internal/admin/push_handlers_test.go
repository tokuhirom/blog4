package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

func TestPushAPI(t *testing.T) {
	release := make(chan error)
	var dryRuns []bool
	r := gin.New()
	setupPushAPI(r.Group("/admin"), &pushJob{push: func(_ context.Context, dryRun bool) (entryrepo.Result, entryfile.Counts, error) {
		dryRuns = append(dryRuns, dryRun)
		err := <-release
		return entryrepo.Result{Commit: "abc", Written: 3, Deleted: 1}, entryfile.Counts{Public: 2, Private: 1}, err
	}})
	send := func(method, body string) (int, PushState) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/admin/api/push-entries", strings.NewReader(body)))
		var state PushState
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &state))
		return w.Code, state
	}
	finished := func() PushState {
		var state PushState
		require.Eventually(t, func() bool {
			_, state = send(http.MethodGet, "")
			return !state.Running
		}, 5*time.Second, time.Millisecond)
		return state
	}

	_, state := send(http.MethodGet, "")
	assert.Equal(t, PushState{}, state)
	code, _ := send(http.MethodPost, "{}")
	assert.Equal(t, http.StatusBadRequest, code, "dry_run must be explicit")

	code, state = send(http.MethodPost, `{"dry_run": true}`)
	assert.Equal(t, http.StatusAccepted, code)
	assert.Equal(t, PushState{Running: true, DryRun: true}, state)
	code, _ = send(http.MethodPost, `{"dry_run": false}`)
	assert.Equal(t, http.StatusConflict, code)
	release <- nil
	assert.Equal(t, PushState{Finished: true, DryRun: true, Commit: "abc", Written: 3, Deleted: 1, Public: 2, Private: 1}, finished())

	code, _ = send(http.MethodPost, `{"dry_run": false}`)
	assert.Equal(t, http.StatusAccepted, code)
	release <- errors.New("GitHub returned 403")
	assert.Equal(t, PushState{Finished: true, Error: "GitHub returned 403"}, finished())
	assert.Equal(t, []bool{true, false}, dryRuns)
}
