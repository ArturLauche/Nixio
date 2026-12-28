// Package ipc defines the framed JSON/binary protocol between the Rust shell and the
// headless Go core. It carries no UI or product rules so both sides can test it alone.
package ipc

import "encoding/json"

const (
	ProtocolMajor = 1
	ProtocolMinor = 0
)

// Frame kinds. Every frame starts with a 4-byte big-endian total length (kind + payload).
const (
	FrameJSON   byte = 1
	FrameBinary byte = 2
)

const (
	MaxJSONBytes        = 16 << 20
	MaxHeaderBytes      = 4096
	MaxBinaryPayload    = 64 << 20
	MaxFrameBytes       = MaxJSONBytes + 1
	MaxRequestIDBytes   = 128
	MaxMethodBytes      = 64
	MaxRecentRequestIDs = 1024
)

// Error codes are stable wire values. UI strings come from messageKey, never from detail.
const (
	CodeMalformedFrame    = "ERR_MALFORMED_FRAME"
	CodeFrameTooLarge     = "ERR_FRAME_TOO_LARGE"
	CodeInvalidRequest    = "ERR_INVALID_REQUEST"
	CodeDuplicateID       = "ERR_DUPLICATE_REQUEST_ID"
	CodeUnknownMethod     = "ERR_UNKNOWN_METHOD"
	CodeInvalidArgs       = "ERR_INVALID_ARGS"
	CodeStaleRevision     = "ERR_STALE_REVISION"
	CodeNeedsConfirm      = "ERR_NEEDS_UNSAVED_CONFIRMATION"
	CodeSaveDestRequired  = "ERR_SAVE_DESTINATION_REQUIRED"
	CodeNoActivePage      = "ERR_NO_ACTIVE_PAGE"
	CodeWorkerUnavailable = "ERR_NATIVE_WORKER_UNAVAILABLE"
	CodeNotFound          = "ERR_NOT_FOUND"
	CodeTooLarge          = "ERR_RESULT_TOO_LARGE"
	CodeUnsupported       = "ERR_UNSUPPORTED_CAPABILITY"
	CodeInternal          = "ERR_INTERNAL"
	CodeShutdown          = "ERR_SHUTTING_DOWN"
)

// Request is one client command. Optional fields stay optional for minor-version compatibility.
type Request struct {
	ID               string          `json:"id"`
	Method           string          `json:"method"`
	Args             json.RawMessage `json:"args,omitempty"`
	DocumentID       string          `json:"documentId,omitempty"`
	Generation       int64           `json:"generation,omitempty"`
	ExpectedRevision int64           `json:"expectedRevision,omitempty"`
}

// Response is the single JSON answer for one request ID.
type Response struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  *Error `json:"error,omitempty"`
}

// Error is a typed failure. Detail must never contain secrets, file paths or stack traces.
type Error struct {
	Code       string `json:"code"`
	MessageKey string `json:"messageKey"`
	Detail     string `json:"detail,omitempty"`
	Retryable  bool   `json:"retryable"`
}

func (e *Error) Error() string { return e.Code + ": " + e.MessageKey }

// Event is a sequenced server notification. Late events are filtered by generation/revision.
type Event struct {
	Seq        uint64          `json:"seq"`
	Type       string          `json:"type"`
	RunID      string          `json:"runId,omitempty"`
	JobID      string          `json:"jobId,omitempty"`
	Generation int64           `json:"generation,omitempty"`
	Revision   int64           `json:"revision,omitempty"`
	Payload    json.RawMessage `json:"payload,omitempty"`
}

// BinaryHeader precedes raw binary bytes in a FrameBinary frame:
// 4-byte big-endian header length, JSON header, then payload.
type BinaryHeader struct {
	ID       string `json:"id"`
	Token    string `json:"token"`
	MIMEType string `json:"mimeType"`
	SHA256   string `json:"sha256"`
	Length   int    `json:"length"`
}

// BinaryAttachment is an out-of-band byte payload bound to one request ID.
type BinaryAttachment struct {
	Header BinaryHeader
	Data   []byte
}
