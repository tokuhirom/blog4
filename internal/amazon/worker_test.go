package amazon

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tokuhirom/blog4/db/admin/admindb"
)

type fakeStore struct {
	bodies   []string
	cached   []string
	inserted []admindb.InsertAmazonProductDetailParams
}

func (s *fakeStore) ListPublicEntryBodiesWithAsin(context.Context) ([]string, error) {
	return s.bodies, nil
}

func (s *fakeStore) ListCachedAsins(context.Context) ([]string, error) {
	return s.cached, nil
}

func (s *fakeStore) InsertAmazonProductDetail(_ context.Context, arg admindb.InsertAmazonProductDetailParams) (int64, error) {
	s.inserted = append(s.inserted, arg)
	s.cached = append(s.cached, arg.Asin)
	return 1, nil
}

type fakeFetcher struct {
	requests [][]string
	missing  string
	err      error
}

func (f *fakeFetcher) GetItems(_ context.Context, asins []string) ([]Product, error) {
	f.requests = append(f.requests, asins)
	if f.err != nil {
		return nil, f.err
	}
	var products []Product
	for _, asin := range asins {
		if asin != f.missing {
			products = append(products, Product{ASIN: asin, Title: "title " + asin, Link: ProductURL(asin)})
		}
	}
	return products, nil
}

func newTestWorker(store Store, fetcher ProductFetcher) *Worker {
	w := NewWorker(store, fetcher)
	w.requestInterval = 0
	return w
}

func TestWorker_FetchMissing(t *testing.T) {
	store := &fakeStore{
		bodies: []string{
			"[asin:B000000001:detail] [asin:B000000002:detail]",
			"[asin:B000000002:detail] [asin:B000000003:detail] [asin:short:detail]",
		},
		cached: []string{"B000000001"},
	}
	fetcher := &fakeFetcher{missing: "B000000003"}
	w := newTestWorker(store, fetcher)

	require.NoError(t, w.FetchMissing(context.Background()))
	assert.Equal(t, [][]string{{"B000000002", "B000000003"}}, fetcher.requests)
	require.Len(t, store.inserted, 1)
	assert.Equal(t, "B000000002", store.inserted[0].Asin)
	assert.Equal(t, "title B000000002", store.inserted[0].Title.String)
	assert.False(t, store.inserted[0].ImageMediumUrl.Valid)

	// Nothing is new, and the unavailable product is not requested again soon.
	require.NoError(t, w.FetchMissing(context.Background()))
	assert.Len(t, fetcher.requests, 1)
}

func TestWorker_FetchMissing_Batches(t *testing.T) {
	store := &fakeStore{}
	for i := range 12 {
		store.bodies = append(store.bodies, fmt.Sprintf("[asin:B%09d:detail]", i))
	}
	fetcher := &fakeFetcher{}

	require.NoError(t, newTestWorker(store, fetcher).FetchMissing(context.Background()))
	require.Len(t, fetcher.requests, 2)
	assert.Len(t, fetcher.requests[0], 10)
	assert.Len(t, fetcher.requests[1], 2)
	assert.Len(t, store.inserted, 12)
}

func TestWorker_FetchMissing_RetriesAfterError(t *testing.T) {
	store := &fakeStore{bodies: []string{"[asin:B000000001:detail]"}}
	fetcher := &fakeFetcher{err: errors.New("throttled")}
	w := newTestWorker(store, fetcher)

	assert.ErrorContains(t, w.FetchMissing(context.Background()), "throttled")
	fetcher.err = nil
	require.NoError(t, w.FetchMissing(context.Background()))
	assert.Len(t, store.inserted, 1)
}

func TestWorker_Run_BacksOffWhileRejected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{bodies: []string{"[asin:B000000001:detail]"}}
		fetcher := &fakeFetcher{err: errors.New("not eligible")}
		ctx, cancel := context.WithTimeout(t.Context(), 24*time.Hour)
		defer cancel()

		NewWorker(store, fetcher).Run(ctx)

		// At 0:00, 0:02, 0:06, 0:14 and 0:30, then hourly from 1:02 to 23:02.
		assert.Len(t, fetcher.requests, 28)
	})
}
