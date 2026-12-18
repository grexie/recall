package sentinel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/grexie/recall/pkg/ingest"
	"github.com/grexie/recall/pkg/mcp"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/store"
	"github.com/grexie/recall/web"
)

const Version = "1.0.0"

// Config configures a running sentinel node.
type Config struct {
	DataDir         string
	DBPath          string // optional custom SQLite DB path or directory anywhere on disk (e.g. /data/db)
	BlobsDir        string // optional custom blob store path anywhere on disk (e.g. /data/blobs)
	BlobBackend     string // "local" (default) | "s3"
	S3              store.S3Config
	NodeName        string
	RelayEndpoints  []string
	Connections     int
	LocalMCPAddr    string
	SocketPath      string // user-owned 0600 Unix domain socket path (e.g. ~/.grexie-recall/recalld.sock)
	WatchDirs       []string
	WatchNamespace  string
	ExtractorConfig ingest.ExtractorConfig
	OpenAIEmbedKey  string
	SeedDemo        bool
}

// Node ties together storage, async ingest, directory watcher, local MCP, and redundant relay tunnels.
type Node struct {
	cfg      Config
	store    *store.Store
	worker   *ingest.Worker
	watcher  *ingest.Watcher
	identity *Identity
	handler  *RPCHandler
	tunnel   *TunnelManager
	mcpSrv   *mcp.Server
}

func NewNode(cfg Config) (*Node, error) {
	id, err := LoadOrCreateIdentity(cfg.DataDir, cfg.NodeName)
	if err != nil {
		return nil, err
	}

	var embedder store.Embedder
	if cfg.OpenAIEmbedKey != "" {
		embedder = store.NewOpenAIEmbedder(cfg.OpenAIEmbedKey, cfg.ExtractorConfig.OpenAIBaseURL, "")
	}
	st, err := store.Open(store.Options{
		DataDir:     cfg.DataDir,
		DBPath:      cfg.DBPath,
		BlobsDir:    cfg.BlobsDir,
		BlobBackend: cfg.BlobBackend,
		S3:          cfg.S3,
		Embedder:    embedder,
	})
	if err != nil {
		return nil, err
	}

	engine := ingest.NewEngine(cfg.ExtractorConfig)
	worker := ingest.NewWorker(st, engine)

	watcher, err := ingest.NewWatcher(st, worker, cfg.WatchDirs, cfg.WatchNamespace)
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	endpoints := cfg.RelayEndpoints
	if len(endpoints) == 0 && id.RelayURL != "" {
		endpoints = []string{id.RelayURL}
	}

	handler := NewRPCHandler(st, worker, id, Version, watcher.Dirs())
	tunnel := NewTunnelManager(endpoints, cfg.Connections, id, handler, Version)

	n := &Node{
		cfg:      cfg,
		store:    st,
		worker:   worker,
		watcher:  watcher,
		identity: id,
		handler:  handler,
		tunnel:   tunnel,
		mcpSrv:   mcp.NewServer("grexie-recall-sentinel", Version),
	}

	if cfg.SeedDemo {
		n.seedDemoIfEmpty(context.Background())
	}

	return n, nil
}

func (n *Node) Identity() *Identity     { return n.identity }
func (n *Node) Store() *store.Store     { return n.store }
func (n *Node) Worker() *ingest.Worker  { return n.worker }
func (n *Node) Handler() *RPCHandler    { return n.handler }
func (n *Node) MCPServer() *mcp.Server  { return n.mcpSrv }
func (n *Node) Close() error            { return n.store.Close() }

// Run starts background ingest worker, directory watcher, local Unix socket / HTTP MCP server, and redundant outbound WebSocket tunnels.
func (n *Node) Run(ctx context.Context) error {
	go n.worker.Run(ctx)

	if len(n.watcher.Dirs()) > 0 {
		go func() {
			if err := n.watcher.Run(ctx); err != nil {
				log.Printf("[watcher] exited: %v", err)
			}
		}()
	}

	var localMux http.Handler
	if n.cfg.SocketPath != "" || n.cfg.LocalMCPAddr != "" {
		localMux = n.buildLocalMux()
	}

	var unixSrv *http.Server
	var unixCleanup func()
	if n.cfg.SocketPath != "" {
		ln, cleanup, err := listenSecureUnixSocket(n.cfg.SocketPath)
		if err != nil {
			return fmt.Errorf("bind unix socket: %w", err)
		}
		unixCleanup = cleanup
		unixSrv = &http.Server{
			Handler:           localMux,
			ReadHeaderTimeout: 10 * time.Second,
		}
		log.Printf("[recalld] Secure user-owned Unix socket ready at %s (mode 0600)", n.cfg.SocketPath)
		go func() {
			if err := unixSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Printf("[recalld] unix socket server error: %v", err)
			}
		}()
	}
	defer func() {
		if unixSrv != nil {
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = unixSrv.Shutdown(shutCtx)
		}
		if unixCleanup != nil {
			unixCleanup()
		}
	}()

	if n.cfg.LocalMCPAddr != "" {
		go n.serveLocalHTTP(ctx, localMux)
	}

	// Run redundant WebSocket tunnels (blocks until ctx done if endpoints exist).
	if len(n.tunnel.endpoints) > 0 {
		n.tunnel.Run(ctx)
		return nil
	}

	<-ctx.Done()
	return nil
}

