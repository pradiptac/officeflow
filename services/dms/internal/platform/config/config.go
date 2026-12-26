// Package config reads settings from environment variables.
package config

import (
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/encrypt"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/limit"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/seals"
	"github.com/pradiptac/officeflow/services/dms/internal/staging"
)

// API holds the settings of the API process.
type API struct {
	ListenAddr   string // public API, reached through the reverse proxy
	InternalAddr string // health endpoints, never published
	LogLevel     slog.Level
	DatabaseURL  string // must use the restricted application role
	ValkeyURL    string
	SolrURL      string // with the account that can only read
	Files
	MaxUpload int64 // bytes
	Login
	Metrics Metrics
	Limits  limit.Rates
	TLS     *tls.Config // for ListenAddr and Metrics
}

// Metrics is where a monitoring system can ask for numbers. Without a token nobody can.
type Metrics struct{ Addr, Token string }

// Files holds what programs need that handle files.
type Files struct {
	FileKeys *secret.Keys
	Staging  staging.Settings
}

// Login holds what the API and tenantctl need to know about addresses and keys.
type Login struct {
	BaseURL   *url.URL // tenants live one level below it: https://acme.dms.example
	RealmsURL string   // Keycloak address that ends in /realms, as users see it
	// KeycloakURL is where our programs reach Keycloak. Only there it can be managed.
	KeycloakURL string
	Keys        *secret.Keys
}

// LoadAPI reads the API settings and reports every problem at once.
func LoadAPI() (API, error) {
	var r reader
	c := API{
		ListenAddr:   r.optional("DMS_LISTEN_ADDR", ":8080"),
		InternalAddr: r.optional("DMS_INTERNAL_ADDR", ":8081"),
		DatabaseURL:  r.url("DMS_DATABASE_URL", "postgres", "postgresql"),
		ValkeyURL:    r.url("DMS_VALKEY_URL", "redis", "rediss"),
		SolrURL:      r.url("DMS_SOLR_URL", "http", "https"),
		Files:        r.files(),
		MaxUpload:    int64(r.number("DMS_MAX_UPLOAD_MB", 1024, 1024)) << 20,
		Login:        r.login(),
		LogLevel:     r.logLevel(),
		Metrics:      r.metrics(),
		Limits:       r.limits(),
	}
	c.TLS = r.certificate(c.ListenAddr, c.Metrics)
	return c, errors.Join(r.errs...)
}

// Worker holds the settings of the worker process. It does not know DMS_SECRET.
type Worker struct {
	InternalAddr string // health endpoints, never published
	LogLevel     slog.Level
	DatabaseURL  string // must use the role dms_worker
	RealmsURL    string
	KeycloakURL  string
	SolrURL      string // with the account that can write
	Scanner      string // host and port of ClamAV
	PlainScanner bool   // it is on this computer and has no encryption
	Signatures   int    // days after which those of ClamAV are too old; 0: never
	Parallel     int    // uploads at the same time
	ReaderURL    string // Tika, which reads the text in files
	Readers      int    // files that are read at the same time
	Drawing      int    // files whose pages are drawn at the same time; each can take more than 1 GB of memory
	BaseURL      *url.URL
	Mail         Mail
	Files
	DestroyKeys *secret.Keys // for the account that can destroy files; the API must not have them
	BackupDays  *int         // how long backups are kept; nil: nobody has said so yet
	Metrics     Metrics
	TLS         *tls.Config // for Metrics
}

// LoadWorker reads the settings of the worker.
func LoadWorker() (Worker, error) {
	var r reader
	c := Worker{
		InternalAddr: r.optional("DMS_INTERNAL_ADDR", ":8081"),
		LogLevel:     r.logLevel(),
		DatabaseURL:  r.url("DMS_WORKER_DATABASE_URL", "postgres", "postgresql"),
		RealmsURL:    r.realms(),
		KeycloakURL:  r.keycloak(),
		SolrURL:      r.url("DMS_SOLR_URL", "http", "https"),
		Scanner:      r.required("DMS_CLAMAV_ADDR"),
		Parallel:     r.number("DMS_WORKER_PARALLEL", 4, 64),
		ReaderURL:    r.url("DMS_READER_URL", "http", "https"),
		Readers:      r.number("DMS_READER_PARALLEL", 2, 16),
		Drawing:      r.number("DMS_PAGES_PARALLEL", 1, 8),
		BaseURL:      r.baseURL(),
		Files:        r.files(),
		DestroyKeys:  r.destroyKeys(),
		Metrics:      r.metrics(),
	}
	c.Mail = r.mail()
	if r.value("DMS_SIGNATURES_DAYS") != "0" {
		c.Signatures = r.number("DMS_SIGNATURES_DAYS", 3, 365)
	}
	if r.value("DMS_BACKUP_DAYS") != "" {
		c.BackupDays = new(r.number("DMS_BACKUP_DAYS", 0, 3650))
	}
	if host, _, err := net.SplitHostPort(c.Scanner); err == nil {
		c.PlainScanner = encrypt.Local(host)
	}
	c.TLS = r.certificate("127.0.0.1", c.Metrics)
	return c, errors.Join(r.errs...)
}

