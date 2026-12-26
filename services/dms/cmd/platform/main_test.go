package main

import (
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/pradiptac/officeflow/services/dms/internal/operators"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/health"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/httpapi"
	"github.com/pradiptac/officeflow/services/dms/internal/platformlog"
	"github.com/pradiptac/officeflow/services/dms/internal/provisioning"
	"github.com/pradiptac/officeflow/services/dms/internal/tenants"
)

func TestRoutesMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi/platform.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths      map[string]map[string]any
		Components struct {
			Schemas struct {
				Action  struct{ Enum []string } `yaml:"PlatformAction"`
				Kind    struct{ Enum []string } `yaml:"ProblemKind"`
				Notice  struct{ Enum []string } `yaml:"NoticeKind"`
				Warning struct{ Enum []string } `yaml:"WarningKind"`
				Queue   struct{ Enum []string } `yaml:"Queue"`
			}
		}
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var documented, served []string
	open := map[string]bool{}
	for path, methods := range spec.Paths {
		for method, operation := range methods {
			if method == "parameters" { // shared by the methods of this path
				continue
			}
			route := strings.ToUpper(method) + " " + path
			documented = append(documented, route)
			_, open[route] = operation.(map[string]any)["security"]
		}
	}
	for _, r := range routes(health.NewMonitor(slog.New(slog.DiscardHandler), time.Second), &operators.Service{}, &tenants.Service{}) {
		served = append(served, r.Pattern)
		if (r.Access != httpapi.Session) != open[r.Pattern] {
			t.Errorf("%s: documentation and code disagree on whether it needs a login", r.Pattern)
		}
	}
	slices.Sort(documented)
	slices.Sort(served)
	if !slices.Equal(documented, served) {
		t.Errorf("documented %v\nserved     %v", documented, served)
	}
	if !slices.Equal(spec.Components.Schemas.Kind.Enum, provisioning.ProblemKinds) {
		t.Errorf("documented %v\nknown      %v", spec.Components.Schemas.Kind.Enum, provisioning.ProblemKinds)
	}
	if !slices.Equal(spec.Components.Schemas.Warning.Enum, tenants.WarningKinds) {
		t.Errorf("documented %v\nknown      %v", spec.Components.Schemas.Warning.Enum, tenants.WarningKinds)
	}
	if !slices.Equal(spec.Components.Schemas.Queue.Enum, provisioning.Queues) {
		t.Errorf("documented %v\nknown      %v", spec.Components.Schemas.Queue.Enum, provisioning.Queues)
	}
	if !slices.Equal(spec.Components.Schemas.Notice.Enum, tenants.NoticeKinds) {
		t.Errorf("documented %v\nknown      %v", spec.Components.Schemas.Notice.Enum, tenants.NoticeKinds)
	}
	if !slices.Equal(spec.Components.Schemas.Action.Enum, platformlog.Actions) {
		t.Errorf("documented %v\nknown      %v", spec.Components.Schemas.Action.Enum, platformlog.Actions)
	}
}
