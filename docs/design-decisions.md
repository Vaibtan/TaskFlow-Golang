# TaskFlow Design Decisions

This document records the collaboration and scalability decisions made through the grill-me design review. It is the reference for future sessions before implementation changes are made.

## Context

The assignment version of TaskFlow is complete as a Go modular monolith with a React frontend, PostgreSQL, Docker Compose, telemetry, and project insights. The post-assignment goal is to evolve it toward a scalable collaborative task platform, closer in shape to Trello or Asana, while preserving the current codebase's pragmatic modular-monolith core.

The guiding principle is to keep transactional project/task/workspace writes simple and strongly consistent, then distribute the read, realtime, collaboration, notification, search, and analytics planes around that core.

## Decisions

### 1. Collaborative editing scope

**Question**: What should be collaboratively editable in v1?

**Decision**: Collaborative editing in v1 covers task descriptions and comments discussion surfaces only at first, with task descriptions receiving true collaborative Markdown editing. Full-board collaborative editing, CRDT task-card movement, and multi-user editing of every task field are out of the CRDT scope.

**Reasoning**: Task descriptions are the highest-value text editing surface and need CRDT semantics. Task status, priority, assignee, due date, create/delete, and board movement are transactional domain mutations and should remain in the normal API write path.

### 2. Live board updates

**Question**: Should live board updates and drag/status sync be part of v1?

**Decision**: Yes. V1 includes live board updates for task create/update/delete/move and drag/status changes broadcast to connected users.

**Reasoning**: Board updates are important to the collaboration experience, but they should be modeled as committed domain events, not CRDT documents.

### 3. Editor format

**Question**: Should collaborative editing be plain text/Markdown or rich text?

**Decision**: Use plain text/Markdown in v1.

**Reasoning**: Markdown lets the system focus on distributed collaboration concerns first: CRDT sync, persistence, reconnect, snapshots, presence, and authorization. Rich text adds editor schema and structural conflict complexity that is not needed initially.

### 4. Collaboration algorithm

**Question**: Should the collaboration engine use CRDT or OT?

**Decision**: Use a CRDT model, specifically a Yjs-style collaboration approach.

**Reasoning**: CRDTs are a better fit for reconnect, distributed merge, and client/server sync without a central transform engine. The server can act as sync hub and persistence coordinator rather than text merge authority.

### 5. Collaborative document source of truth

**Question**: What is the canonical source of truth for collaborative document state: Redis, Postgres snapshots, or collaboration server memory?

**Decision**: Postgres snapshots plus an append-only CRDT update log are the durable source of truth. Redis is ephemeral fanout/presence. Collaboration gateway memory is only a hot working cache.

**Reasoning**: Durable document state must survive process restarts and infrastructure failures. Redis and process memory are not canonical storage. Postgres gives backup, migration, recovery, and auditability.

### 6. Collaboration service boundary

**Question**: Should the collaboration gateway be embedded in the existing API or built as a separate service?

**Decision**: Build a separate `collab` service from the beginning, in the same monorepo, sharing auth and authorization code where practical.

**Reasoning**: Collaboration has a different workload shape: long-lived WebSockets, presence, fanout, backpressure, and reconnect handling. It should scale independently from short-lived REST traffic without forcing broad microservice decomposition.

### 7. Task description storage model

**Question**: Should collaborative task descriptions use the existing `tasks.description` column or a separate document model?

**Decision**: Move canonical collaborative descriptions into `collab_documents` and `collab_document_updates`, while keeping `tasks.description` as a denormalized latest Markdown projection.

**Reasoning**: The scalar task description is useful for list/detail reads, but it cannot represent CRDT state, update history, snapshots, or reconnect replay.

### 8. Offline support

**Question**: Does v1 need full offline editing?

**Decision**: V1 supports reconnect/catch-up only, not full offline editing.

**Reasoning**: Offline-first requires local persistence, conflict UX, stale permission handling, expired auth handling, and sync status UI. Reconnect/catch-up still exercises the core distributed systems behavior without that larger product commitment.

### 9. Board event consistency model

**Question**: What ordering and delivery guarantees should realtime board events provide?

**Decision**: Use per-project ordered event streams with at-least-once delivery and idempotent clients.

**Reasoning**: Project-level ordering is the natural boundary users care about. Global ordering is unnecessary. At-least-once delivery plus `event_id` dedupe and project sequence numbers gives practical recovery behavior.

### 10. Recovery model

**Question**: Should recovery use replay only, snapshots only, or replay with snapshot fallback?

**Decision**: Use replay with snapshot fallback.