// Platform holds the settings of the administration of the platform.
type Platform struct {
	ListenAddr   string // reached through the reverse proxy
	InternalAddr string // health endpoints, never published
	LogLevel     slog.Level
	DatabaseURL  string // must use the role dms_platform
	Login               // with keys of its own
	Mail         Mail   // for emails to operators
	Metrics      Metrics
	Limits       limit.Rates
	LoginEvents  string // where Keycloak counts logins; empty: nobody watches failed ones
	Certificates string // folder with those of all programs; empty: nobody watches when they end
	Website      string // folder with the certificate for browsers; empty: nobody watches when it ends
	TLS          *tls.Config
}

// LoadPlatform reads the settings of the administration of the platform.
func LoadPlatform() (Platform, error) {
	var r reader
	c := Platform{
		ListenAddr:   r.optional("DMS_LISTEN_ADDR", ":8080"),
		InternalAddr: r.optional("DMS_INTERNAL_ADDR", ":8081"),
		LogLevel:     r.logLevel(),
		DatabaseURL:  r.url("DMS_PLATFORM_DATABASE_URL", "postgres", "postgresql"),
		Login:        r.addresses(),
		Metrics:      r.metrics(),
		Limits:       r.limits(),
	}
	c.Keys, c.Mail = r.platformKeys(), r.mail()
	if r.value("DMS_KEYCLOAK_METRICS_URL") != "" {
		c.LoginEvents = r.url("DMS_KEYCLOAK_METRICS_URL", "http", "https")
	}
	c.Certificates, c.Website = r.value("DMS_CERTIFICATES"), r.value("DMS_WEBSITE_CERTIFICATE")
	c.TLS = r.certificate(c.ListenAddr, c.Metrics)
	return c, errors.Join(r.errs...)
}

// Mail is how to reach the mail server.
type Mail struct {
	Host, Port, From string
	StartTLS         bool
	User, Password   string // empty: no login
}

// Server returns the mail server for package mailer. base says who we are.
func (m Mail) Server(base *url.URL) mailer.Server {
	return mailer.Server{Host: m.Host, Port: m.Port, From: m.From, StartTLS: m.StartTLS, User: m.User, Password: m.Password, Hello: base.Hostname()}
}

// mail allows a connection without encryption only on this computer.
func (r *reader) mail() Mail {
	m := Mail{Host: r.required("DMS_SMTP_HOST"), Port: strconv.Itoa(r.number("DMS_SMTP_PORT", 587, 65535)), From: r.required("DMS_SMTP_FROM"), User: r.value("DMS_SMTP_USER")}
	if a, err := mail.ParseAddress(m.From); m.From != "" && (err != nil || a.Address != m.From) {
		r.fail("DMS_SMTP_FROM must be an email address without a name")
	}
	var err error
	if m.StartTLS, err = strconv.ParseBool(r.optional("DMS_SMTP_STARTTLS", "true")); err != nil || !m.StartTLS && !encrypt.Local(m.Host) {
		r.fail("DMS_SMTP_STARTTLS must be true, except for a server on this computer")
	}
	if m.User != "" {
		m.Password = r.required("DMS_SMTP_PASSWORD")
	}
	return m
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
	DatabaseURL      string // the schema owner
	FileKeys         *secret.Keys
	DestroyKeys      *secret.Keys
	PlatformKeys     *secret.Keys // for the login of operators
	AuditKeys        *secret.Keys // for the seals of the logs; no program that writes logs has them
	OldAuditKeys     []seals.OldKey
	KeycloakClient   string
	KeycloakSecret   string
	SMTP             map[string]string // in the format of Keycloak
	KeycloakAdminURL string            // where people administer Keycloak, if that is not the public address
}

