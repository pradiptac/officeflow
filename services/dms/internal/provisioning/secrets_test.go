package provisioning_test

import (
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
)

func TestKeycloakPasswords(t *testing.T) {
	_, k, s := setup(t)
	secret, password := strings.Repeat("n", 32), strings.Repeat("a", 32)
	if s.ChangeKeycloakPasswords(t.Context(), "tenantctl", "short", password) == nil || s.ChangeKeycloakPasswords(t.Context(), "tenantctl", secret, "") == nil {
		t.Error("a short password was accepted")
	}
	k.Clients["master/tenantctl"] = map[string]any{"clientId": "tenantctl"}
	if err := s.ChangeKeycloakPasswords(t.Context(), "tenantctl", secret, password); err != nil {
		t.Error("without the first administrator:", err)
	}
	k.Accounts["master"] = append(k.Accounts["master"], keycloaktest.Account("1", "admin"))
	if err := s.ChangeKeycloakPasswords(t.Context(), "tenantctl", secret, password); err != nil {
		t.Error(err)
	}
	if k.Clients["master/tenantctl"]["secret"] != secret || k.Passwords["1"] != password {
		t.Error("Keycloak does not know the new passwords")
	}
	delete(k.Clients, "master/tenantctl")
	if s.ChangeKeycloakPasswords(t.Context(), "tenantctl", secret, password) == nil {
		t.Error("the client is missing, but no error")
	}
}

func TestAddressOfTheAdministration(t *testing.T) {
	_, k, s := setup(t)
	k.Realms["master"] = map[string]any{"realm": "master", "attributes": map[string]any{"other": "stays"}}
	if err := s.Sync(t.Context()); err != nil || len(k.Realms["master"]["attributes"].(map[string]any)) != 1 {
		t.Error("changed without a setting:", err)
	}
	s.AdminURL = "http://localhost:8081"
	if err := s.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Sync(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if k.Logins != 2 {
		t.Errorf("%d logins: Keycloak does not accept a token from before the change, so there must be one more, and only one", k.Logins)
	}
	if a := k.Realms["master"]["attributes"].(map[string]any); a["frontendUrl"] != s.AdminURL || a["other"] != "stays" {
		t.Error(a)
	}
}

func TestSecretsAreLogged(t *testing.T) {
	db, _, s := setup(t)
	if s.SecretsChanged(t.Context(), "everything") == nil {
		t.Error("an unknown word was accepted")
	}
	for _, what := range []string{"keys", "passwords", "keys"} {
		if err := s.SecretsChanged(t.Context(), what); err != nil {
			t.Fatal(err)
		}
	}
	if all, err := s.Secrets(t.Context()); err != nil || len(all) != 2 || all[0].What != "keys" {
		t.Error(all, err)
	}
	if n := db.Count(t, `SELECT count(*) FROM platform_logs WHERE action = 'secrets.changed'`); n != 3 {
		t.Error(n)
	}
}
