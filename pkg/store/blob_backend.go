package store

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BlobBackend abstracts binary object persistence so blobs can live on local disk/SSD OR S3-compatible object storage.
type BlobBackend interface {
	Put(ctx context.Context, hash string, data []byte, contentType string) (location string, err error)
	Get(ctx context.Context, hash string) ([]byte, error)
	MaterializePath(ctx context.Context, hash string) (path string, cleanup func(), err error)
	Kind() string
}

// LocalBlobBackend stores content-addressed blobs at <root>/sha256/<ab>/<cd>/<hash>.
type LocalBlobBackend struct {
	rootDir string
}

func NewLocalBlobBackend(blobsDir string) (*LocalBlobBackend, error) {
	shaDir := blobsDir
	if filepath.Base(shaDir) != "sha256" {
		shaDir = filepath.Join(blobsDir, "sha256")
	}
	if err := os.MkdirAll(shaDir, 0o700); err != nil {
		return nil, fmt.Errorf("create blobs dir: %w", err)
	}
	return &LocalBlobBackend{rootDir: shaDir}, nil
}

func (l *LocalBlobBackend) Kind() string { return "local" }

func (l *LocalBlobBackend) shardPath(hash string) (string, error) {
	if err := validateSHA256(hash); err != nil {
		return "", err
	}
	return filepath.Join(l.rootDir, hash[0:2], hash[2:4], hash), nil
}

func (l *LocalBlobBackend) Put(_ context.Context, hash string, data []byte, _ string) (string, error) {
	fullPath, err := l.shardPath(hash)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		return "", fmt.Errorf("mkdir blob shard: %w", err)
	}
	tmpPath := fullPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return "", fmt.Errorf("write blob temp: %w", err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("commit blob: %w", err)
	}
	return filepath.Join("blobs", "sha256", hash[0:2], hash[2:4], hash), nil
}

func (l *LocalBlobBackend) Get(_ context.Context, hash string) ([]byte, error) {
	fullPath, err := l.shardPath(hash)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(fullPath)
}

func (l *LocalBlobBackend) MaterializePath(_ context.Context, hash string) (string, func(), error) {
	fullPath, err := l.shardPath(hash)
	if err != nil {
		return "", func() {}, err
	}
	return fullPath, func() {}, nil
}

// S3Config configures S3-compatible blob storage (AWS S3, Cloudflare R2, MinIO, Backblaze B2).
type S3Config struct {
	Bucket          string
	Region          string
	Endpoint        string // optional custom endpoint (e.g., https://<acct>.r2.cloudflarestorage.com or http://minio:9000)
	Prefix          string // optional key prefix (default: "blobs/sha256")
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	ForcePathStyle  bool
}

// S3BlobBackend implements zero-dependency AWS SigV4 signed PUT/GET against any S3-compatible bucket.
type S3BlobBackend struct {
	cfg    S3Config
	client *http.Client
}

