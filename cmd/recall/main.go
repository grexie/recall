package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/grexie/recall/pkg/client"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/sentinel"
)

type globalOpts struct {
	configPath      string
	socketPath      string
	url             string
	sshTarget       string
	sshRemoteSocket string
	sshRemoteAddr   string
	sshArgs         string
	token           string
	domain          string
	jsonOut         bool
}

func main() {
	opts, sub, rest := parseGlobalArgs(os.Args[1:])
	if sub == "" || sub == "help" || sub == "-h" || sub == "--help" {
		printUsage()
		return
	}
	if sub == "version" || sub == "--version" || sub == "-v" {
		fmt.Printf("recall %s (Grexie Recall Connected CLI)\n", sentinel.Version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var err error
	switch sub {
	case "pair", "login":
		err = cmdPair(ctx, opts, rest)
	case "connect":
		err = cmdConnect(ctx, opts, rest)
	case "disconnect", "unpair", "logout":
		err = cmdDisconnect(opts)
	case "status", "whoami", "ping":
		err = cmdStatus(ctx, opts, rest)
	case "remember", "add", "save":
		err = cmdRemember(ctx, opts, rest)
	case "recall", "search", "q":
		err = cmdRecall(ctx, opts, rest)
	case "docs", "search-docs":
		err = cmdSearchDocs(ctx, opts, rest)
	case "link":
		err = cmdLink(ctx, opts, rest)
	case "forget", "rm", "delete":
		err = cmdForget(ctx, opts, rest)
	case "artifact", "get":
		err = cmdArtifact(ctx, opts, rest)
	case "ingest", "upload":
		err = cmdIngest(ctx, opts, rest)
	case "domains", "domain":
		err = cmdDomains(ctx, opts, rest)
	case "graph":
		err = cmdGraph(ctx, opts, rest)
	case "update":
		err = cmdUpdate(ctx, opts, rest)
	case "supersede":
		err = cmdSupersede(ctx, opts, rest)
	case "merge":
		err = cmdMerge(ctx, opts, rest)
	case "jobs":
		err = cmdJobs(ctx, opts, rest)
	case "review", "reviews":
		err = cmdReview(ctx, opts, rest)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", sub)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "recall: %v\n", err)
		os.Exit(1)
	}
}

// parseGlobalArgs extracts global connection/output flags appearing before the subcommand.
func parseGlobalArgs(args []string) (globalOpts, string, []string) {
	var g globalOpts
	i := 0
	for i < len(args) {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			return g, a, args[i+1:]
		}
		if a == "--" {
			if i+1 < len(args) {
				return g, args[i+1], args[i+2:]
			}
			return g, "", nil
		}
		if a == "-h" || a == "--help" || a == "-v" || a == "--version" {
			return g, a, args[i+1:]
		}
		if a == "--json" {
			g.jsonOut = true
			i++
			continue
		}
		// Split --flag=value or consume next arg.
		name, val, hasEq := strings.Cut(a, "=")
		nextVal := func() string {
			if hasEq {
				return val
			}
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch name {
		case "--config":
			g.configPath = nextVal()
		case "--socket", "-s":
			g.socketPath = nextVal()
		case "--url":
			g.url = nextVal()
		case "--ssh":
			g.sshTarget = nextVal()
		case "--remote-socket":
			g.sshRemoteSocket = nextVal()
		case "--remote-addr":
			g.sshRemoteAddr = nextVal()
		case "--ssh-args":
			g.sshArgs = nextVal()
		case "--token":
			g.token = nextVal()
		case "--domain", "-d":
			g.domain = nextVal()
		default:
			// Unknown leading flag -> treat as help/error.
			return g, a, args[i+1:]
		}
		i++
	}
	return g, "", nil
}

func openClient(ctx context.Context, g globalOpts) (*client.Client, error) {
	overrides := client.Config{
		SocketPath:      g.socketPath,
		URL:             g.url,
		SSHTarget:       g.sshTarget,
		SSHRemoteSocket: g.sshRemoteSocket,
		SSHRemoteAddr:   g.sshRemoteAddr,
		Token:           g.token,
		DefaultDomain:   g.domain,
	}
	if g.sshArgs != "" {
		overrides.SSHArgs = strings.Fields(g.sshArgs)
	}
	cfg, err := client.ResolveConfig(g.configPath, overrides)
	if err != nil {
		return nil, err
	}
	// If one-shot --ssh was passed without --remote-socket or --remote-addr, auto-discover remote Unix socket first.
	if cfg.Mode == client.ModeSSH && cfg.SSHRemoteSocket == "" && g.sshRemoteAddr == "" && os.Getenv("RECALL_REMOTE_ADDR") == "" {
		if sock, derr := client.DiscoverRemoteSSHSocket(ctx, cfg, os.Stderr); derr == nil && sock != "" {
			cfg.SSHRemoteSocket = sock
		}
	}
	return client.New(cfg, client.Options{
		Timeout:   60 * time.Second,
		SSHStderr: os.Stderr,
	})
}

func bindCommonFlags(fs *flag.FlagSet, g *globalOpts) {
	fs.StringVar(&g.domain, "domain", g.domain, "Target isolated memory domain (e.g. work, personal)")
	fs.StringVar(&g.domain, "d", g.domain, "Alias for --domain")
	fs.BoolVar(&g.jsonOut, "json", g.jsonOut, "Output machine-readable JSON")
	fs.StringVar(&g.socketPath, "socket", g.socketPath, "Local recalld Unix domain socket path")
	fs.StringVar(&g.url, "url", g.url, "recalld or relay URL")
	fs.StringVar(&g.sshTarget, "ssh", g.sshTarget, "SSH target running self-hosted recalld (e.g. user@host)")
	fs.StringVar(&g.sshRemoteSocket, "remote-socket", g.sshRemoteSocket, "Remote recalld Unix socket path over SSH")
	fs.StringVar(&g.sshRemoteAddr, "remote-addr", g.sshRemoteAddr, "Remote recalld TCP address over SSH (fallback if no Unix socket)")
	fs.StringVar(&g.token, "token", g.token, "Bearer token for remote central relay")
}

// --- Connection & Pairing Commands ---

func cmdPair(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("pair", flag.ContinueOnError)
	relayURL := fs.String("relay", envOr("RECALL_RELAY_URL", client.DefaultRelayURL), "Central relay URL")
	token := fs.String("token", g.token, "Headless scoped bearer token (skips browser Passkey OAuth)")
	domainsFlag := fs.String("domains", g.domain, "Comma-separated domains to pre-select in Passkey approval")
	name := fs.String("name", "", "Device label shown in Passkey consent & token list")
	noOpen := fs.Bool("no-open", false, "Print Passkey approval URL without auto-opening browser")
	jsonOut := fs.Bool("json", g.jsonOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var cfg *client.Config
	var err error
	if strings.TrimSpace(*token) != "" {
		cfg, err = client.PairWithToken(ctx, *relayURL, *token, firstCSV(*domainsFlag))
		if err != nil {
			return err
		}
	} else {
		var preselect []string
		for _, s := range strings.Split(*domainsFlag, ",") {
			if t := strings.TrimSpace(s); t != "" {
				preselect = append(preselect, t)
			}
		}
		cfg, err = client.PairWithRelayOAuth(ctx, client.PairOptions{
			RelayURL:      *relayURL,
			ClientName:    *name,
			Domains:       preselect,
			DefaultDomain: firstCSV(*domainsFlag),
			OnAuthURL: func(authURL string) {
				fmt.Fprintf(os.Stderr, "Approve domain access with your Passkey:\n  %s\n\nWaiting for Passkey verification...\n", authURL)
				if !*noOpen {
					openBrowser(authURL)
				}
			},
		})
		if err != nil {
			return err
		}
	}

	if err := client.SaveConfig(g.configPath, *cfg); err != nil {
		return err
	}
	if *jsonOut {
		redacted := *cfg
		if len(redacted.Token) > 12 {
			redacted.Token = redacted.Token[:12] + "..."
		}
		return printJSON(redacted)
	}
	fmt.Printf("Paired recall CLI with %s\n", cfg.URL)
	if len(cfg.Domains) > 0 {
		fmt.Printf("  Authorized domains: %s\n", strings.Join(cfg.Domains, ", "))
	}
	if cfg.DefaultDomain != "" {
		fmt.Printf("  Default domain:     %s\n", cfg.DefaultDomain)
	}
	fmt.Printf("  Config saved:       %s (0600)\n", configPathOrDefault(g.configPath))
	return nil
}

func cmdConnect(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	sock := fs.String("socket", g.socketPath, "Local user-owned recalld Unix socket path")
	urlFlag := fs.String("url", g.url, "Local recalld HTTP URL (e.g. http://127.0.0.1:7420)")
	sshTarget := fs.String("ssh", g.sshTarget, "SSH host running self-hosted recalld (e.g. user@host or SSH alias)")
	remoteSock := fs.String("remote-socket", g.sshRemoteSocket, "Remote recalld Unix socket path on SSH host (auto-detected if omitted)")
	remoteAddr := fs.String("remote-addr", g.sshRemoteAddr, "Remote recalld TCP address on SSH host (fallback if no Unix socket)")
	sshArgs := fs.String("ssh-args", g.sshArgs, "Optional extra SSH flags (e.g. \"-p 2222\")")
	domain := fs.String("domain", g.domain, "Default isolated domain")
	fs.StringVar(domain, "d", g.domain, "Alias for --domain")
	jsonOut := fs.Bool("json", g.jsonOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var cfg client.Config
	cfg.DefaultDomain = strings.TrimSpace(*domain)

	switch {
	case strings.TrimSpace(*sshTarget) != "":
		cfg.Mode = client.ModeSSH
		cfg.SSHTarget = strings.TrimSpace(*sshTarget)
		cfg.SSHRemoteSocket = strings.TrimSpace(*remoteSock)
		cfg.SSHRemoteAddr = strings.TrimSpace(*remoteAddr)
		if strings.TrimSpace(*sshArgs) != "" {
			cfg.SSHArgs = strings.Fields(*sshArgs)
		}
		if cfg.SSHRemoteSocket == "" && cfg.SSHRemoteAddr == "" {
			fmt.Fprintf(os.Stderr, "Discovering user-owned recalld socket on %s...\n", cfg.SSHTarget)
			discovered, err := client.DiscoverRemoteSSHSocket(ctx, cfg, os.Stderr)
			if err != nil {
				return err
			}
			if discovered != "" {
				cfg.SSHRemoteSocket = discovered
			} else {
				cfg.SSHRemoteAddr = client.DefaultSSHRemoteAddr
			}
		}
	case strings.TrimSpace(*urlFlag) != "":
		cfg.Mode = client.ModeLocal
		cfg.URL = strings.TrimSpace(*urlFlag)
	default:
		cfg.Mode = client.ModeUnix
		if strings.TrimSpace(*sock) != "" {
			cfg.SocketPath = strings.TrimSpace(*sock)
		} else {
			cfg.SocketPath = protocol.DefaultSocketPath()
		}
	}

	c, err := client.New(cfg, client.Options{Timeout: 30 * time.Second, SSHStderr: os.Stderr})
	if err != nil {
		return err
	}
	defer c.Close()

	health, err := c.Health(ctx)
	if err != nil {
		return err
	}
	cfg.NodeID = health.NodeID
	cfg.NodeName = health.NodeName
	cfg.PairedAt = time.Now().Unix()
	if cfg.DefaultDomain == "" {
		if doms, derr := c.ListDomains(ctx); derr == nil && len(doms) > 0 {
			cfg.DefaultDomain = doms[0].Name
		}
	}

	if err := client.SaveConfig(g.configPath, cfg); err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(map[string]any{"config": cfg, "health": health})
	}
	fmt.Printf("Connected recall CLI -> %s\n", c.TargetLabel())
	if health.NodeName != "" || health.NodeID != "" {
		fmt.Printf("  Node:           %s (%s)\n", health.NodeName, health.NodeID)
	}
	fmt.Printf("  Graph:          %d nodes, %d edges, %d blobs\n", health.Nodes, health.Edges, health.Blobs)
	if cfg.DefaultDomain != "" {
		fmt.Printf("  Default domain: %s\n", cfg.DefaultDomain)
	}
	fmt.Printf("  Config saved:   %s (0600)\n", configPathOrDefault(g.configPath))
	return nil
}

func cmdDisconnect(g globalOpts) error {
	if err := client.DeleteConfig(g.configPath); err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(map[string]any{"disconnected": true, "config_path": configPathOrDefault(g.configPath)})
	}
	fmt.Printf("Disconnected (removed %s). CLI will default to local recalld socket.\n", configPathOrDefault(g.configPath))
	return nil
}

func cmdStatus(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	health, err := c.Health(ctx)
	if err != nil {
		return err
	}
	domains, domErr := c.ListDomains(ctx)
	var stats *protocol.SentinelStatsResponse
	if c.Mode() != client.ModeRelay {
		stats, _ = c.Stats(ctx)
	}

	if g.jsonOut {
		return printJSON(map[string]any{
			"mode":           c.Mode(),
			"target":         c.TargetLabel(),
			"default_domain": c.Config().DefaultDomain,
			"health":         health,
			"stats":          stats,
			"domains":        domains,
		})
	}

	fmt.Printf("Target:         %s\n", c.TargetLabel())
	fmt.Printf("Mode:           %s\n", c.Mode())
	if health.NodeName != "" || health.NodeID != "" {
		fmt.Printf("Node:           %s (%s)\n", health.NodeName, health.NodeID)
	}
	if health.SocketPath != "" {
		fmt.Printf("Unix Socket:    %s\n", health.SocketPath)
	}
	if stats != nil {
		fmt.Printf("Version:        %s (uptime %ds, extractor=%s)\n", stats.Version, stats.UptimeSec, stats.ExtractorMode)
		fmt.Printf("Memory Graph:   %d nodes, %d edges, %d blobs (%s)\n", stats.NodeCount, stats.EdgeCount, stats.BlobCount, humanBytes(stats.BlobBytes))
		fmt.Printf("Queues:         %d pending reviews, %d queued ingest jobs\n", stats.PendingReviews, stats.QueuedJobs)
	} else {
		fmt.Printf("Relay Health:   ok=%v (%s %s)\n", health.OK, health.Service, health.Version)
	}
	if c.Config().DefaultDomain != "" {
		fmt.Printf("Default Domain: %s\n", c.Config().DefaultDomain)
	}
	if domErr == nil && len(domains) > 0 {
		fmt.Printf("Domains (%d):\n", len(domains))
		for _, d := range domains {
			fmt.Printf("  - %-16s %-18s %d nodes, %d edges (policy=%s)\n", d.Name, d.DisplayName, d.NodeCount, d.EdgeCount, d.Policy)
		}
	}
	return nil
}

// --- Core Memory & Search Commands ---

func cmdRemember(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("remember", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	title := fs.String("title", "", "Optional short title")
	kind := fs.String("kind", protocol.KindMemory, "Node kind: memory | entity | document | media")
	entities := fs.String("entities", "", "Comma-separated entity names to link")
	source := fs.String("source", "recall-cli", "Provenance source label")
	trust := fs.String("trust", protocol.TrustUserVerified, "Trust level: user_verified | agent_inferred | web_scrape | blob_ocr")
	supersedes := fs.String("supersedes", "", "Optional existing node ID superseded by this memory")
	idempotency := fs.String("idempotency-key", "", "Optional idempotency key")
	if err := fs.Parse(args); err != nil {
		return err
	}

	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" || text == "-" {
		stat, _ := os.Stdin.Stat()
		if text == "-" || (stat != nil && stat.Mode()&os.ModeCharDevice == 0) {
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
			if err != nil {
				return err
			}
			text = strings.TrimSpace(string(raw))
		}
	}
	if text == "" {
		return errors.New("usage: recall remember [-d work] [--title \"...\"] [--entities a,b] <text | ->")
	}

	var entList []string
	for _, e := range strings.Split(*entities, ",") {
		if t := strings.TrimSpace(e); t != "" {
			entList = append(entList, t)
		}
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	res, err := c.Remember(ctx, protocol.RememberRequest{
		IdempotencyKey: *idempotency,
		Text:           text,
		Title:          *title,
		Kind:           *kind,
		Namespace:      g.domain,
		Entities:       entList,
		SupersedesID:   *supersedes,
		Source:         *source,
		TrustLevel:     *trust,
	})
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(res)
	}
	state := "Stored"
	if res.PendingReview {
		state = "Queued for review"
	} else if res.Deduplicated {
		state = "Deduplicated"
	}
	fmt.Printf("%s %s in domain %q (%d entities, %d edges)\n", state, res.Node.ID, res.Node.Namespace, len(res.EntityNodes), len(res.Edges))
	if res.Node.Title != "" {
		fmt.Printf("  Title: %s\n", res.Node.Title)
	}
	return nil
}

func cmdRecall(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("recall", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	maxTokens := fs.Int("max-tokens", 2000, "Maximum token budget to pack")
	includeHistory := fs.Bool("history", false, "Include superseded/historical memories")
	atTime := fs.Int64("at-time", 0, "Optional Unix timestamp for temporal time-travel search")
	if err := fs.Parse(args); err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return errors.New("usage: recall search [-d work] [--max-tokens 2000] <query>")
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	req := protocol.RecallRequest{
		Query:          query,
		Namespace:      g.domain,
		MaxTokens:      *maxTokens,
		IncludeHistory: *includeHistory,
	}
	if *atTime > 0 {
		req.AtTime = atTime
	}
	res, err := c.Recall(ctx, req)
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(res)
	}
	printHits(res.Namespace, res.Query, res.Hits, res.TotalTokens, res.BudgetTokens, res.DurationMs)
	return nil
}

func cmdSearchDocs(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("docs", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	media := fs.String("media", "", "Comma-separated media types (e.g. pdf,csv,image,audio,video)")
	maxTokens := fs.Int("max-tokens", 2000, "Maximum token budget")
	if err := fs.Parse(args); err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return errors.New("usage: recall docs [-d work] [--media pdf,csv] <query>")
	}
	var mediaTypes []string
	for _, m := range strings.Split(*media, ",") {
		if t := strings.TrimSpace(m); t != "" {
			mediaTypes = append(mediaTypes, t)
		}
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	res, err := c.SearchDocs(ctx, protocol.SearchDocsRequest{
		Query:      query,
		MediaTypes: mediaTypes,
		Namespace:  g.domain,
		MaxTokens:  *maxTokens,
	})
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(res)
	}
	printHits(g.domain, res.Query, res.Hits, res.TotalTokens, res.BudgetTokens, res.DurationMs)
	return nil
}

func cmdLink(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	weight := fs.Float64("weight", 1.0, "Edge weight")
	supersedes := fs.String("supersedes", "", "Optional existing edge ID superseded by this link")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 3 {
		return errors.New("usage: recall link [-d work] <from_id> <relation> <to_id>")
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	res, err := c.Link(ctx, protocol.LinkRequest{
		Namespace:        g.domain,
		FromID:           fs.Arg(0),
		Relation:         fs.Arg(1),
		ToID:             fs.Arg(2),
		Weight:           *weight,
		SupersedesEdgeID: *supersedes,
	})
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(res)
	}
	fmt.Printf("Linked %s -[%s]-> %s (edge=%s, domain=%s)\n", res.Edge.FromNode, res.Edge.Relation, res.Edge.ToNode, res.Edge.ID, res.Edge.Namespace)
	return nil
}

func cmdForget(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("forget", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	reason := fs.String("reason", "", "Optional audit reason")
	hard := fs.Bool("hard", false, "Permanently delete instead of soft-invalidating")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: recall forget [-d work] [--reason \"...\"] [--hard] <node_or_edge_id>")
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	res, err := c.Forget(ctx, protocol.ForgetRequest{
		ID:         fs.Arg(0),
		Namespace:  g.domain,
		Reason:     *reason,
		HardDelete: *hard,
	})
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(res)
	}
	action := "Soft-deleted"
	if res.HardDelete {
		action = "Hard-deleted"
	}
	fmt.Printf("%s %s %s\n", action, res.Kind, res.ID)
	return nil
}

func cmdArtifact(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("artifact", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	page := fs.Int("page", 0, "PDF page number")
	slide := fs.Int("slide", 0, "Presentation slide number")
	sheetRange := fs.String("sheet-range", "", "Spreadsheet range (e.g. Sheet1!A1:F40)")
	lineStart := fs.Int("line-start", 0, "Text start line")
	lineEnd := fs.Int("line-end", 0, "Text end line")
	startMs := fs.Int64("start-ms", -1, "Audio/video start timestamp (ms)")
	endMs := fs.Int64("end-ms", -1, "Audio/video end timestamp (ms)")
	maxBytes := fs.Int("max-bytes", 0, "Maximum bytes to fetch")
	raw := fs.Bool("raw", false, "Fetch raw base64/binary blob")
	outFile := fs.String("out", "", "Write raw bytes or slice text to file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: recall artifact <blob_id> [--page N | --sheet-range A1:F40 | --out file]")
	}

	var anchor *protocol.Anchor
	if *page > 0 || *slide > 0 || *sheetRange != "" || *lineStart > 0 || *lineEnd > 0 || *startMs >= 0 || *endMs >= 0 {
		anchor = &protocol.Anchor{SheetRange: *sheetRange}
		if *page > 0 {
			anchor.Page = page
		}
		if *slide > 0 {
			anchor.Slide = slide
		}
		if *lineStart > 0 {
			anchor.LineStart = lineStart
		}
		if *lineEnd > 0 {
			anchor.LineEnd = lineEnd
		}
		if *startMs >= 0 {
			anchor.TStartMs = startMs
		}
		if *endMs >= 0 {
			anchor.TEndMs = endMs
		}
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	res, err := c.GetArtifact(ctx, protocol.GetArtifactRequest{
		BlobID:   fs.Arg(0),
		Anchor:   anchor,
		MaxBytes: *maxBytes,
		Raw:      *raw || *outFile != "",
	})
	if err != nil {
		return err
	}

	if *outFile != "" {
		var payload []byte
		if res.DataBase64 != "" {
			payload, err = base64.StdEncoding.DecodeString(res.DataBase64)
			if err != nil {
				return fmt.Errorf("decode blob base64: %w", err)
			}
		} else {
			payload = []byte(res.SliceText)
		}
		if err := os.WriteFile(*outFile, payload, 0o600); err != nil {
			return err
		}
		if g.jsonOut {
			return printJSON(map[string]any{"written": *outFile, "bytes": len(payload), "blob": res.Blob})
		}
		fmt.Printf("Wrote %d bytes to %s (%s)\n", len(payload), *outFile, res.MimeType)
		return nil
	}
	if g.jsonOut {
		return printJSON(res)
	}
	if res.SliceText != "" {
		fmt.Println(res.SliceText)
	} else {
		fmt.Printf("Blob %s (%s, %s)\n", res.Blob.Hash, res.MimeType, humanBytes(res.TotalBytes))
		if res.DataBase64 != "" {
			fmt.Println("Pass --out <file> or --json to export binary payload.")
		}
	}
	return nil
}

func cmdIngest(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	extractor := fs.String("extractor", "auto", "Extractor mode: auto | local | cloud")
	trust := fs.String("trust", protocol.TrustUserVerified, "Trust level")
	wait := fs.Bool("wait", false, "Wait for async ingest jobs to finish (local/SSH modes)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: recall ingest [-d work] [--wait] <file> [file2 ...]")
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	results := make([]*protocol.IngestUploadResponse, 0, fs.NArg())
	for _, fp := range fs.Args() {
		res, err := c.IngestFile(ctx, fp, g.domain, *trust, *extractor)
		if err != nil {
			return err
		}
		results = append(results, res)
		if !g.jsonOut {
			fmt.Printf("Queued %-24s blob=%s job=%s status=%s\n", fp, shortHash(res.BlobID), res.JobID, res.Status)
		}
	}

	if *wait && c.Mode() != client.ModeRelay {
		pending := map[string]bool{}
		for _, r := range results {
			if r.JobID != "" {
				pending[r.JobID] = true
			}
		}
		deadline := time.Now().Add(2 * time.Minute)
		for len(pending) > 0 && time.Now().Before(deadline) {
			time.Sleep(400 * time.Millisecond)
			jobs, jerr := c.ListIngestJobs(ctx, g.domain, 50)
			if jerr != nil {
				break
			}
			for _, j := range jobs {
				if !pending[j.ID] {
					continue
				}
				if j.Status == protocol.JobDone || j.Status == protocol.JobFailed {
					delete(pending, j.ID)
					if !g.jsonOut {
						if j.Status == protocol.JobDone {
							fmt.Printf("  Done   job=%s chunks=%d\n", j.ID, j.ChunksCreated)
						} else {
							fmt.Printf("  Failed job=%s error=%s\n", j.ID, j.Error)
						}
					}
				}
			}
		}
	}

	if g.jsonOut {
		return printJSON(results)
	}
	return nil
}

// --- Domain Commands ---

func cmdDomains(ctx context.Context, g globalOpts, args []string) error {
	sub := "list"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("domains list", flag.ContinueOnError)
		bindCommonFlags(fs, &g)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c, err := openClient(ctx, g)
		if err != nil {
			return err
		}
		defer c.Close()
		doms, err := c.ListDomains(ctx)
		if err != nil {
			return err
		}
		if g.jsonOut {
			return printJSON(doms)
		}
		for _, d := range doms {
			fmt.Printf("%-16s %-18s %4d nodes %4d edges %4d blobs  policy=%-21s %s\n",
				d.Name, d.DisplayName, d.NodeCount, d.EdgeCount, d.BlobCount, d.Policy, d.Description)
		}
		return nil

	case "create", "new":
		fs := flag.NewFlagSet("domains create", flag.ContinueOnError)
		bindCommonFlags(fs, &g)
		displayName := fs.String("name", "", "Display name")
		desc := fs.String("description", "", "Domain description")
		color := fs.String("color", "#007AFF", "Hex accent color")
		policy := fs.String("policy", protocol.PolicyOpen, "Policy: open | read_only | write_requires_review")
		wait := fs.Bool("wait", false, "Wait for Passkey approval when creating over a central relay")
		noOpen := fs.Bool("no-open", false, "Do not auto-open browser for Passkey approval")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: recall domains create <slug> [--name \"Display\"] [--policy open]")
		}
		c, err := openClient(ctx, g)
		if err != nil {
			return err
		}
		defer c.Close()

		res, err := c.CreateDomain(ctx, protocol.CreateDomainRequest{
			Name:        fs.Arg(0),
			DisplayName: *displayName,
			Description: *desc,
			Color:       *color,
			Policy:      *policy,
		})
		if err != nil {
			return err
		}
		if res.PasskeyRequired && *wait {
			fmt.Fprintf(os.Stderr, "Passkey approval required:\n  %s\nWaiting for Touch ID / Passkey confirmation...\n", res.ApprovalURL)
			if !*noOpen && res.ApprovalURL != "" {
				openBrowser(res.ApprovalURL)
			}
			deadline := time.Now().Add(5 * time.Minute)
			for time.Now().Before(deadline) {
				time.Sleep(2 * time.Second)
				polled, perr := c.PollDomainApproval(ctx, res.RequestID)
				if perr != nil {
					return perr
				}
				res = polled
				if !polled.PasskeyRequired {
					break
				}
			}
		}
		if g.jsonOut {
			return printJSON(res)
		}
		fmt.Println(res.Message)
		if res.PasskeyRequired && res.ApprovalURL != "" && !*wait {
			fmt.Printf("  Approval URL: %s\n", res.ApprovalURL)
		}
		return nil

	case "policy":
		fs := flag.NewFlagSet("domains policy", flag.ContinueOnError)
		bindCommonFlags(fs, &g)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return errors.New("usage: recall domains policy <domain> <open|read_only|write_requires_review>")
		}
		c, err := openClient(ctx, g)
		if err != nil {
			return err
		}
		defer c.Close()
		res, err := c.SetDomainPolicy(ctx, fs.Arg(0), fs.Arg(1))
		if err != nil {
			return err
		}
		if g.jsonOut {
			return printJSON(res)
		}
		fmt.Printf("Domain %q policy set to %s\n", res.Namespace, res.Policy)
		return nil

	default:
		return fmt.Errorf("unknown domains subcommand %q (expected list, create, or policy)", sub)
	}
}

