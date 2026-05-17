package collabdoc

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/dbtx"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

// Update is one persisted entry of the append-only document log. Payload
// is opaque to the server (#58): Phase 17 writes kind="text", Phase 18
// writes kind="yjs" binary CRDT updates over the WebSocket.
type Update struct {
	Seq     int64  `json:"seq"`
	Kind    string `json:"kind"`
	Payload []byte `json:"payload"`
}

// State is everything an editor needs to (re)hydrate after a (re)connect
// (#10): the latest projection/version plus either the tail of updates
// after the client's last seen seq (replay) or, when those were
// compacted away, the snapshot to reset from (SnapshotFallback).
type State struct {
	Version          int64
	Text             string
	Snapshot         []byte
	SnapshotKind     string
	SnapshotVersion  int64
	Updates          []Update
	SnapshotFallback bool
}

// AppendRequest is one durable document write. Payload is the incremental
// opaque update; Snapshot is the writer's full current document state in
// the same format as SnapshotKind. The server stores both opaquely.
type AppendRequest struct {
	Kind         string
	Payload      []byte
	Text         string
	SnapshotKind string
	Snapshot     []byte
}

// Append persists one opaque update before any broadcast/ack (#24/#58):
// it authorizes the writer (owner or assignee, #56), locks the task then
// the document row (Phase 17 lock order), appends the update under the
// given kind, reprojects from the client-supplied Markdown text, advances
// the version, applies the count-based snapshot/compaction policy (#23),
// and refreshes the scalar tasks.description projection (#7).
func (s *Service) Append(ctx context.Context, identity auth.Identity, taskID uuid.UUID, req AppendRequest) (Document, error) {
	req = normalizeAppendRequest(req)
	return dbtx.InTx(ctx, s.db, func(tx pgx.Tx) (Document, error) {
		if err := s.authorizeWriteAndLockTask(ctx, tx, identity, taskID); err != nil {
			return Document{}, err
		}
		if err := ensureDocument(ctx, tx, taskID); err != nil {
			return Document{}, err
		}

		var (
			documentID      uuid.UUID
			seq             int64
			snapshotVersion int64
		)
		if err := tx.QueryRow(ctx, `
			select id, update_seq, snapshot_version from collab_documents where task_id = $1 for update
		`, taskID).Scan(&documentID, &seq, &snapshotVersion); err != nil {
			return Document{}, err
		}
		seq++

		if _, err := tx.Exec(ctx, `
			insert into collab_document_updates (document_id, seq, kind, payload, actor_id)
			values ($1, $2, $3, $4, $5)
		`, documentID, seq, req.Kind, req.Payload, identity.UserID); err != nil {
			return Document{}, err
		}

		var doc Document
		if err := tx.QueryRow(ctx, `
			update collab_documents
			set text_projection = $2,
			    update_seq = $3,
			    updated_at = now()
			where id = $1
			returning text_projection, update_seq, updated_at
		`, documentID, req.Text, seq).Scan(&doc.Text, &doc.Version, &doc.UpdatedAt); err != nil {
			return Document{}, err
		}

		// The WebSocket writer supplies a full causal snapshot on every
		// durable write (the server is not a CRDT authority and cannot
		// fold Yjs updates itself, #58), so snapshot_version tracks
		// update_seq and the count-based shouldSnapshot policy below only
		// governs the legacy REST/text path that omits a snapshot.
		if len(req.Snapshot) > 0 {
			if _, err := tx.Exec(ctx, `
				update collab_documents
				set snapshot = $2, snapshot_version = $3, snapshot_kind = $4
				where id = $1
			`, documentID, req.Snapshot, seq, req.SnapshotKind); err != nil {
				return Document{}, err
			}
		} else if shouldSnapshot(seq, snapshotVersion) {
			if _, err := tx.Exec(ctx, `
				update collab_documents
				set snapshot = convert_to($2, 'UTF8'), snapshot_version = $3, snapshot_kind = 'text'
				where id = $1
			`, documentID, req.Text, seq); err != nil {
				return Document{}, err
			}
		}
		if len(req.Snapshot) > 0 || shouldSnapshot(seq, snapshotVersion) {
			if cutoff := compactionCutoff(seq); cutoff > 0 {
				if _, err := tx.Exec(ctx, `
					delete from collab_document_updates
					where document_id = $1 and seq <= $2
				`, documentID, cutoff); err != nil {
					return Document{}, err
				}
			}
		}

		commandTag, err := tx.Exec(ctx, `
			update tasks
			set description = nullif($2, ''),
			    updated_at = now()
			where id = $1
		`, taskID, req.Text)
		if err != nil {
			return Document{}, err
		}
		if commandTag.RowsAffected() != 1 {
			return Document{}, httpx.NotFoundError()
		}
		return doc, nil
	})
}

