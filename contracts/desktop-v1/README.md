# desktop-v1 contract

Wire contract between the Rust shell (`desktop-rust/`) and the headless Go core
(`cmd/nixio-core`). Both sides test the same fixtures in this folder.

## Transport

- One long-lived Go child process per app session.
- Requests and responses travel over stdin/stdout. No TCP/UDP port is opened.
- stderr is a redacted log stream; stdout carries frames only.
- The launcher resolves the core binary from the verified bundle as an absolute path.
  It does not search `PATH`, the current directory or `go run`.
- Environment is an allowlist (`PATH` only when the OS loader needs it, plus
  `NIXIO_PROFILE_DIR` and `NIXIO_LOCALE`); secrets never travel in argv or env.

## Frame

```
uint32_be total            // kind byte + payload length, max 64 MiB + 4 KiB + 5
uint8     kind             // 1 = JSON, 2 = binary
bytes     payload
```

- Kind 1 payload: UTF-8 JSON, max 16 MiB. Unknown optional fields are ignored.
- Kind 2 payload: `uint32_be header_len` + UTF-8 JSON `BinaryHeader` (max 4096 bytes)
  + raw bytes (max 64 MiB). `header.length` must equal the byte count.
- A frame never mixes JSON and binary. Images never travel as base64 in JSON.

### BinaryHeader

```json
{"id":"req-7","token":"<hex>","mimeType":"image/png","sha256":"<hex>","length":12345}
```

## Envelope

Request:

```json
{"id":"req-1","method":"handshake","args":{},"documentId":"...","generation":1,"expectedRevision":3}
```

- `id`: 1..128 bytes, unique for the session. A duplicate ID is rejected.
- `method`: 1..64 bytes from the method ledger; unknown methods return a typed error.
- `documentId`, `generation`, `expectedRevision`: optional for read methods, required
  where the ledger says so. A mismatch returns `ERR_STALE_REVISION`.

Response: `{"id":"req-1","ok":true,"result":{...}}` or
`{"id":"req-1","ok":false,"error":{"code":"...","messageKey":"...","detail":"...","retryable":false}}`.

Event: `{"seq":1,"type":"export.progress","runId":"","jobId":"job-1","generation":1,"revision":3,"payload":{...}}`.
`seq` is monotonic per session. Late events carry generation/revision; the shell
filters them against the active document cursor. Terminal event types end in
`.terminal`; they are never dropped by backpressure.

## Protocol negotiation

- Current: `protocolMajor = 1`, `protocolMinor = 0`.
- Different major: the shell refuses to start and tells the user to use the matching bundle.
- Higher minor from the core: ignore unknown optional fields and capabilities.
- Lower minor from the core: use only methods listed in `capabilities`.

## Method ledger

| Method | Mutates | Cursor required | Result |
|---|---|---|---|
| `handshake` | no | no | `HandshakeResult` |
| `health` | no | no | `HealthResult` |
| `open_file` | yes | doc/generation if a document is open | `SelectionResult` |
| `import_paths` | yes | doc/generation if a document is open | `SelectionResult` |
| `open_sample` | yes | doc/generation if a document is open | `SelectionResult` |
| `new_project` | yes | doc/generation if a document is open | `SelectionResult` |
| `close_document` | yes | doc/generation if a document is open | `SelectionResult` |
| `resolve_transition` | yes | no | `SelectionResult` |
| `save_project` | yes | documentId + generation + expectedRevision | `SaveResult` |
| `save_recovery` | yes | no | `{snapshotId, status}` |
| `document_summary` | no | no | `DocumentSummary` |
| `page_list` | no | no | `[PageView]` |
| `select_page` | state | doc/generation if open | `SelectionResult` |
| `apply_command` | yes | documentId + generation + expectedRevision | `SelectionResult` |
| `undo` / `redo` | yes | documentId if open | `SelectionResult` |
| `render_preview` | no | document/generation/revision if set | `PreviewResult` + binary frame |
| `export_page_png` | file | doc/generation if open | `ExportResult` |
| `export_chapter_zip` | file | doc/generation if open | `ExportResult`, progress events |
| `worker_status` | no | no | `WorkerCapabilities` |
| `worker_probe` | worker | no | `WorkerCapabilities` or typed worker error |
| `recent_paths` | no | no | `{paths}` |
| `toggle_pin` | profile | no | `{pinned}` |
| `settings_get` | no | no | redacted settings labels only |
| `shutdown` | yes | no | `{closed}`; later requests return `ERR_SHUTTING_DOWN` |

There is no generic exec, arbitrary file read, network proxy or direct storage mutation.
Unsupported features return a typed error; no method reports success without doing the work.

### `apply_command` variants

`update_text`, `delete_box`, `adjust_font_size`, `cycle_shape`, `move_resize`, `rotate`,
`add_box`, `set_layer_opacity`, `toggle_layer_visibility`, `toggle_layer_lock`.
Unknown types return `ERR_INVALID_ARGS`. `NoOp` commands return `changed:false, noOp:true`
and create no undo entry.

## Error codes

`ERR_MALFORMED_FRAME`, `ERR_FRAME_TOO_LARGE`, `ERR_INVALID_REQUEST`, `ERR_DUPLICATE_REQUEST_ID`,
`ERR_UNKNOWN_METHOD`, `ERR_INVALID_ARGS`, `ERR_STALE_REVISION`, `ERR_NEEDS_UNSAVED_CONFIRMATION`,
`ERR_SAVE_DESTINATION_REQUIRED`, `ERR_NO_ACTIVE_PAGE`, `ERR_NATIVE_WORKER_UNAVAILABLE`,
`ERR_NOT_FOUND`, `ERR_RESULT_TOO_LARGE`, `ERR_UNSUPPORTED_CAPABILITY`, `ERR_SHUTTING_DOWN`,
`ERR_INTERNAL`.

`detail` never contains secrets, absolute user paths or stack traces. UI text comes from
`messageKey` in the shell's locale catalogue.

## Fixtures

- `fixtures/handshake_request.json`, `handshake_response.json`
- `fixtures/apply_command_request.json`, `apply_command_response.json`
- `fixtures/error_stale_revision.json`
- `fixtures/event_export_progress.json`
- `fixtures/binary_header.json`
- `fixtures/invalid_request.json` (negative: empty id/method)

Schema: `schema/envelope.schema.json`. Contract drift fails the Go and Rust tests.

## Compatibility and rollback

- Additive optional fields and new methods keep major 1 and add a capability string.
- Removing or renaming a field, changing frame layout or error meaning bumps the major.
- Rollback: the Rust shell only accepts core major 1; an older core with major 1 keeps
  working because every field added in minor versions is optional.

Preview PNGs are capped at 24 MiB and one retained attachment per session. The token is scoped to its document generation/revision; a replacement preview or cursor-changing command drops the old token. The Rust client consumes a validated binary with the response token, length, MIME type, request ID and SHA-256.
