package ingest

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/store"
)

// Worker processes asynchronous multimodal ingest_jobs backed by SQLite.
type Worker struct {
	store  *store.Store
	engine *Engine
	wakeCh chan struct{}
}

func NewWorker(st *store.Store, engine *Engine) *Worker {
	return &Worker{
		store:  st,
		engine: engine,
		wakeCh: make(chan struct{}, 16),
	}
}

func (w *Worker) EngineMode() string {
	return w.engine.Mode()
}

// EnqueueBytes stores bytes in the content-addressed store and schedules an async ingest job (returning immediately for HTTP 202).
func (w *Worker) EnqueueBytes(data []byte, filename, mimeType, namespace, trustLevel, extractor string) (protocol.IngestUploadResponse, error) {
	if namespace == "" {
		namespace = "personal"
	}
	if mimeType == "" {
		mimeType = DetectMimeType(filename, data)
	}
	if extractor == "" {
		extractor = w.engine.Mode()
	}

	blob, dedup, err := w.store.PutBlob(data, filename, mimeType, namespace, trustLevel)
	if err != nil {
		return protocol.IngestUploadResponse{}, err
	}
	if dedup {
		// Still report deduplicated without re-queuing duplicate extraction work.
		return protocol.IngestUploadResponse{
			BlobID:       blob.Hash,
			JobID:        "",
			Status:       protocol.JobDone,
			Deduplicated: true,
		}, nil
	}

	jobID := "job_" + uuid.New().String()[:12]
	job, err := w.store.EnqueueIngestJob(jobID, blob.Hash, extractor)
	if err != nil {
		return protocol.IngestUploadResponse{}, err
	}
	w.Notify()

	return protocol.IngestUploadResponse{
		BlobID:       blob.Hash,
		JobID:        job.ID,
		Status:       job.Status,
		Deduplicated: false,
	}, nil
}

// Notify wakes the background worker loop immediately.
func (w *Worker) Notify() {
	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
}

// Run starts the background worker loop until ctx is canceled.
func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	for {
		w.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-w.wakeCh:
		case <-ticker.C:
		}
	}
}

// ProcessOnce drains all currently queued jobs synchronously (handy for tests and CLI ingest).
func (w *Worker) ProcessOnce(ctx context.Context) int {
	return w.drain(ctx)
}

func (w *Worker) drain(ctx context.Context) int {
	processed := 0
	for {
		if ctx.Err() != nil {
			return processed
		}
		job, err := w.store.ClaimNextIngestJob()
		if err != nil {
			log.Printf("[ingest] claim job error: %v", err)
			return processed
		}
		if job == nil {
			return processed
		}
		processed++
		chunks, err := w.executeJob(ctx, *job)
		if err != nil {
			log.Printf("[ingest] job %s failed: %v", job.ID, err)
			_ = w.store.CompleteIngestJob(job.ID, 0, err)
			continue
		}
		_ = w.store.CompleteIngestJob(job.ID, chunks, nil)
	}
}

func (w *Worker) executeJob(ctx context.Context, job protocol.IngestJob) (int, error) {
	blob, err := w.store.GetBlob(job.BlobHash)
	if err != nil {
		return 0, err
	}
	absPath, cleanup, err := w.store.MaterializeBlobFile(ctx, blob.Hash)
	if err != nil {
		return 0, err
	}
	defer cleanup()

	chunks, err := w.engine.Extract(ctx, blob, absPath, job.Extractor)
	if err != nil {
		return 0, err
	}
	if len(chunks) == 0 {
		return 0, fmt.Errorf("extractor yielded zero chunks")
	}

	parentKind := protocol.KindDocument
	if strings.HasPrefix(strings.ToLower(blob.MimeType), "image/") ||
		strings.HasPrefix(strings.ToLower(blob.MimeType), "audio/") ||
		strings.HasPrefix(strings.ToLower(blob.MimeType), "video/") {
		parentKind = protocol.KindMedia
	}

	// Create root document/media asset node in the graph.
	parentNode, err := w.store.InsertIngestedNode(ctx, protocol.Node{
		ID:         "doc_" + blob.Hash[:12],
		Namespace:  blob.Namespace,
		Kind:       parentKind,
		Title:      displayFilename(blob),
		Content:    fmt.Sprintf("Ingested %s (%s, %d bytes, %d anchored segments)", displayFilename(blob), blob.MimeType, blob.SizeBytes, len(chunks)),
		BlobHash:   blob.Hash,
		TrustLevel: blob.TrustLevel,
		Source:     "ingest:" + job.Extractor,
	}, "")
	if err != nil {
		return 0, fmt.Errorf("insert parent asset node: %w", err)
	}

	created := 0
	for _, ch := range chunks {
		_, err := w.store.InsertIngestedNode(ctx, protocol.Node{
			Namespace:  blob.Namespace,
			Kind:       ch.Kind,
			Title:      ch.Title,
			Content:    ch.Content,
			BlobHash:   blob.Hash,
			Anchor:     ch.Anchor,
			TrustLevel: ch.TrustLevel,
			Source:     "ingest:" + job.Extractor,
		}, parentNode.ID)
		if err != nil {
			return created, err
		}
		created++
	}
	return created, nil
}
