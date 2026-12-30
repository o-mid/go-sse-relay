# go-sse-relay

`go-sse-relay` accepts one JSON event on `POST /v1/hooks/{channel}` and fans it out to every client listening on `GET /v1/stream?channel=...` with Server-Sent Events. A short in-memory replay buffer covers reconnects. Optional HMAC locks ingest. Optional signed tokens lock subscribe. Optional Redis or NATS copies live events to other processes.

## Quick start

Requires Go 1.26.

```bash
git clone https://github.com/o-mid/go-sse-relay.git
cd go-sse-relay
cp .env.example .env
make run
```

`.env.example` sets `ALLOW_INSECURE=1` so a local process can start without secrets. The binary loads `.env` and does not override variables already set in the environment.

In another terminal:

```bash
curl -s http://127.0.0.1:8080/healthz
curl -N 'http://127.0.0.1:8080/v1/stream?channel=demo_user'
```

Then publish:

```bash
curl -s -X POST 'http://127.0.0.1:8080/v1/hooks/demo_user' \
  -H 'Content-Type: application/json' \
  -d '{"type":"payment.updated","data":{"status":"settled","amount":"12.50"}}'
```

The stream prints an `event: payment.updated` frame. The browser demo is at http://127.0.0.1:8080/ : connect, then publish a sample event.

Without `ALLOW_INSECURE=1`, startup requires both `HOOK_SECRET` and `STREAM_SECRET`.

## Architecture

```
POST /v1/hooks/{channel}
        |
        v
  HMAC check (when HOOK_SECRET is set)
        |
        v
  assign id --> local hub --> SSE subscribers
        |              |
        |              +--> drop event if a subscriber buffer is full
        v
  per-channel replay ring
        |
        +--> Redis/NATS bus (other instances)
```

Each process keeps its own hub and replay ring. The bus carries live events only. `INSTANCE_ID` stops a node from applying its own bus echo.

## Known limits

- Replay is local memory, not a shared durable log. Restarting a process clears history. Event ids restart at 1.
- A slow subscriber drops events once its buffer is full. Other subscribers keep receiving.
- Request bodies are capped at 1 MiB on ingest and 64 KiB on token mint.
- The replay ring keeps a bounded number of channels (`MAX_CHANNELS`, default 1024) and evicts the least recently written channel.
- Live streams are capped (`MAX_SUBSCRIBERS`, default 4096).
- With `ALLOW_INSECURE=1` and empty secrets, anyone who can reach the port can publish or subscribe.
- Channel names may contain `.`. Tokens still verify because the parser reads expiry and signature from the right.
- There is no outbound webhook retry, ack, or dead-letter path.

## Stream auth

Set `STREAM_SECRET` to require a signed channel token on `/v1/stream`. Mint with `POST /v1/tokens`. See [docs/auth.md](docs/auth.md).

## Multi-instance bus

```bash
docker compose up -d redis
INSTANCE_ID=relay-a BUS=redis REDIS_URL=redis://127.0.0.1:6379/0 LISTEN_ADDR=127.0.0.1:8080 ALLOW_INSECURE=1 make run
INSTANCE_ID=relay-b BUS=redis REDIS_URL=redis://127.0.0.1:6379/0 LISTEN_ADDR=127.0.0.1:8081 ALLOW_INSECURE=1 make run
```

Or `BUS=nats` with `NATS_URL`. Details: [docs/bus.md](docs/bus.md).

## API at a glance

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/healthz` | Liveness + bus / auth flags |
| `POST` | `/v1/hooks/{channel}` | Ingest one event |
| `POST` | `/v1/tokens` | Mint a stream token |
| `GET` | `/v1/stream?channel=...` | SSE subscribe |
| `GET` | `/` | Demo UI |

## Docs

| Doc | Contents |
| --- | --- |
| [docs/concepts.md](docs/concepts.md) | Channels, fan-out, replay |
| [docs/api.md](docs/api.md) | HTTP reference and env vars |
| [docs/auth.md](docs/auth.md) | Signed stream tokens |
| [docs/bus.md](docs/bus.md) | Redis / NATS multi-instance |
| [docs/architecture.md](docs/architecture.md) | Flow + capability map |
| [CHANGELOG.md](CHANGELOG.md) | Release notes |

## Develop

```bash
make test
make race
make vet
make lint
make build
```

Vendor is tracked. Builds use `-mod=vendor`.

## Docker

```bash
docker build -t go-sse-relay .
docker run --rm -p 8080:8080 -e ALLOW_INSECURE=1 go-sse-relay
```

For a locked-down process, pass `HOOK_SECRET` and `STREAM_SECRET` instead of `ALLOW_INSECURE`.

## License

MIT
