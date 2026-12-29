package ogimage

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/tokuhirom/blog4/internal/entryfile"
)

//go:generate go run go.uber.org/mock/mockgen -source=service.go -destination=mocks/mock_service.go -package=mocks

// EntryImageStore defines the operations needed for entry images
type EntryImageStore interface {
	FindEntry(ctx context.Context, path string) (entryfile.PathEntry, error)
	SetEntryImage(ctx context.Context, path, url string) error
}

// Service orchestrates OG image generation
type Service struct {
	generator *Generator
	store     EntryImageStore
}

// NewService creates a new Service
func NewService(generator *Generator, store EntryImageStore) *Service {
	return &Service{
		generator: generator,
		store:     store,
	}
}

// EnsureOGImage checks if an entry has an image, and generates one if needed
func (s *Service) EnsureOGImage(ctx context.Context, path string) error {
	entry, err := s.store.FindEntry(ctx, path)
	if err != nil {
		return fmt.Errorf("failed to get entry: %w", err)
	}
	if entry.Image != "" {
		slog.Info("Entry image already exists", slog.String("path", path), slog.String("url", entry.Image))
		return nil
	}

	// Generate OG image
	entryInfo := EntryInfo{Path: path, Title: entry.Title}
	if entry.PublishedAt != nil {
		entryInfo.PublishedAt = *entry.PublishedAt
	}

	url, err := s.generator.GenerateOGImage(ctx, entryInfo)
	if err != nil {
		return fmt.Errorf("failed to generate OG image: %w", err)
	}

	if err := s.store.SetEntryImage(ctx, path, url); err != nil {
		return fmt.Errorf("failed to set entry image: %w", err)
	}

	slog.Info("Generated OG image", slog.String("path", path), slog.String("url", url))
	return nil
}
