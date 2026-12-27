package ipc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

// Handler executes one validated request. emitEvent and emitBinary are safe to call during Handle.
type Handler interface {
	Handle(ctx context.Context, req Request, emitEvent func(Event), emitBinary func(BinaryAttachment)) (any, *Error)
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(ctx context.Context, req Request, emitEvent func(Event), emitBinary func(BinaryAttachment)) (any, *Error)

func (f HandlerFunc) Handle(ctx context.Context, req Request, emitEvent func(Event), emitBinary func(BinaryAttachment)) (any, *Error) {
	return f(ctx, req, emitEvent, emitBinary)
}

// Server reads request frames from one reader and writes responses/events/binary frames to one writer.
// Requests are handled in order so document mutations stay serialized; long jobs report progress as events.
type Server struct {
	handler    Handler
	writeMu    sync.Mutex
	writer     io.Writer
	seq        uint64
	recent     map[string]struct{}
	recentRing []string
	recentIdx  int
}

func NewServer(handler Handler) *Server {
	return &Server{handler: handler, recent: make(map[string]struct{})}
}

func (s *Server) write(kind byte, payload []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.writer == nil {
		return errors.New("ipc: server writer is closed")
	}
	return WriteFrame(s.writer, kind, payload)
}

// Serve runs the request loop until EOF, cancellation or an unrecoverable framing error.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	s.writeMu.Lock()
	s.writer = w
	s.writeMu.Unlock()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		kind, payload, err := ReadFrame(r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			if errors.Is(err, ErrTruncatedFrame) {
				return err
			}
			code := CodeMalformedFrame
			if errors.Is(err, ErrFrameTooLarge) {
				code = CodeFrameTooLarge
			}
			_ = s.writeResponse(Response{ID: "", OK: false, Error: &Error{Code: code, MessageKey: "native.ipc." + strings.ToLower(strings.TrimPrefix(code, "ERR_")), Retryable: false}})
			return err
		}
		if kind != FrameJSON {
			_ = s.writeResponse(Response{ID: "", OK: false, Error: &Error{Code: CodeMalformedFrame, MessageKey: "native.ipc.malformed", Retryable: false}})
			continue
		}
		var req Request
		if err := json.Unmarshal(payload, &req); err != nil || !utf8.Valid(payload) {
			_ = s.writeResponse(Response{ID: "", OK: false, Error: &Error{Code: CodeMalformedFrame, MessageKey: "native.ipc.malformed", Retryable: false}})
			continue
		}
		if bad := validateRequest(&req); bad != nil {
			_ = s.writeResponse(Response{ID: req.ID, OK: false, Error: bad})
			continue
		}
		if !s.rememberID(req.ID) {
			_ = s.writeResponse(Response{ID: req.ID, OK: false, Error: &Error{Code: CodeDuplicateID, MessageKey: "native.ipc.duplicate_request", Retryable: false}})
			continue
		}
		result, herr := s.handle(ctx, req)
		resp := Response{ID: req.ID, OK: herr == nil}
		if herr != nil {
			resp.Error = herr
		} else {
			resp.Result = result
		}
		if err := s.writeResponse(resp); err != nil {
			return err
		}
	}
}

func (s *Server) handle(ctx context.Context, req Request) (any, *Error) {
	emitEvent := func(ev Event) {
		s.seq++
		ev.Seq = s.seq
		_ = s.writeJSON(ev)
	}
	emitBinary := func(a BinaryAttachment) {
		if a.Header.SHA256 == "" {
			sum := sha256.Sum256(a.Data)
			a.Header.SHA256 = hex.EncodeToString(sum[:])
		}
		a.Header.ID = req.ID
		payload, err := EncodeBinary(a.Header, a.Data)
		if err == nil {
			_ = s.write(FrameBinary, payload)
		}
	}
	return s.handler.Handle(ctx, req, emitEvent, emitBinary)
}

// CloseWriter drops the writer reference after Serve returns.
func (s *Server) CloseWriter() {
	s.writeMu.Lock()
	s.writer = nil
	s.writeMu.Unlock()
}

func (s *Server) writeResponse(resp Response) error {
	data, err := json.Marshal(resp)
	if err != nil {
		data, _ = json.Marshal(Response{ID: resp.ID, OK: false, Error: &Error{Code: CodeInternal, MessageKey: "native.ipc.internal", Retryable: true}})
	}
	if len(data) > MaxJSONBytes {
		data, _ = json.Marshal(Response{ID: resp.ID, OK: false, Error: &Error{Code: CodeTooLarge, MessageKey: "native.ipc.result_too_large", Retryable: false}})
	}
	return s.write(FrameJSON, data)
}

