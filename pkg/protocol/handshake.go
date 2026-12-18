package protocol

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
)

// PairCompleteRequest is sent by `recalld pair <code>` to node-1 to bind sentinel's Ed25519 public key.
type PairCompleteRequest struct {
	Code      string `json:"code"`
	NodeName  string `json:"node_name"`
	PublicKey string `json:"public_key"` // base64url raw 32-byte Ed25519 public key
	Signature string `json:"signature"`  // base64url Ed25519 signature over "pair:" + code
}

type PairCompleteResponse struct {
	NodeID    string `json:"node_id"`
	AccountID string `json:"account_id"`
	NodeName  string `json:"node_name"`
	RelayURL  string `json:"relay_url,omitempty"`
}

// TunnelHello is the initial frame exchanged over WebSocket before switching into yamux multiplexing.
type TunnelChallenge struct {
	Nonce     string `json:"nonce"`
	Timestamp int64  `json:"timestamp"`
}

type TunnelAuth struct {
	NodeID    string `json:"node_id"`
	ConnIndex int    `json:"conn_index"`
	NodeName  string `json:"node_name"`
	Version   string `json:"version"`
	Signature string `json:"signature"` // base64url Ed25519 signature over "tunnel:" + node_id + ":" + nonce
}

type TunnelAuthResult struct {
	OK        bool   `json:"ok"`
	AccountID string `json:"account_id,omitempty"`
	Error     string `json:"error,omitempty"`
}

// NodeRecoveryChallenge allows account recovery using an already-paired sentinel's Ed25519 key.
type NodeRecoveryVerifyRequest struct {
	NodeID      string `json:"node_id"`
	ChallengeID string `json:"challenge_id"`
	Signature   string `json:"signature"` // base64url Ed25519 signature over "recover:" + challenge_id + ":" + nonce
}

// SignPayload signs message with an Ed25519 private key and returns base64url encoding.
func SignPayload(priv ed25519.PrivateKey, msg string) string {
	sig := ed25519.Sign(priv, []byte(msg))
	return base64.RawURLEncoding.EncodeToString(sig)
}

// VerifyPayload verifies a base64url-encoded Ed25519 signature against a base64url public key.
func VerifyPayload(pubB64, msg, sigB64 string) error {
	pubBytes, err := base64.RawURLEncoding.DecodeString(pubB64)
	if err != nil {
		return fmt.Errorf("decode public key: %w", err)
	}
	if len(pubBytes) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid ed25519 public key length: %d", len(pubBytes))
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}
	if len(sigBytes) != ed25519.SignatureSize {
		return fmt.Errorf("invalid ed25519 signature length: %d", len(sigBytes))
	}
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), []byte(msg), sigBytes) {
		return fmt.Errorf("invalid ed25519 signature")
	}
	return nil
}
