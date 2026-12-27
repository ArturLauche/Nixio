package ipc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

var (
	ErrMalformedFrame = errors.New(CodeMalformedFrame)
	ErrFrameTooLarge  = errors.New(CodeFrameTooLarge)
	ErrTruncatedFrame = errors.New("ipc: truncated frame")
)

// ReadFrame reads one length-prefixed frame and enforces the byte caps before allocating.
func ReadFrame(r io.Reader) (byte, []byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return 0, nil, io.EOF
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, nil, ErrTruncatedFrame
		}
		return 0, nil, err
	}
	total := binary.BigEndian.Uint32(lenBuf[:])
	if total == 0 {
		return 0, nil, ErrMalformedFrame
	}
	// Hard ceiling covers the largest valid frame: kind + 4-byte header length + header + binary payload.
	if int64(total) > int64(1+4+MaxHeaderBytes+MaxBinaryPayload) {
		return 0, nil, ErrFrameTooLarge
	}
	buf := make([]byte, total)
	if _, err := io.ReadFull(r, buf); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, nil, ErrTruncatedFrame
		}
		return 0, nil, err
	}
	kind := buf[0]
	payload := buf[1:]
	switch kind {
	case FrameJSON:
		if len(payload) > MaxJSONBytes {
			return 0, nil, ErrFrameTooLarge
		}
		return kind, payload, nil
	case FrameBinary:
		if len(payload) < 4 {
			return 0, nil, ErrMalformedFrame
		}
		headerLen := int(binary.BigEndian.Uint32(payload[:4]))
		if headerLen <= 0 || headerLen > MaxHeaderBytes || 4+headerLen > len(payload) {
			return 0, nil, ErrMalformedFrame
		}
		if len(payload)-(4+headerLen) > MaxBinaryPayload {
			return 0, nil, ErrFrameTooLarge
		}
		return kind, payload, nil
	default:
		return 0, nil, fmt.Errorf("%w: unknown frame kind %d", ErrMalformedFrame, kind)
	}
}

// WriteFrame writes one complete frame with a single Write call to keep frames atomic on a pipe.
func WriteFrame(w io.Writer, kind byte, payload []byte) error {
	if len(payload) > MaxBinaryPayload+MaxHeaderBytes+4 {
		return ErrFrameTooLarge
	}
	frame := make([]byte, 4+1+len(payload))
	binary.BigEndian.PutUint32(frame[:4], uint32(1+len(payload)))
	frame[4] = kind
	copy(frame[5:], payload)
	_, err := w.Write(frame)
	return err
}

// WriteJSON encodes v as one FrameJSON.
func WriteJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(data) > MaxJSONBytes {
		return ErrFrameTooLarge
	}
	return WriteFrame(w, FrameJSON, data)
}

// EncodeBinary builds the payload for a FrameBinary.
func EncodeBinary(h BinaryHeader, data []byte) ([]byte, error) {
	h.Length = len(data)
	header, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	if len(header) > MaxHeaderBytes {
		return nil, ErrFrameTooLarge
	}
	payload := make([]byte, 4+len(header)+len(data))
	binary.BigEndian.PutUint32(payload[:4], uint32(len(header)))
	copy(payload[4:], header)
	copy(payload[4+len(header):], data)
	return payload, nil
}

// DecodeBinary parses a FrameBinary payload into header + bytes.
func DecodeBinary(payload []byte) (BinaryAttachment, error) {
	if len(payload) < 4 {
		return BinaryAttachment{}, ErrMalformedFrame
	}
	headerLen := int(binary.BigEndian.Uint32(payload[:4]))
	if headerLen <= 0 || headerLen > MaxHeaderBytes || 4+headerLen > len(payload) {
		return BinaryAttachment{}, ErrMalformedFrame
	}
	var header BinaryHeader
	if err := json.Unmarshal(payload[4:4+headerLen], &header); err != nil {
		return BinaryAttachment{}, fmt.Errorf("%w: %v", ErrMalformedFrame, err)
	}
	data := payload[4+headerLen:]
	if header.Length != len(data) {
		return BinaryAttachment{}, fmt.Errorf("%w: header length mismatch", ErrMalformedFrame)
	}
	return BinaryAttachment{Header: header, Data: data}, nil
}
