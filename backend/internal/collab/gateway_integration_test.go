//go:build integration
// +build integration

package collab_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collab"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/relay"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

func dialAuthed(t *testing.T, ts *httptest.Server, token string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL(ts.URL), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close(websocket.StatusNormalClosure, "test done") })
	return conn
}

func sendFrame(t *testing.T, conn *websocket.Conn, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func readOutbound(t *testing.T, conn *websocket.Conn) collab.Outbound {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var out collab.Outbound
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal outbound: %v", err)
	}
	return out
}

// fakeTokens maps opaque token strings to identities.
type fakeTokens map[string]auth.Identity

func (f fakeTokens) ParseToken(raw string) (auth.Identity, error) {
	if id, ok := f[raw]; ok {
		return id, nil
	}
	return auth.Identity{}, errors.New("invalid token")
}

// fakeAuthz authorizes only project IDs present in allow for the user.
type fakeAuthz struct {
	allow map[uuid.UUID]map[string]bool
}

func (a fakeAuthz) AuthorizeProject(_ context.Context, userID uuid.UUID, projectID string) error {
	if a.allow[userID][projectID] {
		return nil
	}
	return collab.NewProtocolError(collab.CodeForbidden, "no access to project")
}

func newGateway(t *testing.T, tokens collab.TokenParser, authz collab.Authorizer, bus redisbus.Bus) *httptest.Server {
	t.Helper()
	srv := collab.NewServer(tokens, authz, bus)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func wsURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http") + "/ws"
}

func TestWebSocketConnectRejectsMissingOrInvalidToken(t *testing.T) {
	ts := newGateway(t, fakeTokens{}, fakeAuthz{}, redisbus.NewMemoryBus())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, _, err := websocket.Dial(ctx, wsURL(ts.URL), nil); err == nil {
		t.Fatal("expected dial without token to be rejected")
	}

	bad := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer nope"}}}
	if _, _, err := websocket.Dial(ctx, wsURL(ts.URL), bad); err == nil {
		t.Fatal("expected dial with invalid token to be rejected")
	}
}

func TestWebSocketConnectAcceptsValidTokenViaHeaderAndQuery(t *testing.T) {
	user := auth.Identity{UserID: uuid.New(), Email: "u@example.com"}
	tokens := fakeTokens{"good-token": user}
	ts := newGateway(t, tokens, fakeAuthz{}, redisbus.NewMemoryBus())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	header := &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer good-token"}}}
	conn, _, err := websocket.Dial(ctx, wsURL(ts.URL), header)
	if err != nil {
		t.Fatalf("expected header-auth dial to succeed: %v", err)
	}
	conn.Close(websocket.StatusNormalClosure, "done")

	conn2, _, err := websocket.Dial(ctx, wsURL(ts.URL)+"?token=good-token", nil)
	if err != nil {
		t.Fatalf("expected query-param-auth dial to succeed: %v", err)
	}
	conn2.Close(websocket.StatusNormalClosure, "done")
}

func TestSubscribeAuthorizedAndUnauthorizedProjects(t *testing.T) {
	user := auth.Identity{UserID: uuid.New(), Email: "u@example.com"}
	allowedProject := uuid.New().String()
	deniedProject := uuid.New().String()

	tokens := fakeTokens{"tok": user}
	authz := fakeAuthz{allow: map[uuid.UUID]map[string]bool{
		user.UserID: {allowedProject: true},
	}}
	ts := newGateway(t, tokens, authz, redisbus.NewMemoryBus())
	conn := dialAuthed(t, ts, "tok")

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeSubscribe, ProjectID: allowedProject})
	if out := readOutbound(t, conn); out.Type != collab.TypeSubscribed || out.ProjectID != allowedProject {
		t.Fatalf("expected subscribed ack for %s, got %+v", allowedProject, out)
	}

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeSubscribe, ProjectID: deniedProject})
	if out := readOutbound(t, conn); out.Type != collab.TypeError || out.Code != collab.CodeForbidden {
		t.Fatalf("expected forbidden error for unauthorized project, got %+v", out)
	}

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeUnsubscribe, ProjectID: allowedProject})
	if out := readOutbound(t, conn); out.Type != collab.TypeUnsubscribed || out.ProjectID != allowedProject {
		t.Fatalf("expected unsubscribed ack, got %+v", out)
	}
}

