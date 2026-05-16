// Package rank generates LexoRank-style string ranks for ordering tasks
// within a project/status column (design decisions #26 and #27). Ranks
// are base-36 strings interpreted as the fractional part of a number;
// Between returns a rank that sorts strictly between two neighbours so
// the server can place a task without renumbering the column.
package rank

import (
	"fmt"
	"strings"
)

const digits = "0123456789abcdefghijklmnopqrstuvwxyz"

const base = len(digits)

func digitVal(b byte) int {
	return strings.IndexByte(digits, b)
}

// Between returns a rank that sorts strictly after prev and strictly
// before next. An empty prev means "no lower neighbour" (top of the
// column) and an empty next means "no upper neighbour" (bottom of the
// column). It walks the two bounds digit by digit, emitting the shared
// prefix and then a midpoint digit as soon as there is room, so the
// result stays close in length to its neighbours.
func Between(prev, next string) (string, error) {
	if prev != "" && next != "" && prev >= next {
		return "", fmt.Errorf("rank: prev %q must sort before next %q", prev, next)
	}

	var result []byte
	nextExhausted := next == ""
	for i := 0; ; i++ {
		lo := 0
		if i < len(prev) {
			lo = digitVal(prev[i])
		}

		hi := base
		if !nextExhausted {
			if i < len(next) {
				hi = digitVal(next[i])
			} else {
				// result has matched all of next's digits without ever
				// dropping below it: it cannot be strictly less than
				// next. Only degenerate bounds reach here.
				return "", fmt.Errorf("rank: no rank exists between %q and %q", prev, next)
			}
		}

		if lo == hi {
			result = append(result, digits[lo])
			continue
		}
		if hi-lo > 1 {
			result = append(result, digits[lo+(hi-lo)/2])
			return string(result), nil
		}

		// Adjacent digits: take prev's digit (which is < next's digit at
		// this position), which already makes the result sort before
		// next. next no longer constrains the deeper digits.
		result = append(result, digits[lo])
		nextExhausted = true
	}
}
