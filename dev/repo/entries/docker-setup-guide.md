---
title: Docker Setup Guide
visibility: public
format: mkdn
created_at: 2026-01-09T12:00:00+09:00
published_at: 2026-01-09T12:00:00+09:00
last_edited_at: 2026-01-09T12:00:00+09:00
image: https://picsum.photos/1200/630?random=2
---
This guide sets up the development environment with Docker Compose.

```bash
git clone https://github.com/tokuhirom/blog4.git
cd blog4
docker-compose up
```

1. **Backend**: the Go server, rebuilt on every change
2. **LocalStack**: S3-compatible storage for uploaded images

The sample entries are in `dev/repo`. Edits are kept in memory, so restarting the backend resets them.

See also [Getting Started with Blog4](/entry/getting-started).
