package encrypt

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"
)

// Validity of everything. The page "Health" warns a month before the end.
const Validity = 397 * 24 * time.Hour

// Trusted is the file with the authority, in the folder of each program. The folder has nothing else, because Go
// reads all files in SSL_CERT_DIR.
const Trusted = "ca/ca.pem"

// Issued is the folder with copies of all certificates, without keys.
const Issued = "trust/issued"

// Authority makes certificates for our programs. Its key is in a folder that no other program sees.
type Authority struct {
	Private string // folder for its key
	Shared  string // one folder for each program, which sees only its own
	Owner   func(path string, user int) error

	pair tls.Certificate
}

// Program gets a certificate.
type Program struct {
	Name  string
	Hosts []string // more names under which others reach it
	User  int      // who can read the key
}

var validName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Open reads the authority, or makes a new one if there is none or if renew is set. Then all programs
// that have a certificate get a new one. The authority before stays trusted, because programs start again
// one after the other.
func (a *Authority) Open(renew bool) error {
	file := filepath.Join(a.Private, "ca.pem")
	old, err := os.ReadFile(file) //nolint:gosec // our own folder
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(old) > 0 && !renew {
		return a.load(file)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	begin := time.Now()
	template := &x509.Certificate{Subject: pkix.Name{CommonName: "DMS programs " + begin.UTC().Format(time.DateTime)}, NotBefore: begin.Add(-time.Hour), NotAfter: begin.Add(Validity),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return err
	}
	content, err := encode(der, key)
	if err != nil {
		return err
	}
	// First everybody trusts the new one, then it is used.
	trusted := certificate(der)
	if block, _ := pem.Decode(old); block != nil {
		trusted = append(trusted, certificate(block.Bytes)...)
	}
	programs, err := a.programs()
	if err != nil {
		return err
	}
	if err := write(filepath.Join(a.Private, "trusted.pem"), trusted, 0o444); err != nil {
		return err
	}
	if err := a.trust("trust"); err != nil {
		return err
	}
	for _, p := range programs {
		if err := a.trust(p.Name); err != nil {
			return err
		}
	}
	if err := write(file, content, 0o400); err != nil {
		return err
	}
	if err := a.load(file); err != nil {
		return err
	}
	for _, p := range programs {
		if err := a.issue(p); err != nil {
			return err
		}
	}
	return nil
}

func (a *Authority) load(file string) (err error) {
	a.pair, err = tls.LoadX509KeyPair(file, file)
	if err != nil {
		return fmt.Errorf("the authority: %w", err)
	}
	return a.trust("trust")
}

// Ensure makes a certificate for a program that has none yet, or that has a new name.
func (a *Authority) Ensure(p Program) error {
	for _, name := range append([]string{p.Name}, p.Hosts...) {
		if !validName.MatchString(name) || len(name) > 63 {
			return fmt.Errorf("%q is not the name of a program", name)
		}
	}
	if p.Name == "trust" {
		return errors.New("this name is needed for something else")
	}
	c, err := a.issued(p.Name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && slices.Equal(c.DNSNames, p.names()) {
		return a.Owner(filepath.Join(a.Shared, p.Name, "tls.pem"), p.User)
	}
	return a.issue(p)
}

func (p Program) names() []string { return append([]string{p.Name, "localhost"}, p.Hosts...) }

func (a *Authority) issue(p Program) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	begin := time.Now()
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{Subject: pkix.Name{CommonName: p.Name}, DNSNames: p.names(), NotBefore: begin.Add(-time.Hour),
		NotAfter: a.pair.Leaf.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, a.pair.Leaf, key.Public(), a.pair.PrivateKey)
	if err != nil {
		return err
	}
	content, err := encode(der, key)
	if err != nil {
		return err
	}
	if err := a.trust(p.Name); err != nil {
		return err
	}
	file := filepath.Join(a.Shared, p.Name, "tls.pem")
	if err := write(file+".new", content, 0o400); err != nil {
		return err
	}
	if err := a.Owner(file+".new", p.User); err != nil {
		return err
	}
	if err := os.Rename(file+".new", file); err != nil {
		return err
	}
	return write(filepath.Join(a.Shared, Issued, p.Name+".pem"), certificate(der), 0o444)
}

// trust gives a program the authority.
func (a *Authority) trust(program string) error {
	b, err := os.ReadFile(filepath.Join(a.Private, "trusted.pem"))
	if err != nil {
		return err
	}
	return write(filepath.Join(a.Shared, program, Trusted), b, 0o444)
}

// programs lists who has a certificate.
func (a *Authority) programs() (all []Program, err error) {
	names, err := os.ReadDir(filepath.Join(a.Shared, Issued))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, n := range names {
		name := n.Name()[:len(n.Name())-len(".pem")]
		c, err := a.issued(name)
		if err != nil {
			return nil, err
		}
		user, err := owner(filepath.Join(a.Shared, name, "tls.pem"))
		if err != nil {
			return nil, err
		}
		all = append(all, Program{Name: name, Hosts: c.DNSNames[2:], User: user})
	}
	return all, err
}

func (a *Authority) issued(program string) (*x509.Certificate, error) {
	return parse(filepath.Join(a.Shared, Issued, program+".pem"))
}

// FirstEnd says when the first certificate in a folder ends.
func FirstEnd(folder string) (time.Time, error) {
	files, err := filepath.Glob(filepath.Join(folder, "*.pem"))
	if err != nil {
		return time.Time{}, err
	}
	if len(files) == 0 {
		return time.Time{}, errors.New("there are no certificates")
	}
	var first time.Time
	for _, file := range files {
		c, err := parse(file)
		if err != nil {
			return time.Time{}, err
		}
		if first.IsZero() || c.NotAfter.Before(first) {
			first = c.NotAfter
		}
	}
	return first, nil
}

func parse(file string) (*x509.Certificate, error) {
	b, err := os.ReadFile(file) //nolint:gosec // names are checked by Ensure
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, fmt.Errorf("%s is not a certificate", filepath.Base(file))
	}
	return x509.ParseCertificate(block.Bytes)
}

// write replaces a file at once, so that nobody reads half of it.
func write(file string, content []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil { //nolint:gosec // the programs must find their files
		return err
	}
	_ = os.Remove(file + ".part")
	if err := os.WriteFile(file+".part", content, mode); err != nil { //nolint:gosec // names are checked by Ensure
		return err
	}
	return os.Rename(file+".part", file)
}

func certificate(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func encode(der []byte, key *ecdsa.PrivateKey) ([]byte, error) {
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return append(certificate(der), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})...), nil
}

// owner returns who a file belongs to.
func owner(file string) (int, error) {
	i, err := os.Stat(file)
	if err != nil {
		return 0, err
	}
	s, ok := i.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.New("the owner of files is not known here")
	}
	return int(s.Uid), nil
}