// LoadTenantctl reads the settings of the operator tool.
func LoadTenantctl() (Tenantctl, error) {
	var r reader
	c := Tenantctl{
		Login:          r.login(),
		DatabaseURL:    r.url("DMS_MIGRATION_DATABASE_URL", "postgres", "postgresql"),
		FileKeys:       r.fileKeys(),
		DestroyKeys:    r.destroyKeys(),
		PlatformKeys:   r.platformKeys(),
		AuditKeys:      r.keysOfTheirOwn("DMS_AUDIT_SECRET", "DMS_PLATFORM_SECRET", "DMS_FILES_SECRET", "DMS_SECRET", "DMS_DESTRUCTION_SECRET"),
		KeycloakClient: r.required("DMS_KEYCLOAK_CLIENT"),
		KeycloakSecret: r.required("DMS_KEYCLOAK_SECRET"),
	}
	c.OldAuditKeys = r.oldAuditKeys()
	if r.optional("DMS_KEYCLOAK_ADMIN_URL", "") != "" {
		c.KeycloakAdminURL = strings.TrimRight(r.url("DMS_KEYCLOAK_ADMIN_URL", "http", "https"), "/")
	}
	m := r.mail()
	c.SMTP = map[string]string{"host": m.Host, "port": m.Port, "from": m.From, "starttls": strconv.FormatBool(m.StartTLS)}
	if m.User != "" {
		c.SMTP["auth"], c.SMTP["user"], c.SMTP["password"] = "true", m.User, m.Password
	}
	return c, errors.Join(r.errs...)
}

// Provisioner holds the settings of the program that sets tenants up. It can do the same as tenantctl.
type Provisioner struct {
	Tenantctl
	InternalAddr string // health endpoints, never published
	LogLevel     slog.Level
	OpenCloudURL string // of a tenant, with {tenant} where its short name belongs
}

// LoadProvisioner reads the settings of the provisioner.
func LoadProvisioner() (Provisioner, error) {
	common, err := LoadTenantctl()
	r := reader{}
	if err != nil {
		r.errs = append(r.errs, err)
	}
	c := Provisioner{Tenantctl: common, InternalAddr: r.optional("DMS_INTERNAL_ADDR", ":8081"), LogLevel: r.logLevel(),
		OpenCloudURL: strings.TrimRight(r.required("DMS_OPENCLOUD_URL"), "/")}
	if c.OpenCloudURL != "" {
		example, err := url.Parse(strings.ReplaceAll(c.OpenCloudURL, "{tenant}", "example"))
		if err != nil || strings.Count(c.OpenCloudURL, "{tenant}") != 1 || !strings.Contains(example.Host, "example") || example.Path != "" || example.User != nil {
			r.fail("DMS_OPENCLOUD_URL must look like https://{tenant}.files.example")
		} else if example.Scheme != "https" {
			r.fail("DMS_OPENCLOUD_URL must use https")
		}
	}
	return c, errors.Join(r.errs...)
}

// BackupStore is where backups are, and how to read them.
type BackupStore struct {
	URL, AccessKey, SecretKey string // the address ends with the name of a bucket
	Signing                   string // empty where backups are only read
	Verify                    string // empty where Signing is known
}

// Backup holds the settings of the program that makes backups.
type Backup struct {
	BackupStore
	Recipient   string
	Days        int    // how long a backup is kept
	Protected   int    // of these, how long the store keeps what was deleted
	DatabaseURL string // must use the role dms_backup
	S3URL       string // the service with the buckets of all tenants
	StagingKey  string
}

// LoadBackup reads the settings for making backups.
func LoadBackup() (Backup, error) {
	var r reader
	c := Backup{
		BackupStore: r.backupStore(),
		Recipient:   r.required("DMS_BACKUP_RECIPIENT"),
		DatabaseURL: r.url("DMS_BACKUP_DATABASE_URL", "postgres", "postgresql"),
		S3URL:       strings.TrimRight(r.url("DMS_S3_URL", "http", "https"), "/"),
		StagingKey:  r.required("DMS_STAGING_SECRET_KEY"),
	}
	c.Signing = r.required("DMS_BACKUP_SIGNING_KEY")
	// How long backups are kept is a decision of the operator, so there is no silent default.
	if r.required("DMS_BACKUP_DAYS") != "" {
		c.Days = r.number("DMS_BACKUP_DAYS", 0, 3650)
	}
	if r.value("DMS_BACKUP_PROTECTED_DAYS") != "" {
		c.Protected = r.number("DMS_BACKUP_PROTECTED_DAYS", 0, 3650)
	}
	if c.Days > 0 && c.Days-c.Protected < 3 {
		r.fail("DMS_BACKUP_DAYS must be at least 3 more than DMS_BACKUP_PROTECTED_DAYS")
	}
	return c, errors.Join(r.errs...)
}

