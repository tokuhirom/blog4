# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Important Git Workflow Instructions

**CRITICAL: Always follow these git workflow rules:**
1. **Create a new branch for EVERY commit** - Never commit directly to main
2. **Create a PR after EVERY commit** - Each commit should have its own PR
3. **Do NOT enable auto-merge** - Manually review and merge PRs
4. **Branch naming convention** - Use descriptive names like `fix/bug-description` or `feat/feature-name`

Example workflow:
```bash
# 1. Create new branch
git checkout -b fix/some-bug

# 2. Make changes and commit
git add .
git commit -m "fix: description"

# 3. Push branch
git push -u origin fix/some-bug

# 4. Create PR
gh pr create --title "fix: description" --body "..."

# 5. Manually review and merge PR
```

## Project Overview

Blog4 is a full-stack blog application with a Preact-based admin interface, built with a Go backend and HTML templates. It features related entries, Amazon product integration, automated image generation, and PWA support with Web Share Target API for sharing content from Android devices.

## Development Setup

The project uses Docker Compose for local development:

```bash
# Start all services
docker-compose up

# Services and ports:
# - Backend API: http://localhost:8181
# - LocalStack (S3): http://localhost:4566
```

The backend shows the sample entries in `dev/repo` (`ENTRIES_DIR`). Edits are kept in memory, so a restart resets them.

### LocalStack S3 Storage

The project uses LocalStack for S3-compatible storage in local development:

- **Endpoint**: http://localhost:4566
- **Buckets**:
  - `blog4-attachments` (public) - for uploaded images and files
- **Credentials**: `test` / `test` (LocalStack defaults)

```bash
# List buckets
aws --endpoint-url=http://localhost:4566 s3 ls

# List files in attachments bucket
aws --endpoint-url=http://localhost:4566 s3 ls s3://blog4-attachments

# Download a file
aws --endpoint-url=http://localhost:4566 s3 cp s3://blog4-attachments/attachments/2024/01/01/file.jpg ./
```

## Build Commands

```bash
# Generate SQLC code for the admin side
make sqlc-admin

# Generate SQLC code for public pages
make sqlc-public

# Generate all code (both)
make gen

# Build production Docker image
make docker-build

# JavaScript linting and formatting
make biome-check  # Check JavaScript files
make biome-fix    # Fix JavaScript files
```

## Architecture

### Code Generation Pipeline
1. **SQL** (`/db/*/queries/*.sql`) → Go code via SQLC
2. **Templates** (`/admin/templates/*.html`) → Rendered by Go html/template

### Entry Storage
- Entries are files in the private repository `tokuhirom/blog4-entries`, which is the source of truth. See "Where entries are stored" in README.md
- The server keeps a copy in SQLite (`ENTRIES_DB_PATH`, schema in `/internal/entryindex/schema.sql`). Only drafts and sessions exist nowhere else
- Search on the admin pages and `/search` uses an FTS5 index of character pairs (`/internal/entryindex/search.go`, adr/002). It also holds private entries and drafts, so public queries must filter by `visibility`
- `/internal/entryfile` parses and formats entry files, `/internal/entryrepo` talks to GitHub, `/internal/entryindex` loads the copy, `/internal/entrystore` handles drafts and commits
- `/db/admin` and `/db/public` hold the SQLC queries. Write query files in ASCII only: SQLC's SQLite parser breaks on multibyte characters

### Admin Interface
Preact-based admin interface with server-side rendering and JSON APIs:

**Key Routes** (`/internal/admin/admin_router.go`):
- `/admin/entries/search` - Entry list page (GET)
- `/admin/entries/edit?path=...` - Entry edit page (GET)
- `/admin/api/entries?q=...&offset=...` - One page of the entry list, searched on the server (GET)
- `/admin/api/entries/create` - Create new entry (POST)
- `/admin/api/entries/title` - Update entry title (PUT)
- `/admin/api/entries/body` - Update entry body (PUT)
- `/admin/api/entries/visibility` - Update visibility (PUT)
- `/admin/api/entries/ai_written` - Mark or unmark an entry as written by AI (PUT)
- `/admin/api/entries/delete` - Delete entry (DELETE)
- `/admin/api/entries/image/regenerate` - Regenerate OG image (POST)
- `/admin/api/entries/upload` - Upload image (POST)
- `/admin/share-target` - Web Share Target endpoint (POST)

**Templates** (`/admin/templates/`):
- `layout.html` - Base layout with PWA meta tags
- `entries.html` - Entry list page
- `entry_edit.html` - Entry edit page with auto-save
- `login.html` - Login page

**Middleware** (`/internal/admin/admin_router.go`):
- `NoCacheMiddleware` - Prevents caching of dynamic admin pages
- `GinSessionMiddleware` - Session authentication