func (s *Server) writeJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.write(FrameJSON, data)
}

func validateRequest(req *Request) *Error {
	bad := func(detail string) *Error {
		return &Error{Code: CodeInvalidRequest, MessageKey: "native.ipc.invalid_request", Detail: detail, Retryable: false}
	}
	if req.ID == "" || len(req.ID) > MaxRequestIDBytes || !utf8.ValidString(req.ID) {
		return bad("id must be 1..128 bytes")
	}
	if req.Method == "" || len(req.Method) > MaxMethodBytes || !utf8.ValidString(req.Method) {
		return bad("method must be 1..64 bytes")
	}
	return nil
}

// rememberID rejects a request ID seen before in this session. The set is bounded so a long
// session cannot grow memory without limit; the oldest ID is forgotten first.
func (s *Server) rememberID(id string) bool {
	if _, seen := s.recent[id]; seen {
		return false
	}
	if len(s.recentRing) < MaxRecentRequestIDs {
		s.recentRing = append(s.recentRing, id)
	} else {
		delete(s.recent, s.recentRing[s.recentIdx])
		s.recentRing[s.recentIdx] = id
		s.recentIdx = (s.recentIdx + 1) % MaxRecentRequestIDs
	}
	s.recent[id] = struct{}{}
	return true
}

// EventQueue is a bounded, coalescing queue for server events. Progress events coalesce by
// key, and terminal events are never dropped once accepted.
type EventQueue struct {
	mu       sync.Mutex
	maxCount int
	maxBytes int
	events   []Event
	bytes    int
	dropped  uint64
	coalesce map[string]int
}

func NewEventQueue(maxCount, maxBytes int) *EventQueue {
	if maxCount <= 0 {
		maxCount = 64
	}
	if maxBytes <= 0 {
		maxBytes = 256 << 10
	}
	return &EventQueue{maxCount: maxCount, maxBytes: maxBytes, coalesce: map[string]int{}}
}

// Push adds ev. When full, it drops the oldest non-terminal event, or rejects a non-terminal
// event when no droppable slot exists. Terminal events (Type ending in ".terminal") are kept.
func (q *EventQueue) Push(ev Event) bool {
	payload := len(ev.Payload) + len(ev.Type) + len(ev.RunID) + len(ev.JobID) + 64
	terminal := strings.HasSuffix(ev.Type, ".terminal") || strings.HasSuffix(ev.Type, ".error")
	q.mu.Lock()
	defer q.mu.Unlock()
	if key := ev.JobID + "|" + ev.Type; ev.JobID != "" && !terminal {
		if idx, ok := q.coalesce[key]; ok {
			q.bytes -= len(q.events[idx].Payload)
			q.events[idx] = ev
			q.bytes += len(ev.Payload)
			return true
		}
	}
	for len(q.events) >= q.maxCount || q.bytes+payload > q.maxBytes {
		drop := -1
		for i := range q.events {
			e := q.events[i]
			if !strings.HasSuffix(e.Type, ".terminal") && !strings.HasSuffix(e.Type, ".error") {
				drop = i
				break
			}
		}
		if drop < 0 {
			q.dropped++
			return false
		}
		q.removeLocked(drop)
	}
	q.events = append(q.events, ev)
	q.bytes += payload
	if key := ev.JobID + "|" + ev.Type; ev.JobID != "" && !terminal {
		q.coalesce[key] = len(q.events) - 1
	}
	return true
}

func (q *EventQueue) removeLocked(i int) {
	ev := q.events[i]
	q.bytes -= len(ev.Payload) + len(ev.Type) + len(ev.RunID) + len(ev.JobID) + 64
	if q.bytes < 0 {
		q.bytes = 0
	}
	q.events = append(q.events[:i], q.events[i+1:]...)
	for key, idx := range q.coalesce {
		switch {
		case idx == i:
			delete(q.coalesce, key)
		case idx > i:
			q.coalesce[key] = idx - 1
		}
	}
}

// Drain returns queued events in order and resets the queue.
func (q *EventQueue) Drain() []Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := append([]Event(nil), q.events...)
	q.events = nil
	q.bytes = 0
	q.coalesce = map[string]int{}
	return out
}

func (q *EventQueue) Dropped() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dropped
}

var _ = fmt.Sprintf
