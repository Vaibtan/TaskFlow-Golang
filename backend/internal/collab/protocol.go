// Package collab is the realtime collaboration gateway: it authenticates
// WebSocket connections, authorizes per-project subscriptions, fans out
// relayed project events from the bus to local connections, and applies
// bounded per-connection backpressure.
package collab

import (
	"encoding/json"
	"fmt"
)

// ProtocolVersion is the single supported envelope version. Clients that
// send another version are rejected so the contract can evolve safely.
const ProtocolVersion = 1

// Inbound message types (client to gateway).
const (
	TypeSubscribe   = "subscribe"
	TypeUnsubscribe = "unsubscribe"
)

// Outbound message types (gateway to client).
const (
	TypeSubscribed   = "subscribed"
	TypeUnsubscribed = "unsubscribed"
	TypeEvent        = "event"
	TypeError        = "error"
)

// Protocol error codes. Stable, machine-readable set per the design
// decision log so clients can act (retry, re-auth, resync) predictably.
const (
	CodeInvalidMessage  = "invalid_message"
	CodeUnauthenticated = "unauthenticated"
	CodeForbidden       = "forbidden"
	CodeNotFound        = "not_found"
	CodeConflict        = "conflict"
	CodeRateLimited     = "rate_limited"
	CodeBackpressure    = "backpressure"
	CodeResyncRequired  = "resync_required"
	CodeInternalError   = "internal_error"
)

// ProtocolError is a typed error that maps to an error outbound frame.
type ProtocolError struct {
	Code    string
	Message string
}

func (e *ProtocolError) Error() string {
	return fmt.Sprintf("collab protocol error: %s: %s", e.Code, e.Message)
}

// NewProtocolError builds a typed protocol error for the given stable code.
func NewProtocolError(code, message string) *ProtocolError {
	return &ProtocolError{Code: code, Message: message}
}

// Inbound is a decoded client frame.
type Inbound struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	ProjectID string `json:"project_id"`
}

// Outbound is a gateway frame.
type Outbound struct {
	V         int             `json:"v"`
	Type      string          `json:"type"`
	ProjectID string          `json:"project_id,omitempty"`
	Code      string          `json:"code,omitempty"`
	Message   string          `json:"message,omitempty"`
	Event     json.RawMessage `json:"event,omitempty"`
}

// DecodeInbound parses and validates a client frame.
func DecodeInbound(raw []byte) (Inbound, error) {
	var msg Inbound
	if err := json.Unmarshal(raw, &msg); err != nil {
		return Inbound{}, NewProtocolError(CodeInvalidMessage, "message is not valid JSON")
	}
	if msg.V != ProtocolVersion {
		return Inbound{}, NewProtocolError(CodeInvalidMessage, fmt.Sprintf("unsupported protocol version %d", msg.V))
	}
	switch msg.Type {
	case TypeSubscribe, TypeUnsubscribe:
	default:
		return Inbound{}, NewProtocolError(CodeInvalidMessage, fmt.Sprintf("unsupported message type %q", msg.Type))
	}
	return msg, nil
}

// ErrorOutbound builds an error frame.
func ErrorOutbound(code, message string) Outbound {
	return Outbound{V: ProtocolVersion, Type: TypeError, Code: code, Message: message}
}

func ackOutbound(msgType, projectID string) Outbound {
	return Outbound{V: ProtocolVersion, Type: msgType, ProjectID: projectID}
}

func eventOutbound(projectID string, event json.RawMessage) Outbound {
	return Outbound{V: ProtocolVersion, Type: TypeEvent, ProjectID: projectID, Event: event}
}
