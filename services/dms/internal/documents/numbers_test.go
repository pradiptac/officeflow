package documents

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/testdb"
)

// The year begins when it begins at the place of the company.
func TestYearInTheTimeZone(t *testing.T) {
	d := testdb.Migrated(t)
	tenant := d.AddTenant(t, "acme")
	at := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	for zone, want := range map[string]string{"UTC": "2026/2026-27/#", "Asia/Kolkata": "2027/2026-27/#", "America/New_York": "2026/2026-27/#"} {
		s := Settings{NumberFormat: "{year}/{financial_year}/{sequence}", TimeZone: zone, FinancialYearStart: 4}
		err := d.App(t, 1).InTenant(t.Context(), tenant, func(tx pgx.Tx) error {
			got, err := s.series(t.Context(), tx, tenant, nil, nil, at)
			if got != want {
				t.Errorf("%s: got %s, want %s", zone, got, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestFinancialYear(t *testing.T) {
	for _, test := range []struct {
		year, month, start int
		want               string
	}{{2026, 12, 4, "2026-27"}, {2027, 3, 4, "2026-27"}, {2027, 4, 4, "2027-28"}, {2099, 12, 12, "2099-00"}, {2027, 1, 1, "2027"}, {2027, 12, 1, "2027"}} {
		if got := financialYear(test.year, test.month, test.start); got != test.want {
			t.Errorf("%d-%d, start %d: got %s, want %s", test.year, test.month, test.start, got, test.want)
		}
	}
}
