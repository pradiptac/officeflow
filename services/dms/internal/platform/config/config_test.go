package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/limit"
)

func valid(t *testing.T) {
	t.Helper()
	t.Setenv("DMS_DATABASE_URL", "postgres://dms_app:pw@db/dms")
	t.Setenv("DMS_VALKEY_URL", "redis://:pw@valkey:6379")
	t.Setenv("DMS_SOLR_URL", "http://dms_search:pw@solr:8983/solr")
	t.Setenv("DMS_BASE_URL", "https://dms.example")
	t.Setenv("DMS_REALMS_URL", "https://auth.dms.example/realms/")
	t.Setenv("DMS_SECRET", strings.Repeat("k", 32))
	files(t)
}

func files(t *testing.T) {
	t.Helper()
	t.Setenv("DMS_FILES_SECRET", strings.Repeat("f", 32))
	t.Setenv("DMS_DESTRUCTION_SECRET", strings.Repeat("d", 32))
	t.Setenv("DMS_PLATFORM_SECRET", strings.Repeat("p", 32))
	t.Setenv("DMS_AUDIT_SECRET", strings.Repeat("a", 32))
	t.Setenv("DMS_STAGING_URL", "https://s3.example/staging")
	t.Setenv("DMS_STAGING_ACCESS_KEY", "staging")
	t.Setenv("DMS_STAGING_SECRET_KEY", "pw")
}

func TestLoadAPI(t *testing.T) {
	valid(t)
	c, err := LoadAPI()
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" || !strings.HasSuffix(c.SolrURL, "@solr:8983/solr") || c.MaxUpload != 1<<30 {
		t.Fatalf("unexpected settings: %q %q", c.ListenAddr, c.SolrURL)
	}
	if c.Limits != (limit.Rates{Address: limit.Rate{PerMinute: 600, Burst: 200}, Person: limit.Rate{PerMinute: 1200, Burst: 300}, Tenant: limit.Rate{PerMinute: 12000, Burst: 2000}}) {
		t.Errorf("limits: %+v", c.Limits)
	}
	t.Setenv("DMS_LIMIT_PERSON", "0")
	if _, err := LoadAPI(); err == nil || !strings.Contains(err.Error(), "DMS_LIMIT_PERSON") {
		t.Error(err)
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
	t.Setenv("DMS_SOLR_URL", "ftp://dms_search:topsecret@solr:8983/solr")
	t.Setenv("DMS_VALKEY_URL", "")
	_, err := LoadAPI()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"DMS_DATABASE_URL", "DMS_SOLR_URL", "DMS_VALKEY_URL"} {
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
	t.Setenv("DMS_FILES_SECRET", "")
	if _, err := LoadTenantctl(); err == nil || !strings.Contains(err.Error(), "DMS_FILES_SECRET") {
		t.Errorf("without a secret for files: %v", err)
	}
	t.Setenv("DMS_FILES_SECRET", os.Getenv("DMS_SECRET"))
	if _, err := LoadTenantctl(); err == nil {
		t.Error("the same secret was accepted for both purposes")
	}
	if _, err := LoadAPI(); err == nil {
		t.Error("the API accepts the same secret for both purposes")
	}
	t.Setenv("DMS_FILES_SECRET", strings.Repeat("f", 32))
	if _, err := LoadTenantctl(); err != nil {
		t.Error(err)
	}
	for _, other := range []string{"DMS_SECRET", "DMS_FILES_SECRET"} { // the API has both
		t.Setenv("DMS_DESTRUCTION_SECRET", os.Getenv(other))
		if _, err := LoadTenantctl(); err == nil || !strings.Contains(err.Error(), other) {
			t.Errorf("the account that destroys files uses %s: %v", other, err)
		}
	}
}

func TestLoadProvisioner(t *testing.T) {
	valid(t)
	t.Setenv("DMS_MIGRATION_DATABASE_URL", "postgres://dms_owner:pw@db/dms")
	t.Setenv("DMS_KEYCLOAK_CLIENT", "tenantctl")
	t.Setenv("DMS_KEYCLOAK_SECRET", "pw")
	t.Setenv("DMS_SMTP_HOST", "mail")
	t.Setenv("DMS_SMTP_FROM", "dms@dms.example")
	for address, ok := range map[string]bool{"https://{tenant}.files.example": true, "https://files-{tenant}.example:9200/": true, "": false, "https://files.example": false,
		"http://{tenant}.files.example": false, "https://files.example/{tenant}": false, "https://{tenant}@files.example": false, "https://{tenant}.{tenant}.example": false, "{tenant}.files.example": false} {
		t.Setenv("DMS_OPENCLOUD_URL", address)
		c, err := LoadProvisioner()
		if (err == nil) != ok {
			t.Errorf("%q: %v", address, err)
		}
		if ok && (c.OpenCloudURL != strings.TrimRight(address, "/") || c.DestroyKeys == nil) {
			t.Errorf("%q: %q", address, c.OpenCloudURL)
		}
	}
}

