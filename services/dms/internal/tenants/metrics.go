package tenants

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
)

// Numbers offers what the database knows about the platform to a monitoring system. Tenants
// are only counted: their names have no business in another system.
type Numbers struct{ *Service }

func desc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(name, help, labels, nil)
}

var (
	tenantsDesc  = desc("dms_tenants", "Organizations by state.", "status")
	storedDesc   = desc("dms_stored_bytes", "Bytes that all organizations have stored.")
	quotaDesc    = desc("dms_quota_bytes", "Bytes that all organizations together may store.")
	noticesDesc  = desc("dms_tenants_with_notice", "Organizations with little space, no free place for people, or a subscription that ends.", "kind")
	problemsDesc = desc("dms_problems", "What the system could not solve by itself, as on the page Health.", "kind")
	waitingDesc  = desc("dms_queue_waiting", "Work that is waiting. tasks and tasks_overdue wait for people.", "queue")
	oldestDesc   = desc("dms_queue_oldest_seconds", "How long the oldest of it has been waiting.", "queue")
	programsDesc = desc("dms_programs", "Copies of programs by state.", "name", "status")
	alertsDesc   = desc("dms_alerts", "What operators should know at the moment.", "kind")
	backupDesc   = desc("dms_backup_age_seconds", "Since the last complete backup began. Missing: there is none.")
	noteDesc     = desc("dms_destruction_list_age_seconds", "Since the list of destroyed documents was stored outside. Missing: never.")
)

// Describe implements prometheus.Collector.
func (n Numbers) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{tenantsDesc, storedDesc, quotaDesc, noticesDesc, problemsDesc, waitingDesc, oldestDesc, programsDesc, alertsDesc, backupDesc, noteDesc} {
		ch <- d
	}
}

// Collect implements prometheus.Collector.
func (n Numbers) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // the interface has no context
	defer cancel()
	if err := n.db.InPlatform(ctx, func(tx pgx.Tx) error { return collect(ctx, tx, ch) }); err != nil {
		ch <- prometheus.NewInvalidMetric(storedDesc, err)
	}
}

func collect(ctx context.Context, tx pgx.Tx, ch chan<- prometheus.Metric) error {
	send := func(d *prometheus.Desc, value float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, value, labels...)
	}
	for d, query := range map[*prometheus.Desc]string{
		tenantsDesc:  `SELECT status, count(*)::float8 FROM tenants GROUP BY status`,
		problemsDesc: `SELECT kind, sum(count)::float8 FROM platform_problems GROUP BY kind`,
		noticesDesc:  notices + `SELECT kind, count(*)::float8 FROM n GROUP BY kind`,
		waitingDesc:  `SELECT queue, waiting::float8 FROM platform_queues`,
		oldestDesc:   `SELECT queue, coalesce(greatest(extract(epoch FROM now() - oldest), 0), 0)::float8 FROM platform_queues`,
		alertsDesc:   `SELECT kind, count(*)::float8 FROM platform_alerts WHERE ended_at IS NULL AND seen_at > now() - interval '2 minutes' GROUP BY kind`,
	} {
		rows, err := tx.Query(ctx, query)
		if err != nil {
			return err
		}
		var label string
		var value float64
		if _, err := pgx.ForEachRow(rows, []any{&label, &value}, func() error { send(d, value, label); return nil }); err != nil {
			return err
		}
	}
	var stored, quota float64
	if err := tx.QueryRow(ctx, `SELECT (SELECT coalesce(sum(bytes), 0)::float8 FROM storage_usage), (SELECT coalesce(sum(quota), 0)::float8 FROM file_platforms)`).Scan(&stored, &quota); err != nil {
		return err
	}
	send(storedDesc, stored)
	send(quotaDesc, quota)
	programs, err := Running(ctx, tx)
	if err != nil {
		return err
	}
	copies := map[[2]string]float64{}
	for _, p := range programs {
		copies[[2]string{p.Name, p.Status}]++
	}
	for key, n := range copies {
		send(programsDesc, n, key[0], key[1])
	}
	backups, err := LastBackup(ctx, tx)
	if err != nil {
		return err
	}
	if backups.BegunAt != nil {
		send(backupDesc, time.Since(*backups.BegunAt).Seconds())
	}
	if backups.NotedAt != nil {
		send(noteDesc, time.Since(*backups.NotedAt).Seconds())
	}
	return nil
}
