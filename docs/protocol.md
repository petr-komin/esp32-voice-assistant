# Device ↔ server protocol

Version 1. Transport: WebSocket, TLS-terminated (`wss://`) in production.
Text frames carry JSON control messages; binary frames carry audio.

Audio in both directions: raw PCM, signed 16-bit little-endian, mono, 16 kHz,
sent in frames of about 100 ms (3200 bytes). The last frame may be shorter.

## Sequence

```
device                                   server
  │ ── hello {device, token, fw, …} ────▶ │  verify token (constant time)
  │ ◀────────────────────────────── ready ─ │  (battery warning first if nearly empty)
  │ ── start {format, rate} ──────────────▶ │
  │ ◀──────────────────────────────── ack ─ │  server is alive and accepting
  │ ══ audio frames (while speaking) ═════▶ │
  │ ── end ───────────────────────────────▶ │
  │ ◀─────────────────────────── thinking ─ │  STT + LLM running
  │ ◀──────────── audio_start {format,rate} │
  │ ◀═════════════════════ reply audio ════ │  device plays frames as they arrive
  │ ◀──────────────────────── done {action} │
  │        (next start … end, or close)     │
```

## Messages

| Direction | Message | Fields |
|---|---|---|
| device → server | `hello` | `device` (id), `token` (shared secret), `fw` (firmware version), `battery_mv` and `battery_pct` (voltage in mV and estimated charge; both omitted on USB power) |
| device → server | `start` | `format` = `"pcm16"`, `rate` = `16000`, `battery_mv`, `battery_pct` (as in `hello`) |
| device → server | `end` | – |
| device → server | `sleep` | – (going to deep sleep; the server answers `audio_start`, a short goodbye and `done`, or just `done` in echo mode) |
| server → device | `ready` | – (after `hello`; the device starts listening only now) |
| server → device | `ack` | – |
| server → device | `thinking` | – |
| server → device | `audio_start` | `format`, `rate` |
| server → device | `done` | `action`: `{name, bytes}`; `name` is `answer`, `not_understood` (noise; does not postpone sleep), `sleep` (spoken command: the device sleeps after playing the reply), `goodbye`, `battery_warning` or `echo` |
| server → device | `error` | `code`: `auth`, `format`, `protocol`, `too_long`, `stt_failed`, `llm_failed`, `tts_failed` |

After an `error` the server closes the connection (WebSocket status 1008).

A receiver must not assume that one read returns one frame. The proxy cuts the
stream into TLS records without regard to frame boundaries, so even a short
control message may arrive in pieces and has to be reassembled.

## Battery

The device estimates the charge from the voltage (it knows its cell
chemistry; the server does not) and reports both in `hello` and every
`start`. The server tells the model the latest value, so it can answer
questions about the battery in volts and add a reminder to charge:

| Charge | Server |
|---|---|
| ≥ 30 % | mentions the battery only when asked |
| 10–30 % | adds a short "I'd like to be charged" note to answers |
| < 10 % | speaks a warning right after `hello`, before `ready` (`audio_start` … `done`, action `battery_warning`), and urges charging in every answer |

Below the device's cut-off voltage (`VT_BATTERY_CUTOFF_MV`) the device does not
start Wi-Fi at all: it plays a clip built into the firmware ("my battery is
empty") and goes back to deep sleep.

## Why an application-level `ack`

A TCP acknowledgement only proves that the kernel received the bytes, not that
the service is running and accepted the request. `ack` gives the device an
end-to-end liveness signal before the user has finished speaking.

## Timeouts

| Where | Limit | Reaction |
|---|---|---|
| server: connect → `hello` | 5 s | close |
| server: any idle read | 120 s | close (matches nginx `proxy_read_timeout`) |
| server: utterance length | 30 s | `error too_long` |
| device: `start` → `ack` | 3 s | "no connection" message, red LED |
| device: `end` → `audio_start` | 15 s | "error" message, red LED |
| device: reply neither arriving nor playing | 5 s | red LED, reconnect |
| server: `sleep` → goodbye ready | 8 s | `error llm_failed` / `tts_failed` |
| device: `hello` → `ready` | 15 s | reconnect |
| device: `sleep` → `audio_start` or `done` | 10 s | sleep without a goodbye |
| device: connection drops mid-request | – | "error" message, red LED |
