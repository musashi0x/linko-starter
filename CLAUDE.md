# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

Linko is a toy URL shortener in Go (`boot.dev/linko`), used as the starter repo for Boot.dev's Logging and Telemetry course. It is intentionally small and slightly messy — the goal is to practice adding logs, metrics, and traces, not to clean up existing code.

## Commands

```bash
go run .                          # run with defaults (port 8899, data dir ./data)
go run . -port 8080 -data /tmp/d  # custom port and data directory
go build -o linko .               # build binary
go test ./...                     # run tests
```

The server exposes `POST /admin/shutdown` for a clean shutdown (disabled when `ENV=production`).

## Architecture

All application code lives in the root package (`main`) except the store.

| File | Responsibility |
|------|---------------|
| `main.go` | CLI flags (`-port`, `-data`), signal handling, graceful shutdown |
| `server.go` | `http.ServeMux` wiring, `server` struct, start/shutdown lifecycle |
| `handlers.go` | HTTP handlers; embeds `index.html` via `//go:embed` |
| `auth.go` | HTTP Basic Auth middleware; hardcoded bcrypt users (`frodo`, `samwise`) |
| `destination.go` | `checkDestination` — validates a URL is reachable before storing/redirecting |
| `internal/store/store.go` | File-based storage: each short code is a 6-char filename, file content is the long URL |

### Request flow

1. `POST /api/shorten` (auth required) → validates URL → `checkDestination` (live HTTP GET) → `store.Create` writes file → returns short code
2. `GET /{shortCode}` → `store.Lookup` reads file → `checkDestination` (live HTTP GET) → `http.Redirect`
3. `GET /api/stats` → returns count of redirects and "bytes saved" from an in-memory slice (`redirects`)

### Storage

`store.Store` uses the filesystem: `Create` writes the long URL into `<dataDir>/<shortCode>`, `Lookup` reads it back. Short codes are 6 characters drawn from `rand.Text()`. `List` is capped at 10 results (`maxURLs`).

### Auth

Users are hardcoded in `allowedUsers` in `auth.go` as bcrypt hashes. The middleware injects the username into request context under `UserContextKey`.

### Known intentional issues (course material)

- `handlerRedirect` calls `bcrypt.GenerateFromPassword` on every redirect (wasted CPU — there to introduce a performance problem)
- `redirects` slice appends `strings.Repeat(longURL, 1024)` per redirect (memory leak — intentional)
- `checkDestination` makes a synchronous outbound HTTP call on every shorten and every redirect (latency problem)
- Global `logger` writes to stderr with `DEBUG:` prefix on every meaningful event
