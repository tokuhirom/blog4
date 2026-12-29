package ogimage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/ogimage/mocks"
)

var publishedAt = time.Date(2026, 1, 27, 12, 0, 0, 0, time.UTC)

func TestEnsureOGImage_ImageExists(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockStore := mocks.NewMockEntryImageStore(ctrl)
	generator := NewGenerator(Config{S3Client: &mockS3Uploader{}, S3BaseURL: "https://example.com"})
	service := NewService(generator, mockStore)

	// Mock: image already exists
	mockStore.EXPECT().
		FindEntry(gomock.Any(), "2026/01/test").
		Return(entryfile.PathEntry{Path: "2026/01/test", Entry: entryfile.Entry{Image: "https://example.com/og-images/test.png"}}, nil)

	err := service.EnsureOGImage(context.Background(), "2026/01/test")
	require.NoError(t, err)
}

func TestEnsureOGImage_GeneratesImage(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockStore := mocks.NewMockEntryImageStore(ctrl)
	mockS3 := &mockS3Uploader{}
	generator := NewGenerator(Config{S3Client: mockS3, S3BaseURL: "https://example.com"})
	service := NewService(generator, mockStore)

	// Mock: get entry info
	mockStore.EXPECT().
		FindEntry(gomock.Any(), "2026/01/test").
		Return(entryfile.PathEntry{Path: "2026/01/test", Entry: entryfile.Entry{Title: "Test Entry", PublishedAt: &publishedAt}}, nil)

	// Mock: insert entry image
	mockStore.EXPECT().
		SetEntryImage(gomock.Any(), "2026/01/test", gomock.Any()).
		Return(nil)

	err := service.EnsureOGImage(context.Background(), "2026/01/test")
	require.NoError(t, err)

	// Verify S3 upload happened
	assert.Contains(t, mockS3.uploadedKey, "og-images/")
	assert.Equal(t, "image/png", mockS3.uploadedContentType)
}

func TestEnsureOGImage_EntryNotFound(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockStore := mocks.NewMockEntryImageStore(ctrl)
	generator := NewGenerator(Config{S3Client: &mockS3Uploader{}, S3BaseURL: "https://example.com"})
	service := NewService(generator, mockStore)

	// Mock: entry not found
	mockStore.EXPECT().
		FindEntry(gomock.Any(), "2026/01/nonexistent").
		Return(entryfile.PathEntry{}, errors.New("not found"))

	err := service.EnsureOGImage(context.Background(), "2026/01/nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get entry")
}

func TestEnsureOGImage_InsertError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockStore := mocks.NewMockEntryImageStore(ctrl)
	mockS3 := &mockS3Uploader{}
	generator := NewGenerator(Config{S3Client: mockS3, S3BaseURL: "https://example.com"})
	service := NewService(generator, mockStore)

	// Mock: get entry info
	mockStore.EXPECT().
		FindEntry(gomock.Any(), "2026/01/test").
		Return(entryfile.PathEntry{Path: "2026/01/test", Entry: entryfile.Entry{Title: "Test Entry", PublishedAt: &publishedAt}}, nil)

	// Mock: insert fails
	mockStore.EXPECT().
		SetEntryImage(gomock.Any(), "2026/01/test", gomock.Any()).
		Return(errors.New("database error"))

	err := service.EnsureOGImage(context.Background(), "2026/01/test")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to set entry image")
}
