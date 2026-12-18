package sentinel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/grexie/recall/pkg/protocol"
	"github.com/hashicorp/yamux"
)

// TunnelManager maintains N >= 2 redundant outbound WebSockets to node-1 with yamux multiplexing,
// 20s ping/pong heartbeats, and exponential backoff + jitter (1s -> 30s cap).
type TunnelManager struct {
	endpoints []string
	conns     int
	identity  *Identity
	handler   *RPCHandler
	version   string
}

func NewTunnelManager(endpoints []string, conns int, id *Identity, handler *RPCHandler, version string) *TunnelManager {
	if conns < 2 {
		conns = 2 // Codex Section 5: maintain at least 2 redundant outbound WebSockets
	}
	normalized := make([]string, 0, len(endpoints))
	for _, ep := range endpoints {
		ep = strings.TrimSpace(ep)
		if ep == "" {
			continue
		}
		normalized = append(normalized, toWebSocketEndpoint(ep))
	}
	return &TunnelManager{
		endpoints: normalized,
		conns:     conns,
		identity:  id,
		handler:   handler,
		version:   version,
	}
}

// Run launches all redundant outbound tunnel workers and blocks until ctx is canceled.
func (tm *TunnelManager) Run(ctx context.Context) {
	if len(tm.endpoints) == 0 {
		log.Printf("[tunnel] no relay endpoints configured; running in local-only mode")
		return
	}
	var wg sync.WaitGroup
	for i := 0; i < tm.conns; i++ {
		idx := i
		ep := tm.endpoints[idx%len(tm.endpoints)]
		wg.Add(1)
		go func() {
			defer wg.Done()
			tm.runWorker(ctx, idx, ep)
		}()
	}
	wg.Wait()
}

func (tm *TunnelManager) runWorker(ctx context.Context, connIndex int, endpoint string) {
	backoff := time.Second
	const maxBackoff = 30 * time.Second
	rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(connIndex*7919)))

	// Slight stagger for secondary socket so reconnect storms never synchronize.
	if connIndex > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(connIndex*350) * time.Millisecond):
		}
	}

	for {
		if ctx.Err() != nil {
			return
		}
		connectedAt := time.Now()
		err := tm.connectOnce(ctx, connIndex, endpoint)
		if ctx.Err() != nil {
			return
		}
		// Reset backoff if the tunnel remained healthy for at least 30 seconds.
		if time.Since(connectedAt) > 30*time.Second {
			backoff = time.Second
		}
		jitter := time.Duration(rng.Int63n(int64(backoff/2) + 1))
		wait := backoff + jitter
		if wait > maxBackoff {
			wait = maxBackoff
		}
		log.Printf("[tunnel #%d] disconnected from %s (%v); reconnecting in %s", connIndex, endpoint, err, wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (tm *TunnelManager) connectOnce(ctx context.Context, connIndex int, endpoint string) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
		ReadBufferSize:   64 * 1024,
		WriteBufferSize:  64 * 1024,
	}
	headers := http.Header{}
	headers.Set("X-Recall-Node-ID", tm.identity.NodeID)

	ws, resp, err := dialer.DialContext(ctx, endpoint, headers)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("dial status %d: %w", resp.StatusCode, err)
		}
		return err
	}
	defer ws.Close()

	// Step 1: Read Ed25519 challenge from node-1.
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, chBytes, err := ws.ReadMessage()
	if err != nil {
		return fmt.Errorf("read challenge: %w", err)
	}
	var ch protocol.TunnelChallenge
	if err := json.Unmarshal(chBytes, &ch); err != nil {
		return fmt.Errorf("parse challenge: %w", err)
	}

	// Step 2: Sign challenge with sentinel's Ed25519 private key.
	sig, err := tm.identity.Sign(fmt.Sprintf("tunnel:%s:%s", tm.identity.NodeID, ch.Nonce))
	if err != nil {
		return fmt.Errorf("sign challenge: %w", err)
	}
	authMsg := protocol.TunnelAuth{
		NodeID:    tm.identity.NodeID,
		ConnIndex: connIndex,
		NodeName:  tm.identity.NodeName,
		Version:   tm.version,
		Signature: sig,
	}
	if err := ws.WriteJSON(authMsg); err != nil {
		return fmt.Errorf("send auth: %w", err)
	}

	// Step 3: Verify authentication approval from node-1.
	_, resBytes, err := ws.ReadMessage()
	if err != nil {
		return fmt.Errorf("read auth result: %w", err)
	}
	var res protocol.TunnelAuthResult
	if err := json.Unmarshal(resBytes, &res); err != nil {
		return fmt.Errorf("parse auth result: %w", err)
	}
	if !res.OK {
		return fmt.Errorf("relay rejected auth: %s", res.Error)
	}
	_ = ws.SetReadDeadline(time.Time{})

	// Step 4: Switch WebSocket into yamux multiplexed server session with 20s ping/pong keepalive.
	wsConn := protocol.NewWSNetConn(ws)
	wsConn.StartHeartbeat(20*time.Second, 50*time.Second)

	ycfg := yamux.DefaultConfig()
	ycfg.KeepAliveInterval = 20 * time.Second
	ycfg.ConnectionWriteTimeout = 20 * time.Second
	ycfg.MaxStreamWindowSize = 2 * 1024 * 1024
	ycfg.LogOutput = io.Discard

	session, err := yamux.Server(wsConn, ycfg)
	if err != nil {
		_ = wsConn.Close()
		return fmt.Errorf("yamux server init: %w", err)
	}
	defer session.Close()

	log.Printf("[tunnel #%d] connected to %s (node=%s, account=%s)", connIndex, endpoint, tm.identity.NodeID, res.AccountID)

	go func() {
		<-ctx.Done()
		_ = session.Close()
		_ = wsConn.Close()
	}()

	for {
		stream, err := session.Accept()
		if err != nil {
			return err
		}
		go tm.handler.HandleStream(ctx, stream)
	}
}

func toWebSocketEndpoint(raw string) string {
	raw = strings.TrimRight(raw, "/")
	if strings.HasPrefix(raw, "https://") {
		raw = "wss://" + strings.TrimPrefix(raw, "https://")
	} else if strings.HasPrefix(raw, "http://") {
		raw = "ws://" + strings.TrimPrefix(raw, "http://")
	} else if !strings.HasPrefix(raw, "ws://") && !strings.HasPrefix(raw, "wss://") {
		raw = "wss://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw + "/api/v1/tunnel/ws"
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/api/v1/tunnel/ws"
	}
	return u.String()
}
