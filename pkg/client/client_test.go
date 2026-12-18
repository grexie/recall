package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/grexie/recall/pkg/mcp"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/grexie/recall/pkg/sentinel"
)

func TestClientLocalUnixSocketSecurityAndOperations(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use /tmp short path so Unix socket stays safely below macOS's 104-byte sun_path limit.
	tmpDir, err := os.MkdirTemp("/tmp", "recall-sock-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	sockPath := filepath.Join(tmpDir, "run", "recalld.sock")
	node, err := sentinel.NewNode(sentinel.Config{
		DataDir:      filepath.Join(tmpDir, "data"),
		NodeName:     "test-local",
		SocketPath:   sockPath,
		LocalMCPAddr: "", // Unix-socket-only zero-TCP test!
	})
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	defer node.Close()

	runErr := make(chan error, 1)
	go func() {
		runErr <- node.Run(ctx)
	}()

	// Wait for secure Unix socket to bind.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if fi, err := os.Stat(sockPath); err == nil && fi.Mode()&os.ModeSocket != 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Verify 0700 parent dir & 0600 user-owned socket permissions.
	dirInfo, err := os.Stat(filepath.Dir(sockPath))
	if err != nil {
		t.Fatalf("stat socket dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("expected socket dir perm 0700, got %04o", perm)
	}
	sockInfo, err := os.Lstat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := sockInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected socket perm 0600, got %04o", perm)
	}
	if st, ok := sockInfo.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		t.Fatalf("expected socket owned by uid %d, got %d", os.Geteuid(), st.Uid)
	}

	c, err := New(Config{
		Mode:          ModeUnix,
		SocketPath:    sockPath,
		DefaultDomain: "work",
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	defer c.Close()

	health, err := c.Health(ctx)
	if err != nil || !health.OK {
		t.Fatalf("Health failed: %+v err=%v", health, err)
	}
	if health.SocketPath != sockPath {
		t.Fatalf("expected socket_path=%s, got %s", sockPath, health.SocketPath)
	}

	domRes, err := c.CreateDomain(ctx, protocol.CreateDomainRequest{
		Name:        "research",
		DisplayName: "Research",
		Description: "Isolated research notes",
		Policy:      protocol.PolicyOpen,
	})
	if err != nil || !domRes.Created {
		t.Fatalf("CreateDomain failed: %+v err=%v", domRes, err)
	}

	mem, err := c.Remember(ctx, protocol.RememberRequest{
		Title:     "Unix Socket Security",
		Text:      "recalld serves a user-owned 0600 Unix domain socket inside a 0700 directory.",
		Namespace: "research",
		Entities:  []string{"recalld", "Unix Socket"},
		Source:    "unit-test",
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}

	rec, err := c.Recall(ctx, protocol.RecallRequest{
		Query:     "Unix domain socket",
		Namespace: "research",
		MaxTokens: 1000,
	})
	if err != nil || len(rec.Hits) == 0 {
		t.Fatalf("Recall failed: %+v err=%v", rec, err)
	}
	if rec.Hits[0].Node.ID != mem.Node.ID {
		t.Fatalf("expected top hit %s, got %s", mem.Node.ID, rec.Hits[0].Node.ID)
	}

	// Verify domain isolation via client: searching "work" must not leak "research".
	workRec, err := c.Recall(ctx, protocol.RecallRequest{
		Query:     "Unix domain socket",
		Namespace: "work",
	})
	if err != nil {
		t.Fatalf("Recall work: %v", err)
	}
	if len(workRec.Hits) != 0 {
		t.Fatalf("expected 0 hits in isolated work domain, got %d", len(workRec.Hits))
	}

	// Ingest a text document via client and fetch artifact slice.
	up, err := c.IngestBytes(ctx, "notes.md", "text/markdown", "research", protocol.TrustUserVerified, "local", []byte("line one\nrecall cli unix socket test\nline three\n"))
	if err != nil || up.BlobID == "" {
		t.Fatalf("IngestBytes: %+v err=%v", up, err)
	}
	art, err := c.GetArtifact(ctx, protocol.GetArtifactRequest{BlobID: up.BlobID})
	if err != nil || !strings.Contains(art.SliceText, "recall cli unix socket test") {
		t.Fatalf("GetArtifact: %+v err=%v", art, err)
	}

	// Verify shutdown cleans up the Unix socket file.
	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("node.Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for node shutdown")
	}
	if _, err := os.Lstat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket %s removed on shutdown, err=%v", sockPath, err)
	}
}

func TestClientRelayMCPAndOAuthPairing(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	node, err := sentinel.NewNode(sentinel.Config{
		DataDir:  tmpDir,
		NodeName: "relay-backed",
	})
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	defer node.Close()

	mcpSrv := mcp.NewServer("grexie-recall-test", "1.0.0")
	const issuedToken = "gxr_test_paired_token_12345"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"service":"grexie-recall-central","version":"1.0.0"}`))
		case "/oauth/register":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"client_id":"mcp_test_cli"}`))
		case "/oauth/token":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": issuedToken,
				"token_type":   "Bearer",
				"expires_in":   7776000,
				"domains":      []string{"work"},
			})
		case "/mcp":
			if r.Header.Get("Authorization") != "Bearer "+issuedToken {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			scope := mcp.AuthScope{
				AccountID:   "acc_1",
				TokenID:     "tok_1",
				TokenName:   "recall-cli",
				Domains:     []string{"work"},
				Permissions: map[string]bool{
					"read:memory":  true,
					"write:memory": true,
					"read:blobs":   true,
					"ingest:blobs": true,
				},
				AgentScoped: true,
			}
			mcpSrv.ServeStreamableHTTP(w, r, node.Handler(), scope)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Exercise the full OAuth 2.1 PKCE browser callback pairing flow in-process.
	pairedCfg, err := PairWithRelayOAuth(ctx, PairOptions{
		RelayURL:   srv.URL,
		ClientName: "test-cli",
		Domains:    []string{"work"},
		OnAuthURL: func(authURL string) {
			go func() {
				// Simulate the browser completing Passkey consent and redirecting to the loopback callback.
				u, _ := http.NewRequest(http.MethodGet, authURL, nil)
				q := u.URL.Query()
				cbURL := fmt.Sprintf("%s?code=gxc_demo_code&state=%s", q.Get("redirect_uri"), q.Get("state"))
				resp, err := http.Get(cbURL)
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
		},
	})
	if err != nil {
		t.Fatalf("PairWithRelayOAuth: %v", err)
	}
	if pairedCfg.Mode != ModeRelay || pairedCfg.Token != issuedToken || pairedCfg.DefaultDomain != "work" {
		t.Fatalf("unexpected paired config: %+v", pairedCfg)
	}

	c, err := New(*pairedCfg)
	if err != nil {
		t.Fatalf("New relay client: %v", err)
	}
	defer c.Close()

	if _, err := c.Remember(ctx, protocol.RememberRequest{
		Title: "Remote Relay Fact",
		Text:  "Paired recall CLI operates cleanly over MCP with scoped domain tokens.",
	}); err != nil {
		t.Fatalf("relay Remember: %v", err)
	}

	hits, err := c.Recall(ctx, protocol.RecallRequest{Query: "scoped domain tokens"})
	if err != nil || len(hits.Hits) == 0 {
		t.Fatalf("relay Recall: %+v err=%v", hits, err)
	}
}

func TestClientSSHTunnelTCPStdio(t *testing.T) {
	ctx := context.Background()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"mode":"standalone","node_id":"nd_ssh_test","node_name":"remote-box","nodes":7,"edges":12}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()

	// Create a tiny fake `ssh` script that mimics `ssh -T ... -W host:port -- target` using python3 sockets.
	tmpDir := t.TempDir()
	fakeSSH := filepath.Join(tmpDir, "fake-ssh")
	bridge := `#!/usr/bin/env python3
import os, sys, socket, select
args = sys.argv[1:]
idx = args.index("-W")
host, port = args[idx+1].rsplit(":", 1)
s = socket.create_connection((host, int(port)))
in_fd = sys.stdin.fileno()
out_fd = sys.stdout.fileno()
s_fd = s.fileno()
open_in = True
while True:
    watch = [s_fd] + ([in_fd] if open_in else [])
    r, _, _ = select.select(watch, [], [])
    if in_fd in r:
        chunk = os.read(in_fd, 65536)
        if not chunk:
            open_in = False
            try: s.shutdown(socket.SHUT_WR)
            except OSError: pass
        else:
            s.sendall(chunk)
    if s_fd in r:
        chunk = s.recv(65536)
        if not chunk:
            break
        os.write(out_fd, chunk)
`
	if err := os.WriteFile(fakeSSH, []byte(bridge), 0o755); err != nil {
		t.Fatal(err)
	}

	c, err := New(Config{
		Mode:          ModeSSH,
		SSHTarget:     "test-host",
		SSHRemoteAddr: ln.Addr().String(),
		SSHBinary:     fakeSSH,
	})
	if err != nil {
		t.Fatalf("New ssh client: %v", err)
	}
	defer c.Close()

	h, err := c.Health(ctx)
	if err != nil {
		t.Fatalf("SSH Health failed: %v", err)
	}
	if !h.OK || h.NodeName != "remote-box" || h.Nodes != 7 {
		t.Fatalf("unexpected health over ssh: %+v", h)
	}
}

