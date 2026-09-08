package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"goim/internal/auth"
)

const (
	defaultOutboundCapacity = 64
	defaultContentLimit     = 64 * 1024
	defaultIdleTimeout      = 60 * time.Second
)

// HandlerOptions controls per-client resource limits and the heartbeat policy.
type HandlerOptions struct {
	OutboundCapacity  int
	MaxContentBytes   int
	IdleTimeout       time.Duration
	HeartbeatInterval time.Duration
	Clock             Clock
	CheckOrigin       func(*http.Request) bool
}

// NewHandler builds the authenticated WebSocket endpoint. It uses the same
// TokenVerifier and numeric principal convention as the HTTP API.
func NewHandler(manager *Manager, verifier auth.TokenVerifier, options HandlerOptions) http.Handler {
	if manager == nil {
		manager = NewManager()
	}
	if options.OutboundCapacity < 1 {
		options.OutboundCapacity = defaultOutboundCapacity
	}
	if options.MaxContentBytes < 1 {
		options.MaxContentBytes = defaultContentLimit
	}
	if options.IdleTimeout < 1 {
		options.IdleTimeout = defaultIdleTimeout
	}
	if options.Clock == nil {
		options.Clock = realClock{}
	}
	return &handler{
		manager:  manager,
		verifier: verifier,
		options:  options,
		upgrader: websocket.Upgrader{CheckOrigin: options.CheckOrigin},
	}
}

type handler struct {
	manager  *Manager
	verifier auth.TokenVerifier
	options  HandlerOptions
	upgrader websocket.Upgrader
}

func (h *handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	userID, ok := h.userID(request)
	if !ok {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !websocket.IsWebSocketUpgrade(request) {
		http.Error(writer, "websocket upgrade required", http.StatusUpgradeRequired)
		return
	}
	websocketConnection, err := h.upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	connection := NewConnectionWithOptions(newConnectionID(), &gorillaWire{connection: websocketConnection}, ConnectionOptions{
		OutboundCapacity: h.options.OutboundCapacity,
		MaxContentBytes:  h.options.MaxContentBytes,
		Clock:            h.options.Clock,
	})
	if err := h.manager.Register(userID, connection); err != nil {
		_ = websocketConnection.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "gateway registration failed"), time.Now().Add(time.Second))
		_ = websocketConnection.Close()
		return
	}
	defer h.manager.UnregisterConnection(userID, connection)

	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	monitorDone := make(chan struct{})
	monitor := NewHeartbeatMonitor(h.options.Clock, h.options.IdleTimeout)
	go func() {
		defer close(monitorDone)
		monitor.Run(ctx, connection, h.options.HeartbeatInterval)
	}()
	connection.Run(ctx)
	cancel()
	<-monitorDone
}

func (h *handler) userID(request *http.Request) (uint64, bool) {
	if h.verifier == nil {
		return 0, false
	}
	parts := strings.Fields(request.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return 0, false
	}
	userID, err := h.verifier.Verify(parts[1])
	return userID, err == nil && userID != 0
}

type gorillaWire struct {
	connection *websocket.Conn
	closeOnce  sync.Once
}

func (w *gorillaWire) ReadMessage() ([]byte, error) {
	messageType, data, err := w.connection.ReadMessage()
	if err != nil {
		return nil, err
	}
	if messageType != websocket.TextMessage {
		return nil, websocket.ErrReadLimit
	}
	return data, nil
}

func (w *gorillaWire) WriteMessage(data []byte) error {
	return w.connection.WriteMessage(websocket.TextMessage, data)
}

func (w *gorillaWire) Close(code int, reason string) error {
	var closeErr error
	w.closeOnce.Do(func() {
		closeErr = w.connection.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
		if err := w.connection.Close(); closeErr == nil {
			closeErr = err
		}
	})
	return closeErr
}

func newConnectionID() string {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(bytes[:])
}