func (n *Node) buildLocalMux() http.Handler {
	mux := http.NewServeMux()
	staticFS := web.DistFS()

	// Local MCP (Streamable HTTP + SSE) — 100% standalone & free with strict per-domain isolation.
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		n.mcpSrv.ServeStreamableHTTP(w, r, n.handler, mcp.AuthScope{})
	})
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		n.mcpSrv.ServeSSE(w, r, "/message")
	})
	mux.HandleFunc("/message", func(w http.ResponseWriter, r *http.Request) {
		n.mcpSrv.ServeSSEMessage(w, r, n.handler, mcp.AuthScope{})
	})

	// Standalone Local Web Memory Studio API (zero account/relay/billing required!).
	mux.HandleFunc("/api/v1/auth/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"mode":       "standalone",
			"node_id":    n.identity.NodeID,
			"node_name":  n.identity.NodeName,
			"paired":     n.identity.AccountID != "",
			"relay_url":   n.identity.RelayURL,
			"public_url":  "http://" + n.cfg.LocalMCPAddr,
			"socket_path": n.cfg.SocketPath,
			"version":     Version,
		})
	})

	mux.HandleFunc("/api/v1/domains", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			list, err := n.store.ListDomains()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"domains": list})
		case http.MethodPost:
			var req protocol.CreateDomainRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			dom, err := n.store.CreateDomain(req)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"domain": dom})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/v1/studio/rpc", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&req); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid rpc body"})
			return
		}
		res, rpcErr := n.handler.execute(r.Context(), req.Method, req.Params)
		w.Header().Set("Content-Type", "application/json")
		if rpcErr != nil {
			code := rpcErr.Code
			if code < 400 || code > 599 {
				code = http.StatusBadRequest
			}
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": rpcErr.Message})
			return
		}
		_ = json.NewEncoder(w).Encode(res)
	})

	mux.HandleFunc("/api/v1/studio/ingest", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var raw []byte
		var filename, mimeType, ns, extractor, trust string
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(32 << 20); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			file, hdr, err := r.FormFile("file")
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "missing file"})
				return
			}
			defer file.Close()
			raw, _ = io.ReadAll(io.LimitReader(file, 32<<20))
			filename = hdr.Filename
			mimeType = hdr.Header.Get("Content-Type")
			ns = r.FormValue("domain")
			if ns == "" {
				ns = r.FormValue("namespace")
			}
			extractor = r.FormValue("extractor")
			trust = r.FormValue("trust_level")
		} else {
			var req struct {
				protocol.IngestUploadRequest
				Domain string `json:"domain,omitempty"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&req); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid json"})
				return
			}
			var err error
			raw, err = base64.StdEncoding.DecodeString(req.DataBase64)
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid base64"})
				return
			}
			filename = req.Filename
			mimeType = req.MimeType
			ns = req.Domain
			if ns == "" {
				ns = req.Namespace
			}
			extractor = req.Extractor
			trust = req.TrustLevel
		}
		if trust == "" {
			trust = protocol.TrustUserVerified
		}
		res, err := n.worker.EnqueueBytes(raw, filename, mimeType, ns, trust, extractor)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(res)
	})

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		nc, ec, bc, bb, pr, qj, _ := n.store.Stats()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":              true,
			"mode":            "standalone",
			"node_id":         n.identity.NodeID,
			"node_name":       n.identity.NodeName,
			"nodes":           nc,
			"edges":           ec,
			"blobs":           bc,
			"blob_bytes":      bb,
			"pending_reviews": pr,
			"queued_jobs":     qj,
			"socket_path":     n.cfg.SocketPath,
		})
	})

	// Embedded Apple-like Local Web Memory Studio SPA
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if staticFS == nil {
			_, _ = w.Write([]byte("Grexie Recall — run `make build-web` to embed Local Web Memory Studio"))
			return
		}
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		f, err := staticFS.Open(clean)
		if err != nil {
			clean = "index.html"
			f, err = staticFS.Open(clean)
			if err != nil {
				http.NotFound(w, r)
				return
			}
		}
		defer f.Close()
		stat, err := f.Stat()
		if err != nil || stat.IsDir() {
			idx, err := staticFS.Open("index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer idx.Close()
			data, _ := io.ReadAll(idx)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
		if rs, ok := f.(io.ReadSeeker); ok {
			http.ServeContent(w, r, stat.Name(), stat.ModTime(), rs)
			return
		}
		data, _ := fs.ReadFile(staticFS, clean)
		_, _ = w.Write(data)
	})

	return mux
}

func (n *Node) serveLocalHTTP(ctx context.Context, handler http.Handler) {
	srv := &http.Server{
		Addr:              n.cfg.LocalMCPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	log.Printf("[recalld] Local Web Memory Studio & MCP ready at http://%s (free standalone mode; /mcp, /sse, /healthz)", n.cfg.LocalMCPAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Printf("[recalld] local server error: %v", err)
	}
}

func (n *Node) seedDemoIfEmpty(ctx context.Context) {
	nc, _, _, _, _, _, _ := n.store.Stats()
	if nc > 0 {
		return
	}
	log.Printf("[sentinel] seeding initial Recall architecture graph for local exploration")

	now := time.Now().Unix()
	day := int64(86400)
	tOld := now - 21*day
	tMid := now - 10*day
	tRecent := now - 2*day

	_, _ = n.store.CreateDomain(protocol.CreateDomainRequest{
		Name:        "personal",
		DisplayName: "Personal",
		Description: "Private notes, security preferences, and personal knowledge",
		Color:       "#007AFF",
		Policy:      protocol.PolicyOpen,
	})
	_, _ = n.store.CreateDomain(protocol.CreateDomainRequest{
		Name:        "work",
		DisplayName: "Work",
		Description: "Grexie architecture, infrastructure, and engineering decisions",
		Color:       "#5856D6",
		Policy:      protocol.PolicyOpen,
	})
	_, _ = n.store.CreateDomain(protocol.CreateDomainRequest{
		Name:        "agent-intake",
		DisplayName: "Agent Intake",
		Description: "Moderated domain where external agent writes require review",
		Color:       "#FF9500",
		Policy:      protocol.PolicyWriteRequiresReview,
	})

	oldArch, _ := n.store.Remember(ctx, protocol.RememberRequest{
		Title:      "Relay Database Proposal (v0)",
		Text:       "Initial prototype stored node-1 control-plane sessions in a single local SQLite file on the relay host.",
		Namespace:  "work",
		Entities:   []string{"node-1", "Grexie Recall"},
		ValidFrom:  &tOld,
		Source:     "design-journal",
		TrustLevel: protocol.TrustUserVerified,
	})

	newArch, _ := n.store.Remember(ctx, protocol.RememberRequest{
		Title:        "Central Relay + Traefik + MongoDB Control Plane",
		Text:         "The central relay runs on Docker Swarm behind Traefik at recall.grexie.com, persisting zero-PII passkeys, paired Ed25519 keys, domain authorizations, and Stripe entitlements in MongoDB while storing zero memories or blobs.",
		Namespace:    "work",
		Entities:     []string{"Central Relay", "Traefik", "MongoDB", "Docker Swarm", "recall.grexie.com"},
		ValidFrom:    &tRecent,
		SupersedesID: oldArch.Node.ID,
		Source:       "codex-v1",
		TrustLevel:   protocol.TrustUserVerified,
	})

	sentMem, _ := n.store.Remember(ctx, protocol.RememberRequest{
		Title:      "Self-Hosted Single Binary (recalld)",
		Text:       "recalld executes as a single Go binary on your self-hosted hardware with embedded SQLite FTS5, isolated domain graphs, vectors, and content-addressed blobs on disk or S3.",
		Namespace:  "work",
		Entities:   []string{"Self-Hosted Node", "SQLite FTS5", "Grexie Recall"},
		ValidFrom:  &tMid,
		Source:     "codex-v1",
		TrustLevel: protocol.TrustUserVerified,
	})

	tunMem, _ := n.store.Remember(ctx, protocol.RememberRequest{
		Title:      "Redundant yamux WebSocket Tunnels",
		Text:       "Your self-hosted node opens at least two outbound WebSocket connections multiplexed with hashicorp/yamux, 20-second ping/pong heartbeats, and exponential backoff with jitter.",
		Namespace:  "work",
		Entities:   []string{"Self-Hosted Node", "Central Relay", "yamux"},
		ValidFrom:  &tMid,
		Source:     "codex-v1",
		TrustLevel: protocol.TrustUserVerified,
	})

	_, _ = n.store.Link(protocol.LinkRequest{
		Namespace: "work",
		FromID:    sentMem.Node.ID,
		ToID:      newArch.Node.ID,
		Relation:  "tunnels_to",
		Weight:    1.2,
		ValidFrom: &tRecent,
	})
	_, _ = n.store.Link(protocol.LinkRequest{
		Namespace: "work",
		FromID:    tunMem.Node.ID,
		ToID:      sentMem.Node.ID,
		Relation:  "connects",
		Weight:    1.0,
		ValidFrom: &tMid,
	})

	_, _ = n.store.Remember(ctx, protocol.RememberRequest{
		Title:      "Passkey Zero-PII Authentication",
		Text:       "Users authenticate exclusively via Touch ID, Face ID, or hardware security keys via WebAuthn with opaque account UUIDs—no emails or passwords ever stored.",
		Namespace:  "personal",
		Entities:   []string{"WebAuthn", "Touch ID", "Grexie Recall"},
		ValidFrom:  &tRecent,
		Source:     "security-review",
		TrustLevel: protocol.TrustUserVerified,
	})

	_, _ = n.store.Remember(ctx, protocol.RememberRequest{
		Title:      "Preferred Coffee & Desk Setup",
		Text:       "Home studio runs Mac mini sentinel silently under the desk with local whisper.cpp transcription for zero-egress voice memos.",
		Namespace:  "personal",
		Entities:   []string{"Mac mini", "whisper.cpp"},
		ValidFrom:  &tMid,
		Source:     "personal-note",
		TrustLevel: protocol.TrustUserVerified,
	})

	// Seed a pending agent write in the moderated domain so the Review Queue has an immediate live example.
	_, _ = n.store.Remember(ctx, protocol.RememberRequest{
		Title:       "Proposed Webhook Endpoint Note",
		Text:        "An automated research agent inferred that Stripe webhooks should point to https://recall.grexie.com/api/v1/billing/webhook with invoice.payment_failed grace throttling set to 7 days.",
		Namespace:   "agent-intake",
		Entities:    []string{"Stripe", "recall.grexie.com"},
		Source:      "mcp-agent:claude",
		TrustLevel:  protocol.TrustAgentInferred,
		AgentScoped: true,
	})

	// Seed a sample spreadsheet and Markdown doc in the work domain so SearchDocs + Artifact Preview work right away.
	csvSample := []byte("Plan,Scale,Monthly GBP,Max Nodes,Monthly Relay Reqs,Bandwidth GB,Rate Limit / min\nFree (Local),-,0,1,5000,1,60\nPersonal,1x,4,2,100000,20,300\nPlus,1x Pro Base,10,5,400000,80,1200\nPro 5x,5x Plus,39,25,2000000,400,6000\nPro 10x,10x Plus,69,50,4000000,800,12000\nPro 20x,20x Plus,129,100,8000000,1600,24000\nPro 50x,50x Plus,279,250,20000000,4000,60000\n")
	_, _ = n.worker.EnqueueBytes(csvSample, "recall-pricing-tiers.csv", "text/csv", "work", protocol.TrustUserVerified, "local")

	mdSample := []byte("# Grexie Recall Security Runbook\n\n## Zero-Trust Domain Guarantees\n1. Every domain (personal, work, custom subjects) has strictly isolated memory—nodes, edges, vectors, and blobs never mix across domains.\n2. MCP authentication explicitly authorizes one or more domains and requires Passkey verification to create new domains.\n3. Every retrieved memory chunk is delimited inside `<recall_memory_data>` blocks with explicit `trust_level` provenance.\n4. Directories such as `~/.ssh`, `.env`, and `.aws` are strictly excluded from directory watching.\n")
	_, _ = n.worker.EnqueueBytes(mdSample, "security-runbook.md", "text/markdown", "work", protocol.TrustUserVerified, "local")

	n.worker.ProcessOnce(ctx)
	fmt.Printf("[sentinel] seeded demo graph cleanly\n")
}
