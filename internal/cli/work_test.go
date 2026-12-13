package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zon/octoba/internal/work"
)

func TestWorkCommandPassesArguments(t *testing.T) {
	original := runWork
	t.Cleanup(func() { runWork = original })

	var got work.Args
	runWork = func(ctx context.Context, args work.Args, runtime work.Runtime) error {
		got = args
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"work",
		"octoba",
		"2026-12-02T12:00:00Z",
		"42",
		"orders.created",
		"orders",
		"orders-created",
		"2",
	}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	want := work.Args{
		Stream:    "octoba",
		Epoch:     "2026-12-02T12:00:00Z",
		Sequence:  42,
		Subject:   "orders.created",
		Namespace: "orders",
		Name:      "orders-created",
		Retry:     2,
	}
	if got != want {
		t.Errorf("Args = %+v, want %+v", got, want)
	}
}

func TestWorkCommandPassesScheduleArguments(t *testing.T) {
	original := runWork
	t.Cleanup(func() { runWork = original })

	var got work.Args
	runWork = func(ctx context.Context, args work.Args, runtime work.Runtime) error {
		got = args
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"work",
		"weekday-report-4k2p9",
		"orders",
		"weekday-report",
		"2",
	}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("Run() = %d, want 0; stderr: %s", code, stderr.String())
	}
	want := work.Args{
		Run:       "weekday-report-4k2p9",
		Namespace: "orders",
		Name:      "weekday-report",
		Retry:     2,
	}
	if got != want {
		t.Errorf("Args = %+v, want %+v", got, want)
	}
}

func TestWorkInputFailureExitsThree(t *testing.T) {
	original := runWork
	t.Cleanup(func() { runWork = original })

	runWork = func(context.Context, work.Args, work.Runtime) error {
		return &work.InputFailure{Err: errors.New("message not found")}
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"work",
		"octoba",
		"2026-12-02T12:00:00Z",
		"42",
		"orders.created",
		"orders",
		"orders-created",
		"0",
	}, &stdout, &stderr)

	if code != 3 {
		t.Fatalf("Run() = %d, want 3; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "message not found") {
		t.Errorf("stderr does not hold the failure:\n%s", stderr.String())
	}
}
