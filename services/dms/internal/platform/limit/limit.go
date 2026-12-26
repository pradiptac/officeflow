// Package limit refuses requests of somebody who sends far more of them than a person can need,
// so that others can go on working (ADR-041). It counts in Valkey, for all copies of a program
// together. Without Valkey each copy counts for itself.
package limit

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/valkey-io/valkey-go"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// Rate is how much is allowed for good, and how much at once after a pause.
type Rate struct{ PerMinute, Burst int }

// Rates is who can send how much.
type Rates struct {
	// Address is for all requests without a login from one address, such as an office. Unknown
	// sessions have a second bucket of the same size, because each costs a question to the
	// database. If it is empty, nobody at that address gets in with a session for a moment.
	Address Rate
	Person  Rate // one login
	Tenant  Rate // everybody of one tenant together
}

// Limiter counts requests. The zero value of the pointer allows everything.
type Limiter struct {
	rates  Rates
	log    *slog.Logger
	url    string // of Valkey; empty: this copy counts alone
	client valkey.Client
	shared atomic.Pointer[valkey.Client] // set while Valkey answers
	own    local
}

// New returns a limiter. Valkey is used as soon as Check has reached it.
func New(rates Rates, valkeyURL string, log *slog.Logger) *Limiter {
	return &Limiter{rates: rates, url: valkeyURL, log: log, own: local{full: map[string]int64{}}}
}

// Check connects to Valkey on first use, because the client refuses to start while the server
// is down. The caller repeats it regularly, never at the same time.
func (l *Limiter) Check(ctx context.Context) error {
	if l.client == nil {
		opt, err := valkey.ParseURL(l.url)
		if err != nil {
			return errors.New("valkey settings are not valid")
		}
		opt.Dialer.Timeout = 2 * time.Second
		client, err := valkey.NewClient(opt)
		if err != nil {
			return err
		}
		l.client = client
	}
	err := l.client.Do(ctx, l.client.B().Ping().Build()).Error()
	if err != nil {
		l.shared.Store(nil)
		return err
	}
	l.shared.Store(&l.client)
	return nil
}

// Close ends the connection. Nobody may use the limiter any more.
func (l *Limiter) Close() {
	if l.client != nil {
		l.client.Close()
	}
}

// Stranger counts a request without a login.
func (l *Limiter) Stranger(w http.ResponseWriter, r *http.Request) error {
	if l == nil {
		return nil
	}
	return l.take(w, r, "address", bucket{"address:" + address(r), l.rates.Address, 1})
}

// Session counts a request with a session, before anybody has looked whether it exists.
func (l *Limiter) Session(w http.ResponseWriter, r *http.Request, tenant string, hash []byte) error {
	if l == nil {
		return nil
	}
	if err := l.take(w, r, "guess", bucket{"guess:" + address(r), l.rates.Address, 0}); err != nil {
		return err
	}
	return l.take(w, r, "person", bucket{"person:" + tenant + ":" + hex.EncodeToString(hash), l.rates.Person, 1})
}

// Unknown counts a session that does not exist or has ended.
func (l *Limiter) Unknown(r *http.Request) {
	if l != nil {
		l.wait(r.Context(), bucket{"guess:" + address(r), l.rates.Address, 1})
	}
}

// Tenant counts a request of somebody who is logged in. Strangers do not count here: otherwise
// they could lock everybody out.
func (l *Limiter) Tenant(w http.ResponseWriter, r *http.Request, tenant uuid.UUID) error {
	if l == nil {
		return nil
	}
	return l.take(w, r, "tenant", bucket{"tenant:" + tenant.String(), l.rates.Tenant, 1})
}

func (l *Limiter) take(w http.ResponseWriter, r *http.Request, who string, b bucket) error {
	wait := l.wait(r.Context(), b)
	if wait <= 0 {
		return nil
	}
	measure.TooMany(who)
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	return &httpapi.Problem{Status: http.StatusTooManyRequests, Code: "TOO_MANY_REQUESTS", Message: "There were too many requests. Please wait a moment and try again."}
}

// bucket holds up to rate.Burst requests and gets rate.PerMinute new ones. cost 0 only looks.
type bucket struct {
	key  string
	rate Rate
	cost int
}

func (b bucket) step() int64 { return int64(time.Minute/time.Microsecond) / int64(b.rate.PerMinute) }
func (b bucket) most() int64 { return b.step() * int64(b.rate.Burst) }

// script does the same as local.wait, in one step for all copies of the program and with the
// clock of Valkey. It stores when the bucket will be full again.
var script = valkey.NewLuaScript(`
local t = redis.call('TIME')
local now = t[1] * 1000000 + t[2]
local step, most, cost = tonumber(ARGV[1]), tonumber(ARGV[2]), tonumber(ARGV[3])
local full = math.max(tonumber(redis.call('GET', KEYS[1]) or 0), now)
local wait = full + step * math.max(cost, 1) - now - most
if wait > 0 then return wait end
if cost > 0 then
  full = full + step * cost
  redis.call('SET', KEYS[1], string.format('%.0f', full), 'PX', math.ceil((full - now) / 1000) + 1000)
end
return 0`)

// wait takes from the bucket. If there is not enough in it, nothing is taken, and it returns
// after which time there is.
func (l *Limiter) wait(ctx context.Context, b bucket) time.Duration {
	if client := l.shared.Load(); client != nil {
		quick, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		n, err := script.Exec(quick, *client, []string{"limit:" + b.key}, []string{strconv.FormatInt(b.step(), 10), strconv.FormatInt(b.most(), 10), strconv.Itoa(b.cost)}).AsInt64()
		if err == nil {
			return time.Duration(n) * time.Microsecond
		}
		if ctx.Err() == nil {
			l.shared.Store(nil) // until the next Check
			l.log.WarnContext(ctx, "cannot count requests together", "error", err)
		}
	}
	return l.own.wait(b, time.Now())
}

// address is who sends the request, as the reverse proxy in front of us has seen it. Nobody
// else can reach this program, so the last entry is always from the proxy. A home or an office
// has a whole /64 of IPv6 addresses.
func address(r *http.Request) string {
	text := r.Header.Get("X-Forwarded-For")
	if text == "" {
		text, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(text[strings.LastIndexByte(text, ',')+1:]))
	if err != nil {
		return "unknown"
	}
	if ip = ip.Unmap(); ip.Is6() {
		p, _ := ip.WithZone("").Prefix(64)
		return p.Addr().String()
	}
	return ip.String()
}
