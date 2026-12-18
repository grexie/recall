package store_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grexie/recall/pkg/ingest"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/store"
)

func TestStoreTemporalGraphHybridRecallAndReview(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(store.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 1. Remember with idempotency key & entity linking.
	t1 := time.Now().Unix() - 3600
	r1, err := st.Remember(ctx, protocol.RememberRequest{
		IdempotencyKey: "idem-1",
		Title:          "Sentinel Hosting Decision v1",
		Text:           "Sentinel initially runs on a Mac mini M2 using embedded SQLite FTS5.",
		Namespace:      "grexie-ops",
		Entities:       []string{"Sentinel", "Mac mini"},
		ValidFrom:      &t1,
		Source:         "architecture-notes",
	})
	if err != nil {
		t.Fatalf("remember v1: %v", err)
	}
	if len(r1.EntityNodes) != 2 || len(r1.Edges) != 2 {
		t.Fatalf("expected 2 entities and 2 edges, got %d / %d", len(r1.EntityNodes), len(r1.Edges))
	}

	// Duplicate idempotency key must not duplicate node.
	r1Dup, err := st.Remember(ctx, protocol.RememberRequest{
		IdempotencyKey: "idem-1",
		Text:           "duplicate",
		Namespace:      "grexie-ops",
	})
	if err != nil || !r1Dup.Deduplicated || r1Dup.Node.ID != r1.Node.ID {
		t.Fatalf("idempotency failed: dup=%v id=%s err=%v", r1Dup.Deduplicated, r1Dup.Node.ID, err)
	}

	// 2. Supersede v1 with v2 while preserving temporal audit trail.
	t2 := time.Now().Unix() - 1200
	r2, err := st.Remember(ctx, protocol.RememberRequest{
		Title:        "Sentinel Hosting Decision v2",
		Text:         "Sentinel upgraded to Mac mini M4 with dual redundant yamux WebSocket tunnels to recall.grexie.com.",
		Namespace:    "grexie-ops",
		Entities:     []string{"Sentinel", "node-1"},
		ValidFrom:    &t2,
		SupersedesID: r1.Node.ID,
		Source:       "codex-v1",
	})
	if err != nil {
		t.Fatalf("remember v2: %v", err)
	}

	// Time-travel snapshot at t1+60 should show v1 active and NOT v2.
	pastTime := t1 + 60
	pastSnap, err := st.GraphSnapshot(protocol.GraphSnapshotRequest{
		Namespace: "grexie-ops",
		AtTime:    &pastTime,
	})
	if err != nil {
		t.Fatalf("past snapshot: %v", err)
	}
	foundV1, foundV2 := false, false
	for _, n := range pastSnap.Nodes {
		if n.ID == r1.Node.ID {
			foundV1 = true
		}
		if n.ID == r2.Node.ID {
			foundV2 = true
		}
	}
	if !foundV1 || foundV2 {
		t.Fatalf("time-travel failed: foundV1=%v foundV2=%v", foundV1, foundV2)
	}

	// 3. Hybrid Recall (BM25 + vector + graph hops + max_tokens budget).
	rec, err := st.Recall(ctx, protocol.RecallRequest{
		Query:     "yamux WebSocket tunnels recall.grexie.com",
		Namespace: "grexie-ops",
		MaxTokens: 512,
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(rec.Hits) == 0 || rec.Hits[0].Node.ID != r2.Node.ID {
		t.Fatalf("expected v2 top hit, got %+v", rec.Hits)
	}
	if rec.TotalTokens > 512 {
		t.Fatalf("token budget exceeded: %d > 512", rec.TotalTokens)
	}

	// 4. Namespace moderation policy: write_requires_review + approve.
	if _, err := st.SetNamespacePolicy("agent-sandbox", protocol.PolicyWriteRequiresReview); err != nil {
		t.Fatalf("set policy: %v", err)
	}
	pending, err := st.Remember(ctx, protocol.RememberRequest{
		Text:        "Untrusted agent proposed fact about deployment ports.",
		Namespace:   "agent-sandbox",
		AgentScoped: true,
	})
	if err != nil || !pending.PendingReview {
		t.Fatalf("expected pending review, got pending=%v err=%v", pending.PendingReview, err)
	}
	q, err := st.ListReviewQueue()
	if err != nil || len(q.Nodes) != 1 {
		t.Fatalf("expected 1 pending node, got %d err=%v", len(q.Nodes), err)
	}
	if err := st.DecideReview(ctx, protocol.ReviewDecisionRequest{
		ItemType: "node",
		ID:       pending.Node.ID,
		Approve:  true,
	}); err != nil {
		t.Fatalf("approve review: %v", err)
	}

	// 5. Multimodal Ingest (CSV spreadsheet with cell range anchors + deduplication + get_artifact).
	worker := ingest.NewWorker(st, ingest.NewEngine(ingest.ExtractorConfig{DefaultMode: "local"}))
	csvData := []byte("Plan,Price,Nodes,Requests\nFree,0,1,5000\nPersonal,4,2,100000\nPro,12,5,1000000\nTeam,29,15,5000000\n")
	up, err := worker.EnqueueBytes(csvData, "billing.csv", "text/csv", "grexie-ops", protocol.TrustUserVerified, "local")
	if err != nil || up.Deduplicated {
		t.Fatalf("enqueue csv: %+v err=%v", up, err)
	}
	if processed := worker.ProcessOnce(ctx); processed != 1 {
		t.Fatalf("expected 1 processed job, got %d", processed)
	}

	docs, err := st.SearchDocs(ctx, protocol.SearchDocsRequest{
		Query:      "Personal 100000",
		MediaTypes: []string{"spreadsheet"},
		Namespace:  "grexie-ops",
		MaxTokens:  512,
	})
	if err != nil || len(docs.Hits) == 0 {
		t.Fatalf("search_docs csv failed: hits=%d err=%v", len(docs.Hits), err)
	}
	if docs.Hits[0].Node.Anchor == nil || docs.Hits[0].Node.Anchor.SheetRange == "" {
		t.Fatalf("expected sheet_range anchor, got %+v", docs.Hits[0].Node.Anchor)
	}

	art, err := ingest.FetchArtifact(st, protocol.GetArtifactRequest{
		BlobID: up.BlobID,
		Anchor: &protocol.Anchor{SheetRange: "billing!A1:B3"},
	})
	if err != nil || art.SliceText == "" {
		t.Fatalf("get_artifact slice failed: %+v err=%v", art, err)
	}
}

func TestCustomPathsAndS3BlobBackend(t *testing.T) {
	// 1. Verify Docker-style /data/db (directory) + /data/blobs layout.
	root := t.TempDir()
	dbDir := filepath.Join(root, "db")
	blobsDir := filepath.Join(root, "blobs")
	stLocal, err := store.Open(store.Options{
		DataDir:  root,
		DBPath:   dbDir,
		BlobsDir: blobsDir,
	})
	if err != nil {
		t.Fatalf("open custom paths store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dbDir, "recall.db")); err != nil {
		t.Fatalf("expected recall.db inside dbDir: %v", err)
	}
	_ = stLocal.Close()

	// 2. Verify SigV4 S3 blob backend against local mock S3 server.
	var mu sync.Mutex
	objects := map[string][]byte{}
	s3Mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIA_TEST/") {
			http.Error(w, "missing sigv4 auth", http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objects[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(b)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Mock.Close()

	stS3, err := store.Open(store.Options{
		DataDir:     t.TempDir(),
		BlobBackend: "s3",
		S3: store.S3Config{
			Bucket:          "recall-blobs-test",
			Region:          "eu-west-2",
			Endpoint:        s3Mock.URL,
			AccessKeyID:     "AKIA_TEST",
			SecretAccessKey: "SECRET_TEST",
			ForcePathStyle:  true,
		},
	})
	if err != nil {
		t.Fatalf("open s3 store: %v", err)
	}
	defer stS3.Close()

	payload := []byte("# S3 Blob Test\nStored cleanly via SigV4.\n")
	blob, dedup, err := stS3.PutBlob(payload, "s3-note.md", "text/markdown", "work", protocol.TrustUserVerified)
	if err != nil || dedup || !strings.HasPrefix(blob.LocalPath, "s3://recall-blobs-test/") {
		t.Fatalf("s3 PutBlob failed: blob=%+v dedup=%v err=%v", blob, dedup, err)
	}
	_, got, err := stS3.ReadBlobBytes(blob.Hash)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("s3 ReadBlobBytes mismatch: got=%q err=%v", string(got), err)
	}
}
