// Package staging holds uploads until they are safely stored, and pictures of pages that can
// be drawn again. It is a private S3 bucket with its own key, separate from the buckets of the
// tenants.
package staging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
)

// Pages is the start of the keys of pictures of pages. Keys of uploads start with a tenant.
const Pages = "pages/"

// ErrNotFound means that there is nothing under a key.
var ErrNotFound = errors.New("staging: nothing there")

// Store is the staging area.
type Store struct {
	client *minio.Core
	bucket string
}

// Settings say where the bucket is.
type Settings struct {
	URL       string // address of the S3 service and name of the bucket: https://s3.example/staging
	AccessKey string
	SecretKey string
}

// New does not connect yet.
func New(s Settings) (*Store, error) {
	u, err := url.Parse(s.URL)
	if err != nil {
		return nil, err
	}
	bucket := strings.Trim(u.Path, "/")
	if bucket == "" || strings.Contains(bucket, "/") {
		return nil, errors.New("the staging address must end with the name of the bucket")
	}
	client, err := minio.NewCore(u.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(s.AccessKey, s.SecretKey, ""),
		Secure:       u.Scheme == "https",
		Region:       "us-east-1", // fixed, otherwise the client asks for it first
		BucketLookup: minio.BucketLookupPath,
		MaxRetries:   1, // callers repeat whole steps
		Transport: measure.Transport("staging", &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: time.Minute,
			IdleConnTimeout:       time.Minute,
			MaxIdleConnsPerHost:   16,
		}),
	})
	if err != nil {
		return nil, fmt.Errorf("staging settings: %w", err)
	}
	return &Store{client, bucket}, nil
}

// Put stores exactly size bytes. In one piece, so that an interrupted transfer leaves nothing.
func (s *Store) Put(ctx context.Context, key string, content io.Reader, size int64) error {
	if _, err := s.client.Client.PutObject(ctx, s.bucket, key, content, size, minio.PutObjectOptions{DisableMultipart: true}); err != nil {
		return fmt.Errorf("staging: %w", err)
	}
	return nil
}

// Open returns the content. The caller closes it.
func (s *Store) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	content, _, _, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if minio.ToErrorResponse(err).Code == minio.NoSuchKey {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("staging: %w", err)
	}
	return content, nil
}

// Remove deletes the content. It is no error if there is none.
func (s *Store) Remove(ctx context.Context, key string) error {
	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("staging: %w", err)
	}
	return nil
}

// Each visits everything whose key starts with prefix, with the time of its arrival.
func (s *Store) Each(ctx context.Context, prefix string, visit func(key string, stored time.Time) error) error {
	ctx, cancel := context.WithCancel(ctx) // ends the listing if visit fails
	defer cancel()
	for object := range s.client.Client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if object.Err != nil {
			return fmt.Errorf("staging: %w", object.Err)
		}
		if err := visit(object.Key, object.LastModified); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// Check tells whether the bucket can be used.
func (s *Store) Check(ctx context.Context) error {
	found, err := s.client.BucketExists(ctx, s.bucket)
	if err == nil && !found {
		err = errors.New("the bucket does not exist")
	}
	return err
}
