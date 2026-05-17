package collabdoc

import "testing"

func TestShouldSnapshot(t *testing.T) {
	cases := []struct {
		seq, snapshotVersion int64
		want                 bool
	}{
		{seq: 99, snapshotVersion: 0, want: false},
		{seq: 100, snapshotVersion: 0, want: true},
		{seq: 150, snapshotVersion: 100, want: false},
		{seq: 200, snapshotVersion: 100, want: true},
	}
	for _, c := range cases {
		if got := shouldSnapshot(c.seq, c.snapshotVersion); got != c.want {
			t.Fatalf("shouldSnapshot(%d, %d) = %v, want %v", c.seq, c.snapshotVersion, got, c.want)
		}
	}
}

func TestReplayUsable(t *testing.T) {
	cases := []struct {
		name                           string
		afterSeq, minRetained, version int64
		want                           bool
	}{
		{"already current", 5, 3, 5, true},
		{"past current", 9, 3, 5, true},
		{"empty log", 0, 0, 0, true},
		{"contiguous from zero", 0, 1, 4, true},
		{"contiguous mid log", 7, 4, 12, true},
		{"first needed update compacted", 2, 6, 12, false},
		{"exactly one behind retained tail", 5, 7, 12, false},
		{"boundary: afterSeq+1 == min", 5, 6, 12, true},
	}
	for _, c := range cases {
		if got := replayUsable(c.afterSeq, c.minRetained, c.version); got != c.want {
			t.Fatalf("%s: replayUsable(%d,%d,%d) = %v, want %v",
				c.name, c.afterSeq, c.minRetained, c.version, got, c.want)
		}
	}
}

func TestCompactionCutoff(t *testing.T) {
	// Below the safety tail: nothing is old enough to delete.
	if got := compactionCutoff(100); got != 0 {
		t.Fatalf("compactionCutoff(100) = %d, want 0 (retain everything)", got)
	}
	// Beyond the tail: updates at or before this seq may be compacted.
	if got := compactionCutoff(1500); got != 500 {
		t.Fatalf("compactionCutoff(1500) = %d, want 500", got)
	}
}
