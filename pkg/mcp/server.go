package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/grexie/recall/pkg/protocol"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server serves MCP JSON-RPC 2.0 over Streamable HTTP, legacy SSE (/sse + /message), and stdio.
type Server struct {
	serverName string
	version    string
	domains    DomainController
	sseMu      sync.Mutex
	sseClients map[string]chan []byte
}

func NewServer(name, version string) *Server {
	if name == "" {
		name = "grexie-recall"
	}
	if version == "" {
		version = "1.0.0"
	}
	return &Server{
		serverName: name,
		version:    version,
		sseClients: make(map[string]chan []byte),
	}
}

// SetDomainController attaches node-1's Passkey-gated domain controller for MCP domain creation.
func (s *Server) SetDomainController(dc DomainController) {
	s.domains = dc
}

// HandleJSONRPC evaluates one MCP JSON-RPC 2.0 request and returns nil for notifications.
func (s *Server) HandleJSONRPC(ctx context.Context, disp Dispatcher, scope AuthScope, raw []byte) ([]byte, error) {
	var req jsonRPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return marshalResp(jsonRPCResponse{
			JSONRPC: "2.0",
			Error:   &jsonRPCError{Code: -32700, Message: "parse error: " + err.Error()},
		})
	}

	if req.Method == "notifications/initialized" || (len(req.ID) == 0 && req.Method != "initialize") {
		return nil, nil
	}

	switch req.Method {
	case "initialize":
		return marshalResp(jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{"listChanged": false},
				},
				"serverInfo": map[string]any{
					"name":    s.serverName,
					"version": s.version,
				},
			},
		})
	case "ping":
		return marshalResp(jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}})
	case "tools/list":
		return marshalResp(jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": Tools()},
		})
	case "resources/list":
		return marshalResp(jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"resources": []any{}},
		})
	case "prompts/list":
		return marshalResp(jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"prompts": []any{}},
		})
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return marshalResp(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32602, Message: "invalid tool call params"},
			})
		}
		text, structured, toolErr := s.callTool(ctx, disp, scope, params.Name, params.Arguments)
		if toolErr != nil {
			return marshalResp(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]any{{"type": "text", "text": toolErr.Error()}},
				},
			})
		}
		result := map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		}
		if structured != nil {
			result["structuredContent"] = structured
		}
		return marshalResp(jsonRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
	default:
		return marshalResp(jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("method %q not found", req.Method)},
		})
	}
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (s *Server) callTool(ctx context.Context, disp Dispatcher, scope AuthScope, name string, args json.RawMessage) (string, any, error) {
	if len(args) == 0 {
		args = []byte("{}")
	}
	switch name {
	case "list_domains":
		var resp protocol.ListDomainsResponse
		if err := disp.Dispatch(ctx, protocol.MethodDomainList, map[string]any{}, &resp); err != nil {
			return "", nil, err
		}
		visible := make([]protocol.DomainConfig, 0, len(resp.Domains))
		for _, d := range resp.Domains {
			if scope.AllowsDomain(d.Name) {
				visible = append(visible, d)
			}
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Authorized isolated memory domains (%d):\n", len(visible)))
		for _, d := range visible {
			sb.WriteString(fmt.Sprintf("- %s (%s): %d nodes, %d edges, policy=%s", d.Name, d.DisplayName, d.NodeCount, d.EdgeCount, d.Policy))
			if d.Description != "" {
				sb.WriteString(" — " + d.Description)
			}
			sb.WriteByte('\n')
		}
		if len(visible) == 0 && len(scope.Domains) > 0 {
			sb.WriteString("Authorized domain slugs (empty): " + strings.Join(scope.Domains, ", "))
		}
		return strings.TrimSpace(sb.String()), map[string]any{
			"domains":            visible,
			"authorized_domains": scope.Domains,
		}, nil

	case "create_domain":
		var req DomainCreateRequest
		if err := json.Unmarshal(args, &req); err != nil {
			return "", nil, err
		}
		// When running behind node-1 relay, domain creation by MCP clients ALWAYS requires Passkey authentication!
		if s.domains != nil {
			if err := scope.AllowsPermission("domains:create"); err != nil {
				// Also permit if token has write:memory (unless explicitly restricted)
				if werr := scope.AllowsPermission("write:memory"); werr != nil {
					return "", nil, err
				}
			}
			outcome, err := s.domains.CreateDomainViaPasskey(ctx, scope, req)
			if err != nil {
				return "", nil, err
			}
			return outcome.Message, outcome, nil
		}
		// Local sentinel stdio/LAN mode (no relay): require explicit local creation or inform about passkey mode.
		if scope.AgentScoped {
			return "", nil, fmt.Errorf("creating a domain from an external MCP client requires Passkey authentication on the central relay")
		}
		var dom protocol.DomainConfig
		if err := disp.Dispatch(ctx, protocol.MethodDomainCreate, protocol.CreateDomainRequest{
			Name:        req.Domain,
			DisplayName: req.DisplayName,
			Description: req.Description,
			Color:       req.Color,
			Policy:      req.Policy,
		}, &dom); err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("Created local isolated domain %q (%s)", dom.Name, dom.DisplayName), dom, nil

	case "remember":
		var rawReq struct {
			protocol.RememberRequest
			Domain string `json:"domain,omitempty"`
		}
		if err := json.Unmarshal(args, &rawReq); err != nil {
			return "", nil, err
		}
		if err := scope.AllowsPermission("write:memory"); err != nil {
			return "", nil, err
		}
		domain, err := scope.ResolveDomain(firstNonEmpty(rawReq.Domain, rawReq.Namespace))
		if err != nil {
			return "", nil, err
		}
		req := rawReq.RememberRequest
		req.Namespace = domain
		req.AgentScoped = scope.AgentScoped
		var resp protocol.RememberResponse
		if err := disp.Dispatch(ctx, protocol.MethodRemember, req, &resp); err != nil {
			return "", nil, err
		}
		status := "stored"
		if resp.PendingReview {
			status = "queued_for_review"
		} else if resp.Deduplicated {
			status = "deduplicated"
		}
		return fmt.Sprintf("Memory %s (id=%s, domain=%s, entities=%d, edges=%d)",
			status, resp.Node.ID, resp.Node.Namespace, len(resp.EntityNodes), len(resp.Edges)), resp, nil

	case "recall":
		var rawReq struct {
			protocol.RecallRequest
			Domain string `json:"domain,omitempty"`
		}
		if err := json.Unmarshal(args, &rawReq); err != nil {
			return "", nil, err
		}
		if err := scope.AllowsPermission("read:memory"); err != nil {
			return "", nil, err
		}
		domain, err := scope.ResolveDomain(firstNonEmpty(rawReq.Domain, rawReq.Namespace))
		if err != nil {
			return "", nil, err
		}
		req := rawReq.RecallRequest
		req.Namespace = domain
		var resp protocol.RecallResponse
		if err := disp.Dispatch(ctx, protocol.MethodRecall, req, &resp); err != nil {
			return "", nil, err
		}
		return WrapRetrievedHits("recall", domain, resp.Query, resp.Hits, resp.TotalTokens, resp.BudgetTokens, resp.Truncated), resp, nil

	case "search_docs":
		var rawReq struct {
			protocol.SearchDocsRequest
			Domain string `json:"domain,omitempty"`
		}
		if err := json.Unmarshal(args, &rawReq); err != nil {
			return "", nil, err
		}
		if err := scope.AllowsPermission("read:memory"); err != nil {
			return "", nil, err
		}
		domain, err := scope.ResolveDomain(firstNonEmpty(rawReq.Domain, rawReq.Namespace))
		if err != nil {
			return "", nil, err
		}
		req := rawReq.SearchDocsRequest
		req.Namespace = domain
		var resp protocol.SearchDocsResponse
		if err := disp.Dispatch(ctx, protocol.MethodSearchDocs, req, &resp); err != nil {
			return "", nil, err
		}
		return WrapRetrievedHits("search_docs", domain, resp.Query, resp.Hits, resp.TotalTokens, resp.BudgetTokens, resp.Truncated), resp, nil

	case "link":
		var rawReq struct {
			protocol.LinkRequest
			Domain string `json:"domain,omitempty"`
		}
		if err := json.Unmarshal(args, &rawReq); err != nil {
			return "", nil, err
		}
		if err := scope.AllowsPermission("write:memory"); err != nil {
			return "", nil, err
		}
		domain, err := scope.ResolveDomain(firstNonEmpty(rawReq.Domain, rawReq.Namespace))
		if err != nil {
			return "", nil, err
		}
		req := rawReq.LinkRequest
		req.Namespace = domain
		req.AgentScoped = scope.AgentScoped
		var resp protocol.LinkResponse
		if err := disp.Dispatch(ctx, protocol.MethodLink, req, &resp); err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("Edge created in domain %q (id=%s, %s -[%s]-> %s, pending_review=%v)",
			domain, resp.Edge.ID, resp.Edge.FromNode, resp.Edge.Relation, resp.Edge.ToNode, resp.PendingReview), resp, nil

	case "forget":
		var rawReq struct {
			protocol.ForgetRequest
			Domain string `json:"domain,omitempty"`
		}
		if err := json.Unmarshal(args, &rawReq); err != nil {
			return "", nil, err
		}
		if err := scope.AllowsPermission("write:memory"); err != nil {
			return "", nil, err
		}
		domain, err := scope.ResolveDomain(firstNonEmpty(rawReq.Domain, rawReq.Namespace))
		if err != nil {
			return "", nil, err
		}
		req := rawReq.ForgetRequest
		req.Namespace = domain
		var resp protocol.ForgetResponse
		if err := disp.Dispatch(ctx, protocol.MethodForget, req, &resp); err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("Forgotten %s %s in domain %q (hard_delete=%v)", resp.Kind, resp.ID, domain, resp.HardDelete), resp, nil

	case "get_artifact":
		var req protocol.GetArtifactRequest
		if err := json.Unmarshal(args, &req); err != nil {
			return "", nil, err
		}
		if err := scope.AllowsPermission("read:blobs"); err != nil {
			return "", nil, err
		}
		var resp protocol.GetArtifactResponse
		if err := disp.Dispatch(ctx, protocol.MethodGetArtifact, req, &resp); err != nil {
			return "", nil, err
		}
		if !scope.AllowsDomain(resp.Blob.Namespace) {
			return "", nil, fmt.Errorf("artifact belongs to domain %q which is not authorized for this MCP token", resp.Blob.Namespace)
		}
		return WrapArtifactResponse(resp), resp, nil

	default:
		return "", nil, fmt.Errorf("unknown tool %q", name)
	}
}

// ServeStreamableHTTP handles MCP Streamable HTTP (POST JSON-RPC, GET SSE stream, DELETE session close).
func (s *Server) ServeStreamableHTTP(w http.ResponseWriter, r *http.Request, disp Dispatcher, scope AuthScope) {
	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet:
		// MCP 2025-03-26 Streamable HTTP: keep an optional server-push SSE stream open cleanly
		// so clients never enter a 405 reconnect loop.
		flusher, ok := w.(http.Flusher)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		_, _ = w.Write([]byte(": connected\n\n"))
		flusher.Flush()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				_, _ = w.Write([]byte(": keepalive\n\n"))
				flusher.Flush()
			}
		}
	case http.MethodPost:
		// handled below
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	if sid := r.Header.Get("Mcp-Session-Id"); sid != "" {
		w.Header().Set("Mcp-Session-Id", sid)
	} else {
		w.Header().Set("Mcp-Session-Id", uuid.New().String())
	}

	// Support JSON-RPC batch arrays in addition to single request objects.
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			http.Error(w, "invalid batch json", http.StatusBadRequest)
			return
		}
		var out []json.RawMessage
		for _, item := range batch {
			rb, err := s.HandleJSONRPC(r.Context(), disp, scope, item)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if rb != nil {
				out = append(out, rb)
			}
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		respBytes, _ := json.Marshal(out)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respBytes)
		return
	}

	respBytes, err := s.HandleJSONRPC(r.Context(), disp, scope, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if respBytes == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respBytes)
}

