package message

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const MaxClientMessageIDBytes = 191

// MySQL TEXT stores at most 65535 bytes, not 65536.
const MaxContentBytes = 65535

var ErrInvalidMessage = errors.New("invalid message")
var ErrIdempotencyConflict = errors.New("client message ID already used for a different request")

func ValidateSend(senderID uint64, key string, conversationID uint64, content string) error {
	if senderID == 0 || conversationID == 0 || strings.TrimSpace(key) == "" || len(key) > MaxClientMessageIDBytes || !utf8.ValidString(key) || strings.TrimSpace(content) == "" || len(content) > MaxContentBytes || !utf8.ValidString(content) {
		return ErrInvalidMessage
	}
	return nil
}
