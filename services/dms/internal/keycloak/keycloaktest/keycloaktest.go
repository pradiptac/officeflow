// Package keycloaktest imitates the administration interface of Keycloak for tests. It
// keeps just enough state to notice missing and repeated steps. The real Keycloak is
// tested by scripts/smoke.py.
package keycloaktest

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
)

// Object is what Keycloak calls a representation.
type Object = map[string]any

// Server is an imitated Keycloak.
type Server struct {
	mu        sync.Mutex
	url       string
	Realms    map[string]Object
	Clients   map[string]Object // by "realm/client"
	Accounts  map[string][]Object
	Mails     []string // receiving accounts
	Rights    []string // roles given to service accounts and clients
	Profile   Object
	Steps     []Object          // of the login; the same for all realms
	Ended     []string          // accounts whose logins were ended
	Fail      string            // requests whose path contains this fail
	Passwords map[string]string // that were given to accounts, by their ID
	Direct    int               // requests to the name localhost instead of 127.0.0.1
	Logins    int               // tokens that were given
}

// New starts a server for the time of the test.
func New(t *testing.T) *Server {
	k := &Server{Realms: map[string]Object{}, Clients: map[string]Object{}, Accounts: map[string][]Object{}, Passwords: map[string]string{}, Steps: []Object{
		{"displayName": "forms", "level": 0, "requirement": "ALTERNATIVE"},
		{"displayName": "Username Password Form", "level": 1, "requirement": "REQUIRED", "providerId": "auth-username-password-form"},
		{"displayName": "Browser - Conditional 2FA", "level": 1, "requirement": "CONDITIONAL"},
		{"displayName": "Condition - user configured", "level": 2, "requirement": "REQUIRED", "providerId": "conditional-user-configured"},
		{"displayName": "Condition - credential", "level": 2, "requirement": "REQUIRED", "providerId": "conditional-credential"},
		{"displayName": "OTP Form", "level": 2, "requirement": "ALTERNATIVE", "providerId": "auth-otp-form"},
		{"displayName": "WebAuthn Authenticator", "level": 2, "requirement": "DISABLED", "providerId": "webauthn-authenticator"},
	}}
	server := httptest.NewServer(k)
	t.Cleanup(server.Close)
	k.url = server.URL
	return k
}

// Account is somebody with a user name.
func Account(id, username string) Object { return Object{"id": id, "username": username} }

// RealmsURL is the address the DMS is configured with.
func (k *Server) RealmsURL() string { return k.url + "/realms" }