func TestPlatformHasKeysOfItsOwn(t *testing.T) {
	valid(t)
	t.Setenv("DMS_PLATFORM_DATABASE_URL", "postgres://dms_platform:pw@db/dms")
	t.Setenv("DMS_SMTP_HOST", "mail.example")
	t.Setenv("DMS_SMTP_FROM", "dms@dms.example")
	if c, err := LoadPlatform(); err != nil || c.Keys == nil || c.RealmsURL != "https://auth.dms.example/realms" || c.LoginEvents != "" || c.Mail.Host != "mail.example" || c.Metrics != (Metrics{Addr: ":9090"}) {
		t.Errorf("%q %v", c.RealmsURL, err)
	}
	t.Run("monitoring", func(t *testing.T) {
		t.Setenv("DMS_KEYCLOAK_METRICS_URL", "http://keycloak:9000/metrics")
		t.Setenv("DMS_METRICS_TOKEN", strings.Repeat("m", 32))
		t.Setenv("DMS_METRICS_ADDR", "127.0.0.1:9100")
		if c, err := LoadPlatform(); err != nil || c.LoginEvents != "http://keycloak:9000/metrics" || c.Metrics != (Metrics{"127.0.0.1:9100", strings.Repeat("m", 32)}) {
			t.Errorf("%+v %v", c.Metrics, err)
		}
	})
	for name, value := range map[string]string{"DMS_METRICS_TOKEN": "short", "DMS_KEYCLOAK_METRICS_URL": "keycloak:9000", "DMS_SMTP_HOST": ""} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if _, err := LoadPlatform(); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%q: %v", value, err)
			}
		})
	}
	for _, other := range []string{"DMS_SECRET", "DMS_FILES_SECRET", "DMS_DESTRUCTION_SECRET"} {
		t.Setenv("DMS_PLATFORM_SECRET", os.Getenv(other))
		if _, err := LoadPlatform(); err == nil || !strings.Contains(err.Error(), other) {
			t.Errorf("the platform uses %s: %v", other, err)
		}
	}
}

func TestLoadWorker(t *testing.T) {
	files(t)
	t.Setenv("DMS_WORKER_DATABASE_URL", "postgres://dms_worker:pw@db/dms")
	t.Setenv("DMS_REALMS_URL", "https://auth.dms.example/realms/")
	t.Setenv("DMS_SOLR_URL", "http://dms_index:pw@solr:8983/solr")
	t.Setenv("DMS_CLAMAV_ADDR", "clamav:3310")
	t.Setenv("DMS_READER_URL", "http://reader:9998")
	t.Setenv("DMS_BASE_URL", "https://dms.example")
	t.Setenv("DMS_SMTP_HOST", "mail.example")
	t.Setenv("DMS_SMTP_FROM", "dms@dms.example")
	if c, err := LoadWorker(); err != nil || c.Parallel != 4 || c.Readers != 2 || c.Drawing != 1 || c.ReaderURL != "http://reader:9998" || c.RealmsURL != "https://auth.dms.example/realms" || c.Mail != (Mail{Host: "mail.example", Port: "587", From: "dms@dms.example", StartTLS: true}) {
		t.Errorf("%d %q %v", c.Parallel, c.RealmsURL, err)
	}
	if c, err := LoadWorker(); err != nil || c.BackupDays != nil {
		t.Errorf("nobody has said how long backups are kept: %v, %v", c.BackupDays, err)
	}
	for value, want := range map[string]int{"": 3, "0": 0, "7": 7} {
		t.Run("signatures "+value, func(t *testing.T) {
			t.Setenv("DMS_SIGNATURES_DAYS", value)
			if c, err := LoadWorker(); err != nil || c.Signatures != want {
				t.Error(c.Signatures, err)
			}
		})
	}
	t.Run("backups", func(t *testing.T) {
		t.Setenv("DMS_BACKUP_DAYS", "35")
		if c, err := LoadWorker(); err != nil || c.BackupDays == nil || *c.BackupDays != 35 {
			t.Error(c.BackupDays, err)
		}
	})
	for name, value := range map[string]string{
		"DMS_DESTRUCTION_SECRET": strings.Repeat("f", 32), "DMS_BACKUP_DAYS": "never", "DMS_SIGNATURES_DAYS": "-1", "DMS_WORKER_PARALLEL": "0", "DMS_READER_PARALLEL": "17", "DMS_PAGES_PARALLEL": "9", "DMS_READER_URL": "", "DMS_CLAMAV_ADDR": "", "DMS_SOLR_URL": "", "DMS_STAGING_SECRET_KEY": "", "DMS_STAGING_URL": "http://s3.example/staging", "DMS_LOG_LEVEL": "loud",
		"DMS_BASE_URL": "http://dms.example", "DMS_SMTP_HOST": "", "DMS_SMTP_PORT": "x", "DMS_SMTP_FROM": "DMS <dms@dms.example>", "DMS_SMTP_STARTTLS": "false",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if _, err := LoadWorker(); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%q: %v", value, err)
			}
		})
	}
}

