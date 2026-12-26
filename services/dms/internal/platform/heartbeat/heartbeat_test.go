package heartbeat_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/heartbeat"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
)

func TestRun(t *testing.T) {
	d := testdb.Migrated(t)
	log := slog.New(slog.DiscardHandler)
	m := health.NewMonitor(log, time.Second,
		health.Check{Name: "good", Run: func(context.Context) error { return nil }},
		health.Check{Name: "bad", Run: func(context.Context) error { return errors.New("down") }})
	ctx, cancel := context.WithCancel(t.Context())
	go m.Run(ctx, time.Hour)
	done := make(chan struct{})
	for program, role := range map[string]string{"api": "dms_app", "worker": "dms_worker", "platform": "dms_platform"} {
		go func() {
			heartbeat.Run(ctx, d.As(t, role, 1).InPlatform, program, m, 5*time.Millisecond, log)
			done <- struct{}{}
		}()
	}
	count := func(where string) int { return d.Count(t, `SELECT count(*) FROM platform_programs WHERE `+where) }
	for end := time.Now().Add(20 * time.Second); count(`status = 'degraded' AND services = '{"good": true, "bad": false}' AND instance <> '' AND (measures->>'disk_used')::float8 > 0`) != 3; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no signs of life")
		}
	}
	d.Exec(t, `UPDATE platform_programs SET seen_at = now() - interval '1 hour'`)
	for end := time.Now().Add(20 * time.Second); count(`seen_at > now() - interval '1 minute'`) != 3; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("only one sign of life")
		}
	}
	cancel()
	for range 3 {
		<-done
	}
	if count(`true`) != 0 {
		t.Error("programs that have stopped as they should are missed")
	}
}