// Authorize is a lightweight read-access check (project visibility, #29)
// with no lazy creation, snapshot read, or row lock. The gateway calls
// it before joining a task's fanout so an unauthorized connection is
// never attached to the broadcast stream (Load re-checks under lock).
func (s *Service) Authorize(ctx context.Context, identity auth.Identity, taskID uuid.UUID) error {
	var allowed bool
	if err := s.db.QueryRow(ctx, `
		select
			exists(
				select 1 from projects p
				where p.id = t.project_id and (
					p.owner_id = $2
					or exists(select 1 from workspace_members m where m.workspace_id = p.workspace_id and m.user_id = $2)
					or exists(select 1 from tasks a where a.project_id = p.id and a.assignee_id = $2)
				)
			)
		from tasks t
		where t.id = $1
	`, taskID, identity.UserID).Scan(&allowed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFoundError()
		}
		return err
	}
	if !allowed {
		return httpx.ForbiddenError()
	}
	return nil
}

// Load authorizes read (project visibility, #29), lazily creates the
// document (#28), and returns the state to hydrate an editor: replay of
// the updates after afterSeq when the log still covers that range, or a
// snapshot fallback (#10) when those updates were compacted away.
func (s *Service) Load(ctx context.Context, identity auth.Identity, taskID uuid.UUID, afterSeq int64) (State, error) {
	return dbtx.InTx(ctx, s.db, func(tx pgx.Tx) (State, error) {
		if err := s.authorizeReadAndLockTask(ctx, tx, identity, taskID); err != nil {
			return State{}, err
		}
		if err := ensureDocument(ctx, tx, taskID); err != nil {
			return State{}, err
		}

		var (
			documentID uuid.UUID
			st         State
		)
		if err := tx.QueryRow(ctx, `
			select id, text_projection, update_seq, snapshot, snapshot_kind, snapshot_version
			from collab_documents
			where task_id = $1
		`, taskID).Scan(&documentID, &st.Text, &st.Version, &st.Snapshot, &st.SnapshotKind, &st.SnapshotVersion); err != nil {
			return State{}, err
		}

		var minRetained int64
		if err := tx.QueryRow(ctx, `
			select coalesce(min(seq), 0) from collab_document_updates where document_id = $1
		`, documentID).Scan(&minRetained); err != nil {
			return State{}, err
		}

		from := afterSeq
		if !replayUsable(afterSeq, minRetained, st.Version) {
			st.SnapshotFallback = true
			from = st.SnapshotVersion
		}

		rows, err := tx.Query(ctx, `
			select seq, kind, payload
			from collab_document_updates
			where document_id = $1 and seq > $2
			order by seq
		`, documentID, from)
		if err != nil {
			return State{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var u Update
			if err := rows.Scan(&u.Seq, &u.Kind, &u.Payload); err != nil {
				return State{}, err
			}
			st.Updates = append(st.Updates, u)
		}
		if err := rows.Err(); err != nil {
			return State{}, err
		}
		return st, nil
	})
}

// replayUsable reports whether a client at afterSeq can be brought
// current by replaying the retained log, given the lowest seq still
// present (minRetainedSeq; 0 when the log is empty) and the latest
// version. False means the caller must fall back to the snapshot.
func replayUsable(afterSeq, minRetainedSeq, version int64) bool {
	if afterSeq >= version {
		return true // already current; nothing to replay
	}
	if minRetainedSeq == 0 {
		return true // empty log; no updates can have been missed
	}
	return afterSeq+1 >= minRetainedSeq
}

func normalizeAppendRequest(req AppendRequest) AppendRequest {
	if req.Kind == "" {
		req.Kind = "text"
	}
	if req.SnapshotKind == "" {
		req.SnapshotKind = req.Kind
	}
	if req.Kind == "text" && len(req.Payload) == 0 {
		req.Payload = []byte(req.Text)
	}
	if req.SnapshotKind == "text" && len(req.Snapshot) == 0 {
		req.Snapshot = []byte(req.Text)
	}
	return req
}
