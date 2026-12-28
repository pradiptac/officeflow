package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/pradiptac/officeflow/services/dms/internal/audit"
	"github.com/pradiptac/officeflow/services/dms/internal/auditlog"
	"github.com/pradiptac/officeflow/services/dms/internal/destruction"
	"github.com/pradiptac/officeflow/services/dms/internal/documents"
	"github.com/pradiptac/officeflow/services/dms/internal/files"
	"github.com/pradiptac/officeflow/services/dms/internal/folders"
	"github.com/pradiptac/officeflow/services/dms/internal/identity"
	"github.com/pradiptac/officeflow/services/dms/internal/links"
	"github.com/pradiptac/officeflow/services/dms/internal/notifications"
	"github.com/pradiptac/officeflow/services/dms/internal/organization"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/retention"
	"github.com/pradiptac/officeflow/services/dms/internal/search"
	"github.com/pradiptac/officeflow/services/dms/internal/tags"
	"github.com/pradiptac/officeflow/services/dms/internal/templates"
	"github.com/pradiptac/officeflow/services/dms/internal/workflows"
)

var quiet = slog.New(slog.DiscardHandler)

func TestRoutesMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct{ Paths map[string]map[string]any }
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var documented, served []string
	for path, methods := range spec.Paths {
		for method := range methods {
			if method != "parameters" { // shared by the methods of this path
				documented = append(documented, strings.ToUpper(method)+" "+path)
			}
		}
	}
	for _, r := range routes(health.NewMonitor(quiet, time.Second), &identity.Service{}, &organization.Service{}, &files.Service{}, allDocs()) {
		served = append(served, r.Pattern)
	}
	slices.Sort(documented)
	slices.Sort(served)
	if !slices.Equal(documented, served) {
		t.Fatalf("documented %v\nserved     %v", documented, served)
	}
}

func TestActionsMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas struct {
				AuditAction struct{ Enum []string } `yaml:"AuditAction"`
			}
		}
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var known []string
	for _, g := range audit.Groups {
		known = append(append(known, g.Name), g.Actions...)
	}
	if documented := spec.Components.Schemas.AuditAction.Enum; !slices.Equal(documented, known) {
		t.Errorf("documented %v\nknown      %v", documented, known)
	}
	slices.Sort(known)
	if len(slices.Compact(known)) != len(known) {
		t.Error("an action is in two groups")
	}
}

func allDocs() []httpapi.Route {
	return slices.Concat((&documents.Service{}).Routes(), (&templates.Service{}).Routes(), (&tags.Service{}).Routes(), (&folders.Service{}).Routes(), (&workflows.Service{}).Routes(), (&notifications.Service{}).Routes(), (&retention.Service{}).Routes(), (&destruction.Service{}).Routes(), (&auditlog.Service{}).Routes(), (&search.Service{}).Routes(), (&links.Service{}).Routes())
}

func get(t *testing.T, h http.Handler, path string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	var body map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, body
}

func TestStatusEndpoints(t *testing.T) {
	broken := func(context.Context) error { return errors.New("down") }
	works := func(context.Context) error { return nil }
	for _, tc := range []struct {
		db, cache func(context.Context) error
		status    string
		ready     int
	}{
		{works, works, "ok", 200},
		{works, broken, "degraded", 200},
		{broken, works, "unavailable", 503},
	} {
		synctest.Test(t, func(t *testing.T) {
			m := health.NewMonitor(quiet, time.Second,
				health.Check{Name: "postgres", Required: true, Run: tc.db}, health.Check{Name: "valkey", Run: tc.cache})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go m.Run(ctx, time.Hour)
			synctest.Wait()
			users := &identity.Service{}
			public := httpapi.NewHandler(quiet, users.Guard, routes(m, users, &organization.Service{}, &files.Service{}, allDocs()))

			code, body := get(t, public, "/api/v1/system/status")
			if code != 200 || len(body) != 1 || body["status"] != tc.status {
				t.Errorf("public: %d %v, want only status %s", code, body, tc.status)
			}
			if code, _ := get(t, health.Handler(m), "/readyz"); code != tc.ready {
				t.Errorf("readyz: %d, want %d", code, tc.ready)
			}
			if code, _ := get(t, health.Handler(m), "/healthz"); code != 204 {
				t.Errorf("healthz: %d", code)
			}
			if code, _ := get(t, public, "/readyz"); code != 404 {
				t.Errorf("readyz is reachable on the public address: %d", code)
			}
		})
	}
}
