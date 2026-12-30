# Changelog

## Unreleased

- Stream tokens accept channel names that contain `.`
- Ingest and mint reject oversized bodies with 413
- Replay ring and hub cap channel and subscriber counts
- SSE writes use a deadline; SIGTERM cancels open streams
- Process refuses to start without secrets unless `ALLOW_INSECURE=1`
- `.env` is loaded at startup
- CI runs gofmt, vet, staticcheck, race tests, and build

## v0.2.0 — 2026-08-08

- Signed stream tokens (`STREAM_SECRET`, `POST /v1/tokens`)
- Multi-instance fan-out over Redis or NATS (`BUS=redis|nats`)
- `INSTANCE_ID` echo suppression on the bus
- `/healthz` reports bus name and whether stream auth is enabled
- Docs: `docs/auth.md`, `docs/bus.md`
- Vendored modules for reliable CI builds

## v0.1.0 — 2026-08-08

First public release.

- Ingest events with `POST /v1/hooks/{channel}`
- Live fan-out over `GET /v1/stream`
- Optional HMAC on ingest
- Per-channel replay buffer + `Last-Event-ID`
- Channel name validation
- Embedded browser demo (single binary)
- Docker image, CI, Makefile
