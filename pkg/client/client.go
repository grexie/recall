package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/grexie/recall/pkg/mcp"
	"github.com/grexie/recall/pkg/protocol"
)

// Options tunes client transport behavior.
type Options struct {
	Timeout   time.Duration
	SSHStderr io.Writer // optional writer for live SSH stderr messages (e.g. Vault approval prompts)
}

// Client operates on a Grexie Recall memory graph over a user-owned Unix socket, local HTTP, SSH tunnel, or a paired central relay.
type Client struct {
	cfg        Config
	httpClient *http.Client
	transport  *http.Transport
	sshTunnel  *sshUnixTunnel
	reqSeq     atomic.Int64
}

// HealthResponse summarizes liveness returned by recalld or the central relay.
type HealthResponse struct {
	OK             bool   `json:"ok"`
	Mode           string `json:"mode,omitempty"`
	Service        string `json:"service,omitempty"`
	Version        string `json:"version,omitempty"`
	NodeID         string `json:"node_id,omitempty"`
	NodeName       string `json:"node_name,omitempty"`
	SocketPath     string `json:"socket_path,omitempty"`
	Nodes          int    `json:"nodes,omitempty"`
	Edges          int    `json:"edges,omitempty"`
	Blobs          int    `json:"blobs,omitempty"`
	BlobBytes      int64  `json:"blob_bytes,omitempty"`
	PendingReviews int    `json:"pending_reviews,omitempty"`
	QueuedJobs     int    `json:"queued_jobs,omitempty"`
}

// CreateDomainResult captures either immediate creation (local/ssh) or a Passkey approval challenge (relay).
type CreateDomainResult struct {
	Created         bool                   `json:"created"`
	Domain          *protocol.DomainConfig `json:"domain,omitempty"`
	PasskeyRequired bool                   `json:"passkey_required,omitempty"`
	Status          string                 `json:"status,omitempty"`
	RequestID       string                 `json:"request_id,omitempty"`
	ApprovalURL     string                 `json:"approval_url,omitempty"`
	ExpiresAt       int64                  `json:"expires_at,omitempty"`
	GrantedToToken  bool                   `json:"granted_to_token,omitempty"`
	Message         string                 `json:"message,omitempty"`
}

// New constructs a connected Client for local, ssh, or relay mode.
func New(cfg Config, opts ...Options) (*Client, error) {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}

	if cfg.Mode == "" {
		switch {
		case cfg.SSHTarget != "":
			cfg.Mode = ModeSSH
		case cfg.Token != "":
			cfg.Mode = ModeRelay
		case cfg.SocketPath != "":
			cfg.Mode = ModeUnix
		default:
			cfg.Mode = ModeLocal
		}
	}

	tr := &http.Transport{
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	var sshTun *sshUnixTunnel

	switch cfg.Mode {
	case ModeUnix:
		if cfg.SocketPath == "" {
			cfg.SocketPath = protocol.DefaultSocketPath()
		}
		sockPath := cfg.SocketPath
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", sockPath)
		}
		cfg.URL = "http://recalld.local"
	case ModeLocal:
		if cfg.URL == "" {
			cfg.URL = DefaultLocalURL
		}
		cfg.URL = normalizeHTTPURL(cfg.URL)
	case ModeSSH:
		if cfg.SSHRemoteSocket != "" {
			tun, err := newSSHUnixTunnel(cfg, opt.SSHStderr)
			if err != nil {
				return nil, err
			}
			sshTun = tun
			tr.DialContext = tun.DialContext
			cfg.URL = "http://recalld.ssh"
		} else {
			if cfg.SSHRemoteAddr == "" {
				cfg.SSHRemoteAddr = DefaultSSHRemoteAddr
			}
			dialer, err := newSSHStdioDialer(cfg, opt.SSHStderr)
			if err != nil {
				return nil, err
			}
			tr.DialContext = dialer.DialContext
			tr.MaxConnsPerHost = 2
			tr.MaxIdleConnsPerHost = 1
			cfg.URL = "http://" + dialer.remoteAddr
		}
	case ModeRelay:
		if cfg.URL == "" {
			cfg.URL = DefaultRelayURL
		}
		cfg.URL = normalizeHTTPURL(cfg.URL)
		if cfg.Token == "" {
			return nil, fmt.Errorf("relay mode requires pairing with %s (run `recall pair --relay %s`)", cfg.URL, cfg.URL)
		}
	default:
		return nil, fmt.Errorf("unsupported connection mode %q", cfg.Mode)
	}

	return &Client{
		cfg:       cfg,
		transport: tr,
		sshTunnel: sshTun,
		httpClient: &http.Client{
			Transport: tr,
			Timeout:   timeout,
		},
	}, nil
}

