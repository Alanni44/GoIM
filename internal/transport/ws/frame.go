// Package ws defines the JSON frames exchanged with gateway clients.
package ws

// FrameType identifies the operation requested by a client or emitted by a gateway.
type FrameType string

const (
	TypeSend    FrameType = "SEND"
	TypePing    FrameType = "PING"
	TypeSync    FrameType = "SYNC"
	TypePong    FrameType = "PONG"
	TypeMessage FrameType = "MESSAGE"
	TypeACK     FrameType = "ACK"
	TypeError   FrameType = "ERROR"
)

// Frame is a client-originated JSON frame.
type Frame struct {
	Type            FrameType `json:"type"`
	ClientMessageID string    `json:"client_message_id,omitempty"`
	ConversationID  uint64    `json:"conversation_id,omitempty"`
	Content         string    `json:"content,omitempty"`
	AfterSequence   uint64    `json:"after_sequence,omitempty"`
}

// MessageFrame is a server-originated message delivery frame.
type MessageFrame struct {
	Type            FrameType `json:"type"`
	ClientMessageID string    `json:"client_message_id,omitempty"`
	ConversationID  uint64    `json:"conversation_id,omitempty"`
	MessageID       uint64    `json:"message_id"`
	Sequence        uint64    `json:"sequence,omitempty"`
	SenderID        uint64    `json:"sender_id,omitempty"`
	Content         string    `json:"content,omitempty"`
	Retryable       bool      `json:"retryable,omitempty"`
}
