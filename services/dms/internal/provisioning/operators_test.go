package provisioning_test

import (
	"slices"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
	"github.com/pradiptac/officeflow/services/dms/internal/operators"
)

func TestOperators(t *testing.T) {
	d, k, s := setup(t)
	const realm = operators.Name
	add := func() {
		t.Helper()
		if err := s.AddOperator(t.Context(), "Olga@host.example"); err != nil {
			t.Fatal(err)
		}
	}
	if s.AddOperator(t.Context(), "nonsense") == nil || len(k.Realms) != 0 {
		t.Error("an address without a sense was accepted")
	}
	k.Fail = "execute-actions-email"
	if s.AddOperator(t.Context(), "Olga@host.example") == nil {
		t.Error("the failure was not reported")
	}
	k.Fail = ""
	add() // goes on where it stopped
	if k.Realms[realm]["resetPasswordAllowed"] != false {
		t.Error("a mail is enough to become an operator")
	}
	want := map[any]string{"Browser - Conditional 2FA": "REQUIRED", "OTP Form": "REQUIRED", "Condition - user configured": "DISABLED", "Condition - credential": "DISABLED", "forms": "ALTERNATIVE"}
	for _, step := range k.Steps {
		if w := want[step["displayName"]]; w != "" && step["requirement"] != w {
			t.Errorf("step %v is %v", step["displayName"], step["requirement"])
		}
	}
	for _, client := range []string{"account", "account-console"} {
		if c := k.Clients[realm+"/"+client]; c == nil || c["enabled"] != false {
			t.Errorf("%s is open: %v", client, c)
		}
	}
	if d.Count(t, `SELECT count(*) FROM operators WHERE active`) != 1 || len(k.Mails) != 1 || d.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'operator.added'`) != 1 {
		t.Errorf("mails %v", k.Mails)
	}
	d.Exec(t, `INSERT INTO operator_sessions (id, operator_id, token_hash, refresh_token, expires_at, next_check_at) SELECT id, id, sha256('x'), 'x', now() + interval '1 hour', now() FROM operators`)

	// Now she has a password and an app.
	settled := func() {
		k.Accounts[realm][0]["requiredActions"] = []any{}
		k.Accounts[realm][0]["credentials"] = []keycloaktest.Object{{"id": "password"}, {"id": "otp"}}
	}
	locked := func() bool {
		a := k.Accounts[realm][0]
		return len(a["credentials"].([]keycloaktest.Object)) == 0 && slices.Contains(a["requiredActions"].([]any), any("UPDATE_PASSWORD")) && a["enabled"] == true
	}
	settled()
	add() // changes nothing
	if locked() || len(k.Mails) != 1 {
		t.Error("adding somebody again took the login away")
	}
	if err := s.ResetOperator(t.Context(), "olga@host.example"); err != nil {
		t.Fatal(err)
	}
	if !locked() || len(k.Mails) != 2 || len(k.Ended) != 2 || d.Count(t, `SELECT count(*) FROM operator_sessions`) != 0 {
		t.Errorf("after the reset: %v, mails %v", k.Accounts[realm][0], k.Mails)
	}

	settled()
	k.Fail = "/users"
	if s.RemoveOperator(t.Context(), "olga@host.example") == nil {
		t.Error("the failure was not reported")
	}
	if d.Count(t, `SELECT count(*) FROM operators WHERE active`) != 0 {
		t.Error("she is still in while Keycloak is down")
	}
	k.Fail = ""
	if err := s.RemoveOperator(t.Context(), "olga@host.example"); err != nil || k.Accounts[realm][0]["enabled"] != false {
		t.Errorf("removed: %v", err)
	}
	if s.ResetOperator(t.Context(), "olga@host.example") == nil {
		t.Error("a reset let a removed operator in again")
	}
	add() // the old password must not work
	if !locked() || d.Count(t, `SELECT count(*) FROM operators WHERE active`) != 1 {
		t.Error("somebody who comes back has the old login")
	}
	if s.RemoveOperator(t.Context(), "nobody@host.example") == nil {
		t.Error("removed somebody unknown")
	}
	if list, err := s.Operators(t.Context()); err != nil || len(list) != 1 || !list[0].Active {
		t.Errorf("list: %v %v", list, err)
	}
	if err := s.Sync(t.Context()); err != nil {
		t.Error(err)
	}
	// Another Keycloak version with other steps must not go unnoticed.
	k.Steps = k.Steps[:4]
	if s.Sync(t.Context()) == nil {
		t.Error("the second factor is not required, and nobody was told")
	}
	if d.Count(t, `SELECT count(*) FROM audit_logs`) != 0 {
		t.Error("operators are in the log of a tenant")
	}
}
