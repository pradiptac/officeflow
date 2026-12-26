// Package httpapi holds what all HTTP endpoints share: routing, request IDs,
// access logs and the standard error format.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"runtime/debug"
	"time"
	"uuid"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// Access says what a route needs before its handler runs.
type Access int

// The zero value is the strictest, so a forgotten setting cannot open a route.
const (
	Session Access = iota // a logged-in user of the tenant
	Tenant                // a known tenant, but no login
	Public                // nothing
)

// Handler answers a request. A returned Problem reaches the client; any other
// error is logged and answered with a general message.
type Handler func(http.ResponseWriter, *http.Request) error

// Route is one endpoint. Pattern has the form "GET /api/v1/things/{id}".
type Route struct {
	Pattern string
	Access  Access
	Handler Handler
}

// Guard adds to a handler the checks that an access level requires.
type Guard func(Access, Handler) Handler

// Problem is an error that the client may see.
type Problem struct {
	Status  int
	Code    string // stable and machine-readable
	Message string
}

func (p *Problem) Error() string { return p.Code }

type ctxKey struct{}

// RequestID returns the ID of the current request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}

// Error is the body of every failed request.
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

// WriteJSON writes v with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may have gone away
}

// WriteError writes the standard error body.
func WriteError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	WriteJSON(w, status, map[string]Error{"error": {code, message, RequestID(r.Context())}})
}

// NewHandler serves the routes behind the guard. Requests that change something and
// come from another website are refused. Unknown paths get the standard error body.
func NewHandler(log *slog.Logger, guard Guard, routes []Route) http.Handler {
	mux := http.NewServeMux()
	crossOrigin := http.NewCrossOriginProtection()
	for _, rt := range routes {
		handler := guard(rt.Access, rt.Handler)
		mux.HandleFunc(rt.Pattern, func(w http.ResponseWriter, r *http.Request) {
			err := crossOrigin.Check(r)
			if err != nil {
				err = &Problem{http.StatusForbidden, "CROSS_ORIGIN", "This request came from another website."}
			} else {
				err = handler(w, r)
			}
			if err == nil {
				return
			}
			var problem *Problem
			if database, ok := errors.AsType[interface {
				error
				SQLState() string
			}](err); ok && database.SQLState() == "23503" { // foreign_key_violation: a document was destroyed at this moment
				log.WarnContext(r.Context(), "something was removed during a request", "request_id", RequestID(r.Context()), "error", err)
				problem = &Problem{http.StatusConflict, "CHANGED_MEANWHILE", "Something that this needs was removed meanwhile. Load the page again."}
			} else if !errors.As(err, &problem) {
				log.ErrorContext(r.Context(), "request failed", "request_id", RequestID(r.Context()), "error", err)
				problem = &Problem{http.StatusInternalServerError, "INTERNAL_ERROR", "Something went wrong."}
			}
			WriteError(w, r, problem.Status, problem.Code, problem.Message)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Always a new ID: one sent by the client could forge log entries.
		id := uuid.NewV7().String()
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, id))
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		rec, body := &recorder{ResponseWriter: w}, &measure.Reader{ReadCloser: r.Body}
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = body
		}
		handler, pattern := mux.Handler(r)

		defer func() { //nolint:contextcheck // r carries the context
			if p := recover(); p != nil {
				if err, ok := p.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(p)
				}
				log.ErrorContext(r.Context(), "panic", "request_id", id, "panic", p, "stack", string(debug.Stack()))
				if rec.status == 0 {
					WriteError(rec, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Something went wrong.")
				}
			}
			// The pattern is logged, not the path: paths and queries can hold tokens.
			log.InfoContext(r.Context(), "request", "request_id", id, "method", r.Method,
				"route", pattern, "status", rec.status, "duration_ms", time.Since(start).Milliseconds())
			measure.Request(r.Context(), pattern, rec.status, time.Since(start), body.Bytes, rec.bytes)
		}()

		if pattern != "" {
			mux.ServeHTTP(rec, r)
			return
		}
		probe := &probe{header: http.Header{}}
		handler.ServeHTTP(probe, r)
		if probe.status == http.StatusMethodNotAllowed {
			rec.Header().Set("Allow", probe.header.Get("Allow"))
			WriteError(rec, r, probe.status, "METHOD_NOT_ALLOWED", "This method is not supported here.")
			return
		}
		WriteError(rec, r, http.StatusNotFound, "NOT_FOUND", "There is nothing at this address.")
	})
}

type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer, for example to stream.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// probe finds out why the router refused a request.
type probe struct {
	header http.Header
	status int
}

func (p *probe) Header() http.Header         { return p.header }
func (p *probe) Write(b []byte) (int, error) { return len(b), nil }
func (p *probe) WriteHeader(status int)      { p.status = status }

const maxBody = 1 << 20

// ReadJSON reads a request body. Unknown fields are refused, so that a typing mistake
// cannot silently change the meaning of a request.
func ReadJSON(w http.ResponseWriter, r *http.Request, into any) error {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		return &Problem{http.StatusUnsupportedMediaType, "JSON_REQUIRED", "Send the request as application/json."}
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	d.DisallowUnknownFields()
	err := d.Decode(into)
	if err == nil && d.More() {
		err = errors.New("more than one value")
	}
	if err != nil {
		return Invalid("The request body is not valid.")
	}
	return nil
}

// Invalid is the answer to a request that cannot work as it is.
func Invalid(message string) error {
	return &Problem{http.StatusBadRequest, "INVALID_REQUEST", message}
}

// PathID reads an ID from the path. A malformed one is as unknown as any other.
func PathID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return id, ErrNotFound
	}
	return id, nil
}

// ErrNotFound hides whether something does not exist or belongs to another tenant.
var ErrNotFound = &Problem{http.StatusNotFound, "NOT_FOUND", "This does not exist."}