**Reasoning**: Replay is efficient for short disconnects. Snapshots bound server cost and client recovery when event ranges or CRDT update ranges are too old or compacted.

### 11. Realtime transport

**Question**: Should v1 use WebSocket, SSE, or both?

**Decision**: Use WebSocket-only realtime transport in v1.

**Reasoning**: CRDT updates, cursor positions, typing state, acknowledgements, and subscriptions require bidirectional communication. SSE would add a second protocol without enough benefit for v1.

### 12. Task metadata write path

**Question**: Should task metadata mutations be accepted over WebSocket, REST, or both?

**Decision**: REST only for task metadata writes in v1. WebSocket broadcasts committed results.

**Reasoning**: The REST path already owns validation, authorization, transactions, metrics, errors, and tests. Keeping one write path avoids duplicated business logic.

### 13. Realtime authorization

**Question**: How should authorization work for realtime subscriptions?

**Decision**: Validate JWT at socket connect, authorize every project/document subscription, and revalidate on permission-changing events.

**Reasoning**: Connect-only checks are too weak. Per-message database checks are too expensive. Subscription-time checks plus permission-change invalidation balance correctness and cost.

### 14. Presence, typing, and cursor state

**Question**: How should ephemeral collaboration state be stored?

**Decision**: Store presence, typing, and cursor state in Redis with TTLs. Gateway memory is only a local cache. Do not persist this state in Postgres.

**Reasoning**: This state is transient and should not add durable write pressure. Redis gives cross-gateway visibility and TTL cleanup.

### 15. Multi-gateway scaling

**Question**: How should collaboration gateways scale across instances?

**Decision**: Use a combination: each WebSocket stays attached to one gateway instance, Redis pub/sub handles cross-gateway ephemeral fanout, and durable events/outbox handle committed board and document events.

**Reasoning**: WebSocket connections are local to an instance, but correctness cannot depend on sticky sessions. Redis is appropriate for disposable low-latency fanout; durable state needs Postgres-backed replay.

### 16. Event backbone

**Question**: What should be the durable event backbone for v1?

**Decision**: Use Postgres transactional outbox first, with a relay abstraction that can later publish to NATS JetStream or Kafka.

**Reasoning**: Postgres already anchors the write transaction. The outbox gives atomicity between state changes and event creation. NATS/Kafka can come later once event contracts are stable.

### 17. Domain event streams

**Question**: Should realtime/domain events reuse `task_events`?

**Decision**: Create separate `project_events` or `workspace_events`; keep `task_events` for product analytics/activity.

**Reasoning**: Realtime replay requires ordering, sequence numbers, retention policy, idempotency, and payload contracts that differ from analytics events.

### 18. Workspace boundary

**Question**: Should collaboration start project-scoped or introduce workspaces first?

**Decision**: Introduce a lightweight workspace/organization model before collaboration, then scope collaboration to workspaces and projects.

**Reasoning**: Workspace is the long-term tenant, rate-limit boundary, subscription boundary, invite boundary, analytics boundary, and future shard key.

### 19. Membership and invites

**Question**: What membership and invite model should v1 support?

**Decision**: Support both adding existing registered users by email and inviting unregistered emails. Invites are workspace-scoped.

**Reasoning**: Collaboration needs explicit membership. Workspace-scoped invites avoid project-by-project permission complexity in v1 while supporting real collaboration flows.

### 20. Roles

**Question**: What roles should workspace membership support?

**Decision**: Use `owner`, `admin`, `member`, and `viewer`.

**Reasoning**: This is enough for owner control, delegated administration, normal collaboration, and read-only access without a complex policy matrix.

### 21. Comments

**Question**: Should comments be collaborative documents, normal comments, or omitted?

**Decision**: Use task-scoped flat comments in v1. Comments are Markdown and realtime-broadcast, but not CRDT-edited.

**Reasoning**: Comments are usually short and append-oriented. Collaborative editing for every comment body adds lifecycle and permission complexity before it is needed.

### 22. Comment shape

**Question**: Should comments be flat, threaded, or text-anchored annotations?

**Decision**: Use a flat task-scoped comment list in v1.

**Reasoning**: Threading and text anchors add UI, moderation, resolution, and CRDT anchor complexity. Flat comments cover the first useful discussion workflow.

### 23. Snapshots and compaction

**Question**: How should collaborative document snapshots and compaction work?

**Decision**: Persist every CRDT update, create periodic snapshots, and compact old updates after the snapshot is safely persisted.

**Reasoning**: Append-only updates support replay. Snapshots bound replay cost. Compaction prevents unbounded growth.

**Policy**: Snapshot every 100 updates or 60 seconds while active, whichever comes first. Keep a safety tail of at least 1000 updates or 24 hours.

