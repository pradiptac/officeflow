package health

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

func up(context.Context) error   { return nil }
func down(context.Context) error { return errors.New("down") }
func hang(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestStatus(t *testing.T) {
	for _, tc := range []struct {
		name               string
		required, optional func(context.Context) error
		want               Status
	}{
		{"all up", up, up, OK},
		{"optional down", up, down, Degraded},
		{"required down", down, up, Unavailable},
		{"both down", down, down, Unavailable},
		{"optional hangs", up, hang, Degraded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewMonitor(slog.New(slog.DiscardHandler), 20*time.Millisecond,
				Check{"optional", false, tc.optional}, Check{"required", true, tc.required})
			if got := m.Report().Status; got != Unavailable {
				t.Fatalf("before the first round: %s", got)
			}
			m.round(t.Context())
			if got := m.Report().Status; got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestRunStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	m := NewMonitor(slog.New(slog.DiscardHandler), time.Second, Check{"a", true, up})
	done := make(chan struct{})
	go func() { m.Run(ctx, time.Millisecond); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}
