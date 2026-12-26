// Command backup makes backups of the whole platform and restores them (ADR-038). It is
// started by scripts/backup.sh, which gives it what it needs.
package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"uuid"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/backup"
	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/config"
	"github.com/pradiptac/officeflow/services/dms/internal/seals"
	"github.com/pradiptac/officeflow/services/dms/migrations"
)

const usage = `usage:
  backup keys              make new keys: lines for the server, an empty line, lines to keep elsewhere
  backup run < SECRETS     make a backup and remove old ones; SECRETS is a tar archive of the files with secrets
  backup note              store the list of documents that were destroyed lately
  backup newest            the ID of the newest backup
  backup list              all backups
  backup check [all]       whether nothing is missing; all: also read everything and compare it
  backup secrets ID        the files with secrets, as a tar archive
  backup destroyed         the list of documents that were destroyed lately
  backup restore ID        fill empty databases, volumes and buckets`

const volumes = "/volumes" // configuration and metadata of the OpenCloud of each tenant

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("failed", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch command := strings.Join(args, " "); {
	case command == "keys":
		return keys()
	case command == "run":
		return makeBackup(ctx)
	case command == "note":
		return note(ctx)
	case command == "newest":
		r, err := store()
		if err != nil {
			return err
		}
		s, err := backup.OpenSet(ctx, r.Store, r.Verify, "")
		if err != nil {
			return err
		}
		fmt.Println(s.ID)
		return nil
	case command == "list":
		return list(ctx)
	case command == "check" || command == "check all":
		return check(ctx, len(args) == 2)
	case command == "destroyed":
		r, _, err := reading()
		if err != nil {
			return err
		}
		all := []destruction.Destroyed{}
		if err := r.Destructions(ctx, &all); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(all)
	case args[0] == "secrets" && len(args) == 2:
		r, _, err := reading()
		if err != nil {
			return err
		}
		s, err := backup.OpenSet(ctx, r.Store, r.Verify, args[1])
		if err != nil {
			return err
		}
		secrets, err := r.Secrets(ctx, s)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(secrets)
		return err
	case args[0] == "restore" && len(args) == 2:
		return restore(ctx, args[1])
	}
	return errors.New(usage)
}

func keys() error {
	k, err := backup.NewKeys()
	if err != nil {
		return err
	}
	fmt.Printf("DMS_BACKUP_RECIPIENT=%s\nDMS_BACKUP_SIGNING_KEY=%s\n\nDMS_BACKUP_IDENTITY=%s\nDMS_BACKUP_VERIFY=%s\n", k.Recipient, k.Signing, k.Identity, k.Verify)
	return nil
}

func log() *slog.Logger { return slog.New(slog.NewJSONHandler(os.Stdout, nil)) }

// open gives access to the store and to the key that proves who made the backups.
func open(c config.BackupStore) (r backup.Restore, err error) {
	bucket, err := backup.NewBucket(c.URL, c.AccessKey, c.SecretKey)
	if err != nil {
		return r, err
	}
	r.Store = bucket
	if c.Verify != "" {
		r.Verify, err = backup.ParseVerify(c.Verify)
		return r, err
	}
	key, err := backup.ParseSigning(c.Signing)
	if err != nil {
		return r, err
	}
	r.Verify, err = backup.Public(key), nil
	return r, err
}

func store() (backup.Restore, error) {
	c, err := config.LoadBackupStore()
	if err != nil {
		return backup.Restore{}, err
	}
	return open(c)
}

// reading also has the key that can decrypt.
func reading() (r backup.Restore, c config.Restore, err error) {
	if c, err = config.LoadRestore(); err != nil {
		return r, c, err
	}
	if r, err = open(c.BackupStore); err != nil {
		return r, c, err
	}
	identity, err := age.ParseHybridIdentity(c.Identity)
	if err != nil {
		return r, c, errors.New("DMS_BACKUP_IDENTITY is not valid")
	}
	r.Identity = identity
	return r, c, nil
}

func writing() (b backup.Backup, c config.Backup, db backup.Database, err error) {
	if c, err = config.LoadBackup(); err != nil {
		return b, c, db, err
	}
	if db, err = backup.NewDatabase(c.DatabaseURL); err != nil {
		return b, c, db, err
	}
	b = backup.Backup{Days: c.Days - c.Protected, Now: time.Now}
	if b.Store, err = backup.NewBucket(c.URL, c.AccessKey, c.SecretKey); err != nil {
		return b, c, db, err
	}
	if b.Signing, err = backup.ParseSigning(c.Signing); err != nil {
		return b, c, db, err
	}
	if b.Recipient, err = age.ParseHybridRecipient(c.Recipient); err != nil {
		return b, c, db, errors.New("DMS_BACKUP_RECIPIENT is not valid")
	}
	return b, c, db, nil
}