### 24. Content persistence before broadcast

**Question**: Should the collab server persist content updates before broadcasting?

**Decision**: Persist document content updates synchronously before broadcasting and acknowledging. Broadcast ephemeral presence/cursor/typing immediately.

**Reasoning**: Anything broadcast as durable document content must be recoverable after restart. Ephemeral updates do not need durable acknowledgement.

### 25. REST description updates

**Question**: How should concurrent REST updates to `tasks.description` interact with active collaborative editing?

**Decision**: Once collaboration is enabled, all description writes go through the collaborative document path. REST `PATCH /tasks/:id` must not directly overwrite `tasks.description`.

**Reasoning**: Direct scalar overwrites would bypass CRDT state and can destroy concurrent collaborative edits.

### 26. Board ordering

**Question**: How should task movement and ordering be represented?

**Decision**: Use explicit transactional ordering per project/status column. Do not use CRDT ordering in v1.

**Reasoning**: Board ordering is a domain mutation with permissions and deterministic committed state. It is not the same problem as collaborative text editing.

### 27. Ranking algorithm

**Question**: Should task ordering use numeric fractional ranks or LexoRank-style strings?

**Decision**: Use LexoRank-style string ranks.

**Reasoning**: String ranks support cheap inserts between neighbors, work well with indexes, and avoid floating-point precision problems.

### 28. Document creation

**Question**: Should collaborative task description documents be created eagerly or lazily?

**Decision**: Create documents lazily on first collaborative access, with backfill support for existing descriptions.

**Reasoning**: Not every task needs a collaborative document. Lazy creation avoids unnecessary rows while preserving compatibility with current task descriptions.

### 29. Document permissions

**Question**: Should documents inherit permissions or define separate ACLs?

**Decision**: Inherit permissions from workspace/project/task policy in v1. Do not add separate document ACLs.

**Reasoning**: Separate document ACLs would create a second permission system too early.

### 30. WebSocket client identity

**Question**: How should clients and sessions be identified?

**Decision**: Use tab/session-specific connection identity associated with the authenticated user.

**Reasoning**: One user can have multiple tabs or editor sessions. Presence, cursors, typing, and CRDT updates need session-level identity.

### 31. WebSocket acknowledgements

**Question**: What acknowledgement model should the WebSocket protocol use?

**Decision**: Use per-message ACKs for durable content/domain messages and fire-and-forget for ephemeral presence/cursor/typing.

**Reasoning**: Durable operations need delivery and persistence feedback. Ephemeral events should not pay ACK overhead.

### 32. Realtime protocol shape

**Question**: Should WebSocket messages use one envelope or ad hoc shapes?

**Decision**: Use one versioned generic envelope.

**Reasoning**: A stable envelope makes auth errors, ACKs, request IDs, sequencing, tracing, compatibility, and tests consistent.

### 33. WebSocket token expiry

**Question**: How should auth refresh work for long-lived sockets?

**Decision**: Close sockets at JWT expiry and rely on reconnect with a fresh token in v1.

**Reasoning**: WebSocket token refresh adds protocol state. Reconnect/catch-up already handles missed durable events.

### 34. Backpressure

**Question**: How should slow WebSocket clients be handled?

**Decision**: Use bounded per-connection send queues. Disconnect slow clients for durable stream pressure, and drop or coalesce ephemeral messages.

**Reasoning**: Unbounded queues can exhaust gateway memory. Durable missed state can be recovered on reconnect; ephemeral state can be safely replaced by latest state.

### 35. Activity and notifications

**Question**: How should activity feed and notifications relate to events?

**Decision**: Activity feed is derived from durable project events. Notifications are derived asynchronously from outbox events.

**Reasoning**: Activity should reflect committed product state. Notifications should not run inside the main write transaction.

### 36. Event retention

**Question**: How long should durable events and updates be retained?

**Decision**: Keep project events for 30 days of online replay, notifications for 90 days by default, CRDT update logs until compacted plus a safety tail, and latest snapshots indefinitely.

**Reasoning**: Realtime replay does not need infinite retention. Activity and audit-like data have different retention needs from replay buffers.

### 37. Protocol error taxonomy

**Question**: What WebSocket protocol errors should v1 expose?

**Decision**: Use a small stable set of machine-readable error codes with human-readable messages.

**Codes**: `invalid_message`, `unauthenticated`, `forbidden`, `not_found`, `conflict`, `rate_limited`, `backpressure`, `resync_required`, `internal_error`.

**Reasoning**: Clients need predictable behavior for retry, re-auth, resync, and permission handling.

