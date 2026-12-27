#!/usr/bin/env bash
# Build the headless Go core, then run the Rust desktop-v1 contract tests against that real binary.
# Usage: scripts/test-desktop-contract.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

export PATH="$ROOT/.tools/go/bin:$PATH"
export GOCACHE="${GOCACHE:-$ROOT/.tools/gocache}"
export GOPATH="${GOPATH:-$ROOT/.tools/gopath}"
export GOTOOLCHAIN=local
export CARGO_HOME="${CARGO_HOME:-$ROOT/.tools/cargo}"
export RUSTUP_HOME="${RUSTUP_HOME:-$ROOT/.tools/rustup}"
export PATH="$ROOT/.tools/cargo/bin:$PATH"
export CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-$ROOT/.tools/cargo-target}"

mkdir -p "$ROOT/.tools/bin"
CORE_BIN="$ROOT/.tools/bin/nixio-core"
BUILD_SHA="$(git rev-parse HEAD)"
go build -trimpath -ldflags "-X main.buildSHA=$BUILD_SHA" -o "$CORE_BIN" ./cmd/nixio-core
export NIXIO_CORE_BUILD_SHA="$BUILD_SHA"
export NIXIO_CORE_BIN="$CORE_BIN"

go test -race -count=1 ./internal/ipc ./internal/desktopapi ./internal/architecture ./internal/agent/session
(cd desktop-rust && cargo test --locked -p nixio-protocol -p nixio-core-client -p nixio-platform)
(cd desktop-rust && cargo test --locked -p nixio-ui)
(cd desktop-rust && cargo check --locked -p nixio-ui)
