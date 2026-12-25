// Package config reads settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// API holds the settings of the API process.
type API struct {
	ListenAddr   string // public API, reached through the reverse proxy
	InternalAddr string // health endpoints, never published
	LogLevel     slog.Level
	DatabaseURL  string // must use the restricted application role
	ValkeyURL    string
	NATSURL      string
	SolrURL      string
	Login
}

// Login holds what the API and tenantctl need to know about addresses and keys.
type Login struct {
	BaseURL   *url.URL // tenants live one level below it: https://acme.dms.example
	RealmsURL string   // Keycloak address that ends in /realms, as users see it
	Keys      *secret.Keys
}

// LoadAPI reads the API settings and reports every problem at once.
func LoadAPI() (API, error) {
	var r reader
	c := API{
		ListenAddr:   r.optional("DMS_LISTEN_ADDR", ":8080"),
		InternalAddr: r.optional("DMS_INTERNAL_ADDR", ":8081"),
		DatabaseURL:  r.url("DMS_DATABASE_URL", "postgres", "postgresql"),
		ValkeyURL:    r.url("DMS_VALKEY_URL", "redis", "rediss"),
		NATSURL:      r.url("DMS_NATS_URL", "nats", "tls"),
		SolrURL:      strings.TrimRight(r.url("DMS_SOLR_URL", "http", "https"), "/"),
		Login:        r.login(),
	}
	if err := c.LogLevel.UnmarshalText([]byte(r.optional("DMS_LOG_LEVEL", "info"))); err != nil {
		r.fail("DMS_LOG_LEVEL: use debug, info, warn or error")
	}
	return c, errors.Join(r.errs...)
}

// LoadMigrationURL reads the database URL of the schema owner.
func LoadMigrationURL() (string, error) {
	var r reader
	u := r.url("DMS_MIGRATION_DATABASE_URL", "postgres", "postgresql")
	return u, errors.Join(r.errs...)
}

// Tenantctl holds the settings of the operator tool.
type Tenantctl struct {
	Login
	DatabaseURL    string // the schema owner
	FileKeys       *secret.Keys
	KeycloakClient string
	KeycloakSecret string
	SMTP           map[string]string // in the format of Keycloak
}

// LoadTenantctl reads the settings of the operator tool.
func LoadTenantctl() (Tenantctl, error) {
	var r reader
	c := Tenantctl{
		Login:          r.login(),
		DatabaseURL:    r.url("DMS_MIGRATION_DATABASE_URL", "postgres", "postgresql"),
		FileKeys:       r.keys("DMS_FILES_SECRET"),
		KeycloakClient: r.required("DMS_KEYCLOAK_CLIENT"),
		KeycloakSecret: r.required("DMS_KEYCLOAK_SECRET"),
		SMTP: map[string]string{
			"host": r.required("DMS_SMTP_HOST"), "port": r.optional("DMS_SMTP_PORT", "587"),
			"from": r.required("DMS_SMTP_FROM"), "starttls": r.optional("DMS_SMTP_STARTTLS", "true"),
		},
	}
	if user := r.value("DMS_SMTP_USER"); user != "" {
		c.SMTP["auth"], c.SMTP["user"], c.SMTP["password"] = "true", user, r.required("DMS_SMTP_PASSWORD")
	}
	// A stolen copy of the one must not be enough for the other.
	if r.value("DMS_FILES_SECRET") == r.value("DMS_SECRET") {
		r.fail("DMS_FILES_SECRET and DMS_SECRET must be different")
	}
	return c, errors.Join(r.errs...)
}

type reader struct{ errs []error }

func (r *reader) required(name string) string {
	v := r.value(name)
	if v == "" {
		r.fail("%s is required", name)
	}
	return v
}

func (r *reader) login() Login {
	l := Login{BaseURL: &url.URL{}, RealmsURL: strings.TrimRight(r.url("DMS_REALMS_URL", "http", "https"), "/")}
	if v := r.url("DMS_BASE_URL", "http", "https"); v != "" {
		l.BaseURL, _ = url.Parse(v)
		if strings.Trim(l.BaseURL.Path, "/") != "" {
			r.fail("DMS_BASE_URL must not contain a path")
		}
		// Without HTTPS a session cookie can be read on the way.
		if l.BaseURL.Scheme == "http" && l.BaseURL.Hostname() != "localhost" {
			r.fail("DMS_BASE_URL must use https, except on localhost")
		}
	}
	l.Keys = r.keys("DMS_SECRET")
	return l
}

func (r *reader) keys(name string) *secret.Keys {
	keys, err := secret.New(r.required(name))
	if err != nil {
		r.fail("%s: %w", name, err)
	}
	return keys
}

func (r *reader) fail(format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf(format, args...))
}

// value returns NAME, or the content of the file named by NAME_FILE.
func (r *reader) value(name string) string {
	path := os.Getenv(name + "_FILE")
	if path == "" {
		return os.Getenv(name)
	}
	if os.Getenv(name) != "" {
		r.fail("%s and %s_FILE are both set", name, name)
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator chooses the path
	if err != nil {
		r.fail("%s_FILE: %w", name, err)
	}
	return strings.TrimSpace(string(b))
}

func (r *reader) optional(name, fallback string) string {
	if v := r.value(name); v != "" {
		return v
	}
	return fallback
}

// url requires an absolute URL. Errors never contain the value, which may hold a password.
func (r *reader) url(name string, schemes ...string) string {
	before := len(r.errs)
	v := r.value(name)
	if len(r.errs) > before {
		return ""
	}
	if v == "" {
		r.fail("%s is required", name)
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		r.fail("%s is not a valid URL", name)
		return ""
	}
	for _, s := range schemes {
		if u.Scheme == s {
			return v
		}
	}
	r.fail("%s must start with %s://", name, strings.Join(schemes, ":// or "))
	return ""
}
