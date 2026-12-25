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

func TestRealScanner(t *testing.T) {
	s := clamav.Scanner{Address: os.Getenv("DMS_CLAMAV_ADDR")}
	if version, err := s.Version(t.Context()); err != nil || !strings.HasPrefix(version, "ClamAV ") {
		t.Fatalf("version %q, %v", version, err)
	}
	if err := s.Check(t.Context()); err != nil {
		t.Error(err)
	}
	deep := []byte("x")
	for range 25 {
		deep = zipped(t, deep)
	}
	for name, test := range map[string]struct {
		content            io.Reader
		malware, unchecked bool
	}{
		"empty":            {content: strings.NewReader("")},
		"harmless":         {content: io.LimitReader(rand.Reader, 5<<20)},
		"malware":          {content: strings.NewReader(eicar), malware: true},
		"malware in a zip": {content: bytes.NewReader(zipped(t, zipped(t, []byte(eicar)))), malware: true},
		"too deep":         {content: bytes.NewReader(deep), unchecked: true},
	} {
		v, err := s.Scan(t.Context(), test.content)
		if err != nil || (v.Malware != "") != test.malware || (v.Unchecked != "") != test.unchecked {
			t.Errorf("%s: %+v, %v", name, v, err)
		}
	}
}