// ServeHTTP answers like Keycloak.
func (k *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	reply := func(status int, body any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if strings.HasPrefix(r.Host, "localhost:") {
		k.Direct++
	}
	if strings.HasSuffix(r.URL.Path, "/token") && k.Fail != "/token" {
		k.Logins++
		token := "t"
		if name, ok := strings.CutPrefix(r.PostFormValue("client_secret"), "secret of "); ok {
			token = name
		}
		if client := signer(r.PostFormValue("client_assertion")); client == keycloak.DestroyClient {
			token = client
		}
		reply(200, Object{"access_token": token, "expires_in": 60})
		return
	}
	if r.Header.Get("Authorization") != "Bearer t" || (k.Fail != "" && strings.Contains(r.URL.Path, k.Fail)) {
		reply(500, Object{})
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var in Object
	_ = json.Unmarshal(raw, &in)                                                 // fails for lists
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/admin/realms"), "/") // "", realm, kind, id
	switch {
	case len(parts) == 1:
		name := in["realm"].(string)
		if k.Realms[name] != nil {
			reply(409, Object{})
			return
		}
		k.Realms[name] = in
		reply(201, Object{})
	case len(parts) == 2 && r.Method == "GET":
		reply(200, k.Realms[parts[1]])
	case len(parts) == 2:
		k.Realms[parts[1]] = in
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/users/profile"):
		if r.Method == "PUT" {
			k.Profile = in
		}
		reply(200, Object{"attributes": []Object{{"name": "username"}, {"name": "email", "permissions": Object{"edit": []string{"admin", "user"}}}}})
	case parts[2] == "roles" && r.Method == "POST":
		reply(201, nil)
	case parts[2] == "roles":
		reply(200, Object{"id": "r", "name": parts[3]})
	case strings.HasSuffix(r.URL.Path, "/role-mappings/realm"):
		var roles []Object
		_ = json.Unmarshal(raw, &roles)
		k.Rights = append(k.Rights, parts[3]+" "+roles[0]["name"].(string))
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/client-secret"):
		reply(200, Object{"value": "secret of " + parts[3]})
	case strings.HasSuffix(r.URL.Path, "/roles/manage-users"):
		reply(200, Object{"id": "r", "name": "manage-users"})
	case parts[2] == "client-scopes":
		reply(200, []Object{{"id": "s1", "name": "email"}, {"id": "s2", "name": "kc-admin-api"}})
	case strings.Contains(r.URL.Path, "/default-client-scopes/"):
		k.Rights = append(k.Rights, "scope "+parts[5])
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/service-account-user"):
		reply(200, Object{"id": "service-" + parts[3]})
	case strings.Contains(r.URL.Path, "-mappings/clients/"):
		k.Rights = append(k.Rights, strings.Join(parts[2:5], "/"))
		reply(204, nil)
	case parts[2] == "clients" && r.Method == "GET":
		id, found := r.URL.Query().Get("clientId"), []Object{}
		if id == "realm-management" || k.Clients[parts[1]+"/"+id] != nil {
			found = append(found, Object{"id": id})
		}
		reply(200, found)
	case parts[2] == "clients":
		k.Clients[parts[1]+"/"+in["clientId"].(string)] = in
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/browser/executions"):
		for i, step := range k.Steps {
			if r.Method == "PUT" && step["displayName"] == in["displayName"] {
				k.Steps[i] = in
			}
		}
		reply(200, k.Steps)
	case strings.HasSuffix(r.URL.Path, "/reset-password"):
		k.Passwords[parts[3]] = in["value"].(string)
		reply(204, nil)
	case parts[2] == "users" && len(parts) > 3:
		k.account(w, r, parts, in)
	case r.Method == "POST":
		in["id"] = rand.Text()
		k.Accounts[parts[1]] = append(k.Accounts[parts[1]], in)
		reply(201, Object{})
	default:
		found := []Object{}
		for _, a := range k.Accounts[parts[1]] {
			if q := r.URL.Query(); q.Has("email") && a["email"] == q.Get("email") || q.Has("username") && a["username"] == q.Get("username") {
				found = append(found, a)
			}
		}
		reply(200, found)
	}
}

// account answers requests about one account.
func (k *Server) account(w http.ResponseWriter, r *http.Request, parts []string, in Object) {
	var what string
	if len(parts) > 4 {
		what = parts[4]
	}
	accounts := k.Accounts[parts[1]]
	i := slices.IndexFunc(accounts, func(a Object) bool { return a["id"] == parts[3] })
	if i < 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	credentials, _ := accounts[i]["credentials"].([]Object)
	switch {
	case what == "execute-actions-email":
		k.Mails = append(k.Mails, parts[3])
	case what == "logout":
		k.Ended = append(k.Ended, parts[3])
	case what == "credentials" && r.Method == "DELETE":
		accounts[i]["credentials"] = slices.DeleteFunc(credentials, func(c Object) bool { return c["id"] == parts[5] })
	case what == "credentials":
		_ = json.NewEncoder(w).Encode(credentials)
	case r.Method == "PUT":
		in["credentials"] = credentials
		accounts[i] = in
	default:
		_ = json.NewEncoder(w).Encode(accounts[i])
	}
}

// signer returns the client that a signed login names. The signature is not checked.
func signer(assertion string) string {
	var claims struct{ Sub string }
	if parts := strings.Split(assertion, "."); len(parts) == 3 {
		raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		_ = json.Unmarshal(raw, &claims)
	}
	return claims.Sub
}
