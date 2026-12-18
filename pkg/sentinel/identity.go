package sentinel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/grexie/recall/pkg/protocol"
)

// Identity persists sentinel's Ed25519 keypair and pairing binding to node-1.
type Identity struct {
	NodeID     string `json:"node_id"`
	NodeName   string `json:"node_name"`
	PublicKey  string `json:"public_key"`  // base64url raw 32-byte Ed25519 pubkey
	PrivateKey string `json:"private_key"` // base64url raw 64-byte Ed25519 privkey
	AccountID  string `json:"account_id,omitempty"`
	RelayURL   string `json:"relay_url,omitempty"`
	PairedAt   int64  `json:"paired_at,omitempty"`
}

func LoadOrCreateIdentity(dataDir, defaultName string) (*Identity, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "identity.json")
	if raw, err := os.ReadFile(path); err == nil {
		var id Identity
		if err := json.Unmarshal(raw, &id); err != nil {
			return nil, fmt.Errorf("parse identity.json: %w", err)
		}
		if id.NodeID != "" && id.PublicKey != "" && id.PrivateKey != "" {
			if defaultName != "" && id.NodeName == "" {
				id.NodeName = defaultName
			}
			return &id, nil
		}
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ed25519 keypair: %w", err)
	}
	if defaultName == "" {
		if hn, err := os.Hostname(); err == nil && hn != "" {
			defaultName = hn
		} else {
			defaultName = "recall-node"
		}
	}
	id := &Identity{
		NodeID:     "nd_" + strings.ReplaceAll(uuid.New().String(), "-", "")[:16],
		NodeName:   defaultName,
		PublicKey:  base64.RawURLEncoding.EncodeToString(pub),
		PrivateKey: base64.RawURLEncoding.EncodeToString(priv),
	}
	if err := id.Save(dataDir); err != nil {
		return nil, err
	}
	return id, nil
}

func (id *Identity) Save(dataDir string) error {
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "identity.json"), raw, 0o600)
}

func (id *Identity) Ed25519PrivateKey() (ed25519.PrivateKey, error) {
	b, err := base64.RawURLEncoding.DecodeString(id.PrivateKey)
	if err != nil {
		return nil, err
	}
	if len(b) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid private key length %d", len(b))
	}
	return ed25519.PrivateKey(b), nil
}

func (id *Identity) Sign(msg string) (string, error) {
	priv, err := id.Ed25519PrivateKey()
	if err != nil {
		return "", err
	}
	return protocol.SignPayload(priv, msg), nil
}

// Pair registers sentinel's Ed25519 public key against an account on node-1 using a short-lived pairing code.
func (id *Identity) Pair(ctx context.Context, dataDir, relayBaseURL, code, nodeName string) (protocol.PairCompleteResponse, error) {
	code = strings.TrimSpace(strings.ToUpper(code))
	if code == "" {
		return protocol.PairCompleteResponse{}, fmt.Errorf("pairing code is required")
	}
	if nodeName != "" {
		id.NodeName = nodeName
	}
	sig, err := id.Sign("pair:" + code)
	if err != nil {
		return protocol.PairCompleteResponse{}, err
	}

	reqPayload := protocol.PairCompleteRequest{
		Code:      code,
		NodeName:  id.NodeName,
		PublicKey: id.PublicKey,
		Signature: sig,
	}
	body, _ := json.Marshal(reqPayload)

	base := strings.TrimRight(relayBaseURL, "/")
	if strings.HasPrefix(base, "wss://") {
		base = "https://" + strings.TrimPrefix(base, "wss://")
	} else if strings.HasPrefix(base, "ws://") {
		base = "http://" + strings.TrimPrefix(base, "ws://")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/nodes/pair/complete", bytes.NewReader(body))
	if err != nil {
		return protocol.PairCompleteResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return protocol.PairCompleteResponse{}, fmt.Errorf("contact relay: %w", err)
	}
	defer resp.Body.Close()

	rawResp, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return protocol.PairCompleteResponse{}, fmt.Errorf("pairing failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	var out protocol.PairCompleteResponse
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return protocol.PairCompleteResponse{}, err
	}

	id.NodeID = out.NodeID
	id.AccountID = out.AccountID
	id.RelayURL = base
	id.PairedAt = time.Now().Unix()
	if out.NodeName != "" {
		id.NodeName = out.NodeName
	}
	if err := id.Save(dataDir); err != nil {
		return protocol.PairCompleteResponse{}, err
	}
	return out, nil
}
