alter table collab_documents
	add column snapshot_kind text not null default 'text'
		check (snapshot_kind in ('text', 'yjs'));
