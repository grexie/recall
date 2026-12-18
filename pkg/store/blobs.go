package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/grexie/recall/pkg/protocol"
)

// PutBlob writes binary content into the content-addressed store (local disk/SSD or S3)
// and records its metadata in SQLite. Identical content is deduplicated automatically.
func (s *Store) PutBlob(data []byte, filename, mimeType, namespace, trustLevel string) (protocol.Blob, bool, error) {
	if namespace == "" {
		namespace = "personal"
	}
	if trustLevel == "" {
		trustLevel = protocol.TrustBlobOCR
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	s.mu.RLock()
	existing, err := s.getBlobLocked(hash)
	s.mu.RUnlock()
	if err == nil {
		return existing, true, nil
	}

	// Write object to local or S3 backend outside the SQLite lock so S3 network I/O never blocks readers.
	location, err := s.blobBackend.Put(context.Background(), hash, data, mimeType)
	if err != nil {
		return protocol.Blob{}, false, fmt.Errorf("store blob (%s): %w", s.blobBackend.Kind(), err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, err := s.getBlobLocked(hash); err == nil {
		return existing, true, nil
	}

	now := time.Now().Unix()
	_, err = s.db.Exec(
		`INSERT INTO blobs(hash, filename, mime_type, size_bytes, local_path, namespace, trust_level, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		hash, filename, mimeType, int64(len(data)), location, namespace, trustLevel, now,
	)
	if err != nil {
		return protocol.Blob{}, false, fmt.Errorf("insert blob metadata: %w", err)
	}

	_, _ = s.db.Exec(`INSERT OR IGNORE INTO namespace_policies(namespace, policy, updated_at) VALUES(?, ?, ?)`,
		namespace, protocol.PolicyOpen, now)

	return protocol.Blob{
		Hash:       hash,
		Filename:   filename,
		MimeType:   mimeType,
		SizeBytes:  int64(len(data)),
		LocalPath:  location,
		Namespace:  namespace,
		TrustLevel: trustLevel,
		CreatedAt:  now,
	}, false, nil
}

func (s *Store) getBlobLocked(hash string) (protocol.Blob, error) {
	var b protocol.Blob
	err := s.db.QueryRow(
		`SELECT hash, filename, mime_type, size_bytes, local_path, namespace, trust_level, created_at
		 FROM blobs WHERE hash = ?`, hash,
	).Scan(&b.Hash, &b.Filename, &b.MimeType, &b.SizeBytes, &b.LocalPath, &b.Namespace, &b.TrustLevel, &b.CreatedAt)
	if err != nil {
		return protocol.Blob{}, err
	}
	return b, nil
}

// GetBlob retrieves blob metadata by SHA-256 hash.
func (s *Store) GetBlob(hash string) (protocol.Blob, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getBlobLocked(hash)
}

// MaterializeBlobFile returns a readable local file path for a blob (direct on local disk, or a temp copy when stored in S3).
func (s *Store) MaterializeBlobFile(ctx context.Context, hash string) (string, func(), error) {
	return s.blobBackend.MaterializePath(ctx, hash)
}

// ReadBlobBytes reads the raw bytes of a stored blob from local disk or S3.
func (s *Store) ReadBlobBytes(hash string) (protocol.Blob, []byte, error) {
	b, err := s.GetBlob(hash)
	if err != nil {
		return protocol.Blob{}, nil, err
	}
	raw, err := s.blobBackend.Get(context.Background(), hash)
	if err != nil {
		return protocol.Blob{}, nil, fmt.Errorf("read blob (%s): %w", s.blobBackend.Kind(), err)
	}
	return b, raw, nil
}

// EnqueueIngestJob records a new async multimodal ingest job in SQLite.
func (s *Store) EnqueueIngestJob(id, blobHash, extractor string) (protocol.IngestJob, error) {
	if extractor == "" {
		extractor = "local"
	}
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO ingest_jobs(id, blob_hash, status, extractor, error, chunks_created, created_at, updated_at)
		 VALUES(?, ?, ?, ?, '', 0, ?, ?)`,
		id, blobHash, protocol.JobQueued, extractor, now, now,
	)
	if err != nil {
		return protocol.IngestJob{}, err
	}
	b, _ := s.getBlobLocked(blobHash)
	return protocol.IngestJob{
		ID:        id,
		BlobHash:  blobHash,
		Filename:  b.Filename,
		MimeType:  b.MimeType,
		Namespace: b.Namespace,
		Status:    protocol.JobQueued,
		Extractor: extractor,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// ClaimNextIngestJob atomically marks the oldest queued ingest job as processing.
func (s *Store) ClaimNextIngestJob() (*protocol.IngestJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var job protocol.IngestJob
	err := s.db.QueryRow(`
		SELECT j.id, j.blob_hash, b.filename, b.mime_type, b.namespace, j.status, j.extractor, j.error, j.chunks_created, j.created_at, j.updated_at
		FROM ingest_jobs j
		JOIN blobs b ON b.hash = j.blob_hash
		WHERE j.status = 'queued'
		ORDER BY j.created_at ASC
		LIMIT 1
	`).Scan(&job.ID, &job.BlobHash, &job.Filename, &job.MimeType, &job.Namespace, &job.Status, &job.Extractor, &job.Error, &job.ChunksCreated, &job.CreatedAt, &job.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	_, err = s.db.Exec(`UPDATE ingest_jobs SET status = 'processing', updated_at = ? WHERE id = ?`, now, job.ID)
	if err != nil {
		return nil, err
	}
	job.Status = protocol.JobProcessing
	job.UpdatedAt = now
	return &job, nil
}

// CompleteIngestJob updates an ingest job to done or failed.
func (s *Store) CompleteIngestJob(jobID string, chunks int, jobErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	status := protocol.JobDone
	errMsg := ""
	if jobErr != nil {
		status = protocol.JobFailed
		errMsg = jobErr.Error()
	}
	_, err := s.db.Exec(
		`UPDATE ingest_jobs SET status = ?, error = ?, chunks_created = ?, updated_at = ? WHERE id = ?`,
		status, errMsg, chunks, now, jobID,
	)
	return err
}

// ListIngestJobs returns recent ingest jobs, optionally filtered by namespace.
func (s *Store) ListIngestJobs(namespace string, limit int) ([]protocol.IngestJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var (
		rows *sql.Rows
		err  error
	)
	if namespace != "" {
		rows, err = s.db.Query(`
			SELECT j.id, j.blob_hash, b.filename, b.mime_type, b.namespace, j.status, j.extractor, j.error, j.chunks_created, j.created_at, j.updated_at
			FROM ingest_jobs j
			JOIN blobs b ON b.hash = j.blob_hash
			WHERE b.namespace = ?
			ORDER BY j.created_at DESC
			LIMIT ?
		`, namespace, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT j.id, j.blob_hash, b.filename, b.mime_type, b.namespace, j.status, j.extractor, j.error, j.chunks_created, j.created_at, j.updated_at
			FROM ingest_jobs j
			JOIN blobs b ON b.hash = j.blob_hash
			ORDER BY j.created_at DESC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	jobs := make([]protocol.IngestJob, 0)
	for rows.Next() {
		var j protocol.IngestJob
		if err := rows.Scan(&j.ID, &j.BlobHash, &j.Filename, &j.MimeType, &j.Namespace, &j.Status, &j.Extractor, &j.Error, &j.ChunksCreated, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}
