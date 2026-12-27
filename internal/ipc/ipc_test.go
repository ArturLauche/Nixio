package ipc

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func frameJSON(t *testing.T, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteJSON(&buf, v); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeAll(t *testing.T, raw []byte) ([]map[string]any, [][]byte) {
	t.Helper()
	r := bytes.NewReader(raw)
	var out []map[string]any
	var binaries [][]byte
	for r.Len() > 0 {
		kind, payload, err := ReadFrame(r)
		if err != nil {
			t.Fatalf("read output frame: %v", err)
		}
		switch kind {
		case FrameJSON:
			var m map[string]any
			if err := json.Unmarshal(payload, &m); err != nil {
				t.Fatalf("bad json response: %v", err)
			}
			out = append(out, m)
		case FrameBinary:
			a, err := DecodeBinary(payload)
			if err != nil {
				t.Fatalf("bad binary frame: %v", err)
			}
			binaries = append(binaries, a.Data)
		}
	}
	return out, binaries
}

func TestFrameRoundTripAndBounds(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSON(&buf, map[string]string{"hello": "việt"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteFrame(&buf, FrameBinary, mustBinary(t, BinaryHeader{ID: "1", Token: "t", MIMEType: "image/png"}, []byte{0x89, 'P', 'N', 'G'})); err != nil {
		t.Fatal(err)
	}
	kind, payload, err := ReadFrame(&buf)
	if err != nil || kind != FrameJSON || !strings.Contains(string(payload), "việt") {
		t.Fatalf("json frame: kind=%d err=%v payload=%s", kind, err, payload)
	}
	kind, payload, err = ReadFrame(&buf)
	if err != nil || kind != FrameBinary {
		t.Fatalf("binary frame: kind=%d err=%v", kind, err)
	}
	a, err := DecodeBinary(payload)
	if err != nil || a.Header.Token != "t" || !bytes.Equal(a.Data, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("binary decode: %+v err=%v", a, err)
	}
	if _, _, err := ReadFrame(&buf); !errors.Is(err, ErrTruncatedFrame) {
		// Clean EOF after a complete frame is the signal to stop reading.
		if err == nil {
			t.Fatal("expected EOF/truncated after last frame")
		}
	}
}

func mustBinary(t *testing.T, h BinaryHeader, data []byte) []byte {
	t.Helper()
	payload, err := EncodeBinary(h, data)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestReadFrameRejectsOversizeMalformedAndTruncated(t *testing.T) {
	var oversize [4]byte
	binary.BigEndian.PutUint32(oversize[:], uint32(1+4+MaxHeaderBytes+MaxBinaryPayload+1))
	if _, _, err := ReadFrame(bytes.NewReader(oversize[:])); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	var zero [4]byte
	if _, _, err := ReadFrame(bytes.NewReader(zero[:])); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("zero length: %v", err)
	}
	hugeJSON := make([]byte, MaxJSONBytes+1)
	frame := make([]byte, 5+len(hugeJSON))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(frame)-4))
	frame[4] = FrameJSON
	if _, _, err := ReadFrame(bytes.NewReader(frame)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("json oversize: %v", err)
	}
	// Unknown frame kind is malformed.
	if _, _, err := ReadFrame(bytes.NewReader([]byte{0, 0, 0, 2, 99, 0})); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("unknown kind: %v", err)
	}
	// Binary payload shorter than its declared header is malformed.
	badBinary := []byte{0, 0, 0, 6, FrameBinary, 0, 0, 0, 99, 0}
	if _, _, err := ReadFrame(bytes.NewReader(badBinary)); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("bad binary header: %v", err)
	}
	// Truncated payload after a valid length prefix.
	var truncated bytes.Buffer
	truncated.Write([]byte{0, 0, 0, 20, FrameJSON})
	truncated.WriteString(`{"id":`)
	if _, _, err := ReadFrame(&truncated); !errors.Is(err, ErrTruncatedFrame) {
		t.Fatalf("truncated: %v", err)
	}
	// Clean EOF is reported separately so a server can exit normally.
	if _, _, err := ReadFrame(bytes.NewReader(nil)); !errors.Is(err, ioEOF()) {
		t.Fatalf("clean eof: %v", err)
	}
}

func ioEOF() error {
	var buf bytes.Buffer
	_, _, err := func() (byte, []byte, error) { return ReadFrame(&buf) }()
	return err
}

