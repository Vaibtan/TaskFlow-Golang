package opsserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/opsserver"
)

func TestReadinessRunsDependencyProbes(t *testing.T) {
	calls := 0
	ready := opsserver.Readiness(context.Background(), time.Second,
		opsserver.Probe{Name: "database", Check: func(context.Context) error {
			calls++
			return nil
		}},
		opsserver.Probe{Name: "redis", Check: func(context.Context) error {
			calls++
			return nil
		}},
	)

	if err := ready(); err != nil {
		t.Fatalf("expected readiness success, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected both probes to run, got %d calls", calls)
	}
}

func TestReadinessNamesFailedDependency(t *testing.T) {
	ready := opsserver.Readiness(context.Background(), time.Second,
		opsserver.Probe{Name: "database", Check: func(context.Context) error {
			return errors.New("down")
		}},
	)

	err := ready()
	if err == nil {
		t.Fatal("expected readiness failure")
	}
	if !strings.Contains(err.Error(), "database not ready") {
		t.Fatalf("expected dependency name in error, got %v", err)
	}
}

func TestReadinessUsesBoundedContext(t *testing.T) {
	ready := opsserver.Readiness(context.Background(), time.Nanosecond,
		opsserver.Probe{Name: "slow", Check: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}},
	)

	if err := ready(); err == nil {
		t.Fatal("expected timeout failure")
	}
}
