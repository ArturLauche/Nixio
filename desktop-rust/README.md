# Nixio Rust experimental shell

Native egui/eframe shell (no Electron, WebView, Tauri, HTML/CSS/JS or localhost server).
The Go core (`cmd/nixio-core`) is the source of truth for document, render, storage,
workflow, settings, jobs, provider, agent and updater policy.

Status: **experimental spike**. Not the default runtime. Electron v1.4.4 remains stable;
Go/Gio remains the native oracle and fallback. See
[../docs/rust-native-migration.md](../docs/rust-native-migration.md) for verified scope,
limits and rollback.

## Workspace

| Crate | Responsibility |
|---|---|
| `crates/protocol` | desktop-v1 typed DTOs, frame codec, golden fixture tests |
| `crates/core-client` | absolute-path launcher, allowlisted env, request correlation, binary frames, event cursor filter |
| `crates/platform` | profile directory, window defaults, log redaction, bundle binary check |
| `crates/ui` | egui/eframe shell: home, pages, inspector edit, preview, Undo/Redo, save, export |

## Build and run (Linux x11 spike)

```sh
# 1. Build the headless Go core (Go 1.24.3+, no Gio required)
go build -trimpath -o .tools/bin/nixio-core ./cmd/nixio-core

# 2. Check/test the Rust crates against the real core binary
NIXIO_CORE_BIN="$PWD/.tools/bin/nixio-core" \
  cargo test --locked --manifest-path desktop-rust/Cargo.toml \
  -p nixio-protocol -p nixio-core-client -p nixio-platform

# 3. Build the experimental shell
cargo build --locked --release --manifest-path desktop-rust/Cargo.toml -p nixio-ui

# 4. Launch from a machine with X11; pass the core binary by absolute path
./desktop-rust/target/release/nixio-desktop --core "$PWD/.tools/bin/nixio-core"
```

The shell accepts `--core <absolute path>` or `NIXIO_CORE_BIN`, and `--profile <dir>` or
`NIXIO_PROFILE_DIR`. It does not search `PATH` or the current directory.

## Dependencies and license status

- Rust crates: `eframe`/`egui` 0.38.1 (MIT OR Apache-2.0), `image` 0.25.10, `serde` 1.0.230,
  `serde_json` 1.0. Pinned in `desktop-rust/Cargo.lock`.
- Linux build uses `glow` + `x11` only. `wayland` and `accesskit` features are off in the UI
  crate because `accesskit_winit` default features pull `wayland-sys`, which needs
  `libwayland-client` development files at build time.
- Repository root still has no `LICENSE` file; this is a project-owner decision before any
  distribution. Check licenses before shipping a bundle.

## Verified vs not verified

- Verified: Rust protocol fixtures, core-client tests against real `nixio-core` (handshake,
  sample, edit, stale reject, preview binary, undo, save/reopen, PNG/ZIP export, shutdown),
  `cargo check --locked -p nixio-ui`.
- Not verified here: opening the window (no display, missing xkbcommon/wayland dev packages),
  links/rendering on a real GPU, IME, accessibility, keyboard-only flow, packaging, installer,
  updater cohort, benchmarks. The shell does not implement native dialogs yet; open/save paths
  are typed text inputs.