### 38. WebSocket and collaboration rate limits

**Question**: What rate limits should apply to collaboration traffic?

**Decision**: Use separate connection, durable-message, and ephemeral-message limits.

**Reasoning**: CRDT updates are durable writes, cursor updates are noisy ephemeral traffic, and connection storms need separate protection.

### 39. Local deployment

**Question**: What should local/dev deployment look like?

**Decision**: Docker Compose remains the first-class environment for every distributed component.

**Reasoning**: Every new distributed dependency must be locally testable before production deployment work begins.

**Local services**: Postgres, Redis, API, collab gateway, worker, frontend, Prometheus, Grafana. Optional later services include OpenSearch, MinIO, MailHog, and NATS.

### 40. Production deployment

**Question**: Can Cloudflare Workers be used, and how should GCP fit?

**Decision**: Use GCP as the primary origin platform and Cloudflare as the edge/proxy layer.

**Reasoning**: The Go API, collab gateway, and workers are normal containerized services, which fit GCP Cloud Run well. Cloudflare is valuable for DNS, TLS, CDN, WAF, bot protection, and edge rate limiting. Durable Objects can be evaluated later for edge collaboration rooms, but should not be required for v1.

### 41. Local event backbone

**Question**: Should local v1 use Postgres outbox plus Redis pub/sub, or introduce NATS immediately?

**Decision**: Use Postgres outbox plus Redis pub/sub first. Add NATS JetStream later after event contracts are stable.

**Reasoning**: Postgres outbox gives transactional correctness. Redis is already needed for presence and rate limiting. NATS is useful later, but it should not be introduced before the event shapes are proven.

### 42. Implementation order

**Question**: What implementation order should the local distributed v1 follow?

**Decision**: Implement in this order:

1. Workspace and membership foundation
2. Project events and transactional outbox
3. Redis and realtime gateway skeleton
4. Live board updates
5. Task ordering with LexoRank-style ranks
6. Collaborative task description documents
7. Collaborative editor UI
8. Flat task comments
9. Notifications
10. Redis-backed rate limiting
11. Observability hardening

**Reasoning**: Subscription authorization and collaboration depend on correct tenant and permission boundaries. Durable event shape should exist before realtime delivery. Realtime UI should be added after replay and catch-up semantics are in place.

## Implementation Interview Decisions (Phases 12–18)

These decisions were settled while building the phased roadmap: some confirmed through implementation-time interviews with the maintainer (43–49, 52–53, 56–57, 59–61), others made by the implementer during a phase or hardened during post-implementation review (50–51, 54–55, 58, 62). They refine the higher-level decisions above with concrete, hard-to-reverse choices and are equally binding for future sessions.

### 43. Default workspace for new projects

**Question**: When a user creates a project without specifying a workspace, where does it go?

**Decision**: New projects default to the creator's personal workspace. An explicit `workspace_id` is optional and is accepted only if the caller is an `owner`, `admin`, or `member` of that workspace; `viewer`s and non-members cannot create projects there.

**Reasoning**: Keeps the existing single-user create flow working unchanged while making workspace placement explicit and authorized when used. (Phase 12.)

### 44. Workspace authorization model

**Question**: How does workspace membership interact with the existing owner/assignee project authorization?

**Decision**: Gate-access-only (additive) authorization. Workspace membership *widens* project visibility and task-create rights; `viewer` is read-only; the legacy owner and task-assignee access paths are preserved. For task creation, explicit workspace membership is authoritative over a legacy assignee relationship (a `viewer` who is also an assignee still cannot create).

**Reasoning**: Adds tenancy without breaking any previously valid access, and avoids a viewer escalating through the legacy assignee path. (Phase 12.)

### 45. Workspace backfill scope

**Question**: Which existing users and rows get migrated into workspaces?

**Decision**: Every existing user receives a personal workspace via migration, and existing projects are attached to their owner's personal workspace. An assignee→workspace-member backfill is explicitly excluded.

**Reasoning**: Guarantees a valid tenant for all current data without over-granting: turning task assignees into workspace members would silently widen access beyond the original project relationship. (Phase 12.)

### 46. Sequenced vs. relayable event scope

**Question**: Which events go into the per-project sequenced replay stream vs. the relayable outbox?

**Decision**: `project_events` (per-project monotonic sequence) carries `task.created`, `task.updated`, `task.deleted`, and `project.updated`. `outbox_events` carries relayable lifecycle/membership events (`project.created`, `project.deleted`, `workspace.member_added`, `workspace.invite_created`). Membership and invite changes are outbox-only — there is no second sequenced stream for them. The pre-existing `task_events` table remains analytics/activity data and is not the realtime replay stream. Relay envelopes for sequenced project events must include the project `sequence`; outbox-only lifecycle/workspace events may omit it.

