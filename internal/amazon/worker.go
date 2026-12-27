package amazon

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

const (
	pollInterval    = time.Minute
	maxBackoff      = time.Hour
	notFoundBackoff = 24 * time.Hour
	// A new account may send one request per second.
	requestInterval = 2 * time.Second
)

// Store defines the database operations needed by Worker.
type Store interface {
	ListPublicEntryBodiesWithAsin(ctx context.Context) ([]string, error)
	ListCachedAsins(ctx context.Context) ([]string, error)
	InsertAmazonProductDetail(ctx context.Context, arg admindb.InsertAmazonProductDetailParams) (int64, error)
}

// ProductFetcher fetches products by ASIN.
type ProductFetcher interface {
	GetItems(ctx context.Context, asins []string) ([]Product, error)
}

// Worker fills amazon_cache for the product links in public entries.
//
// It looks for missing products by itself instead of being called when an entry
// is saved. That way it also covers links added after publishing, entries
// written while the API was unavailable, and requests that failed.
type Worker struct {
	store           Store
	fetcher         ProductFetcher
	requestInterval time.Duration
	// retryAt keeps ASINs that Amazon did not return from being requested every time.
	retryAt map[string]time.Time
}

// NewWorker creates a new Worker.
func NewWorker(store Store, fetcher ProductFetcher) *Worker {
	return &Worker{
		store:           store,
		fetcher:         fetcher,
		requestInterval: requestInterval,
		retryAt:         map[string]time.Time{},
	}
}

// Run fetches missing products until ctx is done.
func (w *Worker) Run(ctx context.Context) {
	wait := pollInterval
	for {
		if err := w.FetchMissing(ctx); err != nil {
			wait = min(wait*2, maxBackoff)
			slog.Error("failed to fetch Amazon products", slog.Any("error", err), slog.Duration("retry_after", wait))
		} else {
			wait = pollInterval
		}
		if !sleep(ctx, wait) {
			return
		}
	}
}

// FetchMissing fetches and stores the products that are not cached yet.
func (w *Worker) FetchMissing(ctx context.Context) error {
	bodies, err := w.store.ListPublicEntryBodiesWithAsin(ctx)
	if err != nil {
		return fmt.Errorf("failed to list entries with ASIN: %w", err)
	}
	cached, err := w.store.ListCachedAsins(ctx)
	if err != nil {
		return fmt.Errorf("failed to list cached ASINs: %w", err)
	}

	now := time.Now()
	missing := slices.DeleteFunc(ExtractASINs(bodies...), func(asin string) bool {
		return slices.Contains(cached, asin) || now.Before(w.retryAt[asin])
	})

	first := true
	for batch := range slices.Chunk(missing, MaxItemsPerRequest) {
		if !first && !sleep(ctx, w.requestInterval) {
			return ctx.Err()
		}
		first = false
		if err := w.fetchBatch(ctx, batch); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) fetchBatch(ctx context.Context, asins []string) error {
	products, err := w.fetcher.GetItems(ctx, asins)
	if err != nil {
		return fmt.Errorf("failed to fetch products: %w", err)
	}

	fetched := map[string]bool{}
	for _, p := range products {
		if p.Title == "" || p.Link == "" || !slices.Contains(asins, p.ASIN) {
			continue
		}
		if _, err := w.store.InsertAmazonProductDetail(ctx, admindb.InsertAmazonProductDetailParams{
			Asin:           p.ASIN,
			Title:          sql.NullString{String: p.Title, Valid: true},
			ImageMediumUrl: sql.NullString{String: p.ImageMediumURL, Valid: p.ImageMediumURL != ""},
			Link:           p.Link,
		}); err != nil {
			return fmt.Errorf("failed to store product %s: %w", p.ASIN, err)
		}
		fetched[p.ASIN] = true
		slog.Info("cached Amazon product", slog.String("asin", p.ASIN), slog.String("title", p.Title))
	}
	for _, asin := range asins {
		if !fetched[asin] {
			slog.Warn("Amazon product is not available", slog.String("asin", asin))
			w.retryAt[asin] = time.Now().Add(notFoundBackoff)
		}
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
