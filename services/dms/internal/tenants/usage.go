package tenants

import (
	"bytes"
	"context"
	"encoding/csv"
	"net/http"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
)

// Day is what was used on one day, by one tenant or by all together: of each tenant the
// highest values of the day.
type Day struct {
	Day     string `json:"day"` // UTC
	Stored  int64  `json:"stored"`
	Files   int64  `json:"files"`
	People  int64  `json:"people"`
	Tenants int64  `json:"tenants"` // that were measured
}

func (s *Service) usageByDay(w http.ResponseWriter, r *http.Request) error {
	tenant, err := httpapi.QueryID(r, "tenant")
	if err != nil {
		return err
	}
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 || days > 366 {
		return httpapi.Invalid("days must be 1 to 366.")
	}
	ctx := r.Context()
	var used []Day
	err = s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT day::text, sum(stored)::bigint, sum(files)::bigint, sum(people)::bigint, count(*) FROM tenant_usage_daily
			WHERE day > (now() AT TIME ZONE 'UTC')::date - $1::integer AND ($2::uuid IS NULL OR tenant_id = $2) GROUP BY tenant_usage_daily.day ORDER BY tenant_usage_daily.day`, days, tenant)
		if err != nil {
			return err
		}
		used, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Day])
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"days": used})
	return nil
}

// Month is what one tenant has used in a month.
type Month struct {
	Tenant        uuid.UUID `json:"tenant_id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	Plans         []string  `json:"plans"` // that it had, in the order of their names
	Days          int64     `json:"days"`  // that were measured
	StoredAverage int64     `json:"stored_average"`
	StoredMost    int64     `json:"stored_most"`
	PeopleMost    int64     `json:"people_most"`
}

// ParseMonth reads a month such as 2026-12.
func ParseMonth(text string) (time.Time, error) {
	month, err := time.Parse("2006-01", text)
	if err != nil || month.Year() < 2000 {
		return month, httpapi.Invalid("The month must look like 2026-12.")
	}
	return month, nil
}

func (s *Service) usageOfMonth(w http.ResponseWriter, r *http.Request) error {
	month, err := ParseMonth(r.URL.Query().Get("month"))
	if err != nil {
		return err
	}
	limit, after, err := httpapi.Page(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	var used []Month
	err = s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT t.id, t.slug, t.name, coalesce(array_agg(DISTINCT p.name) FILTER (WHERE p.name IS NOT NULL), '{}'), count(DISTINCT d.day),
				(sum(d.stored) / count(*))::bigint, max(d.stored), max(d.people)
			FROM tenant_usage_daily d JOIN tenants t ON t.id = d.tenant_id LEFT JOIN plans p ON p.id = d.plan_id
			WHERE d.day >= $1 AND d.day < $1 + interval '1 month' AND t.slug > $2 GROUP BY t.id ORDER BY t.slug LIMIT $3`, month, after, limit+1)
		if err != nil {
			return err
		}
		used, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Month])
		return err
	})
	if err != nil {
		return err
	}
	used, next := httpapi.Cut(used, limit, func(m Month) string { return m.Slug })
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"tenants": used, "next_cursor": next})
	return nil
}

// UsageTable is every day of a month of every tenant as CSV, for a system that writes invoices.
func UsageTable(ctx context.Context, tx pgx.Tx, month time.Time) ([]byte, error) {
	rows, err := tx.Query(ctx, `
		SELECT d.day::text, t.slug, t.name, coalesce(s.reference, ''), coalesce(p.name, ''), d.stored, d.files, d.people
		FROM tenant_usage_daily d JOIN tenants t ON t.id = d.tenant_id LEFT JOIN plans p ON p.id = d.plan_id LEFT JOIN tenant_subscriptions s ON s.tenant_id = t.id
		WHERE d.day >= $1 AND d.day < $1 + interval '1 month' ORDER BY t.slug, d.day`, month)
	if err != nil {
		return nil, err
	}
	var table bytes.Buffer
	out := csv.NewWriter(&table)
	_ = out.Write([]string{"day_utc", "short_name", "name", "reference", "plan", "stored_bytes", "files", "people"})
	var day, slug, name, reference, plan string
	var stored, files, people int64
	if _, err := pgx.ForEachRow(rows, []any{&day, &slug, &name, &reference, &plan, &stored, &files, &people}, func() error {
		return out.Write([]string{day, slug, httpapi.Cell(name), httpapi.Cell(reference), httpapi.Cell(plan), strconv.FormatInt(stored, 10), strconv.FormatInt(files, 10), strconv.FormatInt(people, 10)})
	}); err != nil {
		return nil, err
	}
	out.Flush()
	return table.Bytes(), out.Error()
}

func (s *Service) exportUsage(w http.ResponseWriter, r *http.Request) error {
	month, err := ParseMonth(r.URL.Query().Get("month"))
	if err != nil {
		return err
	}
	ctx := r.Context()
	var table []byte
	err = s.db.InPlatform(ctx, func(tx pgx.Tx) (err error) {
		if err := platformlog.Write(ctx, tx, platformlog.Event{Actor: by(ctx), Action: "usage.exported", Details: map[string]any{"month": month.Format("2006-01")}}); err != nil {
			return err
		}
		table, err = UsageTable(ctx, tx, month)
		return err
	})
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="usage-`+month.Format("2006-01")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\ufeff")) // without it Excel takes the letters for something else
	_, _ = w.Write(table)
	return nil
}

// Notice is something about a tenant that an operator may want to talk about with it.
type Notice struct {
	Tenant     uuid.UUID `json:"tenant_id"`
	TenantName string    `json:"tenant_name"`
	Kind       string    `json:"kind"`    // see NoticeKinds
	EndsOn     *string   `json:"ends_on"` // of the subscription, if the notice is about it
}

// NoticeKinds lists all kinds of notices, the most important ones first. The website has words for each.
var NoticeKinds = []string{"storage_full", "subscription_ended", "storage_almost_full", "people_full", "subscription_ending"}

const (
	mostNotices = 100
	notices     = `
	WITH now AS (SELECT (now() AT TIME ZONE 'UTC')::date AS today),
	a AS (SELECT t.id, t.slug, t.name, coalesce(u.bytes, 0) AS stored, f.quota, t.most_people, s.ends_on, (SELECT d.people FROM tenant_usage_daily d WHERE d.tenant_id = t.id ORDER BY d.day DESC LIMIT 1) AS people
		FROM tenants t LEFT JOIN file_platforms f ON f.tenant_id = t.id LEFT JOIN storage_usage u ON u.tenant_id = t.id LEFT JOIN tenant_subscriptions s ON s.tenant_id = t.id WHERE t.status = 'active'),
	n AS (
		SELECT id, slug, name, 1 AS place, 'storage_full' AS kind, NULL::date AS ends_on FROM a WHERE stored > 0 AND stored >= quota
	UNION ALL SELECT id, slug, name, 2, 'subscription_ended', ends_on FROM a, now WHERE ends_on < today
	UNION ALL SELECT id, slug, name, 3, 'storage_almost_full', NULL FROM a WHERE stored < quota AND stored >= quota * 0.9
	UNION ALL SELECT id, slug, name, 4, 'people_full', NULL FROM a WHERE people >= most_people
	UNION ALL SELECT id, slug, name, 5, 'subscription_ending', ends_on FROM a, now WHERE ends_on BETWEEN today AND today + 30)
	`
)

// Notices returns the most important ones; most nil: all.
func Notices(ctx context.Context, tx pgx.Tx, most *int) ([]Notice, error) {
	rows, err := tx.Query(ctx, notices+`SELECT id, name, kind, ends_on::text FROM n ORDER BY place, ends_on, slug LIMIT $1`, most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Notice])
}

