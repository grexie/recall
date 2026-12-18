package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/grexie/recall/pkg/ingest"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/sentinel"
	"github.com/grexie/recall/pkg/store"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	switch sub {
	case "serve":
		runServe(args)
	case "pair":
		runPair(args)
	case "recover":
		runRecover(args)
	case "mcp":
		runMCPStdio(args)
	case "ingest":
		runIngest(args)
	case "status":
		runStatus(args)
	case "version", "--version", "-v":
		fmt.Printf("recalld %s (Grexie Recall Self-Hosted Node)\n", sentinel.Version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", sub)
		printUsage()
		os.Exit(1)
	}
}

func defaultDataDir() string {
	if env := os.Getenv("RECALL_DATA_DIR"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "./.grexie-recall"
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Grexie Recall")
	}
	return filepath.Join(home, ".grexie-recall")
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Path to Recall data directory (can live anywhere, e.g. external SSD or /data)")
	dbPath := fs.String("db-path", os.Getenv("RECALL_DB_PATH"), "Optional path/dir for recall.db (e.g. /data/db)")
	blobsDir := fs.String("blobs-dir", os.Getenv("RECALL_BLOBS_DIR"), "Optional path for local blobs directory (e.g. /data/blobs)")
	blobBackend := fs.String("blob-backend", envOr("RECALL_BLOB_BACKEND", "local"), "Blob storage backend: local | s3")
	s3Bucket := fs.String("s3-bucket", os.Getenv("RECALL_S3_BUCKET"), "S3 bucket name (when --blob-backend=s3)")
	s3Region := fs.String("s3-region", envOr("RECALL_S3_REGION", envOr("AWS_REGION", "us-east-1")), "S3 region")
	s3Endpoint := fs.String("s3-endpoint", os.Getenv("RECALL_S3_ENDPOINT"), "Optional S3-compatible endpoint (Cloudflare R2, MinIO, B2)")
	s3Prefix := fs.String("s3-prefix", envOr("RECALL_S3_PREFIX", "blobs/sha256"), "Optional S3 key prefix")
	s3PathStyle := fs.Bool("s3-path-style", strings.EqualFold(os.Getenv("RECALL_S3_PATH_STYLE"), "true"), "Use S3 path-style URLs")
	nodeName := fs.String("name", envOr("RECALL_NODE_NAME", defaultNodeName()), "Human-friendly node name")
	relay := fs.String("relay", os.Getenv("RECALL_RELAY_URL"), "Comma-separated central relay URLs (e.g. wss://recall.grexie.com)")
	conns := fs.Int("connections", 2, "Number of redundant outbound WebSocket tunnels (>=2)")
	mcpAddr := fs.String("mcp-addr", envOr("RECALL_MCP_ADDR", "127.0.0.1:7420"), "Local MCP HTTP/SSE listen address (empty to disable TCP)")
	socketPath := fs.String("socket-path", protocol.DefaultSocketPath(), "User-owned 0600 Unix domain socket path (empty to disable)")
	watch := fs.String("watch", os.Getenv("RECALL_WATCH_DIRS"), "Comma-separated allow-listed directories to watch")
	watchNS := fs.String("watch-namespace", envOr("RECALL_WATCH_NAMESPACE", "personal"), "Namespace for watched files")
	extractor := fs.String("extractor", envOr("RECALL_EXTRACTOR", "local"), "Default multimodal extractor mode: local | cloud")
	seedDemo := fs.Bool("seed-demo", false, "Seed sample memories & documents if database is empty")
	_ = fs.Parse(args)

	var endpoints []string
	for _, ep := range strings.Split(*relay, ",") {
		if t := strings.TrimSpace(ep); t != "" {
			endpoints = append(endpoints, t)
		}
	}
	var watchDirs []string
	for _, d := range strings.Split(*watch, ",") {
		if t := strings.TrimSpace(d); t != "" {
			watchDirs = append(watchDirs, t)
		}
	}

	node, err := sentinel.NewNode(sentinel.Config{
		DataDir:     *dataDir,
		DBPath:      *dbPath,
		BlobsDir:    *blobsDir,
		BlobBackend: *blobBackend,
		S3: store.S3Config{
			Bucket:          *s3Bucket,
			Region:          *s3Region,
			Endpoint:        *s3Endpoint,
			Prefix:          *s3Prefix,
			AccessKeyID:     envOr("RECALL_S3_ACCESS_KEY", os.Getenv("AWS_ACCESS_KEY_ID")),
			SecretAccessKey: envOr("RECALL_S3_SECRET_KEY", os.Getenv("AWS_SECRET_ACCESS_KEY")),
			SessionToken:    os.Getenv("AWS_SESSION_TOKEN"),
			ForcePathStyle:  *s3PathStyle,
		},
		NodeName:       *nodeName,
		RelayEndpoints: endpoints,
		Connections:    *conns,
		LocalMCPAddr:   *mcpAddr,
		SocketPath:     *socketPath,
		WatchDirs:      watchDirs,
		WatchNamespace: *watchNS,
		OpenAIEmbedKey: os.Getenv("OPENAI_API_KEY"),
		ExtractorConfig: ingest.ExtractorConfig{
			DefaultMode:    *extractor,
			OpenAIAPIKey:   os.Getenv("OPENAI_API_KEY"),
			OpenAIBaseURL:  os.Getenv("OPENAI_BASE_URL"),
			DeepgramAPIKey: os.Getenv("DEEPGRAM_API_KEY"),
			GeminiAPIKey:   os.Getenv("GEMINI_API_KEY"),
			WhisperBin:     os.Getenv("WHISPER_BIN"),
			WhisperModel:   os.Getenv("WHISPER_MODEL"),
		},
		SeedDemo: *seedDemo,
	})
	if err != nil {
		log.Fatalf("init recall node: %v", err)
	}
	defer node.Close()

	log.Printf("Grexie Recall %s starting", sentinel.Version)
	log.Printf("  Node ID:   %s (%s)", node.Identity().NodeID, node.Identity().NodeName)
	log.Printf("  Data Dir:  %s", *dataDir)
	if *socketPath != "" {
		log.Printf("  Socket:    %s (0600)", *socketPath)
	}
	log.Printf("  Extractor: %s", *extractor)
	if node.Identity().AccountID != "" {
		log.Printf("  Account:   %s (paired)", node.Identity().AccountID)
	} else {
		log.Printf("  Account:   unpaired — run `recalld pair <code>` after clicking Add Node in Web Memory Studio")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := node.Run(ctx); err != nil {
		log.Fatalf("recall node exited with error: %v", err)
	}
}

func runPair(args []string) {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Path to Recall data directory")
	relay := fs.String("relay", envOr("RECALL_RELAY_URL", "https://recall.grexie.com"), "Central relay URL")
	name := fs.String("name", envOr("RECALL_NODE_NAME", defaultNodeName()), "Node display name")
	_ = fs.Parse(args)

	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: recalld pair [--relay https://recall.grexie.com] [--name my-node] <pairing-code>")
		os.Exit(1)
	}
	code := fs.Arg(0)

	id, err := sentinel.LoadOrCreateIdentity(*dataDir, *name)
	if err != nil {
		log.Fatalf("load identity: %v", err)
	}

	res, err := id.Pair(context.Background(), *dataDir, *relay, code, *name)
	if err != nil {
		log.Fatalf("pair failed: %v", err)
	}

	fmt.Printf("✓ Paired successfully!\n")
	fmt.Printf("  Node ID:    %s\n", res.NodeID)
	fmt.Printf("  Node Name:  %s\n", res.NodeName)
	fmt.Printf("  Account ID: %s\n", res.AccountID)
	fmt.Printf("  Relay:      %s\n", *relay)
	fmt.Printf("\nStart your node with:\n  recalld serve --data-dir %q --relay %q\n", *dataDir, *relay)
}

func runRecover(args []string) {
	fs := flag.NewFlagSet("recover", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Path to Recall data directory")
	_ = fs.Parse(args)
	if fs.NArg() < 2 {
		fmt.Fprintln(os.Stderr, "usage: recalld recover [--data-dir <dir>] <challenge-id> <nonce>")
		os.Exit(1)
	}
	challengeID, nonce := fs.Arg(0), fs.Arg(1)
	id, err := sentinel.LoadOrCreateIdentity(*dataDir, "")
	if err != nil {
		log.Fatalf("load identity: %v", err)
	}
	sig, err := id.Sign(fmt.Sprintf("recover:%s:%s", challengeID, nonce))
	if err != nil {
		log.Fatalf("sign recovery challenge: %v", err)
	}
	fmt.Printf("Node ID:   %s\nSignature: %s\n", id.NodeID, sig)
}

func runMCPStdio(args []string) {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Path to Recall data directory")
	_ = fs.Parse(args)

	node, err := sentinel.NewNode(sentinel.Config{
		DataDir: *dataDir,
		ExtractorConfig: ingest.ExtractorConfig{
			DefaultMode: "local",
		},
	})
	if err != nil {
		log.Fatalf("init recall node for stdio mcp: %v", err)
	}
	defer node.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go node.Worker().Run(ctx)

	if err := node.MCPServer().ServeStdio(ctx, os.Stdin, os.Stdout, node.Handler()); err != nil {
		log.Fatalf("mcp stdio: %v", err)
	}
}

func runIngest(args []string) {
	fs := flag.NewFlagSet("ingest", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Path to Recall data directory")
	ns := fs.String("namespace", "personal", "Target namespace")
	extractor := fs.String("extractor", "local", "Extractor mode: local | cloud")
	_ = fs.Parse(args)

	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: recalld ingest [--namespace personal] <file-path>")
		os.Exit(1)
	}

	node, err := sentinel.NewNode(sentinel.Config{
		DataDir: *dataDir,
		ExtractorConfig: ingest.ExtractorConfig{
			DefaultMode:  *extractor,
			OpenAIAPIKey: os.Getenv("OPENAI_API_KEY"),
		},
	})
	if err != nil {
		log.Fatalf("init recall node: %v", err)
	}
	defer node.Close()

	res, err := ingest.IngestFile(node.Store(), node.Worker(), fs.Arg(0), *ns, *extractor)
	if err != nil {
		log.Fatalf("ingest error: %v", err)
	}
	node.Worker().ProcessOnce(context.Background())
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(out))
}

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "Path to Recall data directory")
	_ = fs.Parse(args)

	node, err := sentinel.NewNode(sentinel.Config{DataDir: *dataDir})
	if err != nil {
		log.Fatalf("open recall node: %v", err)
	}
	defer node.Close()

	nc, ec, bc, bb, pr, qj, nss := node.Store().Stats()
	id := node.Identity()
	fmt.Printf("Grexie Recall %s\n", sentinel.Version)
	fmt.Printf("  Node ID:         %s\n", id.NodeID)
	fmt.Printf("  Node Name:       %s\n", id.NodeName)
	fmt.Printf("  Public Key:      %s\n", id.PublicKey)
	fmt.Printf("  Paired Account:  %s\n", emptyDash(id.AccountID))
	fmt.Printf("  Relay URL:       %s\n", emptyDash(id.RelayURL))
	fmt.Printf("  Active Nodes:    %d\n", nc)
	fmt.Printf("  Active Edges:    %d\n", ec)
	fmt.Printf("  Blobs Stored:    %d (%d bytes)\n", bc, bb)
	fmt.Printf("  Pending Reviews: %d\n", pr)
	fmt.Printf("  Queued Jobs:     %d\n", qj)
	fmt.Printf("  Namespaces:      %d\n", len(nss))
}

func defaultNodeName() string {
	if hn, err := os.Hostname(); err == nil && hn != "" {
		return hn
	}
	return "recall-node"
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func emptyDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func printUsage() {
	fmt.Println(`recalld — Grexie Recall (Self-Hosted Single-Binary Multimodal Memory Engine)

Usage:
  recalld serve    [flags]               Start self-hosted daemon (SQLite + ingest + local Studio/MCP + yamux tunnels)
  recalld pair     [flags] <code>        Pair this node's Ed25519 key with a central relay (recall.grexie.com)
  recalld recover  <challenge> <nonce>   Sign an Ed25519 account recovery challenge
  recalld mcp      [flags]               Run local stdio MCP server for direct agent dogfooding
  recalld ingest   [flags] <file>        Ingest a local file into the content-addressed store
  recalld status   [flags]               Show node identity and local graph stats`)
}