func note(ctx context.Context) error {
	b, c, server, err := writing()
	if err != nil {
		return err
	}
	db, err := server.Connect(ctx, "dms")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close(context.WithoutCancel(ctx)) }()
	return storeNote(ctx, &b, c, db)
}

func storeNote(ctx context.Context, b *backup.Backup, c config.Backup, db *pgx.Conn) error {
	begun := time.Now()
	destroyed, err := destruction.Recent(ctx, db, c.Days+1) // one more, so that none is missed at the edge
	if err != nil {
		return err
	}
	if err := b.Note(ctx, destroyed); err != nil {
		return err
	}
	copied := copySeals(ctx, b, db)
	_, err = db.Exec(ctx, `INSERT INTO destruction_notes (noted_at) VALUES ($1) ON CONFLICT (only_one) DO UPDATE SET noted_at = excluded.noted_at`, begun)
	return errors.Join(err, copied)
}

// copySeals stores the new seals of the logs, if those that were stored last still are in the database.
func copySeals(ctx context.Context, b *backup.Backup, db *pgx.Conn) error {
	var chain uuid.UUID
	if err := db.QueryRow(ctx, `SELECT chain FROM audit_state`).Scan(&chain); err != nil {
		return err
	}
	last, fits, err := b.CopySeals(ctx, chain, func(ctx context.Context, from int64, most int) ([]seals.Seal, error) {
		return seals.List(ctx, db, chain, from, most)
	})
	if err != nil {
		return fmt.Errorf("copy the seals of the logs: %w", err)
	}
	if !fits {
		log().ErrorContext(ctx, "the logs were changed: their seals are not the ones that were stored")
	}
	_, err = db.Exec(ctx, `INSERT INTO audit_copies (copied_at, last_seal, differs) VALUES (now(), $1, $2)
		ON CONFLICT (only_one) DO UPDATE SET copied_at = excluded.copied_at, last_seal = excluded.last_seal, differs = excluded.differs`, last, !fits)
	return err
}

func makeBackup(ctx context.Context) error {
	b, c, server, err := writing()
	if err != nil {
		return err
	}
	secrets, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<20))
	if err != nil {
		return err
	}
	tenants, err := tenantKeys(secrets)
	if err != nil {
		return err
	}
	db, err := server.Connect(ctx, "dms")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close(context.WithoutCancel(ctx)) }()
	// As long as this connection is open, no other backup can begin.
	var alone bool
	if err := db.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended('backup', 0))`).Scan(&alone); err != nil {
		return err
	}
	if !alone {
		return errors.New("another backup is running")
	}
	content := backup.Content{Dump: server.Dump, Secrets: secrets}
	if err := db.QueryRow(ctx, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`).Scan(&content.Schema); err != nil {
		return err
	}
	// Every tenant that has files must be in the backup. One that is missing would be noticed only when it is needed.
	rows, err := db.Query(ctx, `SELECT t.slug FROM file_platforms f JOIN tenants t ON t.id = f.tenant_id`)
	if err != nil {
		return err
	}
	slugs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, slug := range slugs {
		if _, ok := tenants[slug]; !ok {
			return fmt.Errorf("the tenant %s has files, but no file with its key was given", slug)
		}
	}
	waiting, err := backup.NewBucket(c.S3URL+"/staging", "staging", c.StagingKey)
	if err != nil {
		return err
	}
	content.Waiting = backup.Source{Bucket: "staging", Store: waiting, Skip: "pages/"}
	for slug, key := range tenants {
		name := "tenant-" + slug
		files, err := backup.NewBucket(c.S3URL+"/"+name, name, key)
		if err != nil {
			return err
		}
		content.Tenants = append(content.Tenants, backup.Source{Bucket: name, Store: files, Tenant: slug, Dir: filepath.Join(volumes, slug)})
	}
	slices.SortFunc(content.Tenants, func(a, b backup.Source) int { return strings.Compare(a.Tenant, b.Tenant) })

	if err := storeNote(ctx, &b, c, db); err != nil {
		return err
	}
	result, err := b.Run(ctx, content)
	s := result.Set
	if s.ID == "" {
		return err
	}
	var files, bytes int64
	for _, f := range s.Files {
		files, bytes = files+f.Count, bytes+f.Bytes
	}
	_, noted := db.Exec(ctx, `INSERT INTO backups (id, begun_at, ended_at, files, bytes, new_bytes) VALUES ($1, $2, $3, $4, $5, $6)`, s.ID, s.Begun(), s.Ended, files, bytes, result.NewBytes)
	log().InfoContext(ctx, "backup is complete", "id", s.ID, "seconds", int(s.Ended.Sub(s.Begun()).Seconds()), "tenants", len(content.Tenants), "files", files, "bytes", bytes, "new_files", result.NewFiles, "new_bytes", result.NewBytes)
	return errors.Join(err, noted)
}

var tenantFile = regexp.MustCompile(`^(?:\./)?\.tenants/([a-z0-9-]+)\.env$`)

