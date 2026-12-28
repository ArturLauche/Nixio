//! Typed desktop-v1 protocol shared by the Rust shell and the Go headless core.
//! Wire types stay additive within major version 1; unknown optional fields are ignored.

use serde::{Deserialize, Serialize};
use std::io::{self, Read, Write};

pub const PROTOCOL_MAJOR: u16 = 1;
pub const PROTOCOL_MINOR: u16 = 0;
pub const FRAME_JSON: u8 = 1;
pub const FRAME_BINARY: u8 = 2;
pub const MAX_JSON_BYTES: usize = 16 << 20;
pub const MAX_HEADER_BYTES: usize = 4096;
pub const MAX_BINARY_PAYLOAD: usize = 64 << 20;
pub const MAX_REQUEST_ID_BYTES: usize = 128;
pub const MAX_METHOD_BYTES: usize = 64;

pub const ERR_MALFORMED_FRAME: &str = "ERR_MALFORMED_FRAME";
pub const ERR_FRAME_TOO_LARGE: &str = "ERR_FRAME_TOO_LARGE";
pub const ERR_INVALID_REQUEST: &str = "ERR_INVALID_REQUEST";
pub const ERR_DUPLICATE_REQUEST_ID: &str = "ERR_DUPLICATE_REQUEST_ID";
pub const ERR_UNKNOWN_METHOD: &str = "ERR_UNKNOWN_METHOD";
pub const ERR_INVALID_ARGS: &str = "ERR_INVALID_ARGS";
pub const ERR_STALE_REVISION: &str = "ERR_STALE_REVISION";
pub const ERR_NEEDS_UNSUPPORTED_CONFIRMATION: &str = "ERR_NEEDS_UNSUPPORTED_CONFIRMATION";

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum FrameKind {
    Json,
    Binary,
}

