//! Launches the verified Go core sidecar over stdio and speaks desktop-v1.
//! No TCP port, no shell interpolation, no PATH or current-directory lookup.

use nixio_protocol::{
    decode_binary, encode_json, read_frame, BinaryFrame, ErrorBody, Event, FrameKind,
    HandshakeResult, ReadFrameError, Request, Response, FRAME_BINARY, FRAME_JSON,
    PROTOCOL_MAJOR,
};
use std::collections::HashMap;
use sha2::{Digest, Sha256};
use std::io::{BufReader, Write};
use std::path::{Component, Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::thread;
use std::time::{Duration, Instant};

/// Environment keys passed to the core. Everything else is dropped, so secrets in the
/// parent process can never leak into the child by accident.
const ENV_ALLOWLIST: &[&str] = &["PATH", "HOME", "TMPDIR", "TEMP", "TMP", "SYSTEMROOT"];

#[derive(Debug)]
pub enum CoreError {
    Launch(String),
    Io(String),
    Protocol(String),
    Timeout,
    Disconnected,
    Rejected(ErrorBody),
}

impl std::fmt::Display for CoreError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            CoreError::Launch(m) => write!(f, "core launch failed: {m}"),
            CoreError::Io(m) => write!(f, "core io failed: {m}"),
            CoreError::Protocol(m) => write!(f, "core protocol error: {m}"),
            CoreError::Timeout => write!(f, "core request timed out"),
            CoreError::Disconnected => write!(f, "core disconnected"),
            CoreError::Rejected(e) => write!(f, "core rejected request: {} ({})", e.code, e.message_key),
        }
    }
}

impl std::error::Error for CoreError {}

/// A validated absolute path to the packaged core binary.
#[derive(Debug, Clone)]
pub struct CoreLaunch {
    binary: PathBuf,
    args: Vec<String>,
    env: Vec<(String, String)>,
}

impl CoreLaunch {
    pub fn new(binary: impl Into<PathBuf>) -> Result<Self, CoreError> {
        let binary = binary.into();
        if !binary.is_absolute() {
            return Err(CoreError::Launch(
                "core binary must be an absolute path from the verified bundle".into(),
            ));
        }
        if binary
            .components()
            .any(|c| matches!(c, Component::ParentDir | Component::CurDir))
        {
            return Err(CoreError::Launch(
                "core binary path must not contain . or .. segments".into(),
            ));
        }
        let meta = std::fs::metadata(&binary)
            .map_err(|_| CoreError::Launch("core binary is missing".into()))?;
        if !meta.is_file() {
            return Err(CoreError::Launch("core binary is not a file".into()));
        }
        Ok(Self {
            binary,
            args: Vec::new(),
            env: Vec::new(),
        })
    }

    pub fn arg(mut self, arg: impl Into<String>) -> Self {
        self.args.push(arg.into());
        self
    }

    pub fn env(mut self, key: impl Into<String>, value: impl Into<String>) -> Self {
        self.env.push((key.into(), value.into()));
        self
    }

    pub fn binary(&self) -> &Path {
        &self.binary
    }

