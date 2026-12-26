// Package opencloudtest imitates the parts of OpenCloud that the DMS uses. Tests can make
// it fail in ways that are hard to cause in the real one. That the real one behaves like
// this is tested by contract_test.go in the package opencloud.
package opencloudtest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"
)

// Object is a JSON object.
type Object = map[string]any

// Server is an imitated OpenCloud. Fields may be changed between requests.
type Server struct {
	URL      string
	Operator string // the token that may create spaces and destroy files

	mu       sync.Mutex
	Spaces   []Object
	Editors  []string          // spaces that were shared
	Managers map[string]bool   // tokens of accounts that may destroy files too
	Files    map[string]string // content by ID
	Names    map[string]string // ID by path
	Folders  map[string]bool
	Trash    map[string]string
	Fail     func(r *http.Request) int // answers with this status unless it is 0
	Lose     func(r *http.Request) int // the same, but after doing what was asked
}

// New starts a server for the time of the test.
func New(t *testing.T, operator string) *Server {
	s := &Server{Operator: operator, Files: map[string]string{}, Names: map[string]string{}, Folders: map[string]bool{}, Trash: map[string]string{}, Managers: map[string]bool{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	s.URL = server.URL
	return s
}

// ServeHTTP answers like OpenCloud.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Lose != nil {
		if status := s.Lose(r); status != 0 {
			client := w
			w = httptest.NewRecorder()
			defer client.WriteHeader(status)
		}
	}
	reply := func(status int, body any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if s.Fail != nil {
		if status := s.Fail(r); status != 0 {
			reply(status, Object{})
			return
		}
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		reply(401, Object{})
		return
	}
	operator := token == s.Operator
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	path := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	id := path[len(path)-1]
	switch {
	case r.URL.Path == "/graph/v1.0/me":
		reply(200, Object{"id": "account of " + token})
	case r.URL.Path == "/graph/v1.0/me/drives":
		reply(200, Object{"value": s.Spaces})
	case r.URL.Path == "/graph/v1.0/drives":
		if !operator {
			reply(403, Object{})
			return
		}
		var space Object
		_ = json.Unmarshal(raw, &space)
		space["id"] = "storage$" + uuid.NewV4().String()
		s.Spaces = append(s.Spaces, space)
		reply(201, space)
	case strings.HasSuffix(r.URL.Path, "/root/invite"):
		for _, space := range s.Spaces {
			if space["id"] == path[3] {
				var in struct {
					Recipients []struct{ ObjectID string }
					Roles      []string
				}
				_ = json.Unmarshal(raw, &in)
				if in.Roles[0] == "312c0871-5ef7-4b3a-85b6-0e4074c64049" {
					s.Managers[strings.TrimPrefix(in.Recipients[0].ObjectID, "account of ")] = true
				} else {
					s.Editors = append(s.Editors, path[3])
				}
				reply(200, Object{})
				return
			}
		}
		reply(404, Object{})
	case r.Method == "PROPFIND" && strings.Contains(r.URL.Path, "/trash-bin/"):
		s.listTrash(w, path[3])
	case strings.Contains(r.URL.Path, "/trash-bin/"):
		file := path[3] + "!" + path[4]
		if _, ok := s.Trash[file]; !ok {
			reply(409, Object{})
		} else if !operator && !s.Managers[token] {
			reply(403, Object{})
		} else {
			delete(s.Trash, file)
			w.WriteHeader(204)
		}
	case r.Method == "PROPFIND":
		s.list(w, strings.TrimSuffix(r.URL.Path, "/"))
	case r.Method == "MKCOL":
		s.Folders[r.URL.Path] = true
		w.WriteHeader(201)
	case r.Method == http.MethodPut:
		file := path[2] + "!" + uuid.NewV4().String()
		s.Files[file] = string(raw)
		s.Names[r.URL.Path] = file
		w.Header().Set("OC-FileId", file)
		w.WriteHeader(201)
	default:
		if name, ok := s.Names[r.URL.Path]; ok {
			id = name
		}
		content, ok := s.Files[id]
		if !ok {
			reply(404, Object{})
			return
		}
		if r.Method == http.MethodDelete {
			delete(s.Files, id)
			s.Trash[id] = content
			w.WriteHeader(204)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(content))
	}
}

// list answers PROPFIND with depth 1.
func (s *Server) list(w http.ResponseWriter, path string) {
	if strings.Count(path, "/") > 3 && !s.Folders[path] {
		w.WriteHeader(404)
		return
	}
	w.WriteHeader(207)
	entry := func(path, id, props string) {
		_, _ = fmt.Fprintf(w, `<d:response><d:href>%s</d:href><d:propstat><d:prop><oc:fileid>%s</oc:fileid>%s</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
			(&url.URL{Path: path}).EscapedPath(), id, props)
	}
	_, _ = io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns">`)
	folder := `<d:resourcetype><d:collection/></d:resourcetype>`
	entry(path+"/", "self", folder)
	for name := range s.Folders {
		if parentOf(name) == path {
			entry(name+"/", "folder "+name, folder)
		}
	}
	for name, id := range s.Names {
		content, there := s.Files[id]
		if there && parentOf(name) == path {
			entry(name, id, fmt.Sprintf(`<d:getcontentlength>%d</d:getcontentlength><d:resourcetype/>`, len(content)))
		}
	}
	_, _ = io.WriteString(w, `</d:multistatus>`)
}

func (s *Server) listTrash(w http.ResponseWriter, space string) {
	w.WriteHeader(207)
	bin := "/dav/spaces/trash-bin/" + space
	_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:response><d:href>%s/</d:href></d:response>`, bin) //nolint:gosec // a test server
	names := map[string]string{}
	for name, id := range s.Names {
		names[id] = name
	}
	for id := range s.Trash {
		if name := cmp.Or(names[id], "somewhere/"+id); strings.HasPrefix(id, space+"!") {
			//nolint:gosec // a test server
			_, _ = fmt.Fprintf(w, `<d:response><d:href>%s/%s</d:href><d:propstat><d:prop><oc:trashbin-original-location>%s</oc:trashbin-original-location></d:prop></d:propstat></d:response>`,
				bin, strings.TrimPrefix(id, space+"!"), strings.TrimPrefix(name, "/dav/spaces/"+space+"/"))
		}
	}
	_, _ = io.WriteString(w, `</d:multistatus>`)
}

func parentOf(path string) string { return path[:strings.LastIndex(path, "/")] }