// --- Graph, Editing, Jobs & Moderation Commands ---

func cmdGraph(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	kinds := fs.String("kind", "", "Comma-separated kinds: memory,entity,document,media")
	trust := fs.String("trust", "", "Comma-separated trust levels")
	limit := fs.Int("limit", 100, "Max nodes to return")
	includeSup := fs.Bool("include-superseded", false, "Include superseded nodes")
	atTime := fs.Int64("at-time", 0, "Optional Unix timestamp for temporal snapshot")
	if err := fs.Parse(args); err != nil {
		return err
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	req := protocol.GraphSnapshotRequest{
		Namespace:         g.domain,
		Kinds:             splitCSV(*kinds),
		TrustLevels:       splitCSV(*trust),
		IncludeSuperseded: *includeSup,
		Limit:             *limit,
	}
	if *atTime > 0 {
		req.AtTime = atTime
	}
	snap, err := c.GraphSnapshot(ctx, req)
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(snap)
	}
	fmt.Printf("Graph snapshot (domain=%s): %d nodes, %d edges\n", g.domain, len(snap.Nodes), len(snap.Edges))
	for _, n := range snap.Nodes {
		sup := ""
		if n.SupersededBy != "" {
			sup = " [superseded by " + n.SupersededBy + "]"
		}
		fmt.Printf("  %-22s [%-8s] %s%s\n", n.ID, n.Kind, firstNonEmpty(n.Title, truncate(n.Content, 72)), sup)
	}
	return nil
}

