package websub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNotifier_Notify(t *testing.T) {
	const feedURL = "https://blog.example.com/feed"

	calls := 0
	okHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if got := r.PostFormValue("hub.mode"); got != "publish" {
			t.Errorf("hub.mode = %q, want publish", got)
		}
		if got := r.PostFormValue("hub.url"); got != feedURL {
			t.Errorf("hub.url = %q, want %q", got, feedURL)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer okHub.Close()

	brokenHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad topic", http.StatusBadRequest)
	}))
	defer brokenHub.Close()

	t.Run("success", func(t *testing.T) {
		calls = 0
		if err := NewNotifier([]string{okHub.URL}, feedURL).Notify(context.Background()); err != nil {
			t.Fatalf("Notify() error = %v", err)
		}
		if calls != 1 {
			t.Errorf("hub was called %d times, want 1", calls)
		}
	})

	t.Run("a broken hub does not stop the others", func(t *testing.T) {
		calls = 0
		err := NewNotifier([]string{brokenHub.URL, okHub.URL}, feedURL).Notify(context.Background())
		if err == nil || !strings.Contains(err.Error(), "bad topic") {
			t.Errorf("Notify() error = %v, want it to contain the hub's message", err)
		}
		if calls != 1 {
			t.Errorf("working hub was called %d times, want 1", calls)
		}
	})

	t.Run("no hubs", func(t *testing.T) {
		if err := NewNotifier(nil, feedURL).Notify(context.Background()); err != nil {
			t.Errorf("Notify() error = %v", err)
		}
	})
}