// LoadBackupStore reads what is needed to look at backups.
func LoadBackupStore() (BackupStore, error) {
	var r reader
	c := r.backupStore()
	if c.Signing == "" && c.Verify == "" {
		r.fail("DMS_BACKUP_VERIFY is required")
	}
	return c, errors.Join(r.errs...)
}

// Restore holds the settings for restoring a backup.
type Restore struct {
	BackupStore
	Identity    string // the key that is kept outside of the server
	DatabaseURL string // the superuser
	S3URL       string
}

// LoadRestore reads the settings for restoring a backup.
func LoadRestore() (Restore, error) {
	store, err := LoadBackupStore()
	r := reader{}
	if err != nil {
		r.errs = append(r.errs, err)
	}
	return Restore{store, r.required("DMS_BACKUP_IDENTITY"), r.value("DMS_RESTORE_DATABASE_URL"), strings.TrimRight(r.value("DMS_S3_URL"), "/")}, errors.Join(r.errs...)
}

func (r *reader) backupStore() BackupStore {
	return BackupStore{URL: r.url("DMS_BACKUP_URL", "http", "https"), AccessKey: r.required("DMS_BACKUP_ACCESS_KEY"), SecretKey: r.required("DMS_BACKUP_SECRET_KEY"),
		Signing: r.value("DMS_BACKUP_SIGNING_KEY"), Verify: r.value("DMS_BACKUP_VERIFY")}
}

type reader struct{ errs []error }

func (r *reader) required(name string) string {
	v := r.value(name)
	if v == "" {
		r.fail("%s is required", name)
	}
	return v
}

func (r *reader) metrics() Metrics {
	m := Metrics{r.optional("DMS_METRICS_ADDR", ":9090"), r.value("DMS_METRICS_TOKEN")}
	if m.Token != "" && len(m.Token) < 32 {
		r.fail("DMS_METRICS_TOKEN must have at least 32 characters")
	}
	return m
}

// limits reads how many requests are allowed in a minute. After a pause a few more are allowed at
// once, because a page asks many things together.
func (r *reader) limits() limit.Rates {
	rate := func(name string, perMinute, seconds int) limit.Rate {
		n := r.number(name, perMinute, 1_000_000)
		return limit.Rate{PerMinute: n, Burst: max(n*seconds/60, 1)}
	}
	return limit.Rates{Address: rate("DMS_LIMIT_ADDRESS", 600, 20), Person: rate("DMS_LIMIT_PERSON", 1200, 15), Tenant: rate("DMS_LIMIT_TENANT", 12000, 10)}
}

func (r *reader) login() Login {
	l := r.addresses()
	l.Keys = r.keys("DMS_SECRET")
	return l
}

func (r *reader) addresses() Login {
	return Login{BaseURL: r.baseURL(), RealmsURL: r.realms(), KeycloakURL: r.keycloak()}
}

func (r *reader) realms() string {
	return strings.TrimRight(r.url("DMS_REALMS_URL", "http", "https"), "/")
}

func (r *reader) keycloak() string {
	return strings.TrimRight(r.url("DMS_KEYCLOAK_URL", "http", "https"), "/")
}

// certificate is needed by every program that others can reach.
func (r *reader) certificate(listen string, m Metrics) *tls.Config {
	local := func(addr string) bool {
		host, _, err := net.SplitHostPort(addr)
		return err != nil && encrypt.Local(addr) || encrypt.Local(host)
	}
	path := r.value("DMS_TLS_FILE")
	if path == "" {
		if !local(listen) || m.Token != "" && !local(m.Addr) {
			r.fail("DMS_TLS_FILE is required, except if DMS_LISTEN_ADDR and DMS_METRICS_ADDR are on this computer")
		}
		return nil
	}
	c, err := encrypt.Server(path)
	if err != nil {
		r.fail("DMS_TLS_FILE: %w", err)
	}
	return c
}

