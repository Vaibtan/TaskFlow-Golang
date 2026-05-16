package rank

import "testing"

// Tracer bullet: a rank can be generated for an empty column (no
// neighbours on either side).
func TestBetweenEmptyBoundsYieldsRank(t *testing.T) {
	got, err := Between("", "")
	if err != nil {
		t.Fatalf("Between(\"\", \"\"): unexpected error: %v", err)
	}
	if got == "" {
		t.Fatalf("Between(\"\", \"\") returned an empty rank")
	}
}

// A non-orderable pair (equal or reversed bounds) must return an error
// so the caller can fall back to a column rebalance.
func TestBetweenRejectsNonOrderableBounds(t *testing.T) {
	for _, c := range [][2]string{{"c", "a"}, {"b", "b"}} {
		if _, err := Between(c[0], c[1]); err == nil {
			t.Fatalf("Between(%q, %q): expected an error, got nil", c[0], c[1])
		}
	}
}

// Appending to the end of a column (no upper neighbour) repeatedly must
// keep producing strictly increasing ranks.
func TestBetweenRepeatedEndAppendIsStrictlyIncreasing(t *testing.T) {
	prev := ""
	for i := range 500 {
		got, err := Between(prev, "")
		if err != nil {
			t.Fatalf("append #%d Between(%q, \"\"): %v", i, prev, err)
		}
		if !(got > prev) {
			t.Fatalf("append #%d: Between(%q, \"\") = %q, not strictly greater", i, prev, got)
		}
		prev = got
	}
}

// Repeatedly inserting just below a fixed upper neighbour must keep
// producing distinct ranks that all stay strictly inside the gap.
func TestBetweenRepeatedSameGapStaysStrictlyBetween(t *testing.T) {
	const prev, top = "b", "c"
	next := top
	seen := map[string]bool{}
	for i := range 500 {
		got, err := Between(prev, next)
		if err != nil {
			t.Fatalf("subdivide #%d Between(%q, %q): %v", i, prev, next, err)
		}
		if !(got > prev && got < top) {
			t.Fatalf("subdivide #%d: %q not strictly between %q and %q", i, got, prev, top)
		}
		if seen[got] {
			t.Fatalf("subdivide #%d: duplicate rank %q", i, got)
		}
		seen[got] = true
		next = got
	}
}

// Reordering between two existing neighbours must yield a rank that
// sorts strictly between them.
func TestBetweenTwoNeighboursSortsStrictlyBetween(t *testing.T) {
	cases := [][2]string{
		{"a", "c"},
		{"a", "b"},
		{"abc", "abd"},
		{"a", "abc"},
	}
	for _, c := range cases {
		prev, next := c[0], c[1]
		got, err := Between(prev, next)
		if err != nil {
			t.Fatalf("Between(%q, %q): unexpected error: %v", prev, next, err)
		}
		if !(got > prev && got < next) {
			t.Fatalf("Between(%q, %q) = %q, want strictly between", prev, next, got)
		}
	}
}
