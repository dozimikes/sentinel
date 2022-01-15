package objectstore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type S3Config struct {
	Endpoint        string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
	UseSSL          bool
	ForcePathStyle  bool
	TLSSkipVerify   bool
}

func S3ConfigFromEnv() S3Config {
	cfg := S3Config{
		Endpoint:        os.Getenv("S3_ENDPOINT"),
		Region:          os.Getenv("S3_REGION"),
		AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
		Bucket:          os.Getenv("S3_BUCKET"),
		UseSSL:          os.Getenv("S3_USE_SSL") != "false",
		ForcePathStyle:  os.Getenv("S3_FORCE_PATH_STYLE") == "true",
		TLSSkipVerify:   os.Getenv("S3_TLS_SKIP_VERIFY") == "true",
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	return cfg
}

type S3Store struct {
	cfg    S3Config
	client *http.Client
}

func NewS3Store(cfg S3Config) (*S3Store, error) {
	if cfg.Endpoint == "" {
		return nil, errors.New("s3: endpoint required")
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.TLSSkipVerify,
			MinVersion:         tls.VersionTLS12,
		},
		IdleConnTimeout: 90 * time.Second,
	}
	return &S3Store{
		cfg:    cfg,
		client: &http.Client{Transport: transport, Timeout: 5 * time.Minute},
	}, nil
}

func (s *S3Store) baseURL(bucket string) string {
	endpoint := strings.TrimRight(s.cfg.Endpoint, "/")
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		scheme := "https://"
		if !s.cfg.UseSSL {
			scheme = "http://"
		}
		endpoint = scheme + endpoint
	}
	if s.cfg.ForcePathStyle {
		return fmt.Sprintf("%s/%s", endpoint, bucket)
	}
	u, err := parseEndpointHost(endpoint)
	if err == nil {
		scheme := "https"
		if !s.cfg.UseSSL {
			scheme = "http"
		}
		return fmt.Sprintf("%s://%s.%s", scheme, bucket, u)
	}
	return fmt.Sprintf("%s/%s", endpoint, bucket)
}

func parseEndpointHost(endpoint string) (string, error) {
	host := strings.TrimPrefix(endpoint, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.Split(host, "/")[0]
	if host == "" {
		return "", errors.New("empty host")
	}
	return host, nil
}

func (s *S3Store) signRequest(req *http.Request) {
	timestamp := time.Now().UTC().Format("20060102T150405Z")
	date := timestamp[:8]
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", date, s.cfg.Region)
	req.Header.Set("X-Amz-Date", timestamp)
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	payloadHash := "UNSIGNED-PAYLOAD"
	canonicalQS := ""
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-date:%s\n", req.Host, timestamp)
	signedHeaders := "host;x-amz-date"
	canonicalReq := fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%s",
		req.Method, req.URL.Path, canonicalQS, canonicalHeaders, signedHeaders, payloadHash)
	hexCanonical := sha256Hex([]byte(canonicalReq))
	stringToSign := fmt.Sprintf("AWS4-HMAC-SHA256\n%s\n%s\n%s", timestamp, scope, hexCanonical)
	kDate := hmacSHA256Bytes([]byte("AWS4"+s.cfg.SecretAccessKey), []byte(date))
	kRegion := hmacSHA256Bytes(kDate, []byte(s.cfg.Region))
	kService := hmacSHA256Bytes(kRegion, []byte("s3"))
	kSigning := hmacSHA256Bytes(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256Bytes(kSigning, []byte(stringToSign)))
	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.cfg.AccessKeyID, scope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
}

func sha256Hex(data []byte) string {
	h := sha256.New()
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func hmacSHA256Bytes(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}

func sha256Sum(data []byte) []byte {
	h := sha256.New()
	h.Write(data)
	return h.Sum(nil)
}

func s3DetectContentType(key string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(key), ".tif"), strings.HasSuffix(strings.ToLower(key), ".tiff"):
		return "image/tiff"
	case strings.HasSuffix(strings.ToLower(key), ".geotiff"):
		return "image/tiff"
	case strings.HasSuffix(strings.ToLower(key), ".jpg"), strings.HasSuffix(strings.ToLower(key), ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(strings.ToLower(key), ".png"):
		return "image/png"
	case strings.HasSuffix(strings.ToLower(key), ".json"):
		return "application/json"
	default:
		return "application/octet-stream"
	}
}