func cmdUpdate(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	title := fs.String("title", "", "New title")
	content := fs.String("content", "", "New content")
	kind := fs.String("kind", "", "New kind")
	trust := fs.String("trust", "", "New trust level")
	source := fs.String("source", "", "New source")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: recall update <node_id> [--title ...] [--content ...] [--trust ...]")
	}
	req := protocol.UpdateNodeRequest{ID: fs.Arg(0)}
	if *title != "" {
		req.Title = title
	}
	if *content != "" {
		req.Content = content
	}
	if *kind != "" {
		req.Kind = kind
	}
	if *trust != "" {
		req.TrustLevel = trust
	}
	if *source != "" {
		req.Source = source
	}

	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()

	node, err := c.UpdateNode(ctx, req)
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(node)
	}
	fmt.Printf("Updated %s (%s)\n", node.ID, node.Title)
	return nil
}

func cmdSupersede(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("supersede", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: recall supersede <old_node_id> <new_node_id>")
	}
	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()
	node, err := c.SupersedeNode(ctx, fs.Arg(0), fs.Arg(1))
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(node)
	}
	fmt.Printf("Marked %s superseded by %s\n", node.ID, node.SupersededBy)
	return nil
}

func cmdMerge(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("merge", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New("usage: recall merge <source_node_id> <target_node_id>")
	}
	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()
	node, err := c.MergeNodes(ctx, fs.Arg(0), fs.Arg(1))
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(node)
	}
	fmt.Printf("Merged %s into %s (%s)\n", fs.Arg(0), node.ID, node.Title)
	return nil
}

