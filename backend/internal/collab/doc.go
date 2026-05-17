package collab

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collabdoc"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

// DocumentStore is the durable collaborative-document seam the gateway
// depends on. *collabdoc.Service satisfies it. The gateway never decodes
// CRDT payloads (#58); it persists before broadcast/ack (#24).
type DocumentStore interface {
	Authorize(ctx context.Context, identity auth.Identity, taskID uuid.UUID) error
	Load(ctx context.Context, identity auth.Identity, taskID uuid.UUID, afterSeq int64) (collabdoc.State, error)
	Append(ctx context.Context, identity auth.Identity, taskID uuid.UUID, req collabdoc.AppendRequest) (collabdoc.Document, error)
}

// WithDocuments wires the document store enabling the doc.* protocol.
// Without it, doc.* frames are rejected as unsupported.
func WithDocuments(store DocumentStore) ServerOption {
	return func(s *Server) {
		if store != nil {
			s.docs = store
		}
	}
}

func docStateOutbound(state collabdoc.State) *DocState {
	updates := make([]DocUpdate, 0, len(state.Updates))
	for _, u := range state.Updates {
		updates = append(updates, DocUpdate{Seq: u.Seq, Kind: u.Kind, Payload: u.Payload})
	}
	return &DocState{
		Version:          state.Version,
		Text:             state.Text,
		Snapshot:         state.Snapshot,
		SnapshotKind:     state.SnapshotKind,
		SnapshotVersion:  state.SnapshotVersion,
		Updates:          updates,
		SnapshotFallback: state.SnapshotFallback,
	}
}

// docError maps a collabdoc/httpx error to a typed protocol error so the
// client sees a stable code (forbidden/not_found/...) instead of a leak.
func docError(err error) *ProtocolError {
	var protoErr *ProtocolError
	if errors.As(err, &protoErr) {
		return protoErr
	}
	var apiErr *httpx.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case http.StatusForbidden:
			return NewProtocolError(CodeForbidden, "no access to document")
		case http.StatusNotFound:
			return NewProtocolError(CodeNotFound, "unknown task")
		case http.StatusBadRequest:
			return NewProtocolError(CodeInvalidMessage, apiErr.Error())
		}
	}
	return NewProtocolError(CodeInternalError, "internal error")
}

func (s *Server) handleDocSubscribe(ctx context.Context, conn *conn, identity auth.Identity, msg Inbound) {
	if s.docs == nil {
		s.reply(conn, ErrorOutbound(CodeInvalidMessage, "document protocol is not enabled"))
		return
	}
	taskID, err := uuid.Parse(msg.TaskID)
	if err != nil {
		s.reply(conn, ErrorOutbound(CodeNotFound, "unknown task"))
		return
	}
	// Authorize before joining the fanout so an unauthorized connection
	// is never attached to the task's broadcast stream, even briefly.
	if err := s.docs.Authorize(ctx, identity, taskID); err != nil {
		s.reply(conn, outboundFromError(docError(err)))
		return
	}
	// Subscribe before Load so an update committed during Load is not
	// missed; a live update that also appears in Load's replay is safe
	// because Yjs update application is idempotent.
	if err := s.docHub.subscribe(ctx, taskID, conn); err != nil {
		s.reply(conn, outboundFromError(docError(err)))
		return
	}
	state, err := s.docs.Load(ctx, identity, taskID, msg.AfterSeq)
	if err != nil {
		s.docHub.unsubscribe(msg.TaskID, conn)
		s.reply(conn, outboundFromError(docError(err)))
		return
	}
	s.reply(conn, docSubscribedOutbound(msg.TaskID, docStateOutbound(state)))
}

func (s *Server) handleDocUpdate(ctx context.Context, conn *conn, identity auth.Identity, msg Inbound) {
	if s.docs == nil {
		s.reply(conn, ErrorOutbound(CodeInvalidMessage, "document protocol is not enabled"))
		return
	}
	taskID, err := uuid.Parse(msg.TaskID)
	if err != nil {
		s.reply(conn, ErrorOutbound(CodeNotFound, "unknown task"))
		return
	}
	// Persist synchronously before acknowledging or broadcasting (#24).
	doc, err := s.docs.Append(ctx, identity, taskID, collabdoc.AppendRequest{
		Kind:         "yjs",
		Payload:      msg.Update,
		Text:         msg.Text,
		SnapshotKind: msg.SnapshotKind,
		Snapshot:     msg.Snapshot,
	})
	if err != nil {
		s.reply(conn, outboundFromError(docError(err)))
		return
	}
	// Acknowledge the durable write before fanout. The writer may receive
	// its own Redis echo, but its ack is queued first on this connection.
	s.reply(conn, docAckOutbound(msg.TaskID, msg.ClientMsgID, doc.Version))
	// Broadcast only the incremental CRDT update to subscribers (#61:
	// gateway publishes to Redis directly). The full snapshot is durably
	// persisted by Append for reconnect/hydrate but is deliberately NOT
	// rebroadcast: live peers converge by applying the incremental update
	// (#4), and re-applying a peer's full state on the live path would
	// destroy concurrent edits. Snapshot delivery is the doc.subscribed
	// (hydrate) path's responsibility only.
	if frame, mErr := json.Marshal(docUpdateOutbound(msg.TaskID, doc.Version, "yjs", msg.Update, "", nil)); mErr == nil {
		if pErr := s.bus.Publish(ctx, docChannel(taskID), frame); pErr != nil {
			s.log.Warn("collab: doc update broadcast failed", "task_id", msg.TaskID, "error", pErr)
		}
	}
}

// handleDocPresence broadcasts ephemeral cursor/typing/presence to the
// task's other subscribers. It is fire-and-forget (#31): never persisted
// (#14), never acknowledged, and dropped if the sender is not subscribed.
func (s *Server) handleDocPresence(ctx context.Context, conn *conn, msg Inbound) {
	taskID, err := uuid.Parse(msg.TaskID)
	if err != nil || !conn.isTrackingDoc(msg.TaskID) {
		return
	}
	if s.presence != nil {
		if pErr := s.presence.Set(ctx, taskID, conn.id, msg.Presence, presenceTTL); pErr != nil {
			s.log.Warn("collab: presence store set failed", "task_id", msg.TaskID, "error", pErr)
		}
	}
	if frame, mErr := json.Marshal(docPresenceOutbound(msg.TaskID, conn.id, msg.Presence)); mErr == nil {
		if pErr := s.bus.Publish(ctx, presenceChannel(taskID), frame); pErr != nil {
			s.log.Warn("collab: presence broadcast failed", "task_id", msg.TaskID, "error", pErr)
		}
	}
}

// clearPresence runs on disconnect: it removes this connection's Redis
// presence entries and broadcasts a null-presence tombstone so live
// peers drop the cursor immediately (the TTL is the crash fallback).
func (s *Server) clearPresence(conn *conn) {
	docs := conn.trackedDocs()
	if len(docs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, id := range docs {
		taskID, err := uuid.Parse(id)
		if err != nil {
			continue
		}
		if s.presence != nil {
			if cErr := s.presence.Clear(ctx, taskID, conn.id); cErr != nil {
				s.log.Warn("collab: presence clear failed", "task_id", id, "error", cErr)
			}
		}
		if frame, mErr := json.Marshal(docPresenceOutbound(id, conn.id, nil)); mErr == nil {
			_ = s.bus.Publish(ctx, presenceChannel(taskID), frame)
		}
	}
}