### PWA Support
- **Manifest**: `/admin/manifest.webmanifest` - PWA configuration
- **Service Worker**: `/admin/static/sw.js` - Caching strategy and Web Share Target support
- **Web Share Target**: Android users can share content directly to Blog4
- **Cache Strategy**: Static assets cached, admin API endpoints always use network

## Key Features Implementation

### English Versions
- The English version of the entry `X` is stored as the entry `X.en` (`entryfile.EnglishPath`). It has its own title, visibility and OG image
- The URL alone decides the language, so that the pages could be served as static files: `/` and `/entry/X` are Japanese, `/en/` and `/en/entry/X` are English (`/internal/public/lang.go`). `/en/` lists only entries with an English version. Each page has its own canonical URL, with `hreflang` links between the two
- On a Japanese URL, readers who prefer English (the `lang` cookie set by the switch links, then `Accept-Language`) get a 302 to the English URL. English URLs never redirect by preference. The old `?lang=ja|en` URLs and `/entry/X.en` get a 301
- `/search` has one URL and shows titles in the reader's language
- Public queries that list entries must exclude `path LIKE '%.en'`; use `localizeEntries` to show the English titles. The feed is Japanese only

### Related Entries
- Entries link to each other with ordinary Markdown links to the entry URL. There is no `[[Entry Title]]` notation any more (adr/003)
- "Related Entries" lists the entries this one links to and the entries that link to it. `/internal/entrylink` extracts the links into the `entry_reference` table, which is rebuilt at every start

### Amazon Product Links
- Pattern: `[asin:B000000000:detail]`
- Rendered by `/internal/markdown/asin.go` from the `amazon_cache` table; products not cached yet become a plain link to the product page
- `/internal/amazon` polls public entries in the background and fills `amazon_cache` through the Creators API

### Entry Images
- Generated automatically via worker (`entry_image_worker.go`)
- Stored in S3-compatible storage
- OG images are rendered in Go (`/internal/ogimage`)
- Small images can be embedded in the body as `data:` URLs. Use `dataimage.Strip` (`/internal/dataimage`) wherever the body is used as plain text (search index, summaries, feed description)

## Common Development Tasks

### Add Database Query
1. Add SQL query to `/db/admin/queries/*.sql` or `/db/public/queries/*.sql`
2. Run `make sqlc-admin` or `make sqlc-public`
3. Use generated code in Go handlers

### Run Specific Test
```bash
go test -run TestFunctionName ./path/to/package
```

### Test Handlers
- `testutil.NewApp` (`/internal/testutil`) runs the real router on a temporary SQLite file and an in-memory entry repository (`/internal/entryrepo/memrepo`)
- `go test ./...` runs everything without other services. CI also runs the e2e tests on every PR

## Environment Configuration

Docker Compose handles all environment variables automatically. Key variables include:
- `ENTRIES_GITHUB_REPO`, `ENTRIES_GITHUB_TOKEN`, `ENTRIES_DB_PATH` (`ENTRIES_DIR` in local development)
- `S3_ATTACHMENTS_BUCKET_NAME`, `S3_ENDPOINT`
- `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY`
- `AMAZON_CREATORS_CREDENTIAL_ID`, `AMAZON_CREATORS_CREDENTIAL_SECRET`, `AMAZON_CREATORS_CREDENTIAL_VERSION`

See `docker-compose.yml` for the complete list and default values.

## Troubleshooting

### SQLC Generation Fails
- On macOS 15+, may encounter `strchrnul` compilation error
- This is a known issue with pg_query_go dependency

### Frontend Build Issues
- Run `make admin-install`, then `make admin-build`
- Commit the rebuilt bundles in `/admin/static/` and the templates that reference them

## Deployment
- Uses Docker with multi-stage build
- `main` is published as `ghcr.io/tokuhirom/blog4` by `.github/workflows/publish-image.yml` and runs on a VPS
- Health check endpoint: `/healthz`
- There is no backup job: entries are in the `blog4-entries` repository

## Git Workflow Best Practices

- after modify tsx or ts, run biome before the commit
- before commit, run biome, go test.
- after send pr, sleep a while, and check the ci state. if it's failed, resolve the issue and commit & push again.
- **IMPORTANT**: Always run `goimports -local github.com/tokuhirom/blog4 -w` on all modified Go files before commit. The `-local` flag ensures imports are ordered correctly:
  1. Standard library packages
  2. External packages
  3. Local packages (github.com/tokuhirom/blog4)

  Example:
  ```bash
  # Format a specific file
  goimports -local github.com/tokuhirom/blog4 -w internal/admin/admin_handlers.go

  # Format all Go files in a directory
  goimports -local github.com/tokuhirom/blog4 -w internal/ogimage/*.go

  # Format all modified Go files (from git root)
  git diff --name-only --diff-filter=AM | grep '\.go$' | xargs -r goimports -local github.com/tokuhirom/blog4 -w
  ```