func cmdJobs(ctx context.Context, g globalOpts, args []string) error {
	fs := flag.NewFlagSet("jobs", flag.ContinueOnError)
	bindCommonFlags(fs, &g)
	limit := fs.Int("limit", 25, "Max ingest jobs to display")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := openClient(ctx, g)
	if err != nil {
		return err
	}
	defer c.Close()
	jobs, err := c.ListIngestJobs(ctx, g.domain, *limit)
	if err != nil {
		return err
	}
	if g.jsonOut {
		return printJSON(jobs)
	}
	if len(jobs) == 0 {
		fmt.Println("No ingest jobs.")
		return nil
	}
	for _, j := range jobs {
		fmt.Printf("%-18s %-10s %-12s chunks=%-3d %s %s\n", j.ID, j.Status, j.Namespace, j.ChunksCreated, j.Filename, j.Error)
	}
	return nil
}

func cmdReview(ctx context.Context, g globalOpts, args []string) error {
	sub := "list"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		rest = args[1:]
	}
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("review list", flag.ContinueOnError)
		bindCommonFlags(fs, &g)
		if err := fs.Parse(rest); err != nil {
			return err
		}
		c, err := openClient(ctx, g)
		if err != nil {
			return err
		}
		defer c.Close()
		q, err := c.ListReviews(ctx)
		if err != nil {
			return err
		}
		if g.jsonOut {
			return printJSON(q)
		}
		fmt.Printf("Pending review: %d nodes, %d edges\n", len(q.Nodes), len(q.Edges))
		for _, n := range q.Nodes {
			fmt.Printf("  node %-20s [%-10s] %s\n", n.ID, n.Namespace, firstNonEmpty(n.Title, truncate(n.Content, 70)))
		}
		for _, e := range q.Edges {
			fmt.Printf("  edge %-20s [%-10s] %s -[%s]-> %s\n", e.ID, e.Namespace, e.FromNode, e.Relation, e.ToNode)
		}
		return nil

	case "approve", "reject":
		fs := flag.NewFlagSet("review "+sub, flag.ContinueOnError)
		bindCommonFlags(fs, &g)
		reason := fs.String("reason", "", "Optional review note")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() != 2 {
			return fmt.Errorf("usage: recall review %s <node|edge> <id>", sub)
		}
		c, err := openClient(ctx, g)
		if err != nil {
			return err
		}
		defer c.Close()
		err = c.DecideReview(ctx, protocol.ReviewDecisionRequest{
			ItemType: fs.Arg(0),
			ID:       fs.Arg(1),
			Approve:  sub == "approve",
			Reason:   *reason,
		})
		if err != nil {
			return err
		}
		if g.jsonOut {
			return printJSON(map[string]any{"ok": true, "decision": sub, "item_type": fs.Arg(0), "id": fs.Arg(1)})
		}
		fmt.Printf("%sd %s %s\n", strings.ToUpper(sub[:1])+sub[1:], fs.Arg(0), fs.Arg(1))
		return nil

	default:
		return fmt.Errorf("unknown review subcommand %q (expected list, approve, or reject)", sub)
	}
}