    pub fn launch(&self) -> Result<Client, CoreError> {
        let mut cmd = Command::new(&self.binary);
        cmd.args(&self.args)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::inherit())
            .env_clear();
        for key in ENV_ALLOWLIST {
            if let Ok(value) = std::env::var(key) {
                cmd.env(key, value);
            }
        }
        for (key, value) in &self.env {
            if ENV_ALLOWLIST.contains(&key.as_str()) || key.starts_with("NIXIO_") {
                cmd.env(key, value);
            }
        }
        let mut child = cmd
            .spawn()
            .map_err(|_| CoreError::Launch("could not start core binary".into()))?;
        let stdin = child
            .stdin
            .take()
            .ok_or_else(|| CoreError::Launch("core stdin unavailable".into()))?;
        let stdout = child
            .stdout
            .take()
            .ok_or_else(|| CoreError::Launch("core stdout unavailable".into()))?;
        let (tx, rx) = mpsc::sync_channel(1);
        thread::Builder::new()
            .name("nixio-core-reader".into())
            .spawn(move || {
                let mut reader = BufReader::new(stdout);
                loop {
                    match read_frame(&mut reader) {
                        Ok(Some((FrameKind::Json, payload))) => {
                            if let Ok(value) = serde_json::from_slice::<serde_json::Value>(&payload) {
                                if value.get("seq").is_some() && value.get("type").is_some() {
                                    if let Ok(ev) = serde_json::from_value::<Event>(value.clone()) {
                                        if tx.send(Inbound::Event(ev)).is_err() {
                                            return;
                                        }
                                        continue;
                                    }
                                }
                                if let Ok(resp) = serde_json::from_value::<Response>(value) {
                                    if tx.send(Inbound::Response(resp)).is_err() {
                                        return;
                                    }
                                    continue;
                                }
                            }
                            let _ = tx.send(Inbound::Fatal("invalid JSON envelope".into()));
                            return;
                        }
                        Ok(Some((FrameKind::Binary, payload))) => match decode_binary(&payload) {
                            Ok(frame) => {
                                if tx.send(Inbound::Binary(frame)).is_err() {
                                    return;
                                }
                            }
                            Err(e) => {
                                let _ = tx.send(Inbound::Fatal(format!("binary frame: {e}")));
                                return;
                            }
                        },
                        Ok(None) => {
                            let _ = tx.send(Inbound::Eof);
                            return;
                        }
                        Err(ReadFrameError::Io(e)) => {
                            let _ = tx.send(Inbound::Fatal(format!("io: {e}")));
                            return;
                        }
                        Err(ReadFrameError::Frame(e)) => {
                            let _ = tx.send(Inbound::Fatal(format!("frame: {e}")));
                            return;
                        }
                    }
                }
            })
            .map_err(|_| CoreError::Launch("reader thread failed".into()))?;
        Ok(Client {
            child,
            stdin,
            rx,
            next_id: 1,
            events: Vec::new(),
            binaries: HashMap::new(),
        })
    }
}

enum Inbound {
    Response(Response),
    Event(Event),
    Binary(BinaryFrame),
    Eof,
    Fatal(String),
}

/// Filters late events against the active document cursor.
#[derive(Debug, Clone, Copy, Default)]
pub struct EventCursor {
    pub generation: Option<i64>,
    pub revision: Option<i64>,
}

impl EventCursor {
    pub fn new(generation: i64, revision: i64) -> Self {
        Self {
            generation: Some(generation),
            revision: Some(revision),
        }
    }

    /// Events without cursor fields are session-level and always pass. Events with a
    /// cursor must match exactly, so a late result from a previous chapter is rejected.
    pub fn accepts(&self, event: &Event) -> bool {
        if let (Some(expected), Some(actual)) = (self.generation, event.generation) {
            if expected != actual {
                return false;
            }
        }
        if let (Some(expected), Some(actual)) = (self.revision, event.revision) {
            if expected != actual {
                return false;
            }
        }
        true
    }
}

pub struct Client {
    child: Child,
    stdin: ChildStdin,
    rx: Receiver<Inbound>,
    next_id: u64,
    events: Vec<Event>,
    binaries: HashMap<String, BinaryFrame>,
}

impl Client {
    pub fn next_request_id(&mut self) -> String {
        let id = format!("rust-{}", self.next_id);
        self.next_id += 1;
        id
    }

    /// Build a request with a fresh session ID, avoiding a double mutable borrow at call sites.
    pub fn auto_req(&mut self, method: &str) -> Request {
        Request::new(self.next_request_id(), method)
    }