// tenantKeys finds the S3 key of each tenant in the archive with the secrets.
func tenantKeys(archive []byte) (map[string]string, error) {
	keys, main := map[string]string{}, false
	in := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := in.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("the files with secrets must be given as a tar archive")
		}
		main = main || strings.TrimPrefix(h.Name, "./") == ".env"
		name := tenantFile.FindStringSubmatch(h.Name)
		if name == nil {
			continue
		}
		content, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(content)) {
			if key, ok := strings.CutPrefix(strings.TrimSpace(line), "S3_SECRET_KEY="); ok {
				keys[name[1]] = key
			}
		}
		if keys[name[1]] == "" {
			return nil, fmt.Errorf("the file of the tenant %s has no key", name[1])
		}
	}
	if !main {
		return nil, errors.New("the archive with the secrets has no file .env")
	}
	return keys, nil
}

func list(ctx context.Context) error {
	r, err := store()
	if err != nil {
		return err
	}
	ids, err := backup.Sets(ctx, r.Store)
	if err != nil {
		return err
	}
	for _, id := range ids {
		s, err := backup.OpenSet(ctx, r.Store, r.Verify, id)
		if err != nil {
			return err
		}
		var files, bytes int64
		for _, f := range s.Files {
			files, bytes = files+f.Count, bytes+f.Bytes
		}
		fmt.Printf("%s  %3d tenants  %9d files  %10.1f GB\n", s.ID, len(s.Volumes), files, float64(bytes)/(1<<30))
	}
	if len(ids) == 0 {
		fmt.Println("There is no backup.")
	}
	return nil
}

func check(ctx context.Context, all bool) error {
	r, err := store()
	if err != nil {
		return err
	}
	report, err := backup.Check(ctx, r.Store, r.Verify, all)
	if err != nil {
		return err
	}
	for _, name := range report.Wrong {
		fmt.Println("Missing or damaged:", name)
	}
	fmt.Printf("Backups: %d, parts: %d, read completely: %d, missing or damaged: %d\n", report.Sets, report.Pieces, report.Checked, len(report.Wrong))
	if len(report.Wrong) > 0 {
		return errors.New("the backups are not complete")
	}
	if report.Sets == 0 {
		return errors.New("there is no backup")
	}
	return nil
}

func restore(ctx context.Context, id string) error {
	r, c, err := reading()
	if err != nil {
		return err
	}
	server, err := backup.NewDatabase(c.DatabaseURL)
	if err != nil {
		return err
	}
	s, err := backup.OpenSet(ctx, r.Store, r.Verify, id)
	if err != nil {
		return err
	}
	if newest, err := migrations.Newest(); err != nil || s.Schema > newest {
		return errors.Join(err, fmt.Errorf("the backup was made by a newer version (database %d, this one knows %d)", s.Schema, newest))
	}
	secrets, err := r.Secrets(ctx, s)
	if err != nil {
		return err
	}
	tenants, err := tenantKeys(secrets)
	if err != nil {
		return err
	}
	stagingKey, err := setting(secrets, "STAGING_SECRET_KEY")
	if err != nil {
		return err
	}
	begun := time.Now()
	for _, name := range []string{"dms", "keycloak"} {
		if err := r.Database(ctx, s, name, func(in io.Reader) error { return server.Load(ctx, name, in) }); err != nil {
			return err
		}
		log().InfoContext(ctx, "database restored", "name", name)
	}
	if err := server.ForgetLogins(ctx); err != nil {
		return err
	}
	for _, f := range s.Files {
		account, key := f.Bucket, stagingKey
		if tenant, ok := strings.CutPrefix(f.Bucket, "tenant-"); ok {
			key = tenants[tenant]
			if err := r.Volume(ctx, s, tenant, filepath.Join(volumes, tenant)); err != nil {
				return err
			}
		}
		to, err := backup.NewBucket(c.S3URL+"/"+f.Bucket, account, key)
		if err != nil {
			return err
		}
		n, err := r.Files(ctx, s, f.Bucket, to)
		if err != nil {
			return err
		}
		log().InfoContext(ctx, "files restored", "bucket", f.Bucket, "files", n)
	}
	log().InfoContext(ctx, "backup is restored", "id", s.ID, "seconds", int(time.Since(begun).Seconds()))
	return nil
}

// setting returns a value of the file .env in the archive with the secrets.
func setting(archive []byte, name string) (string, error) {
	in := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := in.Next()
		if err != nil {
			return "", fmt.Errorf("the secrets of the backup have no %s", name)
		}
		if strings.TrimPrefix(h.Name, "./") != ".env" {
			continue
		}
		content, err := io.ReadAll(in)
		if err != nil {
			return "", err
		}
		for line := range strings.Lines(string(content)) {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), name+"="); ok {
				return value, nil
			}
		}
	}
}
