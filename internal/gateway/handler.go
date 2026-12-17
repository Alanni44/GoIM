package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/auth"
	"goim/internal/conversation"
	"goim/internal/message"
	"goim/internal/observability"
	"goim/internal/presence"
	transportws "goim/internal/transport/ws"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	defaultOutboundCapacity = 64
	defaultContentLimit     = message.MaxContentBytes
	defaultIdleTimeout      = 60 * time.Second
	defaultMessageTimeout   = 3 * time.Second
	defaultPresenceTTL      = 30 * time.Second
)

// HandlerOptions controls per-client resource limits and the heartbeat policy.
type HandlerOptions struct {
	OutboundCapacity    int
	MaxContentBytes     int
	IdleTimeout         time.Duration
	HeartbeatInterval   time.Duration
	Clock               Clock
	CheckOrigin         func(*http.Request) bool
	MessageClient       imv1.MessageServiceClient
	ConversationService *conversation.Service
	MessageTimeout      time.Duration
	Presence            presence.Repository
	GatewayID           string
	PresenceTTL         time.Duration
	Metrics             *observability.Metrics
	Limiter             interface {
		Allow(context.Context, uint64) (bool, error)
	}
}

// NewHandler builds the authenticated WebSocket endpoint. It uses the same
// TokenVerifier and numeric principal convention as the HTTP API.
func NewHandler(manager *Manager, verifier auth.TokenVerifier, options HandlerOptions) gin.HandlerFunc {
	handler := newHandler(manager, verifier, options)
	return func(c *gin.Context) {
		handler.serve(c.Writer, c.Request)
	}
}

func newHandler(manager *Manager, verifier auth.TokenVerifier, options HandlerOptions) *handler {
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
	if options.MessageTimeout <= 0 {
		options.MessageTimeout = defaultMessageTimeout
	}
	if options.PresenceTTL <= 0 {
		options.PresenceTTL = defaultPresenceTTL
	}
	if options.Metrics == nil {
		options.Metrics = observability.NewMetrics()
	}
	manager.SetMetrics(options.Metrics)
	return &handler{
		manager:  manager,
		verifier: verifier,
		options:  options,
		upgrader: websocket.Upgrader{CheckOrigin: options.CheckOrigin},
	}
}

type handler struct {
	manager           *Manager
	verifier          auth.TokenVerifier
	options           HandlerOptions
	upgrader          websocket.Upgrader
	maintenanceMu     sync.Mutex
	sessions          map[*Connection]string
	maintenanceCancel context.CancelFunc
	maintenanceDone   chan struct{}
}

func (h *handler) serve(writer http.ResponseWriter, request *http.Request) {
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
	// JSON may encode each content byte as a six-byte escape. Bound the whole
	// message (including fragmented frames) before Gorilla allocates its payload.
	websocketConnection.SetReadLimit(6*int64(h.options.MaxContentBytes) + 4096)
	var connection *Connection
	lifecycleDone := make(chan struct{})
	defer close(lifecycleDone)
	userIDText := strconv.FormatUint(userID, 10)
	presenceLifecycle := newPresenceLifecycle(h.options.Presence, userIDText, h.options.GatewayID)
	connection = NewConnectionWithOptions(newConnectionID(), &gorillaWire{connection: websocketConnection}, ConnectionOptions{
		OutboundCapacity: h.options.OutboundCapacity,
		MaxContentBytes:  h.options.MaxContentBytes,
		Clock:            h.options.Clock,
		OnFrame: func(ctx context.Context, frame transportws.Frame) error {
			return h.handleFrame(ctx, userID, connection, frame)
		},
		OnUnregistered: presenceLifecycle.Cleanup,
		LifecycleDone:  lifecycleDone,
	})
	if err := h.manager.Register(userID, connection); err != nil {
		_ = websocketConnection.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "gateway registration failed"), time.Now().Add(time.Second))
		_ = websocketConnection.Close()
		return
	}
	h.options.Metrics.ConnectionOpened()
	defer func() { h.options.Metrics.ConnectionClosed(); h.manager.UnregisterConnection(userID, connection) }()
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	if h.options.Presence != nil {
		if err := h.options.Presence.Set(ctx, userIDText, h.options.GatewayID, h.options.PresenceTTL); err != nil {
			presenceLifecycle.Complete(false)
			connection.Close(NormalCloseCode, "presence registration failed")
			return
		}
		presenceLifecycle.Complete(true)
	} else {
		presenceLifecycle.Complete(false)
	}
	h.addSession(connection, userIDText)
	defer h.removeSession(connection)
	connection.Run(ctx)
}

// A handler owns one scanner for all its sockets. Its final session stops and
// joins the scanner, so tests and shutdown do not leak maintenance workers.
func (h *handler) addSession(conn *Connection, userID string) {
	h.maintenanceMu.Lock()
	defer h.maintenanceMu.Unlock()
	if len(h.sessions) == 0 {
		h.sessions = make(map[*Connection]string)
		ctx, cancel := context.WithCancel(context.Background())
		h.maintenanceCancel = cancel
		h.maintenanceDone = make(chan struct{})
		done := h.maintenanceDone
		go func() { defer close(done); h.scanSessions(ctx) }()
	}
	h.sessions[conn] = userID
}

func (h *handler) removeSession(conn *Connection) {
	h.maintenanceMu.Lock()
	delete(h.sessions, conn)
	var done chan struct{}
	if len(h.sessions) == 0 {
		h.maintenanceCancel()
		done = h.maintenanceDone
	}
	h.maintenanceMu.Unlock()
	if done != nil {
		<-done
	}
}