// Close closes idle connections and tears down any managed SSH Unix-socket tunnel.
func (c *Client) Close() error {
	if c.transport != nil {
		c.transport.CloseIdleConnections()
	}
	if c.sshTunnel != nil {
		_ = c.sshTunnel.Close()
	}
	return nil
}

func (c *Client) Config() Config { return c.cfg }
func (c *Client) Mode() string   { return c.cfg.Mode }

func (c *Client) TargetLabel() string {
	switch c.cfg.Mode {
	case ModeUnix:
		return fmt.Sprintf("unix://%s (user-owned socket)", c.cfg.SocketPath)
	case ModeSSH:
		if c.cfg.SSHRemoteSocket != "" {
			return fmt.Sprintf("ssh://%s (unix:%s)", c.cfg.SSHTarget, c.cfg.SSHRemoteSocket)
		}
		return fmt.Sprintf("ssh://%s (%s)", c.cfg.SSHTarget, c.cfg.SSHRemoteAddr)
	case ModeRelay:
		return c.cfg.URL + " (paired relay)"
	default:
		return c.cfg.URL + " (local recalld)"
	}
}

func (c *Client) isDirectNode() bool {
	return c.cfg.Mode == ModeUnix || c.cfg.Mode == ModeLocal || c.cfg.Mode == ModeSSH
}

// Health calls GET /healthz on local recalld, SSH-tunneled recalld, or the central relay.
func (c *Client) Health(ctx context.Context) (*HealthResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.URL+"/healthz", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, c.wrapConnErr(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, formatHTTPError(resp, body)
	}
	var out HealthResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode healthz: %w", err)
	}
	return &out, nil
}

