package provisioning

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/encrypt"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

const (
	spaceName = "DMS documents"
	startTime = 90 * time.Second // for a new OpenCloud to become ready
)

// ConnectFiles links a tenant with its own OpenCloud. It proves with a real file that
// everything works before the DMS uses it, and it can be repeated.
func (s *Service) ConnectFiles(ctx context.Context, slug, endpoint string) error {
	endpoint = strings.TrimRight(endpoint, "/")
	if u, err := url.Parse(endpoint); err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.User != nil {
		return errors.New("the address must look like https://files.example")
	} else if u.Scheme != "https" && !encrypt.Local(u.Hostname()) {
		return errors.New("the address must start with https://")
	}
	var tenant uuid.UUID
	var name, status, known string
	err := s.DB.QueryRow(ctx, `SELECT t.id, t.name, t.status, coalesce(f.space_id, '') FROM tenants t LEFT JOIN file_platforms f ON f.tenant_id = t.id WHERE t.slug = $1`, slug).
		Scan(&tenant, &name, &status, &known)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("there is no tenant %s", slug)
	}
	if err != nil {
		return err
	}
	if status == "suspended" {
		return fmt.Errorf("tenant %s is suspended", slug)
	}
	if err := s.syncRealm(ctx, slug, name); err != nil {
		return err
	}
	password, err := s.Keycloak.ClientPassword(ctx, slug, keycloak.SpacesClient)
	if err != nil {
		return err
	}
	operator := opencloud.New(endpoint, keycloak.NewPasswordTokens(s.RealmsURL, slug, keycloak.SpacesClient, password))
	daily := opencloud.New(endpoint, keycloak.NewSignedTokens(s.RealmsURL, slug, keycloak.FilesClient, s.FileKeys))
	destroyer := opencloud.New(endpoint, keycloak.NewSignedTokens(s.RealmsURL, slug, keycloak.DestroyClient, s.DestroyKeys))

	space, err := prepareSpace(ctx, operator, daily, destroyer, known)
	if known != "" && errors.Is(err, opencloud.ErrNotFound) {
		return fmt.Errorf("the OpenCloud at %s does not have the files of %s", endpoint, slug)
	}
	if err != nil {
		return fmt.Errorf("prepare %s: %w", endpoint, err)
	}
	if err := prove(ctx, daily, destroyer, space); err != nil {
		return fmt.Errorf("test with a file at %s: %w", endpoint, err)
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Whoever changes the limits at this moment waits, and then finds the new storage.
		if err := tenants.Lock(ctx, tx, tenant); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO file_platforms (id, tenant_id, endpoint, space_id, quota, max_file_size)
			SELECT $1, t.id, $3, $4, coalesce(o.quota_gb, 10) << 30, coalesce(o.max_file_mb, 1024) << 20
			FROM tenants t LEFT JOIN tenant_setups o ON o.tenant_id = t.id WHERE t.id = $2
			ON CONFLICT (tenant_id) DO UPDATE SET endpoint = excluded.endpoint, updated_at = now()
			WHERE file_platforms.endpoint <> excluded.endpoint`, uuid.NewV7(), tenant, endpoint, space)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return s.record(ctx, tx, tenant, "files.connected", map[string]any{"endpoint": endpoint})
	})
}

// prepareSpace creates a space only for a tenant that has none. Otherwise a wrong address,
// or an instance that lost its data, would get a new empty one.
func prepareSpace(ctx context.Context, operator, daily, destroyer *opencloud.Client, space string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, startTime)
	defer cancel()
	var account, second string
	if err := patiently(ctx, func() (err error) { account, err = daily.Me(ctx); return err }); err != nil {
		return "", err
	}
	if err := patiently(ctx, func() (err error) { second, err = destroyer.Me(ctx); return err }); err != nil {
		return "", err
	}
	if space == "" {
		if err := patiently(ctx, func() (err error) { space, err = operator.EnsureSpace(ctx, spaceName); return err }); err != nil {
			return "", err
		}
	}
	if err := patiently(ctx, func() error { return operator.AddEditor(ctx, space, account) }); err != nil {
		return "", err
	}
	return space, patiently(ctx, func() error { return operator.AddManager(ctx, space, second) })
}

// prove stores a file with the daily account, reads it back, and destroys it with the account
// for that, which is the only one that can.
func prove(ctx context.Context, daily, destroyer *opencloud.Client, space string) error {
	ctx, cancel := context.WithTimeout(ctx, startTime)
	defer cancel()
	want := rand.Text()
	var id string
	// Users and files are served by different parts of OpenCloud, and files start later.
	err := patiently(ctx, func() (err error) {
		id, err = daily.Put(ctx, space, "connection-test", rand.Text(), strings.NewReader(want), int64(len(want)))
		return err
	})
	if err != nil {
		return err
	}
	err = patiently(ctx, func() error {
		content, err := daily.Open(ctx, id, 0)
		if err != nil {
			return err
		}
		defer func() { _ = content.Close() }()
		if got, err := io.ReadAll(content); err != nil || string(got) != want {
			return errors.Join(err, errors.New("the file came back changed"))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := daily.Trash(ctx, id); err != nil {
		return err
	}
	if err := daily.Purge(ctx, id); !opencloud.HasStatus(err, http.StatusForbidden) {
		return fmt.Errorf("the account for the daily work can destroy files (%w)", err)
	}
	return destroyer.Purge(ctx, id)
}

// patiently repeats a step until it works or the time is over.
func patiently(ctx context.Context, step func() error) error {
	for {
		err := step()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(500 * time.Millisecond):
		}
	}
}
