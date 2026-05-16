package opsserver

import (
	"context"
	"fmt"
	"time"
)

// Probe is one dependency check used by /readyz.
type Probe struct {
	Name  string
	Check func(context.Context) error
}

// Readiness returns a dependency-aware readiness function. Each invocation
// gets a bounded context so a stuck dependency cannot hang the probe.
func Readiness(root context.Context, timeout time.Duration, probes ...Probe) func() error {
	return func() error {
		ctx := root
		cancel := func() {}
		if timeout > 0 {
			ctx, cancel = context.WithTimeout(root, timeout)
		}
		defer cancel()

		for _, probe := range probes {
			if probe.Check == nil {
				continue
			}
			if err := probe.Check(ctx); err != nil {
				if probe.Name == "" {
					return err
				}
				return fmt.Errorf("%s not ready: %w", probe.Name, err)
			}
		}
		return nil
	}
}
