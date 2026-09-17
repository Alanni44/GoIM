package ws

import (
	"errors"
	"testing"
)

func TestValidateClientFrameAcceptsSendPingAndSync(t *testing.T) {
	tests := []struct {
		name string
		json string
		want FrameType
	}{
		{"send", `{"type":"SEND","client_message_id":"client-1","conversation_id":9,"content":"hello"}`, TypeSend},
		{"ping", `{"type":"PING"}`, TypePing},
		{"sync", `{"type":"SYNC","conversation_id":9,"after_sequence":7}`, TypeSync},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			frame, err := ValidateClientFrame([]byte(test.json), 16)
			if err != nil {
				t.Fatalf("ValidateClientFrame() error = %v", err)
			}
			if frame.Type != test.want {
				t.Fatalf("frame.Type = %q, want %q", frame.Type, test.want)
			}
		})
	}
}

func TestValidateClientFrameRejectsUnknownType(t *testing.T) {
	_, err := ValidateClientFrame([]byte(`{"type":"UNKNOWN"}`), 16)
	if !errors.Is(err, ErrUnknownFrameType) {
		t.Fatalf("ValidateClientFrame() error = %v, want ErrUnknownFrameType", err)
	}
}

func TestValidateClientFrameRejectsOversizedSendContent(t *testing.T) {
	_, err := ValidateClientFrame([]byte(`{"type":"SEND","client_message_id":"client-1","conversation_id":9,"content":"hello"}`), 4)
	if !errors.Is(err, ErrContentTooLarge) {
		t.Fatalf("ValidateClientFrame() error = %v, want ErrContentTooLarge", err)
	}
}

func TestValidateClientFrameRejectsTrailingJSONValue(t *testing.T) {
	_, err := ValidateClientFrame([]byte(`{"type":"PING"} {"type":"PING"}`), 16)
	if !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("ValidateClientFrame() error = %v, want ErrInvalidFrame", err)
	}
}
