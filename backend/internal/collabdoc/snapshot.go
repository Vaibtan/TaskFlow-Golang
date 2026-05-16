package collabdoc

// Snapshot and compaction policy (design decision #23): take a snapshot
// every snapshotInterval updates while active, and keep a safety tail of
// at least safetyTailUpdates updates before compacting older ones. The
// time-based components (60s active / 24h tail) are deferred; Phase 17
// exercises the deterministic count-based policy (#58).
const (
	snapshotInterval  int64 = 100
	safetyTailUpdates int64 = 1000
)

// shouldSnapshot reports whether the just-appended update at seq crosses
// a snapshot boundary relative to the last snapshotted version.
func shouldSnapshot(seq, snapshotVersion int64) bool {
	return seq-snapshotVersion >= snapshotInterval
}

// compactionCutoff returns the highest update seq that may be deleted
// after folding a snapshot at snapshotVersion: updates with seq <= the
// cutoff are safely behind the retained tail. A non-positive cutoff
// means nothing is old enough to compact yet.
func compactionCutoff(snapshotVersion int64) int64 {
	cutoff := snapshotVersion - safetyTailUpdates
	if cutoff < 0 {
		return 0
	}
	return cutoff
}
