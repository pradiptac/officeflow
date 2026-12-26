package backup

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
)

// Bucket is an S3 bucket as a Store.
type Bucket struct {
	client *minio.Core
	name   string
}

// NewBucket does not connect yet. The address ends with the name of the bucket.
func NewBucket(address, accessKey, secretKey string) (*Bucket, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, errors.New("the address of a bucket is not valid")
	}
	name := strings.Trim(u.Path, "/")
	if u.Host == "" || name == "" || strings.Contains(name, "/") {
		return nil, errors.New("the address of a bucket must end with its name")
	}
	client, err := minio.NewCore(u.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure:       u.Scheme == "https",
		Region:       "us-east-1", // fixed, otherwise the client asks for it first
		BucketLookup: minio.BucketLookupPath,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 2 * time.Minute,
			IdleConnTimeout:       time.Minute,
			MaxIdleConnsPerHost:   2 * parallel,
		},
	})
	if err != nil {
		return nil, err
	}
	return &Bucket{client, name}, nil
}

const (
	partSize = 64 << 20 // of something with an unknown size; 10,000 parts are possible
	onePiece = 1 << 30  // S3 takes up to 5 GB at once
)

// Put implements Store.
func (b *Bucket) Put(ctx context.Context, name string, content io.Reader, size int64) error {
	_, err := b.client.Client.PutObject(ctx, b.name, name, content, size, minio.PutObjectOptions{
		DisableMultipart: size >= 0 && size <= onePiece, PartSize: partSize, NumThreads: 1, ContentType: "application/octet-stream"})
	return err
}

// Open implements Store.
func (b *Bucket) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	content, _, _, err := b.client.GetObject(ctx, b.name, name, minio.GetObjectOptions{})
	if minio.ToErrorResponse(err).Code == minio.NoSuchKey {
		return nil, ErrNotFound
	}
	return content, err
}

// Each implements Store.
func (b *Bucket) Each(ctx context.Context, prefix string, visit func(string, int64) error) error {
	ctx, cancel := context.WithCancel(ctx) // ends the listing if visit fails
	defer cancel()
	for object := range b.client.Client.ListObjects(ctx, b.name, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if object.Err != nil {
			return fmt.Errorf("bucket %s: %w", b.name, object.Err)
		}
		if err := visit(object.Key, object.Size); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// Remove implements Store.
func (b *Bucket) Remove(ctx context.Context, name string) error {
	return b.client.RemoveObject(ctx, b.name, name, minio.RemoveObjectOptions{})
}
