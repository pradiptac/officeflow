package main

import (
	"archive/tar"
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/migrations"
)

func archive(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for file := range slices.Chunk(files, 2) { // name, content
		name, content := file[0], file[1]
		if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(content)), Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSecrets(t *testing.T) {
	main := "# comment\nSTAGING_SECRET_KEY=abc=\nOTHER=x\n"
	good := archive(t, ".env", main, ".tenants/", "", ".tenants/acme.env", "S3_SECRET_KEY=k1\n", ".tenants/two-b.env", "S3_SECRET_KEY=k2")
	keys, err := tenantKeys(good)
	if err != nil || len(keys) != 2 || keys["acme"] != "k1" || keys["two-b"] != "k2" {
		t.Error(keys, err)
	}
	if v, err := setting(good, "STAGING_SECRET_KEY"); err != nil || v != "abc=" {
		t.Error(v, err)
	}
	if _, err := setting(good, "NOTHING"); err == nil {
		t.Error("a missing value was not noticed")
	}
	for name, bad := range map[string][]byte{
		"nothing":            nil,
		"no archive":         []byte(strings.Repeat("x", 2000)),
		"without .env":       archive(t, ".tenants/acme.env", "S3_SECRET_KEY=k1"),
		"tenant without key": archive(t, ".env", main, ".tenants/acme.env", "OTHER=1"),
	} {
		if _, err := tenantKeys(bad); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "k1") {
			t.Errorf("%s: the error shows a key", name)
		}
	}
}

func TestNewestMigration(t *testing.T) {
	if n, err := migrations.Newest(); err != nil || n < 24 {
		t.Error(n, err)
	}
}