func TestMailLogin(t *testing.T) {
	TestLoadWorker(t)
	t.Setenv("DMS_SMTP_USER", "dms")
	if _, err := LoadWorker(); err == nil || !strings.Contains(err.Error(), "DMS_SMTP_PASSWORD") {
		t.Error("a user without a password:", err)
	}
	t.Setenv("DMS_SMTP_PASSWORD", "pw")
	if c, err := LoadWorker(); err != nil || c.Mail.User != "dms" || c.Mail.Password != "pw" {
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
	t.Setenv("DMS_STAGING_URL", "http://s3.example/staging")
	if _, err := LoadAPI(); err == nil {
		t.Error("staging without encryption was accepted")
	}
	valid(t)
	t.Setenv("DMS_SECRET", "short")
	if _, err := LoadAPI(); err == nil || strings.Contains(err.Error(), "short") {
		t.Errorf("short secret: %v", err)
	}
}

func TestLoadBackup(t *testing.T) {
	for name, value := range map[string]string{
		"DMS_BACKUP_URL": "https://s3.example/backups", "DMS_BACKUP_ACCESS_KEY": "backup", "DMS_BACKUP_SECRET_KEY": "secret", "DMS_BACKUP_RECIPIENT": "age1pq1x", "DMS_BACKUP_SIGNING_KEY": "key",
		"DMS_BACKUP_DAYS": "90", "DMS_BACKUP_DATABASE_URL": "postgres://dms_backup@db/dms", "DMS_S3_URL": "https://files.example/", "DMS_STAGING_SECRET_KEY": "staging", "DMS_BASE_URL": "https://dms.example",
	} {
		t.Setenv(name, value)
	}
	if c, err := LoadBackup(); err != nil || c.Days != 90 || c.Protected != 0 || c.S3URL != "https://files.example" {
		t.Error(c.Days, c.Protected, c.S3URL, err)
	}
	t.Run("protected", func(t *testing.T) {
		t.Setenv("DMS_BACKUP_PROTECTED_DAYS", "30")
		if c, err := LoadBackup(); err != nil || c.Days != 90 || c.Protected != 30 {
			t.Error(c.Days, c.Protected, err)
		}
	})
	for name, value := range map[string]string{
		"DMS_BACKUP_DAYS": "", "DMS_BACKUP_PROTECTED_DAYS": "88", "DMS_BACKUP_URL": "http://s3.example/backups", "DMS_S3_URL": "http://files.example", "DMS_BACKUP_SIGNING_KEY": "", "DMS_BACKUP_RECIPIENT": "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if _, err := LoadBackup(); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%q: %v", value, err)
			}
		})
	}
	// Restoring needs the key from outside.
	if _, err := LoadRestore(); err == nil || !strings.Contains(err.Error(), "DMS_BACKUP_IDENTITY") {
		t.Error(err)
	}
	t.Setenv("DMS_BACKUP_IDENTITY", "AGE-SECRET-KEY-PQ-1X")
	if c, err := LoadRestore(); err != nil || c.Identity == "" {
		t.Error(err)
	}
	t.Setenv("DMS_BACKUP_SIGNING_KEY", "")
	if _, err := LoadRestore(); err == nil || !strings.Contains(err.Error(), "DMS_BACKUP_VERIFY") {
		t.Error(err)
	}
}

// Whoever can write logs must not be able to seal them.
func TestSealsHaveAKeyOfTheirOwn(t *testing.T) {
	valid(t)
	t.Setenv("DMS_MIGRATION_DATABASE_URL", "postgres://dms_owner:pw@db/dms")
	t.Setenv("DMS_KEYCLOAK_CLIENT", "tenantctl")
	t.Setenv("DMS_KEYCLOAK_SECRET", "x")
	t.Setenv("DMS_SMTP_HOST", "mail.example")
	t.Setenv("DMS_SMTP_FROM", "dms@dms.example")
	if _, err := LoadTenantctl(); err != nil {
		t.Fatal(err)
	}
	for _, letter := range []string{"k", "f", "d", "p"} {
		t.Setenv("DMS_AUDIT_SECRET", strings.Repeat(letter, 32))
		if _, err := LoadTenantctl(); err == nil || !strings.Contains(err.Error(), "DMS_AUDIT_SECRET") {
			t.Errorf("%s: %v", letter, err)
		}
	}
}
