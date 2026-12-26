package keycloak_test

import (
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/keycloak/keycloaktest"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// The public address has no administration, so our programs must take the other one.
func TestDirect(t *testing.T) {
	k := keycloaktest.New(t)
	public, inside := "https://auth.dms.example/realms", strings.Replace(strings.TrimSuffix(k.RealmsURL(), "/realms"), "127.0.0.1", "localhost", 1)
	if err := keycloak.Direct(public, inside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keycloak.Direct("https://nowhere.example/realms", inside) })
	if err := keycloak.NewAdmin(public, "tenantctl", "x").Check(t.Context()); err != nil {
		t.Error(err)
	}
	if k.Direct != 2 { // the login and the question
		t.Errorf("%d requests to the inner address", k.Direct)
	}
	if err := keycloak.NewAdmin(k.RealmsURL(), "tenantctl", "x").Check(t.Context()); err != nil || k.Direct != 2 {
		t.Error("another address must stay as it is", err)
	}
}

func TestBothKeysArePublished(t *testing.T) {
	alone, err := secret.New(strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	both, err := secret.NewWithPrevious(strings.Repeat("b", 32), strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	one, _ := keycloak.PublicJWKS(alone)
	two, _ := keycloak.PublicJWKS(both)
	name := one[strings.Index(one, `"kid":"`):]
	name = name[:strings.Index(name, ",")]
	if strings.Count(one, `"kid"`) != 1 || strings.Count(two, `"kid"`) != 2 || strings.Count(two, name) != 1 {
		t.Error("each key needs a name that stays the same:", one, two)
	}
}