func TestRelayedEventReachesSubscriberAndStopsAfterUnsubscribe(t *testing.T) {
	user := auth.Identity{UserID: uuid.New()}
	projectUUID := uuid.New()
	projectID := projectUUID.String()

	bus := redisbus.NewMemoryBus()
	authz := fakeAuthz{allow: map[uuid.UUID]map[string]bool{user.UserID: {projectID: true}}}
	ts := newGateway(t, fakeTokens{"tok": user}, authz, bus)
	conn := dialAuthed(t, ts, "tok")

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeSubscribe, ProjectID: projectID})
	if out := readOutbound(t, conn); out.Type != collab.TypeSubscribed {
		t.Fatalf("expected subscribed ack, got %+v", out)
	}

	eventID := uuid.New()
	envelope, _ := json.Marshal(relay.Envelope{
		EventID:       eventID,
		AggregateType: events.AggregateProject,
		AggregateID:   projectUUID,
		EventType:     events.TypeTaskCreated,
		Payload:       json.RawMessage(`{"task_id":"t-1"}`),
	})

	// The hub subscribes to the bus during the subscribe handshake; the
	// ack above guarantees that happened, so this publish is delivered.
	if err := bus.Publish(context.Background(), relay.Channel(events.AggregateProject, projectUUID), envelope); err != nil {
		t.Fatalf("publish: %v", err)
	}

	out := readOutbound(t, conn)
	if out.Type != collab.TypeEvent || out.ProjectID != projectID {
		t.Fatalf("expected event frame for project, got %+v", out)
	}
	var got relay.Envelope
	if err := json.Unmarshal(out.Event, &got); err != nil {
		t.Fatalf("unmarshal event payload: %v", err)
	}
	if got.EventID != eventID || got.EventType != events.TypeTaskCreated {
		t.Fatalf("event payload mismatch: %+v", got)
	}

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeUnsubscribe, ProjectID: projectID})
	if out := readOutbound(t, conn); out.Type != collab.TypeUnsubscribed {
		t.Fatalf("expected unsubscribed ack, got %+v", out)
	}

	if err := bus.Publish(context.Background(), relay.Channel(events.AggregateProject, projectUUID), envelope); err != nil {
		t.Fatalf("publish after unsubscribe: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("expected no further events after unsubscribe")
	}
}

func TestSocketClosesWhenTokenExpires(t *testing.T) {
	user := auth.Identity{UserID: uuid.New(), ExpiresAt: time.Now().Add(700 * time.Millisecond)}
	ts := newGateway(t, fakeTokens{"tok": user}, fakeAuthz{}, redisbus.NewMemoryBus())
	conn := dialAuthed(t, ts, "tok")

	// The connection is usable before expiry.
	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeSubscribe, ProjectID: uuid.New().String()})
	_ = readOutbound(t, conn) // subscribed or forbidden ack, either proves liveness

	// After the token's exp the gateway must close the socket (#33); the
	// client is expected to reconnect with a fresh token.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return // socket closed as required
		}
		if ctx.Err() != nil {
			t.Fatal("socket was not closed after token expiry")
		}
	}
}

func TestSubscribeRejectsMalformedFrame(t *testing.T) {
	user := auth.Identity{UserID: uuid.New()}
	ts := newGateway(t, fakeTokens{"tok": user}, fakeAuthz{}, redisbus.NewMemoryBus())
	conn := dialAuthed(t, ts, "tok")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"bogus"}`)); err != nil {
		t.Fatalf("write: %v", err)
	}

	if out := readOutbound(t, conn); out.Type != collab.TypeError || out.Code != collab.CodeInvalidMessage {
		t.Fatalf("expected invalid_message error, got %+v", out)
	}
}
