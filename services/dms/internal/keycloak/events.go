package keycloak

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// Failures finds out how many logins Keycloak has refused in all realms. Keycloak counts them
// since its start and offers the number to monitoring systems.
type Failures struct {
	address string
	client  *http.Client
	last    int64
	known   bool
}

// NewFailures takes the address of the metrics of Keycloak.
func NewFailures(address string) *Failures {
	return &Failures{address: address, client: &http.Client{Timeout: 5 * time.Second, Transport: measure.Transport("keycloak", http.DefaultTransport)}}
}

// Somebody has tried a name, a password or a code. Other errors, such as a login page that was
// open for too long, happen to everybody.
var failure = regexp.MustCompile(`^keycloak_user_events_total\{[^}]*error="(?:invalid_user_credentials|user_not_found|user_disabled|user_temporarily_disabled)"[^}]*event="login"[^}]*\} ([0-9.eE+]+)`)

// New returns how many logins have failed since it was called last. The first time it is 0.
func (f *Failures) New(ctx context.Context) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.address, nil)
	if err != nil {
		return 0, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("the metrics of Keycloak: status %d", resp.StatusCode)
	}
	var total int64
	for lines := bufio.NewScanner(io.LimitReader(resp.Body, 32<<20)); ; {
		if !lines.Scan() {
			if err := lines.Err(); err != nil {
				return 0, err
			}
			break
		}
		if m := failure.FindSubmatch(lines.Bytes()); m != nil {
			n, err := strconv.ParseFloat(string(m[1]), 64)
			if err != nil {
				return 0, errors.New("the metrics of Keycloak have a number that is none")
			}
			total += int64(n)
		}
	}
	added := total - f.last
	if added < 0 { // Keycloak has started again
		added = total
	}
	if !f.known {
		added = 0
	}
	f.last, f.known = total, true
	return added, nil
}
