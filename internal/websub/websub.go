// Package websub はフィードの更新を WebSub (旧 PubSubHubbub) の hub に通知する。
package websub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const requestTimeout = 10 * time.Second

// Notifier は hub にフィードの更新を通知する
type Notifier struct {
	client  *http.Client
	hubURLs []string
	feedURL string
}

// NewNotifier creates a new Notifier. hubURLs が空なら何も通知しない。
func NewNotifier(hubURLs []string, feedURL string) *Notifier {
	return &Notifier{
		client:  &http.Client{Timeout: requestTimeout},
		hubURLs: hubURLs,
		feedURL: feedURL,
	}
}

// Notify はすべての hub に通知する。失敗した hub があっても残りには通知する。
func (n *Notifier) Notify(ctx context.Context) error {
	var errs []error
	for _, hubURL := range n.hubURLs {
		if err := n.notifyHub(ctx, hubURL); err != nil {
			errs = append(errs, err)
			continue
		}
		slog.Info("notified WebSub hub", slog.String("hub_url", hubURL), slog.String("feed_url", n.feedURL))
	}
	return errors.Join(errs...)
}

func (n *Notifier) notifyHub(ctx context.Context, hubURL string) error {
	form := url.Values{"hub.mode": {"publish"}, "hub.url": {n.feedURL}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hubURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("failed to create request for hub %s: %w", hubURL, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to post to hub %s: %w", hubURL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("hub %s returned %s: %s", hubURL, resp.Status, body)
	}
	return nil
}