// ServeSSE establishes an SSE stream for MCP clients and advertises the companion POST message endpoint.
func (s *Server) ServeSSE(w http.ResponseWriter, r *http.Request, messagePath string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	sessionID := uuid.New().String()
	ch := make(chan []byte, 32)
	s.sseMu.Lock()
	s.sseClients[sessionID] = ch
	s.sseMu.Unlock()
	defer func() {
		s.sseMu.Lock()
		delete(s.sseClients, sessionID)
		s.sseMu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	fmt.Fprintf(w, "event: endpoint\ndata: %s?sessionId=%s\n\n", messagePath, sessionID)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(msg))
			flusher.Flush()
		}
	}
}

// ServeSSEMessage receives POSTed JSON-RPC frames for an active SSE session.
func (s *Server) ServeSSEMessage(w http.ResponseWriter, r *http.Request, disp Dispatcher, scope AuthScope) {
	sessionID := r.URL.Query().Get("sessionId")
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	respBytes, err := s.HandleJSONRPC(r.Context(), disp, scope, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if respBytes != nil && sessionID != "" {
		s.sseMu.Lock()
		ch, ok := s.sseClients[sessionID]
		s.sseMu.Unlock()
		if ok {
			select {
			case ch <- respBytes:
			default:
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if respBytes != nil {
		_, _ = w.Write(respBytes)
	}
}

// ServeStdio runs the MCP server over newline-delimited JSON-RPC on stdin/stdout for local dogfooding.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer, disp Dispatcher) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		respBytes, err := s.HandleJSONRPC(ctx, disp, AuthScope{}, line)
		if err != nil {
			return err
		}
		if respBytes != nil {
			if _, err := w.Write(append(respBytes, '\n')); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func marshalResp(resp jsonRPCResponse) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(resp); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
