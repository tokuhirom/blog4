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
# - MariaDB: localhost:3306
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

# Access MariaDB console
make db       # as blog4user
make db-root  # as root
```

### Port Numbers

When running with Docker Compose, the following ports are exposed:

| Service | Port | Description |
|---------|------|-------------|
| Backend | 8181 | Go API server with admin interface |
| MariaDB | 3306 | Database |
| LocalStack | 4566 | S3-compatible storage (LocalStack) |


### Project Structure

```
blog4/
├── cmd/
│   └── blog4/       # Main application entry point
├── db/               # Database schemas and queries
│   ├── admin/       # Admin database (write operations)
│   └── public/      # Public database (read operations)
├── internal/
│   ├── admin/       # Admin handlers and routes (Preact-based)
│   ├── public/      # Public handlers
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

## Copying entries to GitHub

Entries are moving from the database to files in a private repository, [tokuhirom/blog4-entries](https://github.com/tokuhirom/blog4-entries). Until the switch, the database stays the source of truth and these commands only read it. They use the same `DATABASE_*` variables as the server.

```bash
# Make the repository match the database, in one commit. Run it as often as you like.
# Edits made only in the repository are overwritten. -dry-run shows the counts without committing.
blog4 push-entries -dry-run
blog4 push-entries

# Write the same files to a local directory instead
blog4 export-entries DIR
```

The GitHub page in the admin menu (`/admin/push-entries`) runs `push-entries` from the browser.

`push-entries` also saves the Amazon product details in the database as `amazon_products.json`. The SQLite copy described below starts with them, so product links keep their title and image even without access to the Amazon API.

`push-entries` needs these variables:

- `ENTRIES_GITHUB_REPO`: `owner/name`. The command refuses to push to a public repository.
- `ENTRIES_GITHUB_TOKEN`: a fine-grained personal access token limited to that repository, with read and write access to Contents.
- `ENTRIES_GITHUB_BRANCH`: defaults to `main`.

### Showing the entries in the repository

Set `ENTRIES_DB_PATH` to a file path, along with the variables above, and public pages show the entries in the repository instead of those in the database. The server keeps a copy in that SQLite file and checks the repository every minute. The copy can be deleted at any time; it is loaded again on the next start.

The admin pages still edit the database, so an edit does not appear on public pages until `push-entries` runs. Use this to compare the two versions, not in production yet.

### Editing the entries in the repository

Set `ENTRIES_SOURCE=github`, along with all the variables above, and the repository becomes the source of the entries. MySQL is not used at all, and the daily backup does not run.

- Edits are saved to the SQLite file at once, and committed a minute after the last edit, every five minutes while editing continues, when the edit page is closed, and when the visibility changes.
- When an entry was also changed on GitHub, nothing is overwritten: the edit page asks which version to keep.
- Entries published by a commit get their `published_at`, OG image and WebSub notification just like those published on the admin pages.
- Keep the SQLite file on a volume that survives restarts. Losing it loses edits that are not committed yet and logs everyone out. Everything else is loaded from the repository again.

To switch, stop editing, run `push-entries` one last time with this version, and restart with `ENTRIES_SOURCE=github`. To go back, make the database match the repository and restart with `ENTRIES_SOURCE=database`:

```bash
# Entries that exist only in the database are deleted. -dry-run shows the counts without changing anything.
blog4 restore-entries -dry-run
blog4 restore-entries
```

## Deployment

Pushes to `main` publish a Docker image to `ghcr.io/tokuhirom/blog4`, and the application runs on a VPS from that image. See `Dockerfile` for the build configuration.

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.