**Reasoning**: Board replay needs ordering, sequence numbers, and a stable payload contract; lifecycle/membership events only need at-least-once relay. A single sequenced stream per project is sufficient for v1. (Phase 13.)

### 47. WebSocket authentication transport

**Question**: How does the JWT reach the collaboration gateway at connect time?

**Decision**: The gateway accepts the JWT via the `Authorization: Bearer <jwt>` header, falling back to a `?token=<jwt>` query parameter. Browser clients use the query parameter because the native WebSocket API cannot set headers. A short-lived connection ticket may replace the query parameter later.

**Reasoning**: Header is preferred for non-browser/test clients; the query-param fallback keeps the browser path working in v1 without a ticket-exchange step. Accepted log-exposure tradeoff for local v1. (Phase 14.)

### 48. Outbox relay placement

**Question**: Where does the outbox→Redis relay run?

**Decision**: The relay runs as a separate worker process (`cmd/worker`) and is the single publisher between the API write path and Redis. The collaboration gateway only consumes Redis. The relay is not embedded in the gateway or the API.

**Reasoning**: A single dedicated publisher avoids duplicate fan-out when multiple gateway instances run, keeps realtime delivery decoupled from the API write path, and is the natural home for the later notifications worker. (Phase 14.)

### 49. Realtime board apply strategy

**Question**: How do committed project events update the board UI?

**Decision**: Refetch-on-event (authoritative). A deduplicated event triggers a 150 ms debounced invalidation of the project detail, task list, project stats, and project insights React Query caches so the board refetches authoritative state; the client does not optimistically patch the cache from event payloads. Events are deduped by `event_id` and ordered by project `sequence`; reconnect uses replay with snapshot fallback.

**Reasoning**: Event payloads are partial task snapshots; refetching avoids partial-card rendering and reuses the existing query/invalidation model, at the cost of one extra fetch per event burst. (Phase 15.)

### 50. Browser WebSocket route

**Question**: How should the browser reach the collaboration gateway in local Docker and later production-like deployments?

**Decision**: The frontend uses a same-origin `/ws` WebSocket route. The frontend Nginx container proxies exact `/ws` requests to the `collab` service with WebSocket upgrade headers and long read/send timeouts. Browser clients send the JWT as `?token=<jwt>` on that route.

**Reasoning**: Same-origin WebSocket routing avoids CORS and mixed-content problems, keeps the frontend deployment model simple, and preserves the Phase 14 gateway auth contract. (Phase 15.)

### 51. Board reconnect and sequence-gap behavior

**Question**: How should the board client handle first connect, reconnect, duplicates, and sequence gaps?

**Decision**: The board client subscribes after the project snapshot has loaded, tracks the last seen project sequence, dedupes by `event_id`, ignores stale sequence numbers, and detects gaps. Reconnect calls `GET /api/projects/:id/events?after=<lastSeq>`. Contiguous replay is applied through the same debounced refetch path; gaps or unavailable replay trigger snapshot fallback. On first connect, if catch-up returns events, the client forces a snapshot resync instead of silently advancing the cursor, because the initial REST snapshot has no sequence watermark.

**Reasoning**: Without a snapshot sequence watermark, silently adopting `latest_sequence` can miss events committed between the initial REST snapshot and the WebSocket subscription. Conservative resync keeps correctness while preserving the simple authoritative refetch strategy. (Phase 15.)

### 52. Task move/reorder API shape

**Question**: How is a board move/reorder (status change + position within a column) written?

**Decision**: A dedicated `POST /tasks/{id}/move` endpoint with body `{ status, previous_task_id, next_task_id }`. `previous_task_id`/`next_task_id` are the neighbor tasks the moved task should land between in the target status column; either may be null to mean the top or bottom edge. The server computes the canonical LexoRank-style rank transactionally — clients never send a rank. The response is the updated task (including its `rank`); the move emits a `task.moved` project event plus outbox entry through the existing events/relay/collab pipeline. `PATCH /tasks/{id}` remains the field-edit/status-dropdown endpoint; if it changes status it appends the task to the target column with a server-computed rank, and if it does not change status it leaves rank unchanged.

