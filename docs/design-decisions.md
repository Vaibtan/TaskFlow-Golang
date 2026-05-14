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

## Current V1 Collaboration Scope

V1 includes:

- workspace and membership model
- workspace-scoped invites
- project-level ordered event stream
- transactional outbox
- Redis pub/sub for low-latency fanout
- separate WebSocket collab service
- live board updates for task create/update/delete/move
- drag/status sync via REST commit plus realtime broadcast
- LexoRank-style task ordering
- collaborative Markdown task descriptions using CRDT documents
- task-scoped flat comments with realtime broadcasts
- Redis-backed presence, cursor, and typing state
- reconnect/catch-up with replay and snapshot fallback
- in-app notifications from async outbox processing
- Redis-backed rate limiting for REST and WebSocket paths
- local Docker Compose support for all new components

V1 excludes:

- full offline editing
- CRDT editing for every scalar task field
- collaborative task form editing
- CRDT board ordering
- text-anchored comment annotations
- Cloudflare Durable Objects as a required dependency
- NATS/Kafka as a required initial dependency
