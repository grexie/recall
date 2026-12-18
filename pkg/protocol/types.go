package protocol

// Trust levels for prompt-injection defense and provenance tracking.
const (
	TrustUserVerified  = "user_verified"
	TrustAgentInferred = "agent_inferred"
	TrustWebScrape     = "web_scrape"
	TrustBlobOCR       = "blob_ocr"
)

// Graph node kinds.
const (
	KindMemory   = "memory"
	KindEntity   = "entity"
	KindDocument = "document"
	KindMedia    = "media"
)

// Namespace write policies.
const (
	PolicyOpen                = "open"
	PolicyReadOnly            = "read_only"
	PolicyWriteRequiresReview = "write_requires_review"
)

// Review statuses for moderated writes.
const (
	ReviewApproved = "approved"
	ReviewPending  = "pending"
	ReviewRejected = "rejected"
)

// Ingest job states.
const (
	JobQueued     = "queued"
	JobProcessing = "processing"
	JobDone       = "done"
	JobFailed     = "failed"
)

// Anchor points back to an exact location within a raw multimodal blob.
type Anchor struct {
	LineStart  *int      `json:"line_start,omitempty"`
	LineEnd    *int      `json:"line_end,omitempty"`
	Page       *int      `json:"page,omitempty"`
	Slide      *int      `json:"slide,omitempty"`
	SheetRange string    `json:"sheet_range,omitempty"`
	TStartMs   *int64    `json:"t_start_ms,omitempty"`
	TEndMs     *int64    `json:"t_end_ms,omitempty"`
	KeyframeID string    `json:"keyframe_id,omitempty"`
	BBox       []float64 `json:"bbox,omitempty"`
}

// Blob holds metadata for a content-addressed binary file on sentinel.
type Blob struct {
	Hash       string `json:"hash"`
	Filename   string `json:"filename,omitempty"`
	MimeType   string `json:"mime_type"`
	SizeBytes  int64  `json:"size_bytes"`
	LocalPath  string `json:"local_path,omitempty"`
	Namespace  string `json:"namespace"`
	TrustLevel string `json:"trust_level"`
	CreatedAt  int64  `json:"created_at"`
}

// Node represents a memory, entity, document, or media chunk in the temporal graph.
type Node struct {
	ID           string  `json:"id"`
	Namespace    string  `json:"namespace"`
	Kind         string  `json:"kind"`
	Title        string  `json:"title"`
	Content      string  `json:"content"`
	BlobHash     string  `json:"blob_hash,omitempty"`
	Anchor       *Anchor `json:"anchor,omitempty"`
	TrustLevel   string  `json:"trust_level"`
	Source       string  `json:"source,omitempty"`
	ValidFrom    int64   `json:"valid_from"`
	ValidTo      *int64  `json:"valid_to,omitempty"`
	SupersededBy string  `json:"superseded_by,omitempty"`
	ReviewStatus string  `json:"review_status"`
	CreatedAt    int64   `json:"created_at"`
}

// Edge represents a directed temporal relationship between two nodes.
type Edge struct {
	ID           string  `json:"id"`
	Namespace    string  `json:"namespace"`
	FromNode     string  `json:"from_node"`
	ToNode       string  `json:"to_node"`
	Relation     string  `json:"relation"`
	Weight       float64 `json:"weight"`
	ValidFrom    int64   `json:"valid_from"`
	ValidTo      *int64  `json:"valid_to,omitempty"`
	ReviewStatus string  `json:"review_status"`
	CreatedAt    int64   `json:"created_at"`
}

// IngestJob tracks asynchronous multimodal extraction on sentinel.
type IngestJob struct {
	ID            string `json:"id"`
	BlobHash      string `json:"blob_hash"`
	Filename      string `json:"filename,omitempty"`
	MimeType      string `json:"mime_type,omitempty"`
	Namespace     string `json:"namespace,omitempty"`
	Status        string `json:"status"`
	Extractor     string `json:"extractor"`
	Error         string `json:"error,omitempty"`
	ChunksCreated int    `json:"chunks_created"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// DomainConfig represents an isolated memory domain (e.g., personal, work, research).
type DomainConfig struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
	Policy      string `json:"policy"`
	NodeCount   int    `json:"node_count,omitempty"`
	EdgeCount   int    `json:"edge_count,omitempty"`
	BlobCount   int    `json:"blob_count,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// CreateDomainRequest creates a new strictly isolated domain on sentinel.
type CreateDomainRequest struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
	Policy      string `json:"policy,omitempty"`
}

type ListDomainsResponse struct {
	Domains []DomainConfig `json:"domains"`
}

