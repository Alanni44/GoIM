//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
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
	AfterSequence   uint64 `json:"after_sequence,omitempty"`
}

type registeredUser struct {
	ID uint64 `json:"id"`
}

type registerResponse struct {
	User registeredUser `json:"user"`
}

type loginResponse struct {
	Token string `json:"token"`
}

type conversationResponse struct {
	Conversation struct {
		ID uint64 `json:"id"`
	} `json:"conversation"`
}

type historyResponse struct {
	Messages []struct {
		Sequence uint64 `json:"sequence"`
	} `json:"messages"`
}

func TestCompleteLoopAcrossTwoGateways(t *testing.T) {
	apiURL := required(t, "GOIM_API_URL")
	senderURL := required(t, "GOIM_GATEWAY_1_WS")
	recipientURL := required(t, "GOIM_GATEWAY_2_WS")
	suffix := strings.ReplaceAll(time.Now().UTC().Format("20060102150405.000000000"), ".", "")
	_, senderToken := registerAndLogin(t, apiURL, "sender-"+suffix+"@example.test")
	recipientUser, recipientToken := registerAndLogin(t, apiURL, "recipient-"+suffix+"@example.test")
	conversationID := createDirect(t, apiURL, senderToken, recipientUser.ID)

	recipientConnection := dial(t, recipientURL, recipientToken)
	defer recipientConnection.Close()
	senderConnection := dial(t, senderURL, senderToken)
	defer senderConnection.Close()
	if err := senderConnection.WriteJSON(frame{Type: "SEND", ClientMessageID: "acceptance-online", ConversationID: conversationID, Content: "online"}); err != nil {
		t.Fatal(err)
	}
	ack := readUntil(t, senderConnection, "ACK")
	if ack.Sequence == 0 || ack.MessageID == 0 {
		t.Fatalf("ACK = %+v, want persisted message ID and sequence", ack)
	}
	received := readUntil(t, recipientConnection, "MESSAGE")
	if received.MessageID != ack.MessageID || received.Sequence != ack.Sequence {
		t.Fatalf("MESSAGE = %+v, want ACK message %+v", received, ack)
	}

	// Closing the recipient makes the next message offline. Both the documented
	// history endpoint and gateway SYNC must return the persisted sequence.
	_ = recipientConnection.Close()
	if err := senderConnection.WriteJSON(frame{Type: "SEND", ClientMessageID: "acceptance-offline", ConversationID: conversationID, Content: "offline"}); err != nil {
		t.Fatal(err)
	}
	offlineAck := readUntil(t, senderConnection, "ACK")
	history := fetchHistory(t, apiURL+"/v1/conversations/"+strconv.FormatUint(conversationID, 10)+"/messages", recipientToken)
	if !containsOrdered(history, ack.Sequence, offlineAck.Sequence) {
		t.Fatalf("history sequences = %v, want ordered online=%d then offline=%d", history, ack.Sequence, offlineAck.Sequence)
	}

	offlineRecipient := dial(t, recipientURL, recipientToken)
	defer offlineRecipient.Close()
	if err := offlineRecipient.WriteJSON(frame{Type: "SYNC", ConversationID: conversationID, AfterSequence: ack.Sequence}); err != nil {
		t.Fatal(err)
	}
	synced := readUntil(t, offlineRecipient, "MESSAGE")
	if synced.MessageID != offlineAck.MessageID || synced.Sequence != offlineAck.Sequence || synced.Content != "offline" {
		t.Fatalf("SYNC MESSAGE = %+v, want offline ACK message %+v", synced, offlineAck)
	}
}

func required(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Skipf("set %s to run the complete-loop acceptance test", name)
	}
	return value
}

func registerAndLogin(t *testing.T, apiURL, email string) (registeredUser, string) {
	t.Helper()
	response := postJSON(t, apiURL+"/v1/auth/register", "", `{"email":"`+email+`","password":"correct horse","display_name":"Acceptance"}`)
	if response.StatusCode != http.StatusCreated {
		response.Body.Close()
		t.Fatalf("register status = %s", response.Status)
	}
	var registered registerResponse
	if err := json.NewDecoder(response.Body).Decode(&registered); err != nil {
		response.Body.Close()
		t.Fatal(err)
	}
	response.Body.Close()
	response = postJSON(t, apiURL+"/v1/auth/login", "", `{"email":"`+email+`","password":"correct horse"}`)
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		t.Fatalf("login status = %s", response.Status)
	}
	var login loginResponse
	if err := json.NewDecoder(response.Body).Decode(&login); err != nil {
		response.Body.Close()
		t.Fatal(err)
	}
	response.Body.Close()
	if registered.User.ID == 0 || login.Token == "" {
		t.Fatalf("register/login = %+v / %+v, want user ID and token", registered, login)
	}
	return registered.User, login.Token
}

func createDirect(t *testing.T, apiURL, token string, peerID uint64) uint64 {
	t.Helper()
	response := postJSON(t, apiURL+"/v1/conversations/direct", token, `{"peer_id":`+strconv.FormatUint(peerID, 10)+`}`)
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create direct status = %s", response.Status)
	}
	var payload conversationResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.Conversation.ID == 0 {
		t.Fatalf("create direct response = %+v, want conversation ID", payload)
	}
	return payload.Conversation.ID
}

func postJSON(t *testing.T, endpoint, token, body string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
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
