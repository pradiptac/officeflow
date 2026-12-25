// Package keycloaktest imitates the administration interface of Keycloak for tests. It
// keeps just enough state to notice missing and repeated steps. The real Keycloak is
// tested by scripts/smoke.py.
package keycloaktest

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Object is what Keycloak calls a representation.
type Object = map[string]any

// Server is an imitated Keycloak.
type Server struct {
	mu       sync.Mutex
	url      string
	Realms   map[string]Object
	Clients  map[string]Object // by "realm/client"
	Accounts map[string][]Object
	Mails    []string // receiving accounts
	Rights   []string // roles given to service accounts and clients
	Profile  Object
	Fail     string // requests whose path contains this fail
}

// New starts a server for the time of the test.
func New(t *testing.T) *Server {
	k := &Server{Realms: map[string]Object{}, Clients: map[string]Object{}, Accounts: map[string][]Object{}}
	server := httptest.NewServer(k)
	t.Cleanup(server.Close)
	k.url = server.URL
	return k
}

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
	if strings.HasSuffix(r.URL.Path, "/token") {
		reply(200, Object{"access_token": "t", "expires_in": 60})
		return
	}
	if r.Header.Get("Authorization") != "Bearer t" || (k.Fail != "" && strings.Contains(r.URL.Path, k.Fail)) {
		reply(500, Object{})
		return
	}
	var in Object
	if r.Method == "POST" {
		_ = json.NewDecoder(r.Body).Decode(&in) // lists, which are not needed, are skipped
	}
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
	case len(parts) == 2:
		_ = json.NewDecoder(r.Body).Decode(&in)
		k.Realms[parts[1]] = in
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/users/profile"):
		if r.Method == "PUT" {
			_ = json.NewDecoder(r.Body).Decode(&k.Profile)
		}
		reply(200, Object{"attributes": []Object{{"name": "username"}, {"name": "email", "permissions": Object{"edit": []string{"admin", "user"}}}}})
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
		if r.Method == "PUT" {
			_ = json.NewDecoder(r.Body).Decode(&in)
		}
		k.Clients[parts[1]+"/"+in["clientId"].(string)] = in
		reply(204, nil)
	case strings.HasSuffix(r.URL.Path, "/execute-actions-email"):
		k.Mails = append(k.Mails, parts[3])
		reply(204, nil)
	case r.Method == "POST":
		in["id"] = rand.Text()
		k.Accounts[parts[1]] = append(k.Accounts[parts[1]], in)
		reply(201, Object{})
	default:
		found := []Object{}
		for _, a := range k.Accounts[parts[1]] {
			if a["email"] == r.URL.Query().Get("email") {
				found = append(found, a)
			}
		}
		reply(200, found)
	}
}
