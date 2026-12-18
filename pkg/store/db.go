package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

// Store manages sentinel's local SQLite graph/FTS5/vector database and content-addressed blob store
// (supporting both local filesystem/SSD and S3-compatible object storage).
type Store struct {
	db          *sql.DB
	dataDir     string
	blobsDir    string
	blobBackend BlobBackend
	embedder    Embedder
	mu          sync.RWMutex
}

// Options configures sentinel local storage. Databases and blobs can live anywhere on disk
// (e.g., /data/db + /data/blobs in Docker, an external SSD on sentinel, ~/Library/Application Support/Grexie Recall on macOS,
// or ~/.grexie-recall on Linux), and blobs can optionally be stored on S3.
type Options struct {
	DataDir     string
	DBPath      string // directory (e.g. /data/db -> /data/db/recall.db) OR explicit .db file path
	BlobsDir    string // local blobs directory (e.g. /data/blobs)
	BlobBackend string // "local" (default) | "s3"
	S3          S3Config
	Embedder    Embedder
}

// Open initializes the local SQLite database (with FTS5 & WAL) and blob backend (local or S3).
func Open(opts Options) (*Store, error) {
	if opts.DataDir == "" {
		return nil, fmt.Errorf("data_dir is required")
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	blobsDir := opts.BlobsDir
	if blobsDir == "" {
		blobsDir = filepath.Join(opts.DataDir, "blobs")
	}

	var backend BlobBackend
	var err error
	if strings.EqualFold(opts.BlobBackend, "s3") {
		backend, err = NewS3BlobBackend(opts.S3)
		if err != nil {
			return nil, fmt.Errorf("init s3 blob backend: %w", err)
		}
	} else {
		backend, err = NewLocalBlobBackend(blobsDir)
		if err != nil {
			return nil, err
		}
	}

	dbPath := opts.DBPath
	if dbPath == "" {
		dbPath = filepath.Join(opts.DataDir, "recall.db")
	} else {
		// If DBPath has no file extension (e.g. /data/db) or is an existing directory, treat as directory containing recall.db.
		lower := strings.ToLower(dbPath)
		if info, statErr := os.Stat(dbPath); (statErr == nil && info.IsDir()) ||
			(!strings.HasSuffix(lower, ".db") && !strings.HasSuffix(lower, ".sqlite") && !strings.HasSuffix(lower, ".sqlite3")) {
			dbPath = filepath.Join(dbPath, "recall.db")
		}
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create db parent dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	embedder := opts.Embedder
	if embedder == nil {
		embedder = NewLocalHashEmbedder(256)
	}

	s := &Store{
		db:          db,
		dataDir:     opts.DataDir,
		blobsDir:    blobsDir,
		blobBackend: backend,
		embedder:    embedder,
	}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

func (s *Store) BlobBackendKind() string {
	return s.blobBackend.Kind()
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) BlobsDir() string {
	return s.blobsDir
}

func (s *Store) migrate() error {
	schema := `
-- Content-addressed binary store metadata (Codex Section 8)
CREATE TABLE IF NOT EXISTS blobs (
    hash TEXT PRIMARY KEY,          -- SHA-256
    filename TEXT NOT NULL DEFAULT '',
    mime_type TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    local_path TEXT NOT NULL,
    namespace TEXT NOT NULL,
    trust_level TEXT NOT NULL,
    created_at INTEGER NOT NULL
);

-- Graph nodes (memories, entities, documents, sheets, media, etc.)
CREATE TABLE IF NOT EXISTS nodes (
    id TEXT PRIMARY KEY,
    namespace TEXT NOT NULL,
    kind TEXT NOT NULL,             -- memory | entity | document | media
    title TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL DEFAULT '',
    blob_hash TEXT REFERENCES blobs(hash),
    anchor_json TEXT,               -- {line_start, line_end, page, slide, sheet_range, t_start_ms, t_end_ms, keyframe_id, bbox}
    trust_level TEXT NOT NULL,
    source TEXT NOT NULL DEFAULT '',
    valid_from INTEGER NOT NULL,
    valid_to INTEGER,               -- NULL = currently active
    superseded_by TEXT REFERENCES nodes(id),
    review_status TEXT NOT NULL DEFAULT 'approved', -- approved | pending | rejected
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_nodes_ns_kind ON nodes(namespace, kind);
CREATE INDEX IF NOT EXISTS idx_nodes_valid ON nodes(valid_from, valid_to);
CREATE INDEX IF NOT EXISTS idx_nodes_blob ON nodes(blob_hash);
CREATE INDEX IF NOT EXISTS idx_nodes_review ON nodes(review_status);

-- Temporal graph edges
CREATE TABLE IF NOT EXISTS edges (
    id TEXT PRIMARY KEY,
    namespace TEXT NOT NULL,
    from_node TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    to_node TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    relation TEXT NOT NULL,
    weight REAL NOT NULL DEFAULT 1.0,
    valid_from INTEGER NOT NULL,
    valid_to INTEGER,
    review_status TEXT NOT NULL DEFAULT 'approved',
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_edges_from ON edges(from_node);
CREATE INDEX IF NOT EXISTS idx_edges_to ON edges(to_node);
CREATE INDEX IF NOT EXISTS idx_edges_ns_valid ON edges(namespace, valid_from, valid_to);
CREATE INDEX IF NOT EXISTS idx_edges_review ON edges(review_status);

-- Full-text search index (BM25 via FTS5)
CREATE VIRTUAL TABLE IF NOT EXISTS nodes_fts USING fts5(
    node_id UNINDEXED,
    namespace UNINDEXED,
    title,
    content
);

-- Embedded vectors for hybrid similarity search
CREATE TABLE IF NOT EXISTS node_vectors (
    node_id TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    dim INTEGER NOT NULL,
    model TEXT NOT NULL,
    vec BLOB NOT NULL,
    updated_at INTEGER NOT NULL
);

-- Async multimodal ingest queue
CREATE TABLE IF NOT EXISTS ingest_jobs (
    id TEXT PRIMARY KEY,
    blob_hash TEXT NOT NULL REFERENCES blobs(hash),
    status TEXT NOT NULL,           -- queued | processing | done | failed
    extractor TEXT NOT NULL,        -- cloud | local
    error TEXT NOT NULL DEFAULT '',
    chunks_created INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ingest_jobs_status ON ingest_jobs(status, created_at);

-- Idempotency keys for remember and ingest mutations (Codex Section 5)
CREATE TABLE IF NOT EXISTS idempotency_keys (
    key TEXT PRIMARY KEY,
    kind TEXT NOT NULL,             -- remember | ingest | link
    result_id TEXT NOT NULL,
    created_at INTEGER NOT NULL
);

-- Per-domain security/moderation policies & metadata (strictly isolated memory domains)
CREATE TABLE IF NOT EXISTS namespace_policies (
    namespace TEXT PRIMARY KEY,
    display_name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    color TEXT NOT NULL DEFAULT '#007AFF',
    policy TEXT NOT NULL DEFAULT 'open', -- open | read_only | write_requires_review
    created_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL
);

INSERT OR IGNORE INTO namespace_policies(namespace, display_name, description, color, policy, created_at, updated_at)
VALUES ('personal', 'Personal', 'Private notes, ideas, and everyday memory', '#007AFF', 'open', strftime('%s','now'), strftime('%s','now'));
INSERT OR IGNORE INTO namespace_policies(namespace, display_name, description, color, policy, created_at, updated_at)
VALUES ('work', 'Work', 'Projects, architecture decisions, and engineering notes', '#5856D6', 'open', strftime('%s','now'), strftime('%s','now'));
`
	_, err := s.db.Exec(schema)
	return err
}
