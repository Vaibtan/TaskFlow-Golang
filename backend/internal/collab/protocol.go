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
	TypeSubscribe      = "subscribe"
	TypeUnsubscribe    = "unsubscribe"
	TypeDocSubscribe   = "doc.subscribe"
	TypeDocUnsubscribe = "doc.unsubscribe"
	TypeDocUpdate      = "doc.update"
	TypeDocPresence    = "doc.presence"
)

// Outbound message types (gateway to client).
const (
	TypeSubscribed      = "subscribed"
	TypeUnsubscribed    = "unsubscribed"
	TypeEvent           = "event"
	TypeError           = "error"
	TypeDocSubscribed   = "doc.subscribed"
	TypeDocUnsubscribed = "doc.unsubscribed"
	TypeDocAck          = "doc.ack"
	// TypeDocUpdate is reused outbound: a peer's persisted update is
	// broadcast to other subscribers under the same type string.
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

// Inbound is a decoded client frame. Board fields (project_id) and
// document fields (task_id, after_seq, ...) share one envelope (#32, #60).
type Inbound struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	ProjectID string `json:"project_id"`
	TaskID    string `json:"task_id"`
	AfterSeq  int64  `json:"after_seq"`
	// ClientMsgID correlates a durable doc.update with its doc.ack (#31).
	ClientMsgID string `json:"client_msg_id"`
	// Update is the opaque binary CRDT update; JSON-encoded as base64 (#58).
	Update []byte `json:"update"`
	// Snapshot is the writer's full current document state in SnapshotKind
	// format. For WebSocket collaboration this is a Yjs state update.
	Snapshot     []byte `json:"snapshot"`
	SnapshotKind string `json:"snapshot_kind"`
	// Text is the client-supplied full Markdown projection (#58: server
	// never decodes the CRDT, the writer always supplies the projection).
	Text string `json:"text"`
	// Presence is opaque ephemeral state (cursor/selection/typing). It is
	// never persisted (#14) and is broadcast fire-and-forget (#31).
	Presence json.RawMessage `json:"presence"`
}

// DocUpdate is the wire form of one persisted document log entry.
type DocUpdate struct {
	Seq     int64  `json:"seq"`
	Kind    string `json:"kind"`
	Payload []byte `json:"payload"`
}

// DocState hydrates an editor on doc.subscribed (#10): the latest
// projection/version plus either the replayed tail of updates or, when
// SnapshotFallback is set, the snapshot to reset from.
type DocState struct {
	Version          int64       `json:"version"`
	Text             string      `json:"text"`
	Snapshot         []byte      `json:"snapshot,omitempty"`
	SnapshotKind     string      `json:"snapshot_kind,omitempty"`
	SnapshotVersion  int64       `json:"snapshot_version"`
	Updates          []DocUpdate `json:"updates"`
	SnapshotFallback bool        `json:"snapshot_fallback"`
}

// Outbound is a gateway frame. Board fields and document fields
// (task_id, doc, seq, ...) share one versioned envelope (#32, #60).
type Outbound struct {
	V            int             `json:"v"`
	Type         string          `json:"type"`
	ProjectID    string          `json:"project_id,omitempty"`
	Code         string          `json:"code,omitempty"`
	Message      string          `json:"message,omitempty"`
	Event        json.RawMessage `json:"event,omitempty"`
	TaskID       string          `json:"task_id,omitempty"`
	ClientMsgID  string          `json:"client_msg_id,omitempty"`
	Seq          int64           `json:"seq,omitempty"`
	Kind         string          `json:"kind,omitempty"`
	Update       []byte          `json:"update,omitempty"`
	Snapshot     []byte          `json:"snapshot,omitempty"`
	SnapshotKind string          `json:"snapshot_kind,omitempty"`
	Doc          *DocState       `json:"doc,omitempty"`
	Presence     json.RawMessage `json:"presence,omitempty"`
	// Origin is the sender's connection identity (#30) on presence
	// frames so clients can attribute and filter their own echo.
	Origin string `json:"origin,omitempty"`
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
	case TypeDocSubscribe, TypeDocUnsubscribe, TypeDocUpdate, TypeDocPresence:
		if msg.TaskID == "" {
			return Inbound{}, NewProtocolError(CodeInvalidMessage, fmt.Sprintf("%s requires task_id", msg.Type))
		}
		if msg.Type == TypeDocUpdate {
			if msg.ClientMsgID == "" {
				return Inbound{}, NewProtocolError(CodeInvalidMessage, "doc.update requires client_msg_id")
			}
			if len(msg.Update) == 0 {
				return Inbound{}, NewProtocolError(CodeInvalidMessage, "doc.update requires update")
			}
			if len(msg.Snapshot) == 0 {
				return Inbound{}, NewProtocolError(CodeInvalidMessage, "doc.update requires snapshot")
			}
			if msg.SnapshotKind != "yjs" {
				return Inbound{}, NewProtocolError(CodeInvalidMessage, "doc.update requires yjs snapshot_kind")
			}
		}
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

func docSubscribedOutbound(taskID string, doc *DocState) Outbound {
	return Outbound{V: ProtocolVersion, Type: TypeDocSubscribed, TaskID: taskID, Doc: doc}
}

func docUnsubscribedOutbound(taskID string) Outbound {
	return Outbound{V: ProtocolVersion, Type: TypeDocUnsubscribed, TaskID: taskID}
}

func docAckOutbound(taskID, clientMsgID string, seq int64) Outbound {
	return Outbound{V: ProtocolVersion, Type: TypeDocAck, TaskID: taskID, ClientMsgID: clientMsgID, Seq: seq}
}

func docUpdateOutbound(taskID string, seq int64, kind string, payload []byte, snapshotKind string, snapshot []byte) Outbound {
	return Outbound{
		V:            ProtocolVersion,
		Type:         TypeDocUpdate,
		TaskID:       taskID,
		Seq:          seq,
		Kind:         kind,
		Update:       payload,
		SnapshotKind: snapshotKind,
		Snapshot:     snapshot,
	}
}

func docPresenceOutbound(taskID, origin string, presence json.RawMessage) Outbound {
	return Outbound{V: ProtocolVersion, Type: TypeDocPresence, TaskID: taskID, Origin: origin, Presence: presence}
}