// Stats returns live node telemetry from local or SSH-tunneled recalld.
func (c *Client) Stats(ctx context.Context) (*protocol.SentinelStatsResponse, error) {
	if !c.isDirectNode() {
		return nil, errors.New("node stats are only available in local or ssh mode; use `status` or `domains` over a central relay")
	}
	var out protocol.SentinelStatsResponse
	if err := c.callLocalRPC(ctx, protocol.MethodSentinelStats, map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListDomains returns isolated memory domains (scoped to authorized domains in relay mode).
func (c *Client) ListDomains(ctx context.Context) ([]protocol.DomainConfig, error) {
	if c.isDirectNode() {
		var out protocol.ListDomainsResponse
		if err := c.callLocalRPC(ctx, protocol.MethodDomainList, map[string]any{}, &out); err != nil {
			return nil, err
		}
		return out.Domains, nil
	}
	var out struct {
		Domains           []protocol.DomainConfig `json:"domains"`
		AuthorizedDomains []string                `json:"authorized_domains"`
	}
	if err := c.callMCPTool(ctx, "list_domains", map[string]any{}, &out); err != nil {
		return nil, err
	}
	if len(out.Domains) == 0 && len(out.AuthorizedDomains) > 0 {
		for _, slug := range out.AuthorizedDomains {
			out.Domains = append(out.Domains, protocol.DomainConfig{
				Name:        slug,
				DisplayName: slug,
				Policy:      protocol.PolicyOpen,
			})
		}
	}
	return out.Domains, nil
}

// CreateDomain creates an isolated domain immediately in local/SSH mode, or initiates Passkey approval in relay mode.
func (c *Client) CreateDomain(ctx context.Context, req protocol.CreateDomainRequest) (*CreateDomainResult, error) {
	if c.isDirectNode() {
		var dom protocol.DomainConfig
		if err := c.callLocalRPC(ctx, protocol.MethodDomainCreate, req, &dom); err != nil {
			return nil, err
		}
		return &CreateDomainResult{
			Created: true,
			Status:  "created",
			Domain:  &dom,
			Message: fmt.Sprintf("Created isolated domain %q (%s)", dom.Name, dom.DisplayName),
		}, nil
	}
	var outcome mcp.DomainCreateOutcome
	args := map[string]any{
		"domain":       req.Name,
		"display_name": req.DisplayName,
		"description":  req.Description,
		"color":        req.Color,
		"policy":       req.Policy,
	}
	if err := c.callMCPTool(ctx, "create_domain", args, &outcome); err != nil {
		return nil, err
	}
	return &CreateDomainResult{
		Created:         outcome.Status == "approved",
		PasskeyRequired: outcome.Status == "passkey_required" || outcome.Status == "pending",
		Status:          outcome.Status,
		RequestID:       outcome.RequestID,
		ApprovalURL:     outcome.ApprovalURL,
		ExpiresAt:       outcome.ExpiresAt,
		GrantedToToken:  outcome.GrantedToToken,
		Message:         outcome.Message,
	}, nil
}

// PollDomainApproval checks the status of a pending Passkey domain approval request on the relay.
func (c *Client) PollDomainApproval(ctx context.Context, requestID string) (*CreateDomainResult, error) {
	if c.isDirectNode() {
		return nil, errors.New("Passkey domain approval polling only applies in relay mode")
	}
	var outcome mcp.DomainCreateOutcome
	if err := c.callMCPTool(ctx, "create_domain", map[string]any{"request_id": requestID}, &outcome); err != nil {
		return nil, err
	}
	return &CreateDomainResult{
		Created:         outcome.Status == "approved",
		PasskeyRequired: outcome.Status == "passkey_required" || outcome.Status == "pending",
		Status:          outcome.Status,
		RequestID:       outcome.RequestID,
		ApprovalURL:     outcome.ApprovalURL,
		ExpiresAt:       outcome.ExpiresAt,
		GrantedToToken:  outcome.GrantedToToken,
		Message:         outcome.Message,
	}, nil
}

// SetDomainPolicy updates a domain's write moderation policy (open, read_only, write_requires_review).
func (c *Client) SetDomainPolicy(ctx context.Context, domain, policy string) (*protocol.NamespacePolicyConfig, error) {
	if !c.isDirectNode() {
		return nil, errors.New("changing domain policies requires local or ssh access to recalld (or Web Memory Studio)")
	}
	var out protocol.NamespacePolicyConfig
	err := c.callLocalRPC(ctx, protocol.MethodNamespaceSetPolicy, protocol.SetNamespacePolicyRequest{
		Namespace: domain,
		Policy:    policy,
	}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Remember stores a memory/fact and extracts entity links inside the target domain.
func (c *Client) Remember(ctx context.Context, req protocol.RememberRequest) (*protocol.RememberResponse, error) {
	req.Namespace = c.resolveDomain(req.Namespace)
	var out protocol.RememberResponse
	if c.isDirectNode() {
		if err := c.callLocalRPC(ctx, protocol.MethodRemember, req, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	args := map[string]any{
		"text":   req.Text,
		"domain": req.Namespace,
	}
	if req.Title != "" {
		args["title"] = req.Title
	}
	if req.Kind != "" {
		args["kind"] = req.Kind
	}
	if len(req.Entities) > 0 {
		args["entities"] = req.Entities
	}
	if req.ValidFrom != nil {
		args["valid_from"] = *req.ValidFrom
	}
	if req.SupersedesID != "" {
		args["supersedes_id"] = req.SupersedesID
	}
	if req.Source != "" {
		args["source"] = req.Source
	}
	if req.TrustLevel != "" {
		args["trust_level"] = req.TrustLevel
	}
	if req.IdempotencyKey != "" {
		args["idempotency_key"] = req.IdempotencyKey
	}
	if err := c.callMCPTool(ctx, "remember", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Recall performs hybrid BM25 + vector + graph-hop memory search within one isolated domain.
func (c *Client) Recall(ctx context.Context, req protocol.RecallRequest) (*protocol.RecallResponse, error) {
	req.Namespace = c.resolveDomain(req.Namespace)
	var out protocol.RecallResponse
	if c.isDirectNode() {
		if err := c.callLocalRPC(ctx, protocol.MethodRecall, req, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	args := map[string]any{
		"query":  req.Query,
		"domain": req.Namespace,
	}
	if req.MaxTokens > 0 {
		args["max_tokens"] = req.MaxTokens
	}
	if req.IncludeHistory {
		args["include_history"] = true
	}
	if req.AtTime != nil {
		args["at_time"] = *req.AtTime
	}
	if err := c.callMCPTool(ctx, "recall", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SearchDocs searches ingested documents & multimodal anchors within one isolated domain.
func (c *Client) SearchDocs(ctx context.Context, req protocol.SearchDocsRequest) (*protocol.SearchDocsResponse, error) {
	req.Namespace = c.resolveDomain(req.Namespace)
	var out protocol.SearchDocsResponse
	if c.isDirectNode() {
		if err := c.callLocalRPC(ctx, protocol.MethodSearchDocs, req, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	args := map[string]any{
		"query":  req.Query,
		"domain": req.Namespace,
	}
	if len(req.MediaTypes) > 0 {
		args["media_types"] = req.MediaTypes
	}
	if req.MaxTokens > 0 {
		args["max_tokens"] = req.MaxTokens
	}
	if err := c.callMCPTool(ctx, "search_docs", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Link creates or supersedes a directed temporal edge between two nodes in the same domain.
func (c *Client) Link(ctx context.Context, req protocol.LinkRequest) (*protocol.LinkResponse, error) {
	req.Namespace = c.resolveDomain(req.Namespace)
	var out protocol.LinkResponse
	if c.isDirectNode() {
		if err := c.callLocalRPC(ctx, protocol.MethodLink, req, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	args := map[string]any{
		"from_id":  req.FromID,
		"relation": req.Relation,
		"to_id":    req.ToID,
		"domain":   req.Namespace,
	}
	if req.Weight != 0 {
		args["weight"] = req.Weight
	}
	if req.ValidFrom != nil {
		args["valid_from"] = *req.ValidFrom
	}
	if req.SupersedesEdgeID != "" {
		args["supersedes_edge_id"] = req.SupersedesEdgeID
	}
	if err := c.callMCPTool(ctx, "link", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Forget soft-deletes (invalidates) or hard-deletes a node or edge.
func (c *Client) Forget(ctx context.Context, req protocol.ForgetRequest) (*protocol.ForgetResponse, error) {
	req.Namespace = c.resolveDomain(req.Namespace)
	var out protocol.ForgetResponse
	if c.isDirectNode() {
		if err := c.callLocalRPC(ctx, protocol.MethodForget, req, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	args := map[string]any{
		"id":     req.ID,
		"domain": req.Namespace,
	}
	if req.Reason != "" {
		args["reason"] = req.Reason
	}
	if req.HardDelete {
		args["hard_delete"] = true
	}
	if err := c.callMCPTool(ctx, "forget", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetArtifact fetches a raw blob or anchored slice (lines, PDF page, slide, spreadsheet range, or time window).
func (c *Client) GetArtifact(ctx context.Context, req protocol.GetArtifactRequest) (*protocol.GetArtifactResponse, error) {
	var out protocol.GetArtifactResponse
	if c.isDirectNode() {
		if err := c.callLocalRPC(ctx, protocol.MethodGetArtifact, req, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	args := map[string]any{
		"blob_id": req.BlobID,
	}
	if req.Anchor != nil {
		args["anchor"] = req.Anchor
	}
	if req.MaxBytes > 0 {
		args["max_bytes"] = req.MaxBytes
	}
	if req.Raw {
		args["raw"] = true
	}
	if err := c.callMCPTool(ctx, "get_artifact", args, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// IngestFile reads a local file and queues it for content-addressed storage and multimodal extraction.
func (c *Client) IngestFile(ctx context.Context, filePath, domain, trustLevel, extractor string) (*protocol.IngestUploadResponse, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filePath, err)
	}
	filename := filepath.Base(filePath)
	mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename)))
	if mimeType == "" {
		mimeType = http.DetectContentType(raw)
	}
	return c.IngestBytes(ctx, filename, mimeType, domain, trustLevel, extractor, raw)
}

// IngestBytes uploads binary content to local/SSH recalld (/api/v1/studio/ingest) or the central relay (/v1/ingest).
func (c *Client) IngestBytes(ctx context.Context, filename, mimeType, domain, trustLevel, extractor string, data []byte) (*protocol.IngestUploadResponse, error) {
	domain = c.resolveDomain(domain)
	if trustLevel == "" {
		trustLevel = protocol.TrustUserVerified
	}
	if extractor == "" {
		extractor = "auto"
	}
	payload := map[string]any{
		"filename":    filename,
		"mime_type":   mimeType,
		"domain":      domain,
		"namespace":   domain,
		"trust_level": trustLevel,
		"extractor":   extractor,
		"data_base64": base64.StdEncoding.EncodeToString(data),
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := c.cfg.URL + "/api/v1/studio/ingest"
	if !c.isDirectNode() {
		endpoint = c.cfg.URL + "/v1/ingest"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, c.wrapConnErr(err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil, formatHTTPError(resp, respBody)
	}
	var out protocol.IngestUploadResponse
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("decode ingest response: %w", err)
	}
	return &out, nil
}

// ListIngestJobs lists asynchronous multimodal ingest jobs (local/SSH modes).
func (c *Client) ListIngestJobs(ctx context.Context, domain string, limit int) ([]protocol.IngestJob, error) {
	if !c.isDirectNode() {
		return nil, errors.New("listing ingest jobs requires local or ssh mode (or Web Memory Studio)")
	}
	var out protocol.ListIngestJobsResponse
	err := c.callLocalRPC(ctx, protocol.MethodIngestJobs, protocol.ListIngestJobsRequest{
		Namespace: domain,
		Limit:     limit,
	}, &out)
	if err != nil {
		return nil, err
	}
	return out.Jobs, nil
}

// GraphSnapshot retrieves a filtered temporal snapshot of nodes and edges (local/SSH modes).
func (c *Client) GraphSnapshot(ctx context.Context, req protocol.GraphSnapshotRequest) (*protocol.GraphSnapshotResponse, error) {
	if !c.isDirectNode() {
		return nil, errors.New("graph snapshots require local or ssh mode (use `recall` / `search` over a central relay)")
	}
	req.Namespace = c.resolveDomain(req.Namespace)
	var out protocol.GraphSnapshotResponse
	if err := c.callLocalRPC(ctx, protocol.MethodGraphSnapshot, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateNode modifies a node inline (local/SSH modes).
func (c *Client) UpdateNode(ctx context.Context, req protocol.UpdateNodeRequest) (*protocol.Node, error) {
	if !c.isDirectNode() {
		return nil, errors.New("inline node updates require local or ssh mode")
	}
	var out protocol.Node
	if err := c.callLocalRPC(ctx, protocol.MethodNodeUpdate, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SupersedeNode marks oldID superseded_by newID (local/SSH modes).
func (c *Client) SupersedeNode(ctx context.Context, oldID, newID string) (*protocol.Node, error) {
	if !c.isDirectNode() {
		return nil, errors.New("supersede requires local or ssh mode (or pass --supersedes to `remember`)")
	}
	var out protocol.Node
	if err := c.callLocalRPC(ctx, protocol.MethodNodeSupersede, protocol.SupersedeNodeRequest{
		OldID: oldID,
		NewID: newID,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MergeNodes merges sourceID into targetID (local/SSH modes).
func (c *Client) MergeNodes(ctx context.Context, sourceID, targetID string) (*protocol.Node, error) {
	if !c.isDirectNode() {
		return nil, errors.New("merge requires local or ssh mode")
	}
	var out protocol.Node
	if err := c.callLocalRPC(ctx, protocol.MethodNodeMerge, protocol.MergeNodesRequest{
		SourceID: sourceID,
		TargetID: targetID,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListReviews returns pending items waiting for moderation (local/SSH modes).
func (c *Client) ListReviews(ctx context.Context) (*protocol.ReviewQueueResponse, error) {
	if !c.isDirectNode() {
		return nil, errors.New("review queue moderation requires local or ssh mode (or Web Memory Studio)")
	}
	var out protocol.ReviewQueueResponse
	if err := c.callLocalRPC(ctx, protocol.MethodReviewList, map[string]any{}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DecideReview approves or rejects a pending node or edge (local/SSH modes).
func (c *Client) DecideReview(ctx context.Context, req protocol.ReviewDecisionRequest) error {
	if !c.isDirectNode() {
		return errors.New("review decisions require local or ssh mode (or Web Memory Studio)")
	}
	return c.callLocalRPC(ctx, protocol.MethodReviewDecide, req, nil)
}

// --- Internal Transport Helpers ---

func (c *Client) resolveDomain(domain string) string {
	d := strings.TrimSpace(domain)
	if d != "" {
		return d
	}
	if strings.TrimSpace(c.cfg.DefaultDomain) != "" {
		return strings.TrimSpace(c.cfg.DefaultDomain)
	}
	if len(c.cfg.Domains) > 0 {
		return c.cfg.Domains[0]
	}
	return "personal"
}

func (c *Client) callLocalRPC(ctx context.Context, method string, params any, out any) error {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	envelope, err := json.Marshal(map[string]any{
		"method": method,
		"params": json.RawMessage(rawParams),
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+"/api/v1/studio/rpc", bytes.NewReader(envelope))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.wrapConnErr(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 400 {
		return formatHTTPError(resp, body)
	}
	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("decode rpc %s response: %w", method, err)
		}
	}
	return nil
}

func (c *Client) callMCPTool(ctx context.Context, toolName string, args map[string]any, out any) error {
	id := c.reqSeq.Add(1)
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+"/mcp", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.wrapConnErr(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 400 {
		return formatHTTPError(resp, body)
	}

	var rpcResp struct {
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
			Content           []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return fmt.Errorf("decode mcp %s response: %w", toolName, err)
	}
	if rpcResp.Error != nil {
		return fmt.Errorf("mcp error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	if rpcResp.Result.IsError {
		msg := "mcp tool returned error"
		if len(rpcResp.Result.Content) > 0 && rpcResp.Result.Content[0].Text != "" {
			msg = rpcResp.Result.Content[0].Text
		}
		return errors.New(msg)
	}
	if out != nil && len(rpcResp.Result.StructuredContent) > 0 {
		if err := json.Unmarshal(rpcResp.Result.StructuredContent, out); err != nil {
			return fmt.Errorf("decode mcp %s structuredContent: %w", toolName, err)
		}
	}
	return nil
}

func (c *Client) wrapConnErr(err error) error {
	switch c.cfg.Mode {
	case ModeUnix:
		return fmt.Errorf("could not connect to local recalld Unix socket at %s: %w\n  Tip: start recalld locally, connect over SSH (`recall connect --ssh <host>`), or pair with central (`recall pair`)", c.cfg.SocketPath, err)
	case ModeLocal:
		return fmt.Errorf("could not connect to local recalld at %s: %w\n  Tip: start recalld locally, connect over SSH (`recall connect --ssh <host>`), or pair with central (`recall pair`)", c.cfg.URL, err)
	case ModeSSH:
		target := c.cfg.SSHRemoteAddr
		if c.cfg.SSHRemoteSocket != "" {
			target = "unix:" + c.cfg.SSHRemoteSocket
		}
		return fmt.Errorf("ssh connection to recalld on %s (%s) failed: %w", c.cfg.SSHTarget, target, err)
	default:
		return fmt.Errorf("request to relay %s failed: %w", c.cfg.URL, err)
	}
}

func formatHTTPError(resp *http.Response, body []byte) error {
	var apiErr struct {
		Error             string `json:"error"`
		ErrorDescription  string `json:"error_description"`
		RetryAfterSeconds int    `json:"retry_after_seconds"`
	}
	if json.Unmarshal(body, &apiErr) == nil {
		if apiErr.Error != "" {
			msg := apiErr.Error
			if apiErr.ErrorDescription != "" {
				msg += ": " + apiErr.ErrorDescription
			}
			if resp.StatusCode == http.StatusTooManyRequests {
				if ra := resp.Header.Get("Retry-After"); ra != "" {
					return fmt.Errorf("HTTP 429 (retry after %ss): %s", ra, msg)
				}
			}
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
		}
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed != "" {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, trimmed)
	}
	return fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status)
}