func TestClientSSHTunnelUnixSocketForward(t *testing.T) {
	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("/tmp", "recall-ssh-unix-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	remoteSock := filepath.Join(tmpDir, "remote.sock")
	ln, err := net.Listen("unix", remoteSock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"mode":"standalone","node_id":"nd_ssh_unix","node_name":"remote-unix-box","nodes":42,"edges":84}`))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()

	// Fake ssh script mimicking `ssh -T -N ... -L localSock:remoteSock -- target`.
	fakeSSH := filepath.Join(tmpDir, "fake-ssh-unix")
	bridge := `#!/usr/bin/env python3
import os, sys, socket, threading
args = sys.argv[1:]
idx = args.index("-L")
local_sock, remote_sock = args[idx+1].split(":", 1)
if os.path.exists(local_sock):
    os.unlink(local_sock)
srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
srv.bind(local_sock)
srv.listen(8)

def pipe(a, b):
    try:
        while True:
            data = a.recv(65536)
            if not data:
                break
            b.sendall(data)
    except OSError:
        pass
    finally:
        try: b.shutdown(socket.SHUT_WR)
        except OSError: pass

while True:
    c, _ = srv.accept()
    r = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    r.connect(remote_sock)
    threading.Thread(target=pipe, args=(c, r), daemon=True).start()
    threading.Thread(target=pipe, args=(r, c), daemon=True).start()
`
	if err := os.WriteFile(fakeSSH, []byte(bridge), 0o755); err != nil {
		t.Fatal(err)
	}

	c, err := New(Config{
		Mode:            ModeSSH,
		SSHTarget:       "test-unix-host",
		SSHRemoteSocket: remoteSock,
		SSHBinary:       fakeSSH,
	})
	if err != nil {
		t.Fatalf("New ssh unix client: %v", err)
	}
	defer c.Close()

	h, err := c.Health(ctx)
	if err != nil {
		t.Fatalf("SSH Unix socket Health failed: %v", err)
	}
	if !h.OK || h.NodeName != "remote-unix-box" || h.Nodes != 42 {
		t.Fatalf("unexpected health over ssh unix forward: %+v", h)
	}
}
