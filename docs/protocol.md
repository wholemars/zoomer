# Zoomer Public Protocol

This document defines the public API and signaling protocol required to build a custom client/peer for Zoomer.

## 1) REST API

Base URL: `http(s)://<host>`

### Create meeting

- **Method**: `POST`
- **Path**: `/api/v1/meetings`
- **Body**:

```json
{
  "name": "Host display name"
}
```

`name` is optional.

- **Success** (`201`):

```json
{
  "meetingId": "AB12CD34",
  "joinUrl": "http://localhost:8080/?meeting=AB12CD34",
  "createdAt": "2026-02-10T21:04:05.999999Z"
}
```

### Check meeting status

- **Method**: `GET`
- **Path**: `/api/v1/meetings/{meetingId}`

- **Success** (`200`):

```json
{
  "meetingId": "AB12CD34",
  "exists": true,
  "activePeers": [
    { "peerId": "c0ffee12", "name": "Alex" },
    { "peerId": "deadbeef", "name": "Morgan" }
  ]
}
```

- **Not found** (`404`):

```json
{
  "error": "meeting not found"
}
```

### Health check

- **Method**: `GET`
- **Path**: `/healthz`

## 2) WebSocket Signaling

### Endpoint

- **Method**: `GET` (WebSocket upgrade)
- **Path**: `/api/v1/ws`
- **Query params**:
  - `meetingId` (required)
  - `name` (optional display name)
  - `peerId` (optional client-defined ID, 3-64 chars: `[a-zA-Z0-9_-]`)

Example:

```text
ws://localhost:8080/api/v1/ws?meetingId=AB12CD34&name=Alex
```

### Message Envelope

All messages are JSON objects:

```json
{
  "type": "message-type",
  "payload": { "...": "..." }
}
```

## 3) Server -> Client Messages

### `welcome`
Sent after successful connect.

```json
{
  "type": "welcome",
  "payload": {
    "selfId": "c0ffee12",
    "meetingId": "AB12CD34",
    "peers": [
      { "peerId": "deadbeef", "name": "Morgan" }
    ]
  }
}
```

Use `payload.peers` to create outbound offers to already-connected peers.

### `peer-joined`
Broadcast to existing peers when a new peer joins.

```json
{
  "type": "peer-joined",
  "payload": {
    "peerId": "newpeer42",
    "name": "Taylor"
  }
}
```

### `peer-left`
Broadcast when a peer disconnects or sends `leave`.

```json
{
  "type": "peer-left",
  "payload": {
    "peerId": "deadbeef"
  }
}
```

### `signal`
Relayed WebRTC signaling payload.

```json
{
  "type": "signal",
  "payload": {
    "from": "deadbeef",
    "data": {
      "description": {
        "type": "offer",
        "sdp": "v=0..."
      }
    }
  }
}
```

`data` can contain either/both:

- `description`: WebRTC session description (`offer` or `answer`)
- `candidate`: ICE candidate object

### `error`
Server-side protocol or routing error.

```json
{
  "type": "error",
  "payload": {
    "message": "target peer is not connected"
  }
}
```

### `pong`
Reply to client `ping`.

```json
{
  "type": "pong",
  "payload": {
    "ts": 1739227000000
  }
}
```

## 4) Client -> Server Messages

### `signal`
Relay signaling data to a target peer.

```json
{
  "type": "signal",
  "payload": {
    "target": "deadbeef",
    "data": {
      "description": {
        "type": "offer",
        "sdp": "v=0..."
      }
    }
  }
}
```

ICE candidate example:

```json
{
  "type": "signal",
  "payload": {
    "target": "deadbeef",
    "data": {
      "candidate": {
        "candidate": "candidate:...",
        "sdpMid": "0",
        "sdpMLineIndex": 0
      }
    }
  }
}
```

### `leave`
Gracefully exit the meeting.

```json
{
  "type": "leave"
}
```

### `ping`
Optional keepalive.

```json
{
  "type": "ping"
}
```

## 5) Recommended Signaling Flow

```mermaid
sequenceDiagram
    participant A as Peer A (new)
    participant S as Zoomer Server
    participant B as Peer B (existing)

    A->>S: WS connect
    S-->>A: welcome(peers=[B])
    S-->>B: peer-joined(A)
    A->>S: signal(target=B, description=offer)
    S-->>B: signal(from=A, offer)
    B->>S: signal(target=A, description=answer)
    S-->>A: signal(from=B, answer)
    A->>S: signal(target=B, candidate)
    B->>S: signal(target=A, candidate)
```

## 6) Compatibility Checklist for Third-Party Clients

1. Implement envelope format exactly (`type` + optional `payload`).
2. Treat `welcome.peers` as authoritative active peers at connect-time.
3. Send WebRTC `offer` to each existing peer from `welcome.peers`.
4. Respond to incoming `offer` with `answer`.
5. Forward ICE candidates through `signal` messages.
6. Handle `peer-left` by closing and removing the remote peer connection.
7. Optionally send `leave` before disconnecting.

## 7) Constraints and Operational Notes

- Meeting IDs are opaque, uppercase short tokens (currently 8 chars).
- Room state and active participant metadata are persisted in Redis.
- This implementation is full-mesh WebRTC; each peer connects to every other peer.
- Cross-origin clients are allowed by default for open interoperability.
