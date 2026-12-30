# blog4

tokuhirom の個人的なブログサービスです｡

## Quick Start

```bash
# Install Docker and Docker Compose
# Then run the entire stack
docker-compose up

# The services are available at:
# - Admin Interface: http://localhost:8181/admin/entries/search
# - Backend API: http://localhost:8181
# - LocalStack (S3): http://localhost:4566
```

## Development Guide

### Prerequisites
- Docker and Docker Compose

### Common Commands

```bash
# Start all services with Docker Compose
docker-compose up

# Start in background
docker-compose up -d

# Stop all services
docker-compose down

# View logs
docker-compose logs -f [service-name]

# Build production Docker image
make docker-build
```

### Port Numbers

When running with Docker Compose, the following ports are exposed:

| Service | Port | Description |
|---------|------|-------------|
| Backend | 8181 | Go API server with admin interface |
| LocalStack | 4566 | S3-compatible storage (LocalStack) |


### Project Structure

```
blog4/
├── cmd/
│   └── blog4/       # Main application entry point
├── db/               # SQL queries and the code generated from them
│   ├── admin/       # Queries for the admin side
│   └── public/      # Queries for public pages
├── dev/repo/         # Sample entries for local development
├── internal/
│   ├── admin/       # Admin handlers and routes (Preact-based)
│   ├── public/      # Public handlers
│   ├── entryfile/   # Entry file format
│   ├── entryrepo/   # Reading and committing entries on GitHub
│   ├── entryindex/  # SQLite copy of the entries, and its schema
│   ├── entrystore/  # Drafts, automatic commits and sessions
│   └── middleware/  # HTTP middleware
├── admin/
│   ├── templates/   # HTML templates for admin interface
│   └── static/      # Static assets (CSS, JS, icons)
├── markdown/        # Markdown processing
└── scripts/         # Build and utility scripts
```

### Making Changes

For detailed development instructions, see [CLAUDE.md](./CLAUDE.md).

Key points:
- Database queries: Add SQL to `/db/*/queries/`, then run `make sqlc-admin` or `make sqlc-public`
- Admin interface: HTML templates in `/admin/templates/` with Preact apps
- Static assets: CSS, JavaScript, icons in `/admin/static/`
- Handlers: Go handlers in `/internal/admin/` and `/internal/public/`
- PWA: Manifest and Service Worker for Web Share Target support

### Code Formatting

#### Go Code
This project uses `goimports` for consistent Go code formatting:

```bash
# Format Go files
goimports -w .

# Install pre-commit hooks (optional)
pre-commit install
```

Import ordering follows `goimports` style:
1. Standard library imports
2. Third-party imports
3. Local imports (github.com/tokuhirom/blog4)

#### JavaScript Code
This project uses Biome for JavaScript linting and formatting:

```bash
# Check JavaScript files
make biome-check

# Fix JavaScript files
make biome-fix
```

### Testing

```bash
# Run all tests
go test ./...

# Run specific test
go test -run TestFunctionName ./path/to/package

# Run with race detector
go test -race ./...
```

### Contributing

1. Create a feature branch
2. Make your changes
3. Run tests and linters
4. Create a pull request

For AI-assisted development with Claude Code, refer to [CLAUDE.md](./CLAUDE.md) for specific workflow instructions.

## Where entries are stored

Entries are Markdown files in a private repository, [tokuhirom/blog4-entries](https://github.com/tokuhirom/blog4-entries). The server keeps a copy in a SQLite file, which serves the pages and holds edits until they are committed.

- `ENTRIES_GITHUB_REPO`: `owner/name`. The server refuses to write to a public repository.
- `ENTRIES_GITHUB_TOKEN`: a fine-grained personal access token limited to that repository, with read and write access to Contents.
- `ENTRIES_GITHUB_BRANCH`: defaults to `main`.
- `ENTRIES_GITHUB_WEBHOOK_SECRET`: optional. The secret of a webhook on that repository that sends push events to `/webhooks/github` as `application/json`.
- `ENTRIES_DB_PATH`: the SQLite file. Keep it on a volume that survives restarts. Losing it loses edits that are not committed yet and logs everyone out. Everything else is loaded from the repository again.

How it works:

- Files changed on GitHub appear on the site too: within seconds with the webhook. The server also checks the repository every minute, in case the webhook is not set up or a delivery is lost.
- Edits on the admin pages are saved to the SQLite file at once, and committed a minute after the last edit, every five minutes while editing continues, when the edit page is closed, and when the visibility changes.
- When an entry was also changed on GitHub, nothing is overwritten: the edit page asks which version to keep.
- Entries published by a commit get their `published_at`, OG image and WebSub notification just like those published on the admin pages.
- `amazon_products.json` in the repository holds Amazon product details, so product links keep their title and image even without access to the Amazon API.

For development, `ENTRIES_DIR` reads the entries from a local directory instead. Docker Compose uses the samples in `dev/repo`. Edits are kept in memory, so the files do not change and a restart resets them. It only works with `LOCAL_DEV=true`.

## Deployment

Pushes to `main` publish a Docker image to `ghcr.io/tokuhirom/blog4`, and the application runs on a VPS from that image. See `Dockerfile` for the build configuration.

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.
