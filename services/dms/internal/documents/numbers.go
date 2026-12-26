package documents

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/access"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/texts"
)

// Settings say how a tenant numbers its documents, and how the text in scans is recognized.
type Settings struct {
	CompanyCode        string   `json:"company_code"`
	NumberFormat       string   `json:"number_format"`
	TimeZone           string   `json:"time_zone"`            // decides when a year begins
	FinancialYearStart int      `json:"financial_year_start"` // month
	TextLanguages      []string `json:"text_languages"`       // the most frequent one first
}

const (
	defaultFormat = "{company}/{department}/{year}/{sequence}"
	noDepartment  = "GEN" // code of documents without a department, or without a code anywhere above
	noTemplate    = "DOC" // code of documents without a template, or whose template has no code
)

func settings(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) (s Settings, err error) {
	var slug string
	var own *string
	err = tx.QueryRow(ctx, `
		SELECT t.slug, s.company_code, coalesce(s.number_format, $2), coalesce(s.time_zone, 'UTC'), coalesce(s.financial_year_start, 4), coalesce(s.text_languages, '{eng}')
		FROM tenants t LEFT JOIN document_settings s ON s.tenant_id = t.id WHERE t.id = $1`, tenant, defaultFormat).
		Scan(&slug, &own, &s.NumberFormat, &s.TimeZone, &s.FinancialYearStart, &s.TextLanguages)
	if own != nil {
		s.CompanyCode = *own
	} else {
		s.CompanyCode = strings.Trim(strings.ToUpper(slug[:min(len(slug), 20)]), "-")
	}
	return s, err
}

var (
	placeholder = regexp.MustCompile(`\{[^}]*\}`)
	formatRest  = regexp.MustCompile(`^[A-Za-z0-9/._-]*$`)
	companyCode = regexp.MustCompile(`^[A-Z0-9-]{1,20}$`)
)

func (s Settings) check() error {
	if !companyCode.MatchString(s.CompanyCode) {
		return httpapi.Invalid("The company code must have 1 to 20 characters: A to Z, 0 to 9 and -.")
	}
	if s.FinancialYearStart < 1 || s.FinancialYearStart > 12 {
		return httpapi.Invalid("financial_year_start must be a month from 1 to 12.")
	}
	if n := len(s.TextLanguages); n < 1 || n > texts.Most {
		return httpapi.Invalid(fmt.Sprintf("Choose 1 to %d languages for scanned pages.", texts.Most))
	}
	for i, l := range s.TextLanguages {
		if !texts.Known(l) {
			return httpapi.Invalid("text_languages must be languages from the list.")
		}
		if slices.Contains(s.TextLanguages[:i], l) {
			return httpapi.Invalid("Choose each language for scanned pages only once.")
		}
	}
	seen := map[string]bool{}
	for _, p := range placeholder.FindAllString(s.NumberFormat, -1) {
		switch p {
		case "{company}", "{department}", "{template}", "{year}", "{financial_year}", "{sequence}":
		default:
			return httpapi.Invalid("The number format can use {company}, {department}, {template}, {year}, {financial_year} and {sequence}.")
		}
		if seen[p] {
			return httpapi.Invalid("The number format can use " + p + " only once.")
		}
		seen[p] = true
	}
	if len(s.NumberFormat) > 100 || !formatRest.MatchString(placeholder.ReplaceAllString(s.NumberFormat, "")) {
		return httpapi.Invalid("The number format can have up to 100 characters. Between the placeholders are letters, digits and / . _ - allowed.")
	}
	// Without a separator "A1" and "000002" would look like "A" and "1000002".
	before, after, found := strings.Cut(s.NumberFormat, "{sequence}")
	if !found || before != "" && !strings.ContainsAny(before[len(before)-1:], "/._-") || after != "" && !strings.ContainsAny(after[:1], "/._-") {
		return httpapi.Invalid("The number format needs {sequence}, separated from the rest by / . _ or -.")
	}
	return nil
}

// series returns the number for a department, a template and a moment, with # in place of the sequence.
func (s Settings) series(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, department, template *uuid.UUID, at time.Time) (string, error) {
	var year, month int
	var code, kind *string
	err := tx.QueryRow(ctx, `
		WITH RECURSIVE place AS (
			SELECT parent_id, code, 0 AS distance FROM departments WHERE tenant_id = $1 AND id = $2
			UNION ALL
			SELECT d.parent_id, d.code, p.distance + 1 FROM departments d JOIN place p ON d.id = p.parent_id WHERE d.tenant_id = $1
		), today AS (SELECT $4::timestamptz AT TIME ZONE $3 AS t)
		SELECT extract(year FROM t)::int, extract(month FROM t)::int,
			(SELECT code FROM place WHERE code IS NOT NULL ORDER BY distance LIMIT 1),
			(SELECT code FROM document_templates WHERE tenant_id = $1 AND id = $5) FROM today`,
		tenant, department, s.TimeZone, at, template).Scan(&year, &month, &code, &kind)
	if err != nil {
		return "", err
	}
	if code == nil {
		code = new(noDepartment)
	}
	if kind == nil {
		kind = new(noTemplate)
	}
	return strings.NewReplacer("{company}", s.CompanyCode, "{department}", *code, "{template}", *kind, "{year}", fmt.Sprint(year),
		"{financial_year}", financialYear(year, month, s.FinancialYearStart), "{sequence}", "#").Replace(s.NumberFormat), nil
}

