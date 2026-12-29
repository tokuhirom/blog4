// Package memrepo provides an in-memory entry repository for tests and local development.
package memrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/tokuhirom/blog4/internal/entryfile"
	"github.com/tokuhirom/blog4/internal/entryrepo"
)

// Repo is an in-memory entry repository, used in place of entryrepo.Client.
// Like the real one, it uses SHA-256 object IDs.
type Repo struct {
	mu       sync.Mutex
	files    map[string]string
	commits  int
	messages []string

	// Fail, if set, runs before a write and can make it fail. Lose makes writes succeed
	// but report an error, as when the response is lost.
	Fail   func() error
	Lose   bool
	Expiry *time.Time
}

func New(files map[string]string) *Repo {
	repo := &Repo{files: make(map[string]string)}
	maps.Copy(repo.files, files)
	return repo
}

// Load reads the files under dir, which is laid out like the real repository.
func Load(dir string) (*Repo, error) {
	files := make(map[string]string)
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		files[name] = string(content)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", dir, err)
	}
	repo := New(files)
	// A copy left from the previous run must not look up to date
	repo.commits = int(time.Now().Unix())
	return repo, nil
}

// Push changes a file as someone else's commit. An empty content deletes the file.
func (f *Repo) Push(name, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commits++
	if content == "" {
		delete(f.files, name)
		return
	}
	f.files[name] = content
}

func (f *Repo) File(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files[name]
}

// Messages returns the messages of the commits made through WriteFile and DeleteFile.
func (f *Repo) Messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.messages...)
}

func (f *Repo) head() string { return fmt.Sprintf("%064d", f.commits) }

func (f *Repo) HeadCommit(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.head(), nil
}

func (f *Repo) ListEntries(context.Context, string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	blobs := make(map[string]string)
	for name, content := range f.files {
		if _, ok := entryfile.EntryPath(name); !ok {
			continue
		}
		blobs[name] = entryrepo.BlobSHA([]byte(content), f.head())
	}
	return blobs, nil
}

func (f *Repo) ReadEntries(_ context.Context, _ string, blobs map[string]string) (entryfile.Files, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	files := make(entryfile.Files)
	for name := range blobs {
		files[name] = []byte(f.files[name])
	}
	return files, nil
}

func (f *Repo) WriteFile(_ context.Context, name string, content []byte, baseSHA, message string) (entryrepo.Commit, error) {
	return f.change(name, baseSHA, message, func() string {
		f.files[name] = string(content)
		return entryrepo.BlobSHA(content, f.head())
	})
}

func (f *Repo) DeleteFile(_ context.Context, name, baseSHA, message string) (entryrepo.Commit, error) {
	return f.change(name, baseSHA, message, func() string {
		delete(f.files, name)
		return ""
	})
}

func (f *Repo) change(name, baseSHA, message string, apply func() string) (entryrepo.Commit, error) {
	if f.Fail != nil {
		if err := f.Fail(); err != nil {
			return entryrepo.Commit{}, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	current := ""
	if content, ok := f.files[name]; ok {
		current = entryrepo.BlobSHA([]byte(content), f.head())
	}
	if current != baseSHA {
		return entryrepo.Commit{}, entryrepo.ErrStale
	}
	commit := entryrepo.Commit{Parent: f.head(), BlobSHA: apply()}
	f.commits++
	f.messages = append(f.messages, message)
	commit.SHA = f.head()
	if f.Lose {
		return entryrepo.Commit{}, errors.New("connection reset")
	}
	return commit, nil
}

func (f *Repo) TokenExpiry() *time.Time { return f.Expiry }

func (f *Repo) ReadAmazonProducts(context.Context) ([]entryrepo.AmazonProduct, error) {
	content := f.File(entryrepo.AmazonFile)
	if content == "" {
		return nil, nil
	}
	var products []entryrepo.AmazonProduct
	err := json.Unmarshal([]byte(content), &products)
	return products, err
}
