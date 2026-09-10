//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type frame struct {
	Type            string `json:"type"`
	ClientMessageID string `json:"client_message_id,omitempty"`
	ConversationID  uint64 `json:"conversation_id,omitempty"`
	Content         string `json:"content,omitempty"`
	MessageID       uint64 `json:"message_id,omitempty"`
	Sequence        uint64 `json:"sequence,omitempty"`
}

type historyResponse struct {
	Messages []struct {
		Sequence uint64 `json:"sequence"`
	} `json:"messages"`
}

func TestCompleteLoopAcrossTwoGateways(t *testing.T) {
	senderURL, senderToken := required(t, "GOIM_GATEWAY_1_WS", "GOIM_SENDER_TOKEN")
	recipientURL, recipientToken := required(t, "GOIM_GATEWAY_2_WS", "GOIM_RECIPIENT_TOKEN")
	historyURL, historyToken := required(t, "GOIM_HISTORY_URL", "GOIM_RECIPIENT_TOKEN")
	conversationID, err := strconv.ParseUint(os.Getenv("GOIM_CONVERSATION_ID"), 10, 64)
	if err != nil || conversationID == 0 {
		t.Skip("set GOIM_CONVERSATION_ID to run the complete-loop acceptance test")
	}

	recipient := dial(t, recipientURL, recipientToken)
	defer recipient.Close()
	sender := dial(t, senderURL, senderToken)
	defer sender.Close()
	if err := sender.WriteJSON(frame{Type: "SEND", ClientMessageID: "acceptance-online", ConversationID: conversationID, Content: "online"}); err != nil {
		t.Fatal(err)
	}
	ack := readUntil(t, sender, "ACK")
	if ack.Sequence == 0 || ack.MessageID == 0 {
		t.Fatalf("ACK = %+v, want persisted message ID and sequence", ack)
	}
	received := readUntil(t, recipient, "MESSAGE")
	if received.MessageID != ack.MessageID || received.Sequence != ack.Sequence {
		t.Fatalf("MESSAGE = %+v, want ACK message %+v", received, ack)
	}

	// Closing the recipient makes the next message offline. Synchronization is
	// performed through the documented history endpoint until gateway SYNC has a
	// server implementation.
	_ = recipient.Close()
	if err := sender.WriteJSON(frame{Type: "SEND", ClientMessageID: "acceptance-offline", ConversationID: conversationID, Content: "offline"}); err != nil {
		t.Fatal(err)
	}
	offlineAck := readUntil(t, sender, "ACK")
	history := fetchHistory(t, historyURL, historyToken)
	if !containsOrdered(history, ack.Sequence, offlineAck.Sequence) {
		t.Fatalf("history sequences = %v, want ordered online=%d then offline=%d", history, ack.Sequence, offlineAck.Sequence)
	}
}

func required(t *testing.T, names ...string) (string, string) {
	t.Helper()
	values := make([]string, len(names))
	for index, name := range names {
		values[index] = os.Getenv(name)
		if values[index] == "" {
			t.Skipf("set %s to run the complete-loop acceptance test", name)
		}
	}
	return values[0], values[1]
}

func dial(t *testing.T, endpoint, token string) *websocket.Conn {
	t.Helper()
	connection, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func readUntil(t *testing.T, connection *websocket.Conn, want string) frame {
	t.Helper()
	if err := connection.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		var response frame
		if err := connection.ReadJSON(&response); err != nil {
			t.Fatal(err)
		}
		if response.Type == want {
			return response
		}
	}
}

func fetchHistory(t *testing.T, endpoint, token string) []uint64 {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("history status = %s", response.Status)
	}
	var payload historyResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	sequences := make([]uint64, 0, len(payload.Messages))
	for _, message := range payload.Messages {
		sequences = append(sequences, message.Sequence)
	}
	return sequences
}

func containsOrdered(values []uint64, first, second uint64) bool {
	firstIndex, secondIndex := -1, -1
	for index, value := range values {
		if value == first {
			firstIndex = index
		}
		if value == second {
			secondIndex = index
		}
	}
	return firstIndex >= 0 && secondIndex > firstIndex && sort.SliceIsSorted(values, func(i, j int) bool { return values[i] < values[j] })
}
