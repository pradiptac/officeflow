package provisioning_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud/opencloudtest"
)

func TestConnectFiles(t *testing.T) {
	d, k, s := setup(t)
	s.Base.Scheme = "http"
	if err := s.Create(t.Context(), "acme", "Acme", "admin@acme.example"); err != nil {
		t.Fatal(err)
	}
	oc := opencloudtest.New(t, keycloak.SpacesClient)

	busy := 2 // a new instance refuses the first requests
	oc.Fail = func(*http.Request) int {
		if busy--; busy >= 0 {
			return http.StatusUnauthorized
		}
		return 0
	}
	for range 2 {
		if err := s.ConnectFiles(t.Context(), "acme", oc.URL+"/"); err != nil {
			t.Fatal(err)
		}
	}
	if len(oc.Spaces) != 1 || len(oc.Files)+len(oc.Trash) != 0 {
		t.Errorf("%d spaces, files %v, trash %v", len(oc.Spaces), oc.Files, oc.Trash)
	}
	if n := d.Count(t, `SELECT count(*) FROM audit_logs WHERE action = 'files.connected'`); n != 1 {
		t.Errorf("%d audit entries", n)
	}

	if destroyer := k.Clients["acme/"+keycloak.DestroyClient]; destroyer["clientAuthenticatorType"] != "client-jwt" || !oc.Managers[keycloak.DestroyClient] || len(oc.Managers) != 1 {
		t.Errorf("only one account may destroy files: %v, %v", oc.Managers, destroyer)
	}
	daily, operator := k.Clients["acme/"+keycloak.FilesClient], k.Clients["acme/"+keycloak.SpacesClient]
	if daily["clientAuthenticatorType"] != "client-jwt" || operator["clientAuthenticatorType"] != "client-secret" {
		t.Errorf("wrong logins: %v, %v", daily, operator)
	}
	if !slices.Contains(k.Rights, "dms-service opencloudUser") && !slices.Contains(k.Rights, "service-dms-service opencloudUser") {
		t.Errorf("missing role: %v", k.Rights)
	}
	for _, right := range k.Rights {
		if strings.Contains(right, "SpaceAdmin") && !strings.Contains(right, keycloak.SpacesClient) {
			t.Errorf("only the operator may be a space admin: %v", k.Rights)
		}
	}
	if b, _ := json.Marshal(daily); !strings.Contains(string(b), `"included.custom.audience":"opencloud-acme"`) {
		t.Errorf("the login is not limited to the instance of the tenant: %s", b)
	}

	// The same files at a new address.
	moved := opencloudtest.New(t, keycloak.SpacesClient)
	moved.Spaces = oc.Spaces
	if err := s.ConnectFiles(t.Context(), "acme", moved.URL); err != nil {
		t.Error(err)
	}
	if n := d.Count(t, `SELECT count(*) FROM file_platforms WHERE endpoint = '`+moved.URL+`'`); n != 1 {
		t.Error("the new address was not saved")
	}
}

func TestConnectFilesRefuses(t *testing.T) {
	d, _, s := setup(t)
	for _, slug := range []string{"acme", "other"} {
		if err := s.Create(t.Context(), slug, slug, "admin@acme.example"); err != nil {
			t.Fatal(err)
		}
	}
	oc := opencloudtest.New(t, keycloak.SpacesClient)
	if err := s.ConnectFiles(t.Context(), "acme", "http://files.example"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Error("an unencrypted connection was accepted:", err)
	}
	connect := func(slug, url string) error {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		return s.ConnectFiles(ctx, slug, url)
	}
	for _, address := range []string{"", "files.example", "ftp://files.example", "http://files.example/path", "http://user:pw@files.example", "http://files.example?x"} {
		if connect("acme", address) == nil {
			t.Errorf("accepted %q", address)
		}
	}
	if connect("nobody", oc.URL) == nil {
		t.Error("an unknown tenant was connected")
	}

	everybody := opencloudtest.New(t, "t") // the account for the daily work can destroy files
	everybody.Fail = func(r *http.Request) int {
		if r.Header.Get("Authorization") == "Bearer "+keycloak.SpacesClient {
			r.Header.Set("Authorization", "Bearer t")
		}
		return 0
	}
	if err := connect("acme", everybody.URL); err == nil || !strings.Contains(err.Error(), "can destroy files") {
		t.Errorf("an instance with too many rights: %v", err)
	}
	if n := d.Count(t, `SELECT count(*) FROM file_platforms`); n != 0 {
		t.Errorf("%d connections after refusals", n)
	}

	if err := connect("acme", oc.URL); err != nil {
		t.Fatal(err)
	}
	if connect("other", oc.URL) == nil {
		t.Error("two tenants share a space")
	}
	empty := opencloudtest.New(t, keycloak.SpacesClient)
	if err := connect("acme", empty.URL); err == nil || !strings.Contains(err.Error(), "does not have the files") {
		t.Errorf("an instance without the files: %v", err)
	}
	if len(empty.Spaces) != 0 {
		t.Error("a space was created although the tenant has one elsewhere")
	}
	if err := s.Suspend(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	}
	if connect("acme", oc.URL) == nil {
		t.Error("a suspended tenant was connected")
	}
}
