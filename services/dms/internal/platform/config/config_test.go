package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func valid(t *testing.T) {
	t.Helper()
	t.Setenv("DMS_DATABASE_URL", "postgres://dms_app:pw@db/dms")
	t.Setenv("DMS_VALKEY_URL", "redis://:pw@valkey:6379")
	t.Setenv("DMS_NATS_URL", "nats://token@nats:4222")
	t.Setenv("DMS_SOLR_URL", "http://solr:8983/solr/")
	t.Setenv("DMS_BASE_URL", "https://dms.example")
	t.Setenv("DMS_REALMS_URL", "https://auth.dms.example/realms/")
	t.Setenv("DMS_SECRET", strings.Repeat("k", 32))
}

func TestLoadAPI(t *testing.T) {
	valid(t)
	c, err := LoadAPI()
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" || c.SolrURL != "http://solr:8983/solr" {
		t.Fatalf("unexpected settings: %q %q", c.ListenAddr, c.SolrURL)
	}
}

func TestSecretFromFile(t *testing.T) {
	valid(t)
	path := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(path, []byte("postgres://dms_app:file@db/dms\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DMS_DATABASE_URL_FILE", path)
	if _, err := LoadAPI(); err == nil {
		t.Fatal("value and file together must be refused")
	}
	t.Setenv("DMS_DATABASE_URL", "")
	c, err := LoadAPI()
	if err != nil || !strings.Contains(c.DatabaseURL, ":file@") || strings.HasSuffix(c.DatabaseURL, "\n") {
		t.Fatalf("got %q, %v", c.DatabaseURL, err)
	}
}

func TestErrorsNameTheSettingButNotTheSecret(t *testing.T) {
	valid(t)
	t.Setenv("DMS_DATABASE_URL", "postgres://dms_app:topsecret@db:bad port/dms")
	t.Setenv("DMS_NATS_URL", "http://topsecret@nats:4222")
	t.Setenv("DMS_VALKEY_URL", "")
	_, err := LoadAPI()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"DMS_DATABASE_URL", "DMS_NATS_URL", "DMS_VALKEY_URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s", want)
		}
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Error("error contains a secret")
	}
}

func TestToolNeedsItsOwnFileSecret(t *testing.T) {
	valid(t)
	t.Setenv("DMS_MIGRATION_DATABASE_URL", "postgres://dms_owner:pw@db/dms")
	t.Setenv("DMS_KEYCLOAK_CLIENT", "tenantctl")
	t.Setenv("DMS_KEYCLOAK_SECRET", "pw")
	t.Setenv("DMS_SMTP_HOST", "mail")
	t.Setenv("DMS_SMTP_FROM", "dms@dms.example")
	if _, err := LoadTenantctl(); err == nil || !strings.Contains(err.Error(), "DMS_FILES_SECRET") {
		t.Errorf("without a secret for files: %v", err)
	}
	t.Setenv("DMS_FILES_SECRET", os.Getenv("DMS_SECRET"))
	if _, err := LoadTenantctl(); err == nil {
		t.Error("the same secret was accepted for both purposes")
	}
	t.Setenv("DMS_FILES_SECRET", strings.Repeat("f", 32))
	if _, err := LoadTenantctl(); err != nil {
		t.Error(err)
	}
}

func TestInsecureAddressOnlyOnLocalhost(t *testing.T) {
	for address, ok := range map[string]bool{
		"https://dms.example": true, "http://localhost:8080": true,
		"http://dms.example": false, "http://localhost.evil.example": false, "https://dms.example/path": false,
	} {
		valid(t)
		t.Setenv("DMS_BASE_URL", address)
		if _, err := LoadAPI(); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
	valid(t)
	t.Setenv("DMS_SECRET", "short")
	if _, err := LoadAPI(); err == nil || strings.Contains(err.Error(), "short") {
		t.Errorf("short secret: %v", err)
	}
}