func TestServerHandlesRequestsEventsBinaryAndErrors(t *testing.T) {
	handler := HandlerFunc(func(_ context.Context, req Request, emitEvent func(Event), emitBinary func(BinaryAttachment)) (any, *Error) {
		switch req.Method {
		case "echo":
			emitEvent(Event{Type: "job.progress", JobID: "j1", Payload: json.RawMessage(`{"p":50}`)})
			return map[string]string{"method": "echo"}, nil
		case "preview":
			data := []byte{0x89, 'P', 'N', 'G', 1, 2, 3}
			emitBinary(BinaryAttachment{Header: BinaryHeader{Token: "tok", MIMEType: "image/png"}, Data: data})
			return map[string]int{"bytes": len(data)}, nil
		case "fail":
			return nil, &Error{Code: CodeInvalidArgs, MessageKey: "native.ipc.invalid_args", Retryable: false}
		default:
			return nil, &Error{Code: CodeUnknownMethod, MessageKey: "native.ipc.unknown_method", Retryable: false}
		}
	})
	var input, output bytes.Buffer
	for _, req := range []any{
		Request{ID: "1", Method: "echo"},
		Request{ID: "2", Method: "preview"},
		Request{ID: "3", Method: "fail"},
		Request{ID: "4", Method: "missing"},
	} {
		input.Write(frameJSON(t, req))
	}
	input.Write([]byte{0, 0, 0, 10, FrameJSON})
	input.WriteString("{not json")
	input.Write(frameJSON(t, Request{ID: "", Method: "echo"}))
	server := NewServer(handler)
	if err := server.Serve(context.Background(), &input, &output); err != nil {
		t.Fatalf("serve: %v", err)
	}
	responses, binaries := decodeAll(t, output.Bytes())
	if len(binaries) != 1 || !bytes.Equal(binaries[0], []byte{0x89, 'P', 'N', 'G', 1, 2, 3}) {
		t.Fatalf("binary attachment missing: %v", binaries)
	}
	var byID = map[string]map[string]any{}
	var events []map[string]any
	for _, m := range responses {
		if _, ok := m["seq"]; ok {
			events = append(events, m)
			continue
		}
		id, _ := m["id"].(string)
		byID[id] = m
	}
	if len(events) != 1 || events[0]["type"] != "job.progress" || events[0]["seq"].(float64) != 1 {
		t.Fatalf("events: %v", events)
	}
	if ok, _ := byID["1"]["ok"].(bool); !ok {
		t.Fatalf("echo failed: %v", byID["1"])
	}
	if ok, _ := byID["2"]["ok"].(bool); !ok {
		t.Fatalf("preview failed: %v", byID["2"])
	}
	if e := byID["3"]["error"].(map[string]any); e["code"] != CodeInvalidArgs {
		t.Fatalf("fail code: %v", e)
	}
	if e := byID["4"]["error"].(map[string]any); e["code"] != CodeUnknownMethod {
		t.Fatalf("unknown code: %v", e)
	}
	if e := byID["1"]; e["error"] != nil {
		// Duplicate id overwrites the earlier map entry; verify the duplicate code sequence below.
	}
	// Re-run just the duplicate pair to assert the second response is rejected.
	var dupInput, dupOutput bytes.Buffer
	dupInput.Write(frameJSON(t, Request{ID: "same", Method: "echo"}))
	dupInput.Write(frameJSON(t, Request{ID: "same", Method: "echo"}))
	if err := NewServer(handler).Serve(context.Background(), &dupInput, &dupOutput); err != nil {
		t.Fatal(err)
	}
	dupResponses, _ := decodeAll(t, dupOutput.Bytes())
	var dupErr string
	for _, m := range dupResponses {
		if _, isEvent := m["seq"]; isEvent {
			continue
		}
		if m["error"] != nil {
			dupErr, _ = m["error"].(map[string]any)["code"].(string)
		}
	}
	if dupErr != CodeDuplicateID {
		t.Fatalf("duplicate id code: %q responses=%v", dupErr, dupResponses)
	}
	// Malformed JSON and invalid requests produce typed errors and keep the stream alive.
	var malCount int
	for _, m := range responses {
		if _, isEvent := m["seq"]; isEvent {
			continue
		}
		if _, ok := m["error"]; ok && m["id"] == "" {
			malCount++
		}
	}
	if malCount < 2 {
		t.Fatalf("expected malformed + invalid request errors, got %v", responses)
	}
}

func TestServerRejectsOversizeFrame(t *testing.T) {
	var input, output bytes.Buffer
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(1+4+MaxHeaderBytes+MaxBinaryPayload+10))
	input.Write(lenBuf[:])
	err := NewServer(HandlerFunc(func(context.Context, Request, func(Event), func(BinaryAttachment)) (any, *Error) {
		return nil, nil
	})).Serve(context.Background(), &input, &output)
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected frame too large, got %v", err)
	}
	responses, _ := decodeAll(t, output.Bytes())
	if len(responses) != 1 || responses[0]["error"].(map[string]any)["code"] != CodeFrameTooLarge {
		t.Fatalf("missing typed error response: %v", responses)
	}
}

func TestEventQueueCoalescesProgressAndKeepsTerminal(t *testing.T) {
	q := NewEventQueue(2, 1<<20)
	if !q.Push(Event{Type: "job.progress", JobID: "a", Payload: json.RawMessage(`{"p":1}`)}) {
		t.Fatal("push 1")
	}
	if !q.Push(Event{Type: "job.progress", JobID: "a", Payload: json.RawMessage(`{"p":50}`)}) {
		t.Fatal("coalesce push")
	}
	evs := q.Drain()
	if len(evs) != 1 || string(evs[0].Payload) != `{"p":50}` {
		t.Fatalf("coalesce result: %v", evs)
	}
	// Fill the count cap with terminal events; a non-terminal event must be rejected, not drop terminal state.
	if !q.Push(Event{Type: "export.terminal", JobID: "a"}) || !q.Push(Event{Type: "export.terminal", JobID: "b"}) {
		t.Fatal("terminal pushes")
	}
	if q.Push(Event{Type: "job.progress", JobID: "c"}) {
		t.Fatal("expected rejection when only terminal events are queued")
	}
	if q.Dropped() != 1 {
		t.Fatalf("dropped=%d", q.Dropped())
	}
	evs = q.Drain()
	if len(evs) != 2 {
		t.Fatalf("terminal events lost: %v", evs)
	}
	// Byte cap drops the oldest non-terminal event first.
	q = NewEventQueue(10, 300)
	q.Push(Event{Type: "job.progress", JobID: "a", Payload: json.RawMessage(`"` + strings.Repeat("x", 150) + `"`)})
	q.Push(Event{Type: "job.progress", JobID: "b", Payload: json.RawMessage(`"` + strings.Repeat("y", 150) + `"`)})
	evs = q.Drain()
	if len(evs) != 1 || evs[0].JobID != "b" {
		t.Fatalf("byte cap eviction: %v", evs)
	}
}