// oldAuditKeys reads what scripts/secrets.sh has written: LAST_SEAL:PUBLIC_KEY, with spaces between.
func (r *reader) oldAuditKeys() (all []seals.OldKey) {
	for _, one := range strings.Fields(r.value("DMS_AUDIT_OLD_KEYS")) {
		number, key, _ := strings.Cut(one, ":")
		until, err := strconv.ParseInt(number, 10, 64)
		b, second := base64.StdEncoding.DecodeString(key)
		if err != nil || second != nil || len(b) != ed25519.PublicKeySize || len(all) > 0 && until < all[len(all)-1].Until {
			r.fail("DMS_AUDIT_OLD_KEYS is damaged")
			return nil
		}
		all = append(all, seals.OldKey{Until: until, Key: b})
	}
	return all
}

func (r *reader) baseURL() *url.URL {
	base := &url.URL{}
	if v := r.url("DMS_BASE_URL", "http", "https"); v != "" {
		base, _ = url.Parse(v)
		if strings.Trim(base.Path, "/") != "" {
			r.fail("DMS_BASE_URL must not contain a path")
		}
	}
	return base
}

func (r *reader) keys(name string) *secret.Keys {
	now, previous := r.required(name), r.value(name+"_PREVIOUS")
	if now != "" && now == previous {
		r.fail("%s and %s_PREVIOUS must be different", name, name)
	}
	keys, err := secret.NewWithPrevious(now, previous)
	if err != nil {
		r.fail("%s: %w", name, err)
	}
	return keys
}

// fileKeys refuses the main secret: a stolen copy of the one must not be enough for the other.
func (r *reader) fileKeys() *secret.Keys {
	if v := r.value("DMS_FILES_SECRET"); v != "" && v == r.value("DMS_SECRET") {
		r.fail("DMS_FILES_SECRET and DMS_SECRET must be different")
	}
	return r.keys("DMS_FILES_SECRET")
}

// destroyKeys refuses the secrets that the API has: whoever takes it over must not be able to
// destroy files.
func (r *reader) destroyKeys() *secret.Keys {
	return r.keysOfTheirOwn("DMS_DESTRUCTION_SECRET", "DMS_FILES_SECRET", "DMS_SECRET")
}

// platformKeys refuses all other secrets: no other program may be able to act for operators.
func (r *reader) platformKeys() *secret.Keys {
	return r.keysOfTheirOwn("DMS_PLATFORM_SECRET", "DMS_FILES_SECRET", "DMS_SECRET", "DMS_DESTRUCTION_SECRET")
}

func (r *reader) keysOfTheirOwn(name string, others ...string) *secret.Keys {
	v := r.value(name)
	for _, other := range others {
		if v != "" && v == r.value(other) {
			r.fail("%s and %s must be different", name, other)
		}
	}
	return r.keys(name)
}

func (r *reader) files() Files {
	return Files{r.fileKeys(), staging.Settings{
		URL: r.url("DMS_STAGING_URL", "http", "https"), AccessKey: r.required("DMS_STAGING_ACCESS_KEY"), SecretKey: r.required("DMS_STAGING_SECRET_KEY"),
	}}
}

func (r *reader) logLevel() (level slog.Level) {
	if err := level.UnmarshalText([]byte(r.optional("DMS_LOG_LEVEL", "info"))); err != nil {
		r.fail("DMS_LOG_LEVEL: use debug, info, warn or error")
	}
	return level
}

func (r *reader) number(name string, fallback, most int) int {
	n, err := strconv.Atoi(r.optional(name, strconv.Itoa(fallback)))
	if err != nil || n < 1 || n > most {
		r.fail("%s must be a number from 1 to %d", name, most)
	}
	return n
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

// url requires an absolute URL. A connection without encryption is only possible on this computer. Errors never contain the value, which may hold a password.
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
	if slices.Contains(schemes, u.Scheme) {
		switch {
		case encrypt.Local(u.Hostname()):
		case u.Scheme == "http" || u.Scheme == "redis":
			r.fail("%s must use %ss, except on localhost", name, u.Scheme)
		case strings.HasPrefix(u.Scheme, "postgres") && u.Query().Get("sslmode") != "verify-full":
			r.fail("%s must end with ?sslmode=verify-full, except on localhost", name)
		}
		return v
	}
	r.fail("%s must start with %s://", name, strings.Join(schemes, ":// or "))
	return ""
}
