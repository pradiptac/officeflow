package provisioning_test

import (
	"strings"
	"testing"
)

func TestProblems(t *testing.T) {
	db, _, s := setup(t)
	id := db.AddTenant(t, "acme").String()
	for _, stmt := range []string{
		`INSERT INTO users (id, tenant_id, email) VALUES ($1, $1, 'a@example.org')`,
		`INSERT INTO uploads (id, tenant_id, user_id, idempotency_key, name, size, state, reason, sha256, staging_key, received_at, next_attempt_at)
			SELECT gen_random_uuid(), $1, $1, n || state || reason, 'n', 1, state, reason, sha256('x'), n || state || reason, now() - n * interval '2 hours', now()
			FROM (VALUES (0, 'checking', ''), (1, 'checking', ''), (0, 'infected', 'EICAR'), (0, 'failed', 'STORAGE_UNAVAILABLE'), (0, 'failed', 'CANNOT_BE_CHECKED')) v (n, state, reason)`,
		`INSERT INTO storage_attempts (id, tenant_id, upload_id, folder, outcome, tries)
			SELECT gen_random_uuid(), $1, (SELECT id FROM uploads LIMIT 1), 'f', outcome, tries FROM (VALUES ('removing', 3), ('removing', 2), ('used', 0)) v (outcome, tries)`,
	} {
		db.Exec(t, stmt, id)
	}
	problems, err := s.Problems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, p := range problems {
		text.WriteString(p.Tenant + " " + p.Text + "\n")
	}
	for _, want := range []string{"acme", "waiting to be stored", "infected: EICAR", "STORAGE_UNAVAILABLE", "does not let go"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("%q is missing", want)
		}
	}
	if len(problems) != 4 {
		t.Errorf("got:\n%s", &text)
	}
}
