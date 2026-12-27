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

Blog4 is a full-stack blog application with a Preact-based admin interface, built with a Go backend and HTML templates. It features wiki-style linking, Amazon product integration, automated image generation, and PWA support with Web Share Target API for sharing content from Android devices.

## Development Setup

The project uses Docker Compose for local development:

```bash
# Start all services
docker-compose up

# Services and ports:
# - Backend API: http://localhost:8181
# - MariaDB: localhost:3306
# - LocalStack (S3): http://localhost:4566
```

### LocalStack S3 Storage

The project uses LocalStack for S3-compatible storage in local development:

- **Endpoint**: http://localhost:4566
- **Buckets**:
  - `blog4-attachments` (public) - for uploaded images and files
  - `blog4-backup` (private) - for database backups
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
# Generate SQLC code for admin database
make sqlc-admin

# Generate SQLC code for public database
make sqlc-public

# Generate all code (both databases)
make gen

# Build production Docker image
make docker-build

# JavaScript linting and formatting
make biome-check  # Check JavaScript files
make biome-fix    # Fix JavaScript files

# Database access
make db       # Access MariaDB console as blog4user
make db-root  # Access MariaDB console as root
```

## Architecture

### Code Generation Pipeline
1. **SQL** (`/db/*/queries/*.sql`) → Go code via SQLC
2. **Templates** (`/admin/templates/*.html`) → Rendered by Go html/template

### Database Structure
- **MySQL/MariaDB** with two schemas:
  - `admindb`: Admin operations (write)
  - `publicdb`: Public queries (read)
- Key tables: `entry`, `entry_image`, `visibility`
- Uses n-gram parser for Japanese full-text search

### Admin Interface
Preact-based admin interface with server-side rendering and JSON APIs:

**Key Routes** (`/internal/admin/admin_router.go`):
- `/admin/entries/search` - Entry list page (GET)
- `/admin/entries/edit?path=...` - Entry edit page (GET)
- `/admin/api/entries` - Entry list data (GET)
- `/admin/api/entries/create` - Create new entry (POST)
- `/admin/api/entries/title` - Update entry title (PUT)
- `/admin/api/entries/body` - Update entry body (PUT)
- `/admin/api/entries/visibility` - Update visibility (PUT)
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

### Wiki-Style Links
- Pattern: `[[Entry Title]]` in markdown
- Processed by `/markdown/wiki_link.go`
- Two-hop link tracking in `twohop.go`

### Amazon Product Links
- Pattern: `[asin:B000000000:detail]`
- Rendered by `/internal/markdown/asin.go` from the `amazon_cache` table; products not cached yet become a plain link to the product page
- `/internal/amazon` polls public entries in the background and fills `amazon_cache` through the Creators API

### Entry Images
- Generated automatically via worker (`entry_image_worker.go`)
- Stored in S3-compatible storage
- OG images are rendered in Go (`/internal/ogimage`)

## Common Development Tasks

### Add Database Query
1. Add SQL query to `/db/admin/queries/*.sql` or `/db/public/queries/*.sql`
2. Run `make sqlc-admin` or `make sqlc-public`
3. Use generated code in Go handlers

### Run Specific Test
```bash
go test -run TestFunctionName ./path/to/package
```

### Test Handlers Against a Real Database
- `testutil.NewApp` (`/internal/testutil`) runs the real router on a fresh database with the schema in `/db/init/01-schema.sql`
- These tests are skipped unless `TEST_DATABASE_DSN` is set. `docker-compose up -d mariadb && make test-db` runs them locally
- CI runs them, and the e2e tests, on every PR

## Environment Configuration

Docker Compose handles all environment variables automatically. Key variables include:
- `DATABASE_USER`, `DATABASE_PASSWORD`, `DATABASE_HOST`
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
- Backup runs daily inside the server process (`/internal/backup.go`) and is stored in S3

## Git Workflow Best Practices

- after modify tsx or ts, run biome before the commit
- use mockgen for db testing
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