func (s *S3Store) Put(ctx context.Context, bucket, key string, data []byte, metadata map[string]string) (*ObjectRef, error) {
	if bucket == "" || key == "" {
		return nil, errors.New("bucket and key required")
	}
	baseURL := s.baseURL(bucket)
	u := baseURL + "/" + key
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("s3 put request: %w", err)
	}
	req.ContentLength = int64(len(data))
	req.Header.Set("Content-Type", s3DetectContentType(key))
	for k, v := range metadata {
		req.Header.Set("x-amz-meta-"+strings.ToLower(k), v)
	}
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	s.signRequest(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("s3 put %s/%s: %w", bucket, key, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("s3 put %s/%s: status %d", bucket, key, resp.StatusCode)
	}
	hash := sha256Sum(data)
	ref := &ObjectRef{
		Bucket:   bucket,
		Key:      key,
		Hash:     api.HashRef{Algorithm: "sha256", Digest: hash},
		Size:     int64(len(data)),
		StoredAt: time.Now().UTC(),
		Metadata: metadata,
	}
	return ref, nil
}

func (s *S3Store) Get(ctx context.Context, bucket, key string) (io.ReadCloser, *ObjectRef, error) {
	if bucket == "" || key == "" {
		return nil, nil, errors.New("bucket and key required")
	}
	baseURL := s.baseURL(bucket)
	u := baseURL + "/" + key
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("s3 get request: %w", err)
	}
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	s.signRequest(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("s3 get %s/%s: %w", bucket, key, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, nil, fmt.Errorf("s3: key %s not found in bucket %s", key, bucket)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, nil, fmt.Errorf("s3 get %s/%s: status %d", bucket, key, resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("s3 get body: %w", err)
	}
	hash := sha256Sum(data)
	ref := &ObjectRef{
		Bucket:   bucket,
		Key:      key,
		Hash:     api.HashRef{Algorithm: "sha256", Digest: hash},
		Size:     int64(len(data)),
		StoredAt: time.Now().UTC(),
	}
	reader := &memReader{buf: bytes.NewReader(data)}
	return reader, ref, nil
}

func (s *S3Store) Head(ctx context.Context, bucket, key string) (*ObjectRef, error) {
	if bucket == "" || key == "" {
		return nil, errors.New("bucket and key required")
	}
	baseURL := s.baseURL(bucket)
	u := baseURL + "/" + key
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
	if err != nil {
		return nil, fmt.Errorf("s3 head request: %w", err)
	}
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	s.signRequest(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("s3 head %s/%s: %w", bucket, key, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("s3: key %s not found in bucket %s", key, bucket)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("s3 head %s/%s: status %d", bucket, key, resp.StatusCode)
	}
	return &ObjectRef{
		Bucket:   bucket,
		Key:      key,
		Size:     resp.ContentLength,
		StoredAt: time.Now().UTC(),
	}, nil
}

func (s *S3Store) Delete(ctx context.Context, bucket, key string) error {
	if bucket == "" || key == "" {
		return errors.New("bucket and key required")
	}
	baseURL := s.baseURL(bucket)
	u := baseURL + "/" + key
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return fmt.Errorf("s3 delete request: %w", err)
	}
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	s.signRequest(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("s3 delete %s/%s: %w", bucket, key, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("s3 delete %s/%s: status %d", bucket, key, resp.StatusCode)
	}
	return nil
}

func (s *S3Store) Health(ctx context.Context, bucket string) error {
	b := bucket
	if b == "" {
		b = s.cfg.Bucket
	}
	if b == "" {
		return errors.New("s3: no bucket specified for health check")
	}
	baseURL := s.baseURL(b)
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, baseURL+"/", nil)
	if err != nil {
		return fmt.Errorf("s3 health request: %w", err)
	}
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	s.signRequest(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("s3 health: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return fmt.Errorf("s3 health: bucket %s returned status %d", b, resp.StatusCode)
	}
	return nil
}