func (h *handler) scanSessions(ctx context.Context) {
	interval := h.options.HeartbeatInterval
	if interval <= 0 {
		interval = h.options.IdleTimeout / 2
	}
	if renewal := h.options.PresenceTTL / 3; interval > renewal {
		interval = renewal
	}
	if interval <= 0 {
		interval = time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		h.maintenanceMu.Lock()
		sessions := make(map[*Connection]string, len(h.sessions))
		for conn, user := range h.sessions {
			sessions[conn] = user
		}
		h.maintenanceMu.Unlock()
		users := make(map[string]struct{})
		for conn, user := range sessions {
			if !conn.IsClosed() && h.options.Clock.Now().Sub(conn.LastActive()) > h.options.IdleTimeout {
				conn.closeAsync(NormalCloseCode, "idle timeout")
			}
			if !conn.IsClosed() {
				users[user] = struct{}{}
			}
		}
		if h.options.Presence != nil {
			for user := range users {
				if ctx.Err() != nil {
					return
				}
				renewCtx, cancel := context.WithTimeout(ctx, time.Second)
				err := h.options.Presence.RenewIfOwned(renewCtx, user, h.options.GatewayID, h.options.PresenceTTL)
				cancel()
				if err != nil {
					// Missing or uncertain routes must not leave apparently healthy
					// sockets that cannot receive delivery. Reconnect registers anew.
					for conn, sessionUser := range sessions {
						if sessionUser == user {
							conn.closeAsync(websocket.CloseGoingAway, "presence unavailable; reconnect")
						}
					}
				}
			}
		}
	}
}

type presenceLifecycle struct {
	repository presence.Repository
	userID     string
	gatewayID  string
	ready      chan struct{}
	registered bool
}

func newPresenceLifecycle(repository presence.Repository, userID, gatewayID string) *presenceLifecycle {
	return &presenceLifecycle{repository: repository, userID: userID, gatewayID: gatewayID, ready: make(chan struct{})}
}

func (l *presenceLifecycle) Complete(registered bool) {
	l.registered = registered
	close(l.ready)
}

func (l *presenceLifecycle) Cleanup(last bool) {
	if !last {
		return
	}
	<-l.ready
	if !l.registered {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = l.repository.DeleteIfOwned(cleanupCtx, l.userID, l.gatewayID)
}

func (h *handler) handleFrame(ctx context.Context, userID uint64, connection *Connection, frame transportws.Frame) error {
	if frame.Type == transportws.TypePing {
		return connection.Enqueue(transportws.MessageFrame{Type: transportws.TypePong})
	}
	if frame.Type == transportws.TypeSync {
		return h.sync(ctx, userID, connection, frame)
	}
	if frame.Type != transportws.TypeSend {
		return nil
	}
	if h.options.MessageClient == nil {
		h.options.Metrics.SendRejected()
		return connection.Enqueue(transportws.MessageFrame{Type: transportws.TypeError, ClientMessageID: frame.ClientMessageID, Retryable: true})
	}
	if h.options.Limiter != nil {
		allowed, err := h.options.Limiter.Allow(ctx, userID)
		if err != nil || !allowed {
			h.options.Metrics.SendRejected()
			return connection.Enqueue(transportws.MessageFrame{Type: transportws.TypeError, ClientMessageID: frame.ClientMessageID, Retryable: err != nil})
		}
	}
	rpcCtx, cancel := context.WithTimeout(ctx, h.options.MessageTimeout)
	defer cancel()
	response, err := h.options.MessageClient.SendMessage(rpcCtx, &imv1.SendMessageRequest{
		SenderId:        userID,
		ClientMessageId: frame.ClientMessageID,
		ConversationId:  frame.ConversationID,
		Content:         frame.Content,
	})
	if err != nil {
		h.options.Metrics.SendRejected()
		retryable := true
		switch status.Code(err) {
		case codes.PermissionDenied, codes.Unauthenticated, codes.InvalidArgument, codes.AlreadyExists, codes.NotFound, codes.FailedPrecondition:
			retryable = false
		}
		return connection.Enqueue(transportws.MessageFrame{Type: transportws.TypeError, ClientMessageID: frame.ClientMessageID, Retryable: retryable})
	}
	h.options.Metrics.SendAccepted()
	return connection.Enqueue(transportws.MessageFrame{
		Type:            transportws.TypeACK,
		ClientMessageID: frame.ClientMessageID,
		MessageID:       response.GetMessageId(),
		Sequence:        response.GetSequence(),
	})
}

// sync emits the caller's authorized conversation history as normal MESSAGE
// frames. ListMessages enforces membership and returns ascending sequences.
func (h *handler) sync(ctx context.Context, userID uint64, connection *Connection, frame transportws.Frame) error {
	ctx, cancel := context.WithTimeout(ctx, h.options.MessageTimeout)
	defer cancel()
	if h.options.ConversationService == nil {
		return connection.Enqueue(transportws.MessageFrame{Type: transportws.TypeError, ConversationID: frame.ConversationID, Retryable: true})
	}
	messages, err := h.options.ConversationService.ListMessages(ctx, userID, frame.ConversationID, frame.AfterSequence, 100)
	if err != nil {
		return connection.Enqueue(transportws.MessageFrame{Type: transportws.TypeError, ConversationID: frame.ConversationID, Retryable: false})
	}
	for _, message := range messages {
		if err := connection.EnqueueWait(ctx, transportws.MessageFrame{
			Type:           transportws.TypeMessage,
			ConversationID: message.ConversationID,
			MessageID:      message.ID,
			Sequence:       message.Sequence,
			SenderID:       message.SenderID,
			Content:        message.Content,
		}); err != nil {
			return err
		}
	}
	return nil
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