// financialYear names a financial year like 2026-27, or like 2026 if it starts in January.
func financialYear(year, month, start int) string {
	if month < start {
		year--
	}
	if start == 1 {
		return fmt.Sprint(year)
	}
	return fmt.Sprintf("%d-%02d", year, (year+1)%100)
}

func numbered(series string, sequence int64) string {
	return strings.Replace(series, "#", fmt.Sprintf("%06d", sequence), 1)
}

// nextNumber takes the next number of a series. The row of the counter stays locked until
// the document is saved, so numbers have no gaps and nobody gets the same one.
func nextNumber(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, department, template *uuid.UUID) (string, error) {
	s, err := settings(ctx, tx, tenant)
	if err != nil {
		return "", err
	}
	series, err := s.series(ctx, tx, tenant, department, template, time.Now())
	if err != nil {
		return "", err
	}
	for {
		var last int64
		if err := tx.QueryRow(ctx, `INSERT INTO document_counters AS c (tenant_id, series, last) VALUES ($1, $2, 1)
			ON CONFLICT (tenant_id, series) DO UPDATE SET last = c.last + 1 RETURNING last`, tenant, series).Scan(&last); err != nil {
			return "", err
		}
		// After a change of the format two series can meet, as "#-000001" and "000001-#" do.
		var taken bool
		number := numbered(series, last)
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM documents WHERE tenant_id = $1 AND number = $2)
			OR EXISTS (SELECT FROM destruction_items WHERE tenant_id = $1 AND number = $2 AND state IN ('destroying', 'destroyed'))`, tenant, number).Scan(&taken); err != nil || !taken {
			return number, err
		}
	}
}

type settingsView struct {
	Settings
	Example   string           `json:"example"`
	Languages []texts.Language `json:"languages"` // to choose from
}

func (c call) view(s Settings) (settingsView, error) {
	series, err := s.series(c, c.Tx, c.tenant, nil, nil, time.Now())
	return settingsView{s, numbered(series, 1), texts.Languages}, err
}

func (s *Service) getSettings(w http.ResponseWriter, r *http.Request) error {
	var out settingsView
	err := s.in(r, func(c call) error {
		if err := c.allowed(access.Can(c, c.Tx, c.tenant, c.user, access.ManageSettings, nil)); err != nil {
			return err
		}
		now, err := settings(c, c.Tx, c.tenant)
		if err != nil {
			return err
		}
		out, err = c.view(now)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}

// setSettings changes the numbers of future documents; existing ones keep theirs. With other
// languages, scanned pages are read again.
func (s *Service) setSettings(w http.ResponseWriter, r *http.Request) error {
	var in Settings
	if err := httpapi.ReadJSON(w, r, &in); err != nil {
		return err
	}
	var out settingsView
	err := s.in(r, func(c call) error {
		if err := c.allowed(access.Can(c, c.Tx, c.tenant, c.user, access.ManageSettings, nil)); err != nil {
			return err
		}
		if err := in.check(); err != nil {
			return err
		}
		var known bool
		if err := c.QueryRow(c, `SELECT EXISTS (SELECT FROM pg_timezone_names WHERE name = $1)`, in.TimeZone).Scan(&known); err != nil {
			return err
		}
		if !known {
			return httpapi.Invalid("time_zone must be a name like Europe/Berlin.")
		}
		var err error
		if out, err = c.view(in); err != nil {
			return err
		}
		if _, err := c.Exec(c, `INSERT INTO document_settings (tenant_id, company_code, number_format, time_zone, financial_year_start, text_languages) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (tenant_id) DO UPDATE SET company_code = excluded.company_code, number_format = excluded.number_format,
				time_zone = excluded.time_zone, financial_year_start = excluded.financial_year_start, text_languages = excluded.text_languages, updated_at = now()`,
			c.tenant, in.CompanyCode, in.NumberFormat, in.TimeZone, in.FinancialYearStart, in.TextLanguages); err != nil {
			return err
		}
		return c.audit("document_settings.changed", c.tenant, map[string]any{"company_code": in.CompanyCode, "number_format": in.NumberFormat,
			"time_zone": in.TimeZone, "financial_year_start": in.FinancialYearStart, "text_languages": in.TextLanguages})
	})
	if err != nil {
		return err
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
	return nil
}