impl FrameKind {
    pub fn byte(self) -> u8 {
        match self {
            FrameKind::Json => FRAME_JSON,
            FrameKind::Binary => FRAME_BINARY,
        }
    }
    pub fn from_byte(b: u8) -> Option<Self> {
        match b {
            FRAME_JSON => Some(FrameKind::Json),
            FRAME_BINARY => Some(FrameKind::Binary),
            _ => None,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum FrameError {
    Truncated,
    Malformed(&'static str),
    TooLarge,
}

impl std::fmt::Display for FrameError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            FrameError::Truncated => write!(f, "truncated frame"),
            FrameError::Malformed(why) => write!(f, "malformed frame: {why}"),
            FrameError::TooLarge => write!(f, "frame exceeds protocol limit"),
        }
    }
}

impl std::error::Error for FrameError {}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct ProtocolVersion {
    pub major: u16,
    pub minor: u16,
}

impl ProtocolVersion {
    pub fn current() -> Self {
        Self {
            major: PROTOCOL_MAJOR,
            minor: PROTOCOL_MINOR,
        }
    }
    pub fn is_major_compatible(&self, shell_major: u16) -> bool {
        self.major == shell_major
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct Request {
    pub id: String,
    pub method: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub args: Option<serde_json::Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub document_id: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub generation: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub expected_revision: Option<i64>,
}

impl Request {
    pub fn new(id: impl Into<String>, method: impl Into<String>) -> Self {
        Self {
            id: id.into(),
            method: method.into(),
            ..Default::default()
        }
    }
    pub fn with_args(mut self, args: serde_json::Value) -> Self {
        self.args = Some(args);
        self
    }
    pub fn with_cursor(mut self, document_id: &str, generation: i64, revision: i64) -> Self {
        self.document_id = Some(document_id.to_string());
        self.generation = Some(generation);
        self.expected_revision = Some(revision);
        self
    }
    /// Mirrors the Go validator: IDs and methods are bounded UTF-8 strings.
    pub fn validate(&self) -> Result<(), &'static str> {
        if self.id.is_empty() || self.id.len() > MAX_REQUEST_ID_BYTES {
            return Err("id must be 1..128 bytes");
        }
        if self.method.is_empty() || self.method.len() > MAX_METHOD_BYTES {
            return Err("method must be 1..64 bytes");
        }
        Ok(())
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ErrorBody {
    pub code: String,
    pub message_key: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub detail: Option<String>,
    #[serde(default)]
    pub retryable: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Response {
    pub id: String,
    pub ok: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub result: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub error: Option<ErrorBody>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Event {
    pub seq: u64,
    #[serde(rename = "type")]
    pub kind: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub run_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub job_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub generation: Option<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub revision: Option<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub payload: Option<serde_json::Value>,
}

impl Event {
    pub fn is_terminal(&self) -> bool {
        self.kind.ends_with(".terminal") || self.kind.ends_with(".error")
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BinaryHeader {
    pub id: String,
    pub token: String,
    pub mime_type: String,
    pub sha256: String,
    pub length: usize,
}

#[derive(Debug, Clone)]
pub struct BinaryFrame {
    pub header: BinaryHeader,
    pub data: Vec<u8>,
}

// Typed DTOs shared with Go's internal/desktopapi.

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct WorkerCapabilities {
    #[serde(default)]
    pub probed: bool,
    #[serde(default)]
    pub ready: bool,
    #[serde(default)]
    pub operations: Vec<String>,
    #[serde(default)]
    pub languages: Vec<String>,
    #[serde(default)]
    pub ocr_error: Option<String>,
    #[serde(default)]
    pub probe_error: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct HandshakeResult {
    pub protocol_major: u16,
    pub protocol_minor: u16,
    pub core_version: String,
    pub build_sha: String,
    #[serde(default)]
    pub capabilities: Vec<String>,
    #[serde(default)]
    pub worker: WorkerCapabilities,
    #[serde(default)]
    pub profile_mode: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct DocumentSummary {
    pub project_id: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub active_path: Option<String>,
    pub kind: String,
    pub page_count: usize,
    pub current_page: i32,
    pub generation: i64,
    pub revision: i64,
    pub saved_revision: i64,
    pub recovery_status: String,
    pub dirty: bool,
    pub can_undo: bool,
    pub can_redo: bool,
    #[serde(default)]
    pub pending_transition: Option<String>,
    #[serde(default)]
    pub pending_description: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct Rect {
    pub x: f64,
    pub y: f64,
    pub w: f64,
    pub h: f64,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BoxView {
    pub id: String,
    pub text: String,
    pub rect: Rect,
    pub font_size: f64,
    pub font: String,
    pub color: String,
    pub align: String,
    #[serde(default)]
    pub bold: bool,
    #[serde(default)]
    pub italic: bool,
    #[serde(default)]
    pub vertical: bool,
    #[serde(default)]
    pub rotation: f64,
    #[serde(default)]
    pub fill: bool,
    #[serde(default)]
    pub fill_shape: String,
    #[serde(default)]
    pub cleanup: bool,
    #[serde(default)]
    pub speaker: Option<String>,
    #[serde(default)]
    pub source: Option<String>,
    #[serde(default)]
    pub script_state: Option<String>,
    #[serde(default)]
    pub notes: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LayerView {
    pub index: usize,
    pub id: String,
    pub kind: String,
    pub name: String,
    pub visible: bool,
    pub opacity: f64,
    pub locked: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PageView {
    pub index: usize,
    pub id: String,
    pub name: String,
    pub width: i32,
    pub height: i32,
    #[serde(default)]
    pub boxes: Vec<BoxView>,
    #[serde(default)]
    pub layers: Vec<LayerView>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct SelectionResult {
    pub summary: DocumentSummary,
    pub changed: bool,
    #[serde(default)]
    pub undo_token: Option<String>,
    #[serde(default)]
    pub no_op: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct SaveResult {
    pub version: i32,
    pub bytes: u64,
    pub summary: DocumentSummary,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct PreviewResult {
    pub token: String,
    pub width: i32,
    pub height: i32,
    pub bytes: usize,
    pub sha256: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ExportResult {
    pub pages: usize,
    pub bytes: u64,
    #[serde(default)]
    pub sha256: Option<String>,
}

/// Closed command union for `apply_command`. Unknown variants are never sent.
#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct CommandDto {
    #[serde(rename = "type")]
    pub kind: String,
    pub page_index: i32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub box_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub text: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub group: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub delta: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub rect: Option<Rect>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub rotation: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub style: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub layer_index: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub opacity: Option<f64>,
}

impl CommandDto {
    pub fn update_text(page_index: i32, box_id: impl Into<String>, text: impl Into<String>) -> Self {
        Self {
            kind: "update_text".into(),
            page_index,
            box_id: Some(box_id.into()),
            text: Some(text.into()),
            ..Default::default()
        }
    }
}

/// Encode one complete frame. Length is the kind byte plus payload.
pub fn encode_frame(kind: FrameKind, payload: &[u8]) -> Result<Vec<u8>, FrameError> {
    let allowed = match kind {
        FrameKind::Json => payload.len() <= MAX_JSON_BYTES,
        FrameKind::Binary => payload.len() <= MAX_HEADER_BYTES + MAX_BINARY_PAYLOAD + 4,
    };
    if !allowed {
        return Err(FrameError::TooLarge);
    }
    let total = 1usize + payload.len();
    let total_u32 = u32::try_from(total).map_err(|_| FrameError::TooLarge)?;
    let mut out = Vec::with_capacity(4 + total);
    out.extend_from_slice(&total_u32.to_be_bytes());
    out.push(kind.byte());
    out.extend_from_slice(payload);
    Ok(out)
}

pub fn encode_json<T: Serialize>(value: &T) -> Result<Vec<u8>, FrameError> {
    let bytes = serde_json::to_vec(value).map_err(|_| FrameError::Malformed("json encode"))?;
    encode_frame(FrameKind::Json, &bytes)
}

pub fn encode_binary(header: &BinaryHeader, data: &[u8]) -> Result<Vec<u8>, FrameError> {
    if data.len() > MAX_BINARY_PAYLOAD {
        return Err(FrameError::TooLarge);
    }
    let mut header_value = header.clone();
    header_value.length = data.len();
    let header_bytes =
        serde_json::to_vec(&header_value).map_err(|_| FrameError::Malformed("binary header"))?;
    if header_bytes.is_empty() || header_bytes.len() > MAX_HEADER_BYTES {
        return Err(FrameError::TooLarge);
    }
    let mut payload = Vec::with_capacity(4 + header_bytes.len() + data.len());
    payload.extend_from_slice(&(header_bytes.len() as u32).to_be_bytes());
    payload.extend_from_slice(&header_bytes);
    payload.extend_from_slice(data);
    encode_frame(FrameKind::Binary, &payload)
}

/// Read one frame from a reader. Clean EOF returns `Ok(None)`.
pub fn read_frame<R: Read>(reader: &mut R) -> Result<Option<(FrameKind, Vec<u8>)>, ReadFrameError> {
    let mut len_buf = [0u8; 4];
    match reader.read_exact(&mut len_buf) {
        Ok(()) => {}
        Err(e) if e.kind() == io::ErrorKind::UnexpectedEof => return Ok(None),
        Err(e) => return Err(ReadFrameError::Io(e)),
    }
    let total = u32::from_be_bytes(len_buf) as usize;
    if total == 0 {
        return Err(ReadFrameError::Frame(FrameError::Malformed("zero length")));
    }
    if total > 1 + 4 + MAX_HEADER_BYTES + MAX_BINARY_PAYLOAD {
        return Err(ReadFrameError::Frame(FrameError::TooLarge));
    }
    let mut body = vec![0u8; total];
    reader
        .read_exact(&mut body)
        .map_err(|e| match e.kind() {
            io::ErrorKind::UnexpectedEof => ReadFrameError::Frame(FrameError::Truncated),
            _ => ReadFrameError::Io(e),
        })?;
    let kind = FrameKind::from_byte(body[0])
        .ok_or(ReadFrameError::Frame(FrameError::Malformed("unknown frame kind")))?;
    let payload = body[1..].to_vec();
    match kind {
        FrameKind::Json if payload.len() > MAX_JSON_BYTES => {
            Err(ReadFrameError::Frame(FrameError::TooLarge))
        }
        FrameKind::Json => Ok(Some((kind, payload))),
        FrameKind::Binary => {
            if payload.len() < 4 {
                return Err(ReadFrameError::Frame(FrameError::Malformed(
                    "binary header length missing",
                )));
            }
            let header_len = u32::from_be_bytes([payload[0], payload[1], payload[2], payload[3]])
                as usize;
            if header_len == 0 || header_len > MAX_HEADER_BYTES || 4 + header_len > payload.len() {
                return Err(ReadFrameError::Frame(FrameError::Malformed(
                    "binary header length invalid",
                )));
            }
            Ok(Some((kind, payload)))
        }
    }
}

#[derive(Debug)]
pub enum ReadFrameError {
    Io(io::Error),
    Frame(FrameError),
}

impl std::fmt::Display for ReadFrameError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            ReadFrameError::Io(e) => write!(f, "io error: {e}"),
            ReadFrameError::Frame(e) => write!(f, "{e}"),
        }
    }
}

impl std::error::Error for ReadFrameError {}

pub fn decode_binary(payload: &[u8]) -> Result<BinaryFrame, FrameError> {
    if payload.len() < 4 {
        return Err(FrameError::Malformed("binary header length missing"));
    }
    let header_len = u32::from_be_bytes([payload[0], payload[1], payload[2], payload[3]]) as usize;
    if header_len == 0 || header_len > MAX_HEADER_BYTES || 4 + header_len > payload.len() {
        return Err(FrameError::Malformed("binary header length invalid"));
    }
    let header: BinaryHeader = serde_json::from_slice(&payload[4..4 + header_len])
        .map_err(|_| FrameError::Malformed("binary header json"))?;
    let data = payload[4 + header_len..].to_vec();
    if header.length != data.len() {
        return Err(FrameError::Malformed("binary header length mismatch"));
    }
    Ok(BinaryFrame { header, data })
}

pub fn write_frame<W: Write>(writer: &mut W, kind: FrameKind, payload: &[u8]) -> Result<(), FrameError> {
    let bytes = encode_frame(kind, payload)?;
    writer
        .write_all(&bytes)
        .map_err(|_| FrameError::Malformed("write failed"))
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;
    use std::io::Cursor;
    use std::path::PathBuf;

    fn fixture(name: &str) -> PathBuf {
        PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("..")
            .join("..")
            .join("..")
            .join("contracts")
            .join("desktop-v1")
            .join("fixtures")
            .join(name)
    }

    fn read_fixture<T: serde::de::DeserializeOwned>(name: &str) -> T {
        let raw = fs::read_to_string(fixture(name)).expect("fixture");
        serde_json::from_str(&raw).expect("fixture json")
    }

    #[test]
    fn golden_fixtures_decode_and_round_trip() {
        let req: Request = read_fixture("handshake_request.json");
        assert_eq!(req.id, "req-1");
        assert_eq!(req.method, "handshake");
        assert!(req.validate().is_ok());

        let apply: Request = read_fixture("apply_command_request.json");
        assert_eq!(apply.method, "apply_command");
        assert_eq!(apply.document_id.as_deref(), Some("11111111-1111-4111-8111-000000000000"));
        assert_eq!(apply.generation, Some(2));
        assert_eq!(apply.expected_revision, Some(1));
        assert_eq!(apply.args.as_ref().unwrap()["command"]["type"], "update_text");

        let resp: Response = read_fixture("handshake_response.json");
        assert!(resp.ok);
        let hs: HandshakeResult = serde_json::from_value(resp.result.unwrap()).unwrap();
        assert_eq!(hs.protocol_major, PROTOCOL_MAJOR);
        assert!(hs.capabilities.contains(&"apply_command".to_string()));

        let apply_resp: Response = read_fixture("apply_command_response.json");
        let sel: SelectionResult = serde_json::from_value(apply_resp.result.unwrap()).unwrap();
        assert!(sel.changed && !sel.no_op);
        assert!(sel.summary.dirty);

        let err: Response = read_fixture("error_stale_revision.json");
        assert!(!err.ok);
        let e = err.error.unwrap();
        assert_eq!(e.code, ERR_STALE_REVISION);
        assert!(e.retryable);

        let ev: Event = read_fixture("event_export_progress.json");
        assert_eq!(ev.seq, 3);
        assert_eq!(ev.kind, "export.progress");
        assert!(!ev.is_terminal());
        assert_eq!(ev.job_id.as_deref(), Some("job-1"));

        let header: BinaryHeader = read_fixture("binary_header.json");
        assert_eq!(header.mime_type, "image/png");
        assert_eq!(header.length, 0);
    }

    #[test]
    fn invalid_fixture_is_rejected_by_validation() {
        let req: Request = read_fixture("invalid_request.json");
        assert!(req.validate().is_err());
    }

    #[test]
    fn unknown_optional_fields_are_ignored() {
        let raw = r#"{"id":"x","method":"handshake","futureField":123,"args":{"newOption":true}}"#;
        let req: Request = serde_json::from_str(raw).unwrap();
        assert_eq!(req.id, "x");
        assert!(req.validate().is_ok());
    }

    #[test]
    fn json_frame_round_trip() {
        let req = Request::new("req-1", "handshake");
        let encoded = encode_json(&req).unwrap();
        let mut cursor = Cursor::new(encoded);
        let (kind, payload) = read_frame(&mut cursor).unwrap().unwrap();
        assert_eq!(kind, FrameKind::Json);
        let decoded: Request = serde_json::from_slice(&payload).unwrap();
        assert_eq!(decoded.method, "handshake");
        assert!(read_frame(&mut cursor).unwrap().is_none());
    }

    #[test]
    fn binary_frame_round_trip_and_length_mismatch() {
        let header = BinaryHeader {
            id: "req-2".into(),
            token: "abc".into(),
            mime_type: "image/png".into(),
            sha256: "00".repeat(32),
            length: 0,
        };
        let data = vec![0x89, b'P', b'N', b'G', 1, 2, 3];
        let encoded = encode_binary(&header, &data).unwrap();
        let mut cursor = Cursor::new(encoded);
        let (kind, payload) = read_frame(&mut cursor).unwrap().unwrap();
        assert_eq!(kind, FrameKind::Binary);
        let frame = decode_binary(&payload).unwrap();
        assert_eq!(frame.header.length, data.len());
        assert_eq!(frame.data, data);

        let mut bad = payload.clone();
        bad[4] = b'{';
        // Header length mismatch (data shorter than declared) is rejected.
        let mut header2 = header.clone();
        header2.length = 99;
        let mut payload2 = Vec::new();
        let hb = serde_json::to_vec(&header2).unwrap();
        payload2.extend_from_slice(&(hb.len() as u32).to_be_bytes());
        payload2.extend_from_slice(&hb);
        payload2.extend_from_slice(&data);
        assert!(decode_binary(&payload2).is_err());
    }

    #[test]
    fn frame_bounds_reject_oversize_and_truncated() {
        assert!(encode_frame(FrameKind::Json, &vec![0u8; MAX_JSON_BYTES + 1]).is_err());
        let mut oversize = Vec::new();
        oversize.extend_from_slice(&u32::MAX.to_be_bytes());
        oversize.push(FRAME_JSON);
        let err = read_frame(&mut Cursor::new(oversize)).unwrap_err();
        assert!(matches!(err, ReadFrameError::Frame(FrameError::TooLarge)));

        let zero = [0u8; 4];
        assert!(read_frame(&mut Cursor::new(zero)).is_err());

        let truncated = [0u8, 0, 0, 20, FRAME_JSON, b'{'];
        let err = read_frame(&mut Cursor::new(truncated)).unwrap_err();
        assert!(matches!(err, ReadFrameError::Frame(FrameError::Truncated)));

        let unknown_kind = [0u8, 0, 0, 2, 99, 0];
        assert!(read_frame(&mut Cursor::new(unknown_kind)).is_err());

        let bad_binary_header = [0u8, 0, 0, 6, FRAME_BINARY, 0, 0, 0, 99, 0];
        assert!(read_frame(&mut Cursor::new(bad_binary_header)).is_err());
    }

    #[test]
    fn version_compatibility_requires_same_major() {
        assert!(ProtocolVersion { major: 1, minor: 7 }.is_major_compatible(1));
        assert!(!ProtocolVersion { major: 2, minor: 0 }.is_major_compatible(1));
        assert!(ProtocolVersion::current().is_major_compatible(PROTOCOL_MAJOR));
    }
}