// NamespacePolicyConfig configures prompt-injection/moderation rules per domain/namespace.
type NamespacePolicyConfig struct {
	Namespace   string `json:"namespace"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
	Policy      string `json:"policy"`
	NodeCount   int    `json:"node_count,omitempty"`
	UpdatedAt   int64  `json:"updated_at"`
}

// RememberRequest stores a memory/fact and extracts entity links.
type RememberRequest struct {
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	Text           string   `json:"text"`
	Title          string   `json:"title,omitempty"`
	Kind           string   `json:"kind,omitempty"`
	Namespace      string   `json:"namespace"`
	Entities       []string `json:"entities,omitempty"`
	ValidFrom      *int64   `json:"valid_from,omitempty"`
	SupersedesID   string   `json:"supersedes_id,omitempty"`
	Source         string   `json:"source,omitempty"`
	TrustLevel     string   `json:"trust_level,omitempty"`
	AgentScoped    bool     `json:"agent_scoped,omitempty"`
}

type RememberResponse struct {
	Node          Node   `json:"node"`
	EntityNodes   []Node `json:"entity_nodes,omitempty"`
	Edges         []Edge `json:"edges,omitempty"`
	Deduplicated  bool   `json:"deduplicated,omitempty"`
	PendingReview bool   `json:"pending_review,omitempty"`
}

// RecallRequest runs hybrid search (BM25 + vector + 1-2 hop graph expansion).
type RecallRequest struct {
	Query          string `json:"query"`
	Namespace      string `json:"namespace,omitempty"`
	MaxTokens      int    `json:"max_tokens,omitempty"`
	IncludeHistory bool   `json:"include_history,omitempty"`
	AtTime         *int64 `json:"at_time,omitempty"`
}

// RecallHit represents one ranked node plus scoring provenance.
type RecallHit struct {
	Node        Node     `json:"node"`
	Blob        *Blob    `json:"blob,omitempty"`
	BM25Score   float64  `json:"bm25_score"`
	VectorScore float64  `json:"vector_score"`
	GraphScore  float64  `json:"graph_score"`
	FinalScore  float64  `json:"final_score"`
	HopDepth    int      `json:"hop_depth"`
	HopPath     []string `json:"hop_path,omitempty"`
	TokensUsed  int      `json:"tokens_used"`
}

type RecallResponse struct {
	Query        string      `json:"query"`
	Namespace    string      `json:"namespace,omitempty"`
	Hits         []RecallHit `json:"hits"`
	TotalTokens  int         `json:"total_tokens"`
	BudgetTokens int         `json:"budget_tokens"`
	Truncated    bool        `json:"truncated"`
	DurationMs   int64       `json:"duration_ms"`
}

// SearchDocsRequest searches ingested documents & multimodal anchors.
type SearchDocsRequest struct {
	Query      string   `json:"query"`
	MediaTypes []string `json:"media_types,omitempty"`
	Namespace  string   `json:"namespace,omitempty"`
	MaxTokens  int      `json:"max_tokens,omitempty"`
}

type SearchDocsResponse struct {
	Query        string      `json:"query"`
	Hits         []RecallHit `json:"hits"`
	TotalTokens  int         `json:"total_tokens"`
	BudgetTokens int         `json:"budget_tokens"`
	Truncated    bool        `json:"truncated"`
	DurationMs   int64       `json:"duration_ms"`
}

// LinkRequest creates or supersedes a directed graph edge.
type LinkRequest struct {
	IdempotencyKey   string  `json:"idempotency_key,omitempty"`
	Namespace        string  `json:"namespace,omitempty"`
	FromID           string  `json:"from_id"`
	Relation         string  `json:"relation"`
	ToID             string  `json:"to_id"`
	Weight           float64 `json:"weight,omitempty"`
	ValidFrom        *int64  `json:"valid_from,omitempty"`
	SupersedesEdgeID string  `json:"supersedes_edge_id,omitempty"`
	AgentScoped      bool    `json:"agent_scoped,omitempty"`
}

type LinkResponse struct {
	Edge          Edge `json:"edge"`
	PendingReview bool `json:"pending_review,omitempty"`
}

// ForgetRequest soft-deletes/invalidates (or optionally hard-deletes) a node or edge.
type ForgetRequest struct {
	ID         string `json:"id"`
	Namespace  string `json:"namespace,omitempty"`
	Reason     string `json:"reason,omitempty"`
	HardDelete bool   `json:"hard_delete,omitempty"`
}

type ForgetResponse struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // "node" or "edge"
	HardDelete bool   `json:"hard_delete"`
	ValidTo    int64  `json:"valid_to"`
}

// GetArtifactRequest fetches a blob or anchored slice progressively.
type GetArtifactRequest struct {
	BlobID   string  `json:"blob_id"`
	Anchor   *Anchor `json:"anchor,omitempty"`
	MaxBytes int     `json:"max_bytes,omitempty"`
	Raw      bool    `json:"raw,omitempty"`
}

type GetArtifactResponse struct {
	Blob       Blob    `json:"blob"`
	Anchor     *Anchor `json:"anchor,omitempty"`
	MimeType   string  `json:"mime_type"`
	SliceText  string  `json:"slice_text,omitempty"`
	DataBase64 string  `json:"data_base64,omitempty"`
	Truncated  bool    `json:"truncated"`
	TotalBytes int64   `json:"total_bytes"`
}

// GraphSnapshotRequest powers the Interactive Graph Explorer with temporal time-travel.
type GraphSnapshotRequest struct {
	Namespace         string   `json:"namespace,omitempty"`
	Kinds             []string `json:"kinds,omitempty"`
	TrustLevels       []string `json:"trust_levels,omitempty"`
	AtTime            *int64   `json:"at_time,omitempty"`
	IncludeSuperseded bool     `json:"include_superseded,omitempty"`
	Limit             int      `json:"limit,omitempty"`
}

type GraphSnapshotResponse struct {
	Nodes      []Node                  `json:"nodes"`
	Edges      []Edge                  `json:"edges"`
	Blobs      map[string]Blob         `json:"blobs,omitempty"`
	Namespaces []NamespacePolicyConfig `json:"namespaces"`
	MinTime    int64                   `json:"min_time"`
	MaxTime    int64                   `json:"max_time"`
}

// UpdateNodeRequest modifies a node inline from Web Memory Studio.
type UpdateNodeRequest struct {
	ID         string  `json:"id"`
	Title      *string `json:"title,omitempty"`
	Content    *string `json:"content,omitempty"`
	Kind       *string `json:"kind,omitempty"`
	Namespace  *string `json:"namespace,omitempty"`
	TrustLevel *string `json:"trust_level,omitempty"`
	Source     *string `json:"source,omitempty"`
}

// SupersedeNodeRequest marks old_id superseded_by new_id (creating a superseded_by relation).
type SupersedeNodeRequest struct {
	OldID string `json:"old_id"`
	NewID string `json:"new_id"`
}

// MergeNodesRequest merges source_id into target_id, rewiring edges and superseding source_id.
type MergeNodesRequest struct {
	SourceID string `json:"source_id"`
	TargetID string `json:"target_id"`
}

// ReviewQueueResponse returns pending nodes and edges for moderation.
type ReviewQueueResponse struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

type ReviewDecisionRequest struct {
	ItemType string `json:"item_type"` // "node" | "edge"
	ID       string `json:"id"`
	Approve  bool   `json:"approve"`
	Reason   string `json:"reason,omitempty"`
}

// IngestUploadRequest accepts binary content for content-addressed blob storage + async ingest.
type IngestUploadRequest struct {
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	Filename       string `json:"filename"`
	MimeType       string `json:"mime_type"`
	Namespace      string `json:"namespace"`
	TrustLevel     string `json:"trust_level,omitempty"`
	Extractor      string `json:"extractor,omitempty"`
	DataBase64     string `json:"data_base64"`
}

type IngestUploadResponse struct {
	BlobID       string `json:"blob_id"`
	JobID        string `json:"job_id"`
	Status       string `json:"status"`
	Deduplicated bool   `json:"deduplicated"`
}

type ListIngestJobsRequest struct {
	Namespace string `json:"namespace,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

type ListIngestJobsResponse struct {
	Jobs []IngestJob `json:"jobs"`
}

type SetNamespacePolicyRequest struct {
	Namespace string `json:"namespace"`
	Policy    string `json:"policy"`
}

// SentinelStatsResponse summarizes local node storage & worker state.
type SentinelStatsResponse struct {
	NodeID         string                  `json:"node_id"`
	NodeName       string                  `json:"node_name"`
	Version        string                  `json:"version"`
	UptimeSec      int64                   `json:"uptime_sec"`
	NodeCount      int                     `json:"node_count"`
	EdgeCount      int                     `json:"edge_count"`
	BlobCount      int                     `json:"blob_count"`
	BlobBytes      int64                   `json:"blob_bytes"`
	PendingReviews int                     `json:"pending_reviews"`
	QueuedJobs     int                     `json:"queued_jobs"`
	Namespaces     []NamespacePolicyConfig `json:"namespaces"`
	WatchedDirs    []string                `json:"watched_dirs"`
	ExtractorMode  string                  `json:"extractor_mode"`
}
