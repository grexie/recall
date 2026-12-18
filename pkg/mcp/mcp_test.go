package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/grexie/recall/pkg/ingest"
	"github.com/grexie/recall/pkg/mcp"
	"github.com/grexie/recall/pkg/sentinel"
)

func TestMCPMultiDomainIsolationAndBoundaries(t *testing.T) {
	ctx := context.Background()
	node, err := sentinel.NewNode(sentinel.Config{
		DataDir: t.TempDir(),
		ExtractorConfig: ingest.ExtractorConfig{
			DefaultMode: "local",
		},
	})
	if err != nil {
		t.Fatalf("new node: %v", err)
	}
	defer node.Close()

	srv := mcp.NewServer("test-recall", "1.0.0")

	// 1. tools/list includes list_domains, create_domain, and all 6 core memory tools (8 total).
	listResp, err := srv.HandleJSONRPC(ctx, node.Handler(), mcp.AuthScope{}, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	var parsed struct {
		Result struct {
			Tools []mcp.ToolDefinition `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listResp, &parsed); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(parsed.Result.Tools) != 8 {
		t.Fatalf("expected 8 MCP tools (6 core + list_domains + create_domain), got %d", len(parsed.Result.Tools))
	}

	// 2. Multi-domain token authorizes ["work", "personal"] ONLY — rejects "secret-subject".
	scope := mcp.AuthScope{
		Domains:     []string{"work", "personal"},
		Permissions: map[string]bool{"read:memory": true, "write:memory": true},
		AgentScoped: true,
	}
	denyResp, _ := srv.HandleJSONRPC(ctx, node.Handler(), scope, []byte(`{
		"jsonrpc":"2.0","id":2,"method":"tools/call",
		"params":{"name":"remember","arguments":{"text":"secret","domain":"secret-subject"}}
	}`))
	if !strings.Contains(string(denyResp), `"isError":true`) {
		t.Fatalf("expected unauthorized domain denial, got %s", string(denyResp))
	}

	// 3. Omitting domain on a multi-domain token must prompt for explicit domain (never mix memories!).
	ambigResp, _ := srv.HandleJSONRPC(ctx, node.Handler(), scope, []byte(`{
		"jsonrpc":"2.0","id":22,"method":"tools/call",
		"params":{"name":"recall","arguments":{"query":"Traefik"}}
	}`))
	if !strings.Contains(string(ambigResp), `"isError":true`) {
		t.Fatalf("expected explicit domain requirement on multi-domain token, got %s", string(ambigResp))
	}

	// 4. Write separate memories to "work" and "personal" and verify zero leakage across domains.
	_, _ = srv.HandleJSONRPC(ctx, node.Handler(), scope, []byte(`{
		"jsonrpc":"2.0","id":3,"method":"tools/call",
		"params":{"name":"remember","arguments":{"text":"Work Swarm runs Traefik TLS 1.3 at recall.grexie.com.","domain":"work","entities":["Traefik"]}}
	}`))
	_, _ = srv.HandleJSONRPC(ctx, node.Handler(), scope, []byte(`{
		"jsonrpc":"2.0","id":4,"method":"tools/call",
		"params":{"name":"remember","arguments":{"text":"Personal holiday itinerary in Kyoto in April.","domain":"personal","entities":["Kyoto"]}}
	}`))

	// Querying "work" for "Kyoto" must NOT return personal memory!
	workRec, _ := srv.HandleJSONRPC(ctx, node.Handler(), scope, []byte(`{
		"jsonrpc":"2.0","id":5,"method":"tools/call",
		"params":{"name":"recall","arguments":{"query":"Kyoto holiday","domain":"work","max_tokens":512}}
	}`))
	if !strings.Contains(string(workRec), "hits=0") || strings.Contains(string(workRec), "itinerary") {
		t.Fatalf("cross-domain memory leak detected! work recall saw personal memory: %s", string(workRec))
	}

	// Querying "work" for "Traefik" returns work memory wrapped in prompt-injection boundary tags.
	recResp, _ := srv.HandleJSONRPC(ctx, node.Handler(), scope, []byte(`{
		"jsonrpc":"2.0","id":6,"method":"tools/call",
		"params":{"name":"recall","arguments":{"query":"Traefik TLS","domain":"work","max_tokens":512}}
	}`))
	s := string(recResp)
	if !strings.Contains(s, "RECALL DATA BOUNDARY") || !strings.Contains(s, "<recall_memory_data") || !strings.Contains(s, `domain=\"work\"`) {
		t.Fatalf("expected prompt-injection data boundary tags with domain in recall response: %s", s)
	}
}
