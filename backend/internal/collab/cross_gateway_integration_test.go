//go:build integration
// +build integration

package collab_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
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

func redisURL() string {
	if v := os.Getenv("TASKFLOW_TEST_REDIS_URL"); v != "" {
		return v
	}
	return "redis://127.0.0.1:6379/0"
}

func redisGateway(t *testing.T, tokens collab.TokenParser, authz collab.Authorizer) *httptest.Server {
	t.Helper()
	bus, err := redisbus.NewRedisBus(redisURL())
	if err != nil {
		t.Fatalf("redis bus: %v", err)
	}
	t.Cleanup(func() { bus.Close() })
	ts := httptest.NewServer(collab.NewServer(tokens, authz, bus).Handler())
	t.Cleanup(ts.Close)
	return ts
}

// Two independent gateway instances backed by the same Redis must both
// deliver a relayed project event to their local subscribers.
func TestRedisPubSubFansOutAcrossGatewayInstances(t *testing.T) {
	user := auth.Identity{UserID: uuid.New()}
	projectUUID := uuid.New()
	projectID := projectUUID.String()

	tokens := fakeTokens{"tok": user}
	authz := fakeAuthz{allow: map[uuid.UUID]map[string]bool{user.UserID: {projectID: true}}}

	gatewayA := redisGateway(t, tokens, authz)
	gatewayB := redisGateway(t, tokens, authz)

	connA := dialAuthed(t, gatewayA, "tok")
	connB := dialAuthed(t, gatewayB, "tok")

	for _, c := range []*websocket.Conn{connA, connB} {
		sendFrame(t, c, collab.Inbound{V: 1, Type: collab.TypeSubscribe, ProjectID: projectID})
		if out := readOutbound(t, c); out.Type != collab.TypeSubscribed {
			t.Fatalf("expected subscribed ack, got %+v", out)
		}
	}

	publisher, err := redisbus.NewRedisBus(redisURL())
	if err != nil {
		t.Fatalf("publisher bus: %v", err)
	}
	defer publisher.Close()

	eventID := uuid.New()
	envelope, _ := json.Marshal(relay.Envelope{
		EventID:       eventID,
		AggregateType: events.AggregateProject,
		AggregateID:   projectUUID,
		EventType:     events.TypeTaskUpdated,
		Payload:       json.RawMessage(`{"task_id":"t-9"}`),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := publisher.Publish(ctx, relay.Channel(events.AggregateProject, projectUUID), envelope); err != nil {
		t.Fatalf("publish: %v", err)
	}

	for name, c := range map[string]*websocket.Conn{"gatewayA": connA, "gatewayB": connB} {
		out := readOutbound(t, c)
		if out.Type != collab.TypeEvent || out.ProjectID != projectID {
			t.Fatalf("%s: expected event frame, got %+v", name, out)
		}
		var got relay.Envelope
		if err := json.Unmarshal(out.Event, &got); err != nil {
			t.Fatalf("%s: unmarshal event: %v", name, err)
		}
		if got.EventID != eventID {
			t.Fatalf("%s: expected event id %s, got %s", name, eventID, got.EventID)
		}
	}
}
