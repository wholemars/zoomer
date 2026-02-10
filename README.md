# Zoomer

Zoomer is an open, browser-based video meeting platform inspired by Zoom. It uses:

- **WebRTC** for peer-to-peer media transport (audio/video).
- **Go** for signaling and API services.
- **Redis** as the meeting/session datastore.

The app includes:

- Meeting creation API.
- Meeting join flow via browser UI.
- WebSocket signaling for SDP/ICE exchange.
- Public protocol documentation so third parties can build clients.

## Architecture

- `cmd/server`: Go entrypoint.
- `internal/meeting`: Redis-backed meeting and participant state.
- `internal/signal`: WebSocket room and signal relay hub.
- `internal/httpapi`: REST endpoints and static web serving.
- `web`: Browser client (create/join meeting UI + WebRTC peer logic).
- `docs/protocol.md`: Full wire protocol and event contract.
- `docs/openapi.yaml`: REST API spec.

## Quick Start

### 1) Start Redis

With Docker:

```bash
docker compose up -d redis
```

Or run any Redis instance and point `REDIS_ADDR` to it.

### 2) Configure environment

```bash
cp .env.example .env
```

Defaults are suitable for local development (`localhost:8080`, `localhost:6379`).

### 3) Run the server

```bash
go run ./cmd/server
```

Open [http://localhost:8080](http://localhost:8080).

## REST API

See:

- `docs/openapi.yaml`
- `docs/protocol.md` (REST + WebSocket + signaling contract)

## Building a Third-Party Client

A compatible client only needs to:

1. Create or locate a meeting (`POST /api/v1/meetings` / `GET /api/v1/meetings/{meetingId}`).
2. Connect to `GET /api/v1/ws?meetingId=...&name=...`.
3. Exchange WebRTC SDP/ICE payloads via `type: "signal"` envelopes.

Detailed message shapes and examples are in `docs/protocol.md`.

## Docker Compose (Full Stack)

```bash
docker compose up --build
```

This starts Redis and the Zoomer API/server at [http://localhost:8080](http://localhost:8080).

## Notes

- This is an intentionally open signaling service: `CheckOrigin` allows cross-origin WebSocket clients.
- STUN defaults to `stun:stun.l.google.com:19302` in the web client.
- Media is peer-to-peer mesh. For very large rooms, an SFU architecture is recommended.
