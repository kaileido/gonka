package stream

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/productscience/inference/stream/streamv1"
)

const lengthPrefixBytes = 4

// MaxFrameBytes bounds the length a frame may announce, so a corrupt prefix cannot make a reader allocate without limit.
const MaxFrameBytes = 1 << 30

// MaxResumeRequestBytes bounds the length of the one message a reader sends.
const MaxResumeRequestBytes = 64

type marshaler interface{ Marshal() ([]byte, error) }

type unmarshaler interface{ Unmarshal([]byte) error }

// WriteFrame writes frame with a 4-byte big-endian length prefix in one write.
func WriteFrame(writer io.Writer, frame *streamv1.Frame) error {
	return writeMessage(writer, frame, MaxFrameBytes)
}

// ReadFrame reads one length-prefixed frame.
func ReadFrame(reader io.Reader) (*streamv1.Frame, error) {
	frame := &streamv1.Frame{}
	if err := readMessage(reader, frame, MaxFrameBytes); err != nil {
		return nil, err
	}
	return frame, nil
}

// WriteResumeRequest writes the message a reader sends first.
func WriteResumeRequest(writer io.Writer, request *streamv1.ResumeRequest) error {
	return writeMessage(writer, request, MaxResumeRequestBytes)
}

// ReadResumeRequest reads the message a reader sends first.
func ReadResumeRequest(reader io.Reader) (*streamv1.ResumeRequest, error) {
	request := &streamv1.ResumeRequest{}
	if err := readMessage(reader, request, MaxResumeRequestBytes); err != nil {
		return nil, err
	}
	return request, nil
}

func writeMessage(writer io.Writer, message marshaler, maxBytes int) error {
	payload, err := message.Marshal()
	if err != nil {
		return fmt.Errorf("marshal message: %w", err)
	}
	if len(payload) > maxBytes {
		return fmt.Errorf("message is %d bytes, the limit is %d", len(payload), maxBytes)
	}
	buffer := make([]byte, lengthPrefixBytes+len(payload))
	binary.BigEndian.PutUint32(buffer, uint32(len(payload))) //nolint:gosec // bounded by maxBytes above
	copy(buffer[lengthPrefixBytes:], payload)
	if _, err := writer.Write(buffer); err != nil {
		return fmt.Errorf("write message: %w", err)
	}
	return nil
}

func readMessage(reader io.Reader, message unmarshaler, maxBytes int) error {
	var prefix [lengthPrefixBytes]byte
	if _, err := io.ReadFull(reader, prefix[:]); err != nil {
		return fmt.Errorf("read length prefix: %w", err)
	}
	length := binary.BigEndian.Uint32(prefix[:])
	if int64(length) > int64(maxBytes) {
		return fmt.Errorf("message announces %d bytes, the limit is %d", length, maxBytes)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return fmt.Errorf("read message body: %w", err)
	}
	if err := message.Unmarshal(payload); err != nil {
		return fmt.Errorf("unmarshal message: %w", err)
	}
	return nil
}