    pub fn send(&mut self, req: &Request) -> Result<(), CoreError> {
        req.validate()
            .map_err(|m| CoreError::Protocol(m.to_string()))?;
        let bytes = encode_json(req).map_err(|e| CoreError::Protocol(e.to_string()))?;
        self.stdin
            .write_all(&bytes)
            .and_then(|_| self.stdin.flush())
            .map_err(|_| CoreError::Disconnected)
    }

    /// Send a request and wait for the response with the same ID. Events and binary frames
    /// that arrive first are stored in order.
    pub fn call(&mut self, mut req: Request, timeout: Duration) -> Result<Response, CoreError> {
        if req.id.is_empty() {
            req.id = self.next_request_id();
        }
        let id = req.id.clone();
        self.binaries.clear();
        self.send(&req)?;
        let deadline = Instant::now() + timeout;
        loop {
            let remaining = deadline.saturating_duration_since(Instant::now());
            if remaining.is_zero() {
                return Err(CoreError::Timeout);
            }
            match self.rx.recv_timeout(remaining) {
                Ok(Inbound::Response(resp)) => {
                    if resp.id == id {
                        return Ok(resp);
                    }
                    return Err(CoreError::Protocol("response id mismatch".into()));
                }
                Ok(Inbound::Event(ev)) => {
                    self.events.push(ev);
                    if self.events.len() > 512 {
                        self.events.drain(0..256);
                    }
                }
                Ok(Inbound::Binary(frame)) => {
                    if frame.header.id != id || frame.data.len() > (24 << 20) || format!("{:x}", Sha256::digest(&frame.data)) != frame.header.sha256 {
                        return Err(CoreError::Protocol("invalid preview attachment identity or size".into()));
                    }
                    if !self.binaries.is_empty() {
                        return Err(CoreError::Protocol("multiple preview attachments".into()));
                    }
                    self.binaries.insert(frame.header.token.clone(), frame);
                }
                Ok(Inbound::Eof) => return Err(CoreError::Disconnected),
                Ok(Inbound::Fatal(msg)) => return Err(CoreError::Protocol(msg)),
                Err(RecvTimeoutError::Timeout) => return Err(CoreError::Timeout),
                Err(RecvTimeoutError::Disconnected) => return Err(CoreError::Disconnected),
            }
        }
    }

    pub fn call_ok<T: serde::de::DeserializeOwned>(
        &mut self,
        req: Request,
        timeout: Duration,
    ) -> Result<T, CoreError> {
        let resp = self.call(req, timeout)?;
        if !resp.ok {
            return Err(CoreError::Rejected(resp.error.unwrap_or(ErrorBody {
                code: "ERR_INTERNAL".into(),
                message_key: "native.ipc.internal".into(),
                detail: None,
                retryable: false,
            })));
        }
        let value = resp.result.unwrap_or(serde_json::Value::Null);
        serde_json::from_value(value).map_err(|_| CoreError::Protocol("unexpected result shape".into()))
    }

    pub fn handshake(&mut self, timeout: Duration) -> Result<HandshakeResult, CoreError> {
        let req = self.auto_req("handshake");
        let hs: HandshakeResult = self.call_ok(req, timeout)?;
        if hs.protocol_major != PROTOCOL_MAJOR {
            return Err(CoreError::Protocol(format!(
                "incompatible core protocol major {} (shell expects {})",
                hs.protocol_major, PROTOCOL_MAJOR
            )));
        }
        Ok(hs)
    }

    pub fn events(&self) -> &[Event] {
        &self.events
    }

    pub fn binary_for(&self, token: &str) -> Option<&BinaryFrame> {
        self.binaries.get(token)
    }

    /// Transfer ownership of the current request's preview; no PNG clone.
    pub fn take_binary(&mut self, token: &str) -> Option<BinaryFrame> {
        self.binaries.remove(token)
    }

