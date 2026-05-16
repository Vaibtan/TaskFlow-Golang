// Package collabdoc owns the durable collaborative task-description
// document model (design decisions #4, #5, #7, #23, #28, #56, #58). The
// server is a persistence coordinator, not a CRDT merge authority: it
// stores opaque updates plus a snapshot and a denormalized Markdown
// text projection, and keeps tasks.description as the scalar projection.
package collabdoc

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/dbtx"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

// Document is the REST view of a task description document.
type Document struct {
	Text      string    `json:"text"`
	Version   int64     `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Get lazily creates (seeding from the scalar tasks.description) or
// loads the task's description document. Read access inherits the
// task/project visibility policy (#29).
func (s *Service) Get(ctx context.Context, identity auth.Identity, taskID uuid.UUID) (Document, error) {
	return dbtx.InTx(ctx, s.db, func(tx pgx.Tx) (Document, error) {
		if err := s.authorizeReadAndLockTask(ctx, tx, identity, taskID); err != nil {
			return Document{}, err
		}
		if err := ensureDocument(ctx, tx, taskID); err != nil {
			return Document{}, err
		}
		return readDocument(ctx, tx, taskID)
	})
}

// Write appends a text update to the task's description document,
// reprojects it, advances the version, and updates the scalar
// tasks.description projection (#7). Write access is task owner or
// assignee (#56). The document row is locked so concurrent writes
// serialize and never collide on an update sequence.
func (s *Service) Write(ctx context.Context, identity auth.Identity, taskID uuid.UUID, text string) (Document, error) {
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
			values ($1, $2, 'text', convert_to($3, 'UTF8'), $4)
		`, documentID, seq, text, identity.UserID); err != nil {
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
		`, documentID, text, seq).Scan(&doc.Text, &doc.Version, &doc.UpdatedAt); err != nil {
			return Document{}, err
		}

		// Periodic snapshot + compaction (#23): fold the snapshot every
		// snapshotInterval updates and drop log entries safely behind the
		// retained tail.
		if shouldSnapshot(seq, snapshotVersion) {
			if _, err := tx.Exec(ctx, `
				update collab_documents
				set snapshot = convert_to($2, 'UTF8'), snapshot_version = $3
				where id = $1
			`, documentID, text, seq); err != nil {
				return Document{}, err
			}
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
		`, taskID, text)
		if err != nil {
			return Document{}, err
		}
		if commandTag.RowsAffected() != 1 {
			return Document{}, httpx.NotFoundError()
		}
		return doc, nil
	})
}

// authorizeWriteAndLockTask enforces that the caller is the project
// owner or task assignee (#56) and locks the task row before the
// document row. That keeps description projection writes ordered with
// task update/delete paths and avoids a task-delete cascade deadlock.
func (s *Service) authorizeWriteAndLockTask(ctx context.Context, tx pgx.Tx, identity auth.Identity, taskID uuid.UUID) error {
	var allowed bool
	if err := tx.QueryRow(ctx, `
		select (p.owner_id = $2 or t.assignee_id = $2)
		from tasks t
		join projects p on p.id = t.project_id
		where t.id = $1
		for update of t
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

// authorizeReadAndLockTask verifies the task exists and the caller can
// see its project. The key-share lock keeps a concurrent delete from
// removing the task between authorization and lazy document creation.
func (s *Service) authorizeReadAndLockTask(ctx context.Context, tx pgx.Tx, identity auth.Identity, taskID uuid.UUID) error {
	var allowed bool
	if err := tx.QueryRow(ctx, `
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
		for key share of t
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

// ensureDocument upserts the document row, seeding its projection and
// snapshot from the current scalar task description on first access (the
// existing scalar initializes the first snapshot, #28).
func ensureDocument(ctx context.Context, tx pgx.Tx, taskID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		insert into collab_documents (task_id, text_projection, snapshot)
		select t.id, coalesce(t.description, ''), convert_to(coalesce(t.description, ''), 'UTF8')
		from tasks t
		where t.id = $1
		on conflict (task_id) do nothing
	`, taskID)
	return err
}

func readDocument(ctx context.Context, tx pgx.Tx, taskID uuid.UUID) (Document, error) {
	var doc Document
	if err := tx.QueryRow(ctx, `
		select text_projection, update_seq, updated_at
		from collab_documents
		where task_id = $1
	`, taskID).Scan(&doc.Text, &doc.Version, &doc.UpdatedAt); err != nil {
		return Document{}, err
	}
	return doc, nil
}
