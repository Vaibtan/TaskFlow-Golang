package collab

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

// defaultSendQueue bounds the per-connection outbound buffer. A client
// that cannot keep up with this is disconnected (backpressure) and is
// expected to recover missed durable events via replay on reconnect.
const defaultSendQueue = 32

// TokenParser validates a raw bearer token into an identity. auth.Service
// satisfies this directly.
type TokenParser interface {
	ParseToken(raw string) (auth.Identity, error)
}

// Authorizer decides whether a user may subscribe to a project's stream.
// It returns a *ProtocolError (forbidden/not_found) when access is denied.
type Authorizer interface {
	AuthorizeProject(ctx context.Context, userID uuid.UUID, projectID string) error
}

type Server struct {
	tokens    TokenParser
	authz     Authorizer
	bus       redisbus.Bus
	docs      DocumentStore
	presence  PresenceStore
	log       *slog.Logger
	hub       *hub
	docHub    *docHub
	sendQueue int
}

type ServerOption func(*Server)

func WithLogger(log *slog.Logger) ServerOption {
	return func(s *Server) {
		if log != nil {
			s.log = log
		}
	}
}

func WithSendQueue(n int) ServerOption {
	return func(s *Server) {
		if n > 0 {
			s.sendQueue = n
		}
	}
}

func NewServer(tokens TokenParser, authz Authorizer, bus redisbus.Bus, opts ...ServerOption) *Server {
	s := &Server{
		tokens:    tokens,
		authz:     authz,
		bus:       bus,
		log:       slog.Default(),
		sendQueue: defaultSendQueue,
	}
	for _, opt := range opts {
		opt(s)
	}
	s.hub = newHub(bus, s.log)
	s.docHub = newDocHub(bus, s.log)
	return s
}

// Handler exposes the WebSocket endpoint. Operational endpoints
// (health/readyz/metrics) are mounted by the cmd binary.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.serveWS)
	return mux
}

func tokenFromRequest(r *http.Request) string {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	raw := tokenFromRequest(r)
	if raw == "" {
		http.Error(w, "missing bearer token", http.StatusUnauthorized)
		return
	}
	identity, err := s.tokens.ParseToken(raw)
	if err != nil {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
	if err != nil {
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	conn := newConn(wsConn, s.sendQueue)
	go conn.writeLoop(ctx)

	// Close the socket at JWT expiry (#33): no in-band token refresh;
	// the client reconnects with a fresh token and replays/catches up.
	if !identity.ExpiresAt.IsZero() {
		timer := time.AfterFunc(time.Until(identity.ExpiresAt), func() {
			s.reply(conn, ErrorOutbound(CodeUnauthenticated, "token expired"))
			cancel()
		})
		defer timer.Stop()
	}

	defer s.hub.removeAll(conn)
	defer s.docHub.removeAll(conn)
	defer wsConn.CloseNow()
	// Declared last so it runs first (LIFO): clear presence while the
	// connection's doc subscriptions are still tracked.
	defer s.clearPresence(conn)

	s.readLoop(ctx, conn, identity)
}

func (s *Server) readLoop(ctx context.Context, conn *conn, identity auth.Identity) {
	for {
		_, data, err := conn.ws.Read(ctx)
		if err != nil {
			return
		}

		msg, decodeErr := DecodeInbound(data)
		if decodeErr != nil {
			s.reply(conn, outboundFromError(decodeErr))
			continue
		}

		switch msg.Type {
		case TypeSubscribe:
			if err := s.authz.AuthorizeProject(ctx, identity.UserID, msg.ProjectID); err != nil {
				s.reply(conn, outboundFromError(err))
				continue
			}
			if err := s.hub.subscribe(ctx, msg.ProjectID, conn); err != nil {
				s.reply(conn, outboundFromError(err))
				continue
			}
			s.reply(conn, ackOutbound(TypeSubscribed, msg.ProjectID))
		case TypeUnsubscribe:
			s.hub.unsubscribe(msg.ProjectID, conn)
			s.reply(conn, ackOutbound(TypeUnsubscribed, msg.ProjectID))
		case TypeDocSubscribe:
			s.handleDocSubscribe(ctx, conn, identity, msg)
		case TypeDocUnsubscribe:
			s.docHub.unsubscribe(msg.TaskID, conn)
			s.reply(conn, docUnsubscribedOutbound(msg.TaskID))
		case TypeDocUpdate:
			s.handleDocUpdate(ctx, conn, identity, msg)
		case TypeDocPresence:
			s.handleDocPresence(ctx, conn, msg)
		}
	}
}

// reply enqueues a control frame; a client too slow to accept even acks
// is treated as backpressure and disconnected.
func (s *Server) reply(conn *conn, out Outbound) {
	encoded, err := json.Marshal(out)
	if err != nil {
		return
	}
	if !conn.enqueue(encoded) {
		conn.closeWithBackpressure()
	}
}

func outboundFromError(err error) Outbound {
	var protoErr *ProtocolError
	if errors.As(err, &protoErr) {
		return ErrorOutbound(protoErr.Code, protoErr.Message)
	}
	return ErrorOutbound(CodeInternalError, "internal error")
}

const writeTimeout = 10 * time.Second
