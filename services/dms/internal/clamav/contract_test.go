//go:build contract

package clamav_test

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/clamav"
)

// The harmless file with which every scanner can be tested. In two parts, so that no
// scanner complains about this source file.
const eicar = `X5O!P%@AP[4\PZX54(P^)7CC)7}$` + `EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`

func zipped(t *testing.T, content []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.Create("inner")
	if err == nil {
		_, err = f.Write(content)
	}
	if err != nil || w.Close() != nil {
		t.Fatal("zip: ", err)
	}
	return b.Bytes()
}

// locked changes a zip so that it says that its content needs a password.
func locked(z []byte) []byte {
	z = bytes.Clone(z)
	for header, flags := range map[string]int{"PK\x03\x04": 6, "PK\x01\x02": 8} {
		z[bytes.Index(z, []byte(header))+flags] |= 1
	}
	return z
}

func TestRealScanner(t *testing.T) {
	s := clamav.Scanner{Address: os.Getenv("DMS_CLAMAV_ADDR")}
	if version, err := s.Version(t.Context()); err != nil || !strings.HasPrefix(version, "ClamAV ") {
		t.Fatalf("version %q, %v", version, err)
	}
	if err := s.Check(t.Context()); err != nil {
		t.Error(err)
	}
	if err := s.Fresh(t.Context(), 1000*24*time.Hour); err != nil { // the form of the date
		t.Error(err)
	}
	deep := []byte("x")
	for range 25 {
		deep = zipped(t, deep)
	}
	for name, test := range map[string]struct {
		content            io.Reader
		malware, unchecked bool
		locked             bool
	}{
		"empty":            {content: strings.NewReader("")},
		"harmless":         {content: io.LimitReader(rand.Reader, 5<<20)},
		"malware":          {content: strings.NewReader(eicar), malware: true},
		"malware in a zip": {content: bytes.NewReader(zipped(t, zipped(t, []byte(eicar)))), malware: true},
		"too deep":         {content: bytes.NewReader(deep), unchecked: true},
		"password":         {content: bytes.NewReader(locked(zipped(t, []byte("secret")))), locked: true},
		"password inside":  {content: bytes.NewReader(zipped(t, locked(zipped(t, []byte("secret"))))), locked: true},
	} {
		v, err := s.Scan(t.Context(), test.content)
		if err != nil || (v.Malware != "") != test.malware || (v.Unchecked != "") != test.unchecked || v.Locked != test.locked {
			t.Errorf("%s: %+v, %v", name, v, err)
		}
	}
}
