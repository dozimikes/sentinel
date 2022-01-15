package objectstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type ObjectRef struct {
	Bucket string
	Key    string
	Hash   api.HashRef
	Size   int64
	StoredAt time.Time
	Metadata map[string]string
}

type Store interface {
	Put(ctx context.Context, bucket, key string, data []byte, metadata map[string]string) (*ObjectRef, error)
	Get(ctx context.Context, bucket, key string) (io.ReadCloser, *ObjectRef, error)
	Head(ctx context.Context, bucket, key string) (*ObjectRef, error)
	Delete(ctx context.Context, bucket, key string) error
	Health(ctx context.Context, bucket string) error
}

type MemoryStore struct {
	mu    sync.RWMutex
	data  map[string]map[string]*stored
}

type stored struct {
	data     []byte
	ref      *ObjectRef
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{data: make(map[string]map[string]*stored)}
}

func (s *MemoryStore) bucket(b string) map[string]*stored {
	if s.data[b] == nil {
		s.data[b] = make(map[string]*stored)
	}
	return s.data[b]
}

func (s *MemoryStore) Put(ctx context.Context, bucket, key string, data []byte, metadata map[string]string) (*ObjectRef, error) {
	if bucket == "" || key == "" {
		return nil, errors.New("bucket and key required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := sha256.Sum256(data)
	ref := &ObjectRef{
		Bucket:   bucket,
		Key:      key,
		Hash:     api.HashRef{Algorithm: "sha256", Digest: append([]byte(nil), h[:]...)},
		Size:     int64(len(data)),
		StoredAt: time.Now().UTC(),
		Metadata: metadata,
	}
	bkt := s.bucket(bucket)
	bkt[key] = &stored{data: append([]byte(nil), data...), ref: ref}
	return ref, nil
}

type memReader struct{ buf *bytes.Reader }

func (r *memReader) Read(p []byte) (int, error) { return r.buf.Read(p) }
func (r *memReader) Close() error                 { return nil }

func (s *MemoryStore) Get(ctx context.Context, bucket, key string) (io.ReadCloser, *ObjectRef, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bkt, ok := s.data[bucket]
	if !ok {
		return nil, nil, fmt.Errorf("bucket %s not found", bucket)
	}
	sr, ok := bkt[key]
	if !ok {
		return nil, nil, fmt.Errorf("key %s not found", key)
	}
	return &memReader{bytes.NewReader(append([]byte(nil), sr.data...))}, sr.ref, nil
}

func (s *MemoryStore) Head(ctx context.Context, bucket, key string) (*ObjectRef, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bkt, ok := s.data[bucket]
	if !ok {
		return nil, fmt.Errorf("bucket %s not found", bucket)
	}
	sr, ok := bkt[key]
	if !ok {
		return nil, fmt.Errorf("key %s not found", key)
	}
	refCopy := *sr.ref
	return &refCopy, nil
}

func (s *MemoryStore) Delete(ctx context.Context, bucket, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if bkt, ok := s.data[bucket]; ok {
		delete(bkt, key)
	}
	return nil
}

func (s *MemoryStore) Health(ctx context.Context, bucket string) error { return nil }

const (
	BucketRawFrames  = "sentinel-raw-frames"
	BucketModels     = "sentinel-models"
	BucketArtifacts  = "sentinel-artifacts"
	BucketReports    = "sentinel-reports"
	BucketGeoTIFFRaw = "sentinel-geotiff-raw"
)
