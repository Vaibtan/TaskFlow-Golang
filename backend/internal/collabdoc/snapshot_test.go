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
