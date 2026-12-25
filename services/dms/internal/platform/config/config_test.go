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