func NewS3BlobBackend(cfg S3Config) (*S3BlobBackend, error) {
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("s3 bucket is required when blob backend is s3")
	}
	if strings.TrimSpace(cfg.Region) == "" {
		cfg.Region = "us-east-1"
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return nil, fmt.Errorf("s3 access key and secret key are required")
	}
	cfg.Prefix = strings.Trim(cfg.Prefix, "/")
	if cfg.Prefix == "" {
		cfg.Prefix = "blobs/sha256"
	}
	if cfg.Endpoint != "" && !strings.HasPrefix(cfg.Endpoint, "http://") && !strings.HasPrefix(cfg.Endpoint, "https://") {
		cfg.Endpoint = "https://" + cfg.Endpoint
	}
	return &S3BlobBackend{
		cfg:    cfg,
		client: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func (s *S3BlobBackend) Kind() string { return "s3" }

func (s *S3BlobBackend) objectKey(hash string) (string, error) {
	if err := validateSHA256(hash); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%s/%s", s.cfg.Prefix, hash[0:2], hash[2:4], hash), nil
}

func (s *S3BlobBackend) objectURL(key string) (*url.URL, error) {
	if s.cfg.Endpoint != "" {
		base, err := url.Parse(strings.TrimRight(s.cfg.Endpoint, "/"))
		if err != nil {
			return nil, err
		}
		if s.cfg.ForcePathStyle || !strings.Contains(base.Host, ".") || strings.Contains(base.Host, "localhost") || strings.Contains(base.Host, ":") {
			base.Path = "/" + s.cfg.Bucket + "/" + key
		} else {
			base.Host = s.cfg.Bucket + "." + base.Host
			base.Path = "/" + key
		}
		return base, nil
	}
	if s.cfg.ForcePathStyle {
		return url.Parse(fmt.Sprintf("https://s3.%s.amazonaws.com/%s/%s", s.cfg.Region, s.cfg.Bucket, key))
	}
	return url.Parse(fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s", s.cfg.Bucket, s.cfg.Region, key))
}

func (s *S3BlobBackend) Put(ctx context.Context, hash string, data []byte, contentType string) (string, error) {
	key, err := s.objectKey(hash)
	if err != nil {
		return "", err
	}
	u, err := s.objectURL(key)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	s.signV4(req, data)

	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("s3 put %s: %w", key, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("s3 put failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return fmt.Sprintf("s3://%s/%s", s.cfg.Bucket, key), nil
}

func (s *S3BlobBackend) Get(ctx context.Context, hash string) ([]byte, error) {
	key, err := s.objectKey(hash)
	if err != nil {
		return nil, err
	}
	u, err := s.objectURL(key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	s.signV4(req, nil)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("s3 get %s: %w", key, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("s3 get failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return io.ReadAll(resp.Body)
}

// MaterializePath downloads an S3 object to a short-lived temp file for local extractors (ffmpeg/pdftotext/etc.).
func (s *S3BlobBackend) MaterializePath(ctx context.Context, hash string) (string, func(), error) {
	data, err := s.Get(ctx, hash)
	if err != nil {
		return "", func() {}, err
	}
	f, err := os.CreateTemp("", "recall-s3-blob-*")
	if err != nil {
		return "", func() {}, err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", func() {}, err
	}
	_ = f.Close()
	return name, func() { _ = os.Remove(name) }, nil
}

// signV4 signs an HTTP request using AWS Signature Version 4.
func (s *S3BlobBackend) signV4(req *http.Request, payload []byte) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	sum := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(sum[:])

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if s.cfg.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", s.cfg.SessionToken)
	}

	headersMap := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if ct := req.Header.Get("Content-Type"); ct != "" {
		headersMap["content-type"] = ct
	}
	if s.cfg.SessionToken != "" {
		headersMap["x-amz-security-token"] = s.cfg.SessionToken
	}

	keys := make([]string, 0, len(headersMap))
	for k := range headersMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonHeaders strings.Builder
	for _, k := range keys {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(strings.TrimSpace(headersMap[k]))
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonicalReq := strings.Join([]string{
		req.Method,
		req.URL.EscapedPath(),
		req.URL.RawQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	crSum := sha256.Sum256([]byte(canonicalReq))
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, s.cfg.Region)
	stringToSign := fmt.Sprintf("AWS4-HMAC-SHA256\n%s\n%s\n%s", amzDate, scope, hex.EncodeToString(crSum[:]))

	kDate := hmacSHA256([]byte("AWS4"+s.cfg.SecretAccessKey), dateStamp)
	kRegion := hmacSHA256(kDate, s.cfg.Region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.cfg.AccessKeyID, scope, signedHeaders, signature)
	req.Header.Set("Authorization", auth)
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(data))
	return h.Sum(nil)
}

func validateSHA256(hash string) error {
	if len(hash) != 64 {
		return fmt.Errorf("invalid sha256 hash")
	}
	for _, c := range hash {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return fmt.Errorf("invalid sha256 hex char")
		}
	}
	return nil
}
