package ws

import (
	"bytes"
	"encoding/json"
	"errors"
	"goim/internal/message"
	"io"
	"strings"
)

var (
	ErrInvalidFrame     = errors.New("invalid websocket frame")
	ErrUnknownFrameType = errors.New("unknown websocket frame type")
	ErrContentTooLarge  = errors.New("websocket frame content exceeds limit")
)

// ValidateClientFrame decodes and validates one client JSON frame. maxContentBytes
// applies only to SEND content and must be non-negative.
func ValidateClientFrame(data []byte, maxContentBytes int) (Frame, error) {
	var frame Frame
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&frame); err != nil {
		return Frame{}, ErrInvalidFrame
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Frame{}, ErrInvalidFrame
	}

	switch frame.Type {
	case TypeSend:
		if frame.ClientMessageID == "" || frame.ConversationID == 0 || strings.TrimSpace(frame.Content) == "" {
			return Frame{}, ErrInvalidFrame
		}
		if len([]byte(frame.Content)) > maxContentBytes {
			return Frame{}, ErrContentTooLarge
		}
		if message.ValidateSend(1, frame.ClientMessageID, frame.ConversationID, frame.Content) != nil {
			return Frame{}, ErrInvalidFrame
		}
	case TypePing:
	case TypeSync:
		if frame.ConversationID == 0 {
			return Frame{}, ErrInvalidFrame
		}
	default:
		return Frame{}, ErrUnknownFrameType
	}
	return frame, nil
}