    pub fn shutdown(mut self) {
        let id = self.next_request_id();
        let _ = self.call(Request::new(id, "shutdown"), Duration::from_secs(2));
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

impl Drop for Client {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

// Keep the frame kind constants visibly referenced for downstream crates that pattern match.
pub const CORE_JSON_FRAME: u8 = FRAME_JSON;
pub const CORE_BINARY_FRAME: u8 = FRAME_BINARY;

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;
    use std::time::Duration;

    #[test]
    fn event_cursor_rejects_late_events() {
        let cursor = EventCursor::new(2, 5);
        let fresh = Event {
            seq: 1,
            kind: "export.progress".into(),
            run_id: None,
            job_id: Some("j".into()),
            generation: Some(2),
            revision: Some(5),
            payload: None,
        };
        assert!(cursor.accepts(&fresh));
        let late = Event {
            generation: Some(1),
            ..fresh.clone()
        };
        assert!(!cursor.accepts(&late));
        let old_rev = Event {
            revision: Some(4),
            ..fresh.clone()
        };
        assert!(!cursor.accepts(&old_rev));
        let session_event = Event {
            generation: None,
            revision: None,
            ..fresh
        };
        assert!(cursor.accepts(&session_event));
    }

    #[test]
    fn launch_rejects_relative_missing_and_parent_paths() {
        assert!(CoreLaunch::new("nixio-core").is_err());
        assert!(CoreLaunch::new("/definitely/missing/nixio-core").is_err());
        assert!(CoreLaunch::new("/tmp/../tmp/nixio-core").is_err());
        assert!(CoreLaunch::new("../nixio-core").is_err());
    }

    #[test]
    fn real_core_round_trip_when_binary_is_provided() {
        let Ok(binary) = std::env::var("NIXIO_CORE_BIN") else {
            eprintln!("skip: set NIXIO_CORE_BIN to the built nixio-core binary to run the cross-language test");
            return;
        };
        let dir = std::env::temp_dir().join(format!("nixio-rust-contract-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let profile = dir.join("profile");
        let launch = CoreLaunch::new(PathBuf::from(&binary))
            .unwrap()
            .arg("--user-data")
            .arg(profile.to_string_lossy().to_string())
            .arg("--disable-ai")
            .arg("--profile")
            .arg("isolated");
        let mut client = launch.launch().unwrap();
        let hs = client.handshake(Duration::from_secs(10)).unwrap();
        assert_eq!(hs.protocol_major, PROTOCOL_MAJOR);
        if let Ok(sha) = std::env::var("NIXIO_CORE_BUILD_SHA") {
            assert_eq!(hs.build_sha, sha);
        }
        assert!(hs.capabilities.iter().any(|c| c == "open_sample"));

        let opened: nixio_protocol::SelectionResult = client
            .call_ok(
                Request::new("", "open_sample").with_args(json!({"force": false})),
                Duration::from_secs(20),
            )
            .unwrap();
        let summary = opened.summary;
        assert_eq!(summary.page_count, 2);
        assert_eq!(summary.kind, "sample");

        let pages: Vec<nixio_protocol::PageView> = client
            .call_ok(Request::new("", "page_list"), Duration::from_secs(20))
            .unwrap();
        assert_eq!(pages.len(), 2);
        let box_id = pages[0].boxes[0].id.clone();

        let cmd = nixio_protocol::CommandDto::update_text(0, &box_id, "Xin chào từ Rust");
        let edited: nixio_protocol::SelectionResult = client
            .call_ok(
                Request::new("", "apply_command")
                    .with_cursor(&summary.project_id, summary.generation, summary.revision)
                    .with_args(json!({"command": cmd})),
                Duration::from_secs(20),
            )
            .unwrap();
        assert!(edited.changed);
        assert!(edited.summary.dirty);

        // A stale cursor is rejected and leaves the document unchanged.
        let stale = client
            .call(
                Request::new("", "apply_command")
                    .with_cursor(&summary.project_id, summary.generation, summary.revision)
                    .with_args(json!({"command": cmd})),
                Duration::from_secs(20),
            )
            .unwrap();
        assert!(!stale.ok);
        assert_eq!(stale.error.unwrap().code, "ERR_STALE_REVISION");

        // Preview bytes arrive in a binary frame, never base64 in JSON.
        let preview: nixio_protocol::PreviewResult = client
            .call_ok(
                Request::new("", "render_preview").with_args(json!({"pageIndex": 0})),
                Duration::from_secs(30),
            )
            .unwrap();
        let bin = client.take_binary(&preview.token).expect("preview binary frame");
        assert!(client.take_binary(&preview.token).is_none());
        assert_eq!(bin.header.mime_type, "image/png");
        assert_eq!(bin.data.len(), preview.bytes);
        assert_eq!(bin.header.sha256, preview.sha256);
        assert!(bin.data.starts_with(&[0x89, b'P', b'N', b'G']));

        let undone: nixio_protocol::SelectionResult = client
            .call_ok(
                Request::new("", "undo")
                    .with_cursor(&edited.summary.project_id, edited.summary.generation, edited.summary.revision),
                Duration::from_secs(20),
            )
            .unwrap();
        assert!(undone.changed);

        // Save, close, reopen through the real core.
        let project_path = dir.join("chapter.khungthoai");
        let saved: nixio_protocol::SaveResult = client
            .call_ok(
                Request::new("", "save_project")
                    .with_cursor(&undone.summary.project_id, undone.summary.generation, undone.summary.revision)
                    .with_args(json!({"dest": project_path.to_string_lossy()})),
                Duration::from_secs(30),
            )
            .unwrap();
        assert!(saved.bytes > 0 && !saved.summary.dirty);
        let _: nixio_protocol::SelectionResult = client
            .call_ok(
                Request::new("", "close_document").with_args(json!({"force": true})),
                Duration::from_secs(20),
            )
            .unwrap();
        let reopened: nixio_protocol::SelectionResult = client
            .call_ok(
                Request::new("", "open_file").with_args(json!({"path": project_path.to_string_lossy(), "force": true})),
                Duration::from_secs(30),
            )
            .unwrap();
        assert_eq!(reopened.summary.page_count, 2);

        // Export PNG and deterministic chapter ZIP.
        let png_path = dir.join("page-1.png");
        let png: nixio_protocol::ExportResult = client
            .call_ok(
                Request::new("", "export_page_png")
                    .with_cursor(&reopened.summary.project_id, reopened.summary.generation, reopened.summary.revision)
                    .with_args(json!({"pageIndex": 0, "dest": png_path.to_string_lossy(), "strict": false})),
                Duration::from_secs(30),
            )
            .unwrap();
        assert_eq!(png.pages, 1);
        assert!(std::fs::read(&png_path).unwrap().starts_with(&[0x89, b'P', b'N', b'G']));

        let zip_path = dir.join("chapter.zip");
        let zip: nixio_protocol::ExportResult = client
            .call_ok(
                Request::new("", "export_chapter_zip")
                    .with_cursor(&reopened.summary.project_id, reopened.summary.generation, reopened.summary.revision)
                    .with_args(json!({"dest": zip_path.to_string_lossy(), "strict": false, "jobId": "rust-job"})),
                Duration::from_secs(60),
            )
            .unwrap();
        assert_eq!(zip.pages, 2);
        assert!(std::fs::read(&zip_path).unwrap().starts_with(b"PK"));

        // Unknown method returns a typed error; no generic exec exists.
        let bad = client
            .call(Request::new("", "exec_shell"), Duration::from_secs(10))
            .unwrap();
        assert_eq!(bad.error.unwrap().code, "ERR_UNKNOWN_METHOD");

        let shutdown: serde_json::Value = client
            .call_ok(Request::new("", "shutdown"), Duration::from_secs(10))
            .unwrap();
        assert_eq!(shutdown["closed"], true);
        client.shutdown();
        let _ = std::fs::remove_dir_all(&dir);
    }
}