**Reasoning**: Keeps reorder intent separate from field edits, preserves the single REST write path (#12), and gives an explicit, hard-to-misuse contract for the server-owned rank (#26/#27). Neighbor context (rather than an absolute index or client rank) is what survives concurrent boards. (Phase 16.)

### 53. Board drag/drop frontend implementation

**Question**: How is the board drag/drop UI built on the frontend?

**Decision**: Use `@dnd-kit/core` + `@dnd-kit/sortable`. Drag end derives the target status column and the previous/next task ids from the drop position and calls the move endpoint; board convergence (local and remote) is via the existing refetch-on-event path (#49). The client never holds or sends a canonical rank.

**Reasoning**: Accessible keyboard/touch drag/drop out of the box; the small added dependency is justified versus hand-rolling accessible DnD. Reusing the refetch-on-event path keeps the apply model consistent with Phase 15. (Phase 16.)

### 54. Deterministic rank computation and rebalance (implementer)

**Question**: How are concurrent same-gap moves made deterministic and distinct, and how is unbounded rank growth bounded?

**Decision**: The move transaction first locks the project row (the same row that gates the event sequence in `RecordProjectEvent`), serializing all concurrent moves in a project. The new rank is anchored on the `previous` task and the **live successor rank** queried from the column inside the transaction (the client-supplied `next_task_id` is validated for a coherent request but is not used as the upper bound), so a serialized second move into the same gap sees the first move's committed rank as its successor and gets a distinct rank. If the computed rank would exceed `maxRankLength` (16) or no rank exists between the bounds, the column is rebalanced in the same transaction: every task in the (project, status) column is renumbered with fresh evenly spaced fixed-width ranks in current order, splicing the moved task into its requested slot.

**Reasoning**: Per-project serialization plus a live-successor bound gives deterministic distinct ranks under concurrency without CRDTs (#26) and without trusting stale client neighbour context. A bounded length with a transactional renumber keeps rank strings short and indexes healthy; rebalance is rare under normal drag/drop and cheap when it happens. (Phase 16.)

### 55. Rank integrity hardening (post-review)

**Question**: What additional invariants keep server-owned ranks correct under all task write paths and a partial board?

**Decision**: (a) A unique index `uq_tasks_project_status_rank (project_id, status, rank)` is enforced (migration `000006`, which first re-normalizes existing ranks to evenly spaced values). (b) Every task write that allocates or relocates a rank — `Create`, `Update` (on status change), `Move`, and `Delete` — first takes the project-row lock, so rank allocation (including concurrent creates) is serialized per project, not just moves. (c) `PATCH /tasks/{id}` that changes status reassigns the task an end-of-column rank in the new status column and returns `rank`; non-status PATCHes leave `rank` unchanged. (d) `rebalanceColumn` renumbers in two phases — first to per-row unique temporary ranks, then to the final spaced ranks — so the unique index never sees a transient collision. (e) The frontend enables drag/drop only on the full, unfiltered, first-page project-detail board (`canReorderBoard = useProjectDetailTasks`); filtered or paginated boards disable DnD because neighbour context cannot be derived from a partial column. Frontend `Task.rank` is required.

**Reasoning**: The unique index makes any duplicate-rank regression a hard failure instead of silent disorder; per-project serialization closes the concurrent-create race; status-change re-ranking prevents a PATCHed task from carrying a foreign column's rank; two-phase rebalance keeps the new constraint satisfiable; disabling partial-board DnD prevents wrong neighbour computation. (Phase 16, post-implementation review.)

### 56. Collaborative description document API and storage model

**Question**: How are task description documents exposed over REST and stored, given the server is not the CRDT merge authority (#4/#5)?

**Decision**: Dedicated endpoints `GET /tasks/{id}/description` (lazily creates or loads the document, returns `{ text, version, updated_at }`) and `PUT /tasks/{id}/description { text }` (appends an update, reprojects, returns the new state). Storage (migrations `000007` and `000008`): `collab_documents` (one row per `task_id`, holding the latest `text_projection`, a typed `snapshot` blob, `snapshot_kind`, `snapshot_version`, and the monotonic `update_seq`) and append-only `collab_document_updates` (`document_id`, `seq`, `kind`, `payload bytea`, `actor_id`, unique `(document_id, seq)`). The document is created lazily on first access, seeding `text_projection`/`snapshot` from the existing scalar `tasks.description` (#28). Every write appends an update row, sets `tasks.description` to the new projection, and bumps `tasks.updated_at` (#7). Permissions are inherited from the task/project policy (#29): read = project access, write = task owner or assignee.

**Reasoning**: A dedicated resource mirrors the move endpoint (#52), gives Phase 18's WebSocket sync the same durable model, and keeps `tasks.description` as a read projection without overloading the task resource. (Phase 17.)

### 57. PATCH /tasks/{id} no longer accepts description

**Question**: After the document path exists, can `PATCH /tasks/{id}` still write `description`?

**Decision**: No. `PATCH /tasks/{id}` rejects a `description` field with `400` (validation error directing clients to the description endpoint). All description writes go exclusively through the document path, and unrelated metadata/status PATCHes leave the existing `tasks.description` projection untouched. The frontend TaskModal and any description-via-PATCH tests are updated to use `GET`/`PUT /tasks/{id}/description`.

**Reasoning**: Enforces decision #25 as a single hard-edged writer instead of a quietly-rerouted field, preventing a scalar overwrite from ever bypassing the CRDT update log. (Phase 17.)

### 58. Server treats CRDT updates as opaque, Phase 17 writes text updates (implementer)

**Question**: What is in `collab_document_updates.payload`, and does the server interpret it?

**Decision**: The server never merges CRDT state (decision #4's reasoning: it is a persistence coordinator, not a text-merge authority). `payload` is an opaque `bytea` plus a `kind` discriminator. Phase 17's REST path writes `kind='text'` updates whose payload/snapshot is the full Markdown. Phase 18 WebSocket writes use `kind='yjs'` for the incremental update and also send a full Yjs state snapshot with `snapshot_kind='yjs'`; migration `000008` records the snapshot kind explicitly. The writer always supplies the latest text projection. The server stores the writer's typed snapshot as the reconnect baseline and retains the append-only update tail for replay/diagnostics. Phase 17 implemented the count-based part of #23; Phase 18 hardens it by ensuring every WebSocket write leaves a causally valid Yjs snapshot. The time/age-based snapshot and retention triggers remain a future async-worker refinement.

**Reasoning**: Keeping updates opaque honors #4/#5, avoids committing an immature Go Yjs decoder before Phase 18 needs it, and makes the durable model and policies testable now with simple text updates. (Phase 17.)

### 59. Frontend collaborative editor stack

**Question**: What CRDT and editor library does the Phase 18 collaborative Markdown editor use, given plain-Markdown (#3) and Yjs-style CRDT (#4)?

**Decision**: The frontend uses **Yjs** (`yjs`) bound to **CodeMirror 6** via `y-codemirror.next`, with a custom WebSocket provider (not `y-websocket`) that speaks the existing collab envelope. The editor is plain-text/Markdown (no rich-text schema). Remote cursors/selections render through `y-codemirror.next`'s native decorations driven by Yjs awareness. The server remains an opaque persistence coordinator (#58) — it never loads a Yjs runtime; the client supplies the incremental binary Yjs update, a full Yjs state snapshot, and the resulting full Markdown text projection on every durable write.

**Reasoning**: A maintained Y.Text↔editor binding removes the highest-risk custom code (cursor/IME/selection mapping) and gives remote-caret rendering for free, while staying within the plain-Markdown decision. A custom provider (vs `y-websocket`) keeps one socket and the versioned envelope (#32, #60) instead of adopting y-websocket's parallel protocol. (Phase 18.)

### 60. Document sync multiplexed on the existing socket

**Question**: Does the editor open its own WebSocket per document, or reuse the board socket?

**Decision**: Document traffic uses the same versioned WebSocket envelope and same `/ws` gateway as board events. The envelope (#32) gains `doc.subscribe` / `doc.unsubscribe` / `doc.update` inbound and `doc.subscribed` / `doc.unsubscribed` / `doc.ack` / `doc.update` / `doc.presence` outbound message types, each keyed by `task_id` and independent of project `subscribe`. The backend protocol supports multiplexing board and document subscriptions on one connection. The current frontend implementation still instantiates the board realtime client and document editor client separately; extracting a shared browser transport remains the follow-up needed to satisfy the strict "one socket per tab" version of this decision.

**Reasoning**: One connection reuses the established auth, backpressure, reconnect, and envelope machinery instead of duplicating it per document, and matches the tab/session connection-identity decision (#30). (Phase 18.)

### 61. Gateway publishes document updates directly to Redis

**Question**: How does a persisted document update fan out across gateway instances, given board events are relay-only (#48)?

**Decision**: After persisting a durable document update (`collabdoc.Append`, synchronous, before ack — #24), the **collab gateway publishes the update directly to a Redis document channel** (`doc.<task_uuid>`) and subscribes to that channel for cross-gateway fanout. This narrowly extends #48: the gateway is a publisher **for document traffic only**; board/domain events still flow exclusively outbox→worker→Redis and the gateway remains a consumer for those. Ephemeral presence/cursor/typing (#14) is also published by the gateway to a Redis presence channel and never touches the outbox or Postgres.

**Reasoning**: Document updates are not outbox domain events; routing them through the worker relay would inject relay latency into the synchronous ACK path (#24/#31) and overload the transactional outbox with high-frequency CRDT traffic. A dedicated gateway→Redis publish for document/ephemeral channels keeps the ACK path low-latency while preserving #48 for the durable domain-event backbone. (Phase 18.)

### 62. Document broadcast is incremental-only; authorize before fanout (post-review)

**Question**: After the Phase 18 refactor added per-write Yjs snapshots, how do live updates fan out without losing concurrent edits, and how is the fanout kept private?

**Decision**: (a) **Live `doc.update` broadcast is strictly incremental.** `Append` durably persists the writer's full Yjs snapshot (`snapshot_kind='yjs'`, migration `000008` records the kind; `snapshot_version` tracks `update_seq`), but the gateway rebroadcasts **only the incremental update** — never the snapshot. The canonical Yjs baseline is delivered to a (re)joining client **only** via `doc.subscribed` (hydrate/resync). The client applies only the incremental on a live `doc.update` (Yjs buffers updates whose causal deps are not yet present); a legacy text baseline is promoted to the canonical Yjs state only at `doc.subscribed`. Re-applying a peer's full snapshot on the live path (a destructive reset) is forbidden because it erases concurrent local edits. (b) **`doc.subscribe` authorizes before joining the fanout.** `collabdoc.Authorize` is a lightweight project-visibility check (#29) with no lazy-create or row lock; the gateway calls it before `docHub.subscribe`, so an unauthorized connection is never attached to the task's Redis channel. Subscribe still precedes `Load` so no update committed during `Load` is missed; an update that also appears in `Load`'s replay is safe because Yjs application is idempotent. (c) The count-based `shouldSnapshot`/`compactionCutoff` policy (#23) now governs only the legacy REST/text path that omits a snapshot; the WebSocket path supplies a causal snapshot every write.

**Reasoning**: Rebroadcasting a full CRDT snapshot on every keystroke both amplified bandwidth and, when applied as a reset, destroyed concurrent edits — violating the "multiple clients edit concurrently" criterion and decision #4. Incremental-only live fanout with snapshot-only-at-hydrate is the standard sync-on-join CRDT model and converges correctly. Authorizing before joining closes a brief window where an authenticated-but-unauthorized connection could receive in-flight document updates. (Phase 18, post-implementation review.)

## Distributed Collaboration Scope

### Implemented Through Phase 18

The codebase currently includes:

- workspace and membership model
- workspace-scoped invites
- project-level ordered event stream
- transactional outbox
- Redis pub/sub for low-latency fanout
- separate WebSocket collab service
- separate outbox relay worker
- same-origin frontend `/ws` proxy to the collab gateway
- live board updates for task create/update/delete events (status moves delivered via `task.updated`)
- reconnect/catch-up with replay and snapshot fallback for board events
- idempotent board client dedupe by event ID and sequence
- refetch-on-event board convergence using authoritative REST queries
- LexoRank-style server-owned task ordering per project/status column with column rebalance
- drag/drop (`@dnd-kit`) status/reorder sync via the `POST /tasks/{id}/move` REST commit plus a `task.moved` realtime broadcast
- collaborative task-description document model (`collab_documents` + append-only `collab_document_updates`), lazily created from the scalar description, with count-based snapshot/compaction and `tasks.description` as the projection; dedicated `GET`/`PUT /tasks/{id}/description` endpoints and `PATCH` no longer accepting or rewriting `description`
- collaborative Markdown editor (Yjs + CodeMirror 6) over the collab WebSocket endpoint: per-task `doc.subscribe`/`doc.unsubscribe`/`doc.update`/`doc.presence`, typed Yjs snapshots for causal reconnect, persist-before-broadcast with per-message `doc.ack` carrying the durable `update_seq`, gateway-published `doc.<task>`/`presence.<task>` Redis channels, Redis-TTL presence with disconnect tombstones and remote carets, reconnect replay with snapshot fallback, and JWT-expiry socket close. Backend envelope multiplexing is implemented; frontend shared-socket extraction remains a follow-up.
- local Docker Compose support for Postgres, Redis, API, collab, worker, frontend, Prometheus, and Grafana

### Remaining V1 Target Scope

The remaining distributed-collaboration roadmap includes:

- task-scoped flat comments with realtime broadcasts (Phase 19)
- in-app notifications from async outbox processing (Phase 20)
- Redis-backed rate limiting for REST and WebSocket paths (Phase 21)

V1 excludes:

- full offline editing
- CRDT editing for every scalar task field
- collaborative task form editing
- CRDT board ordering
- text-anchored comment annotations
- Cloudflare Durable Objects as a required dependency
- NATS/Kafka as a required initial dependency