// --- Formatting & OS Helpers ---

func printHits(domain, query string, hits []protocol.RecallHit, totalTokens, budget int, durationMs int64) {
	if len(hits) == 0 {
		fmt.Printf("No matches for %q in domain %q (%dms)\n", query, domain, durationMs)
		return
	}
	fmt.Printf("Found %d hit(s) for %q (tokens %d/%d, %dms):\n\n", len(hits), query, totalTokens, budget, durationMs)
	for i, h := range hits {
		title := firstNonEmpty(h.Node.Title, "(untitled)")
		fmt.Printf("%d. %s  [%s | %s | score=%.3f hop=%d]\n", i+1, title, h.Node.ID, h.Node.Namespace, h.FinalScore, h.HopDepth)
		if h.Node.BlobHash != "" {
			fmt.Printf("   blob=%s", shortHash(h.Node.BlobHash))
			if h.Blob != nil && h.Blob.Filename != "" {
				fmt.Printf(" (%s)", h.Blob.Filename)
			}
			fmt.Println()
		}
		body := strings.TrimSpace(h.Node.Content)
		if body != "" {
			fmt.Printf("   %s\n", truncate(strings.ReplaceAll(body, "\n", " "), 220))
		}
		fmt.Println()
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "linux":
		cmd = exec.Command("xdg-open", u)
	default:
		return
	}
	_ = cmd.Start()
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func firstCSV(s string) string {
	parts := splitCSV(s)
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func shortHash(h string) string {
	if len(h) <= 16 {
		return h
	}
	return h[:16]
}

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func configPathOrDefault(p string) string {
	if p != "" {
		return p
	}
	return client.DefaultConfigPath()
}

func printUsage() {
	fmt.Printf(`Grexie Recall Connected CLI (recall %s)

Operate on your Grexie Recall memory graph from local scripts, tools, and terminals:
  • Local host:   connects directly over recalld's user-owned 0600 Unix socket (%s)
  • Over SSH:     connects via OpenSSH socket forwarding (recall connect --ssh <host>)
  • Via Central:  pairs with recall.grexie.com using Passkey OAuth 2.1 (recall pair)

Global Flags (before or after subcommand):
  -d, --domain <slug>        Target isolated memory domain (e.g. work, personal)
  --json                     Emit machine-readable JSON for scripts & local tools
  -s, --socket <path>        Local user-owned recalld Unix domain socket
  --ssh <user@host>          Connect over SSH to a self-hosted recalld node
  --remote-socket <path>     Remote recalld Unix socket path over SSH (auto-detected)
  --remote-addr <host:port>  Remote recalld TCP address over SSH (fallback)
  --url <url>                Local recalld HTTP URL or central relay URL
  --token <gxr_...>          Scoped bearer token for central relay

Connection Commands:
  recall connect [--socket <path> | --ssh <host> | --url <local>] [-d work]
  recall pair [--relay https://recall.grexie.com] [--domains work,personal] [--token <gxr_...>]
  recall disconnect          Clear saved remote/SSH profile
  recall status              Show active connection, node health, stats, and domains

Memory & Search Commands:
  recall remember [-d work] [--title "..."] [--entities a,b] <text | ->
  recall search   [-d work] [--max-tokens 2000] [--history] <query>
  recall docs     [-d work] [--media pdf,csv] <query>
  recall link     [-d work] <from_id> <relation> <to_id>
  recall forget   [-d work] [--reason "..."] [--hard] <id>
  recall artifact <blob_id> [--page N | --sheet-range A1:F40 | --out file]
  recall ingest   [-d work] [--wait] <file> [file2 ...]

Domains, Graph & Moderation:
  recall domains [list | create <slug> [--wait] | policy <slug> <policy>]
  recall graph   [-d work] [--kind memory,entity] [--limit 100]
  recall update  <id> [--title ...] [--content ...]
  recall supersede <old_id> <new_id>
  recall merge   <source_id> <target_id>
  recall jobs    [-d work] [--limit 25]
  recall review  [list | approve <node|edge> <id> | reject <node|edge> <id>]
`, sentinel.Version, protocol.DefaultSocketPath())
}