func (s *Service) overview(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	out := struct {
		Active       int64    `json:"active"`
		Suspended    int64    `json:"suspended"`
		Provisioning int64    `json:"provisioning"`
		Stored       int64    `json:"stored"`   // bytes, now
		QuotaGB      int64    `json:"quota_gb"` // of all tenants together
		People       int64    `json:"people"`   // on the last day that was measured
		Notices      []Notice `json:"notices"`
		NoticesTotal int64    `json:"notices_total"`
		Problems     int64    `json:"problems"` // see the page about health
		ProgramsDown int64    `json:"programs_down"`
		BackupsLate  bool     `json:"backups_late"` // the backup, or the list of destroyed documents
		Warnings     int64    `json:"warnings"`     // the others on the page about health
	}{}
	err := s.db.InPlatform(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FILTER (WHERE status = 'active'), count(*) FILTER (WHERE status = 'suspended'), count(*) FILTER (WHERE status = 'provisioning'),
				(SELECT coalesce(sum(bytes), 0)::bigint FROM storage_usage), (SELECT coalesce(sum(quota >> 30), 0)::bigint FROM file_platforms),
				(SELECT coalesce(sum(people), 0)::bigint FROM tenant_usage_daily WHERE day = (SELECT max(day) FROM tenant_usage_daily)),
				(SELECT count(*) FROM platform_problems),
				(SELECT count(*) FROM platform_alerts WHERE ended_at IS NULL AND seen_at > now() - interval '2 minutes' AND tenant_id IS NULL AND kind NOT IN ('program_silent', 'program_degraded', 'backup_late', 'list_late'))
			FROM tenants`).Scan(&out.Active, &out.Suspended, &out.Provisioning, &out.Stored, &out.QuotaGB, &out.People, &out.Problems, &out.Warnings); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, notices+`SELECT count(*) FROM n`).Scan(&out.NoticesTotal); err != nil {
			return err
		}
		var err error
		if out.Notices, err = Notices(ctx, tx, &[]int{mostNotices}[0]); err != nil {
			return err
		}
		programs, err := Running(ctx, tx)
		for _, p := range programs {
			if p.Status != "ok" {
				out.ProgramsDown++
			}
		}
		if err != nil {
			return err
		}
		backups, err := LastBackup(ctx, tx)
		out.BackupsLate = backups.Late || backups.NoteLate
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}
