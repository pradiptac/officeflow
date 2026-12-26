// Package files brings uploads into storage and back to people (ADR-017). The Service
// answers requests; the Worker checks and stores what has arrived. The database holds the
// state between them, so either can stop at any moment.
package files

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/pradiptac/officeflow/services/dms/internal/keycloak"
	"github.com/pradiptac/officeflow/services/dms/internal/opencloud"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
)

// Staging is the area where uploads wait. Package staging implements it.
type Staging interface {
	Put(ctx context.Context, key string, content io.Reader, size int64) error
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	Remove(ctx context.Context, key string) error
	Each(ctx context.Context, prefix string, visit func(key string, stored time.Time) error) error
}

// States of an upload.
const (
	waiting  = "waiting"
	checking = "checking"
	stored   = "stored"
	infected = "infected"
	failed   = "failed"
	expired  = "expired"
)

// Platforms gives access to the OpenCloud of each tenant.
type Platforms struct {
	realmsURL string
	account   string
	keys      *secret.Keys
	mu        sync.Mutex
	clients   map[[2]string]*opencloud.Client
}

// NewPlatforms needs the keys made from DMS_FILES_SECRET.
func NewPlatforms(realmsURL string, keys *secret.Keys) *Platforms {
	return &Platforms{realmsURL: realmsURL, account: keycloak.FilesClient, keys: keys, clients: map[[2]string]*opencloud.Client{}}
}

// NewDestroyers gives access with the account that can destroy files. It needs the keys made
// from DMS_DESTRUCTION_SECRET, which only the worker has.
func NewDestroyers(realmsURL string, keys *secret.Keys) *Platforms {
	return &Platforms{realmsURL: realmsURL, account: keycloak.DestroyClient, keys: keys, clients: map[[2]string]*opencloud.Client{}}
}

// Open streams a stored file of a tenant.
func (p *Platforms) Open(ctx context.Context, slug, endpoint, externalID string) (io.ReadCloser, error) {
	return p.client(slug, endpoint).Open(ctx, externalID, 0)
}

// client returns the same client every time, because it keeps its login.
func (p *Platforms) client(slug, endpoint string) *opencloud.Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := [2]string{slug, endpoint}
	if p.clients[key] == nil {
		p.clients[key] = opencloud.New(endpoint, keycloak.NewSignedTokens(p.realmsURL, slug, p.account, p.keys))
	}
	return p.clients[key]
}
