package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// PairOptions configures pairing a remote recall CLI with a central relay (e.g. https://recall.grexie.com).
type PairOptions struct {
	RelayURL      string
	ClientName    string
	Domains       []string // optional pre-selected domain slugs in the Passkey consent sheet
	DefaultDomain string
	OnAuthURL     func(authURL string)
	Timeout       time.Duration
}

// PairWithRelayOAuth pairs this CLI with a central relay via OAuth 2.1 + PKCE + WebAuthn Passkey consent.
// It opens a temporary loopback callback server, registers an OAuth client dynamically, lets the user approve
// one or more isolated domains with Touch ID / Face ID / Passkey, and exchanges the code for a revocable bearer token.
func PairWithRelayOAuth(ctx context.Context, opts PairOptions) (*Config, error) {
	relayURL := normalizeHTTPURL(opts.RelayURL)
	if relayURL == "" {
		relayURL = DefaultRelayURL
	}
	clientName := strings.TrimSpace(opts.ClientName)
	if clientName == "" {
		host, _ := os.Hostname()
		if host != "" {
			clientName = fmt.Sprintf("recall-cli (%s)", host)
		} else {
			clientName = "recall-cli"
		}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// 1. Start ephemeral loopback callback listener.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback callback: %w", err)
	}
	defer ln.Close()

	redirectURI := fmt.Sprintf("http://%s/callback", ln.Addr().String())
	httpClient := &http.Client{Timeout: 20 * time.Second}

	// 2. Dynamic OAuth 2.1 client registration (/oauth/register).
	regPayload, _ := json.Marshal(map[string]any{
		"client_name":   clientName,
		"redirect_uris": []string{redirectURI},
	})
	regReq, err := http.NewRequestWithContext(ctx, http.MethodPost, relayURL+"/oauth/register", bytes.NewReader(regPayload))
	if err != nil {
		return nil, err
	}
	regReq.Header.Set("Content-Type", "application/json")
	regResp, err := httpClient.Do(regReq)
	if err != nil {
		return nil, fmt.Errorf("register cli with %s: %w", relayURL, err)
	}
	regBody, _ := io.ReadAll(io.LimitReader(regResp.Body, 1<<20))
	_ = regResp.Body.Close()
	if regResp.StatusCode >= 400 {
		return nil, fmt.Errorf("oauth registration failed: %w", formatHTTPError(regResp, regBody))
	}
	var regOut struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(regBody, &regOut); err != nil || regOut.ClientID == "" {
		return nil, fmt.Errorf("invalid oauth registration response from %s", relayURL)
	}

	// 3. PKCE S256 verifier/challenge + CSRF state.
	codeVerifier := randomURLToken(32)
	sum := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randomURLToken(20)

	type callbackResult struct {
		code string
		err  error
	}
	resCh := make(chan callbackResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errMsg := q.Get("error"); errMsg != "" {
			desc := q.Get("error_description")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(callbackErrorHTML(errMsg + " " + desc)))
			select {
			case resCh <- callbackResult{err: fmt.Errorf("authorization declined: %s %s", errMsg, desc)}:
			default:
			}
			return
		}
		if q.Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		}
		code := q.Get("code")
		if code == "" {
			http.Error(w, "missing code", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(callbackSuccessHTML(clientName, relayURL)))
		select {
		case resCh <- callbackResult{code: code}:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	// 4. Build Passkey OAuth consent URL and notify caller.
	authU, err := url.Parse(relayURL + "/oauth/authorize")
	if err != nil {
		return nil, err
	}
	q := authU.Query()
	q.Set("response_type", "code")
	q.Set("client_id", regOut.ClientID)
	q.Set("client_name", clientName)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	if len(opts.Domains) > 0 {
		q.Set("domains", strings.Join(opts.Domains, ","))
	}
	authU.RawQuery = q.Encode()

	if opts.OnAuthURL != nil {
		opts.OnAuthURL(authU.String())
	}

	// 5. Wait for Passkey browser redirect.
	var cb callbackResult
	select {
	case cb = <-resCh:
	case <-ctx.Done():
		return nil, errors.New("timed out waiting for Passkey approval in browser")
	}
	if cb.err != nil {
		return nil, cb.err
	}

	// 6. Exchange authorization code + PKCE verifier for a scoped multi-domain bearer token.
	tokPayload, _ := json.Marshal(map[string]any{
		"grant_type":    "authorization_code",
		"code":          cb.code,
		"code_verifier": codeVerifier,
		"redirect_uri":  redirectURI,
		"client_id":     regOut.ClientID,
	})
	tokReq, err := http.NewRequestWithContext(ctx, http.MethodPost, relayURL+"/oauth/token", bytes.NewReader(tokPayload))
	if err != nil {
		return nil, err
	}
	tokReq.Header.Set("Content-Type", "application/json")
	tokResp, err := httpClient.Do(tokReq)
	if err != nil {
		return nil, fmt.Errorf("exchange oauth token: %w", err)
	}
	tokBody, _ := io.ReadAll(io.LimitReader(tokResp.Body, 1<<20))
	_ = tokResp.Body.Close()
	if tokResp.StatusCode >= 400 {
		return nil, fmt.Errorf("token exchange failed: %w", formatHTTPError(tokResp, tokBody))
	}
	var tokOut struct {
		AccessToken string   `json:"access_token"`
		TokenType   string   `json:"token_type"`
		ExpiresIn   int      `json:"expires_in"`
		Domains     []string `json:"domains"`
	}
	if err := json.Unmarshal(tokBody, &tokOut); err != nil || tokOut.AccessToken == "" {
		return nil, errors.New("relay returned empty access_token")
	}

	defDomain := strings.TrimSpace(opts.DefaultDomain)
	if defDomain == "" && len(tokOut.Domains) > 0 {
		defDomain = tokOut.Domains[0]
	}

	return &Config{
		Mode:          ModeRelay,
		URL:           relayURL,
		Token:         tokOut.AccessToken,
		Domains:       tokOut.Domains,
		DefaultDomain: defDomain,
		PairedAt:      time.Now().Unix(),
	}, nil
}

// PairWithToken validates a scoped agent bearer token against a central relay and builds a saved relay Config.
func PairWithToken(ctx context.Context, relayURL, token, defaultDomain string) (*Config, error) {
	relayURL = normalizeHTTPURL(relayURL)
	if relayURL == "" {
		relayURL = DefaultRelayURL
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("token is required")
	}
	cfg := Config{
		Mode:  ModeRelay,
		URL:   relayURL,
		Token: token,
	}
	c, err := New(cfg)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	domains, err := c.ListDomains(ctx)
	if err != nil {
		return nil, fmt.Errorf("verify token against %s: %w", relayURL, err)
	}
	slugs := make([]string, 0, len(domains))
	for _, d := range domains {
		slugs = append(slugs, d.Name)
	}
	defDom := strings.TrimSpace(defaultDomain)
	if defDom == "" && len(slugs) > 0 {
		defDom = slugs[0]
	}
	cfg.Domains = slugs
	cfg.DefaultDomain = defDom
	cfg.PairedAt = time.Now().Unix()
	return &cfg, nil
}

func randomURLToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func callbackSuccessHTML(clientName, relayURL string) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>Grexie Recall — CLI Paired</title>
<style>
  :root { color-scheme: light dark; }
  body {
    margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 24px;
    font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Helvetica Neue", sans-serif;
    background: #f5f5f7; color: #1d1d1f;
  }
  @media (prefers-color-scheme: dark) {
    body { background: #111114; color: #f5f5f7; }
    .card { background: rgba(28,28,32,.85) !important; border-color: rgba(255,255,255,.12) !important; }
    p { color: #a1a1a6 !important; }
  }
  .card {
    max-width: 420px; width: 100%%; padding: 32px; border-radius: 22px; text-align: center;
    background: rgba(255,255,255,.88); backdrop-filter: blur(24px);
    border: 1px solid rgba(0,0,0,.08); box-shadow: 0 20px 60px rgba(0,0,0,.10);
  }
  .badge {
    width: 56px; height: 56px; border-radius: 16px; margin: 0 auto 18px; display: grid; place-items: center;
    background: linear-gradient(155deg, #28CD41, #1E9E35); color: #fff; font-size: 28px; font-weight: 700;
  }
  h1 { margin: 0 0 8px; font-size: 22px; letter-spacing: -.025em; }
  p { margin: 0; font-size: 14px; line-height: 1.5; color: #6e6e73; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px; }
</style>
</head>
<body>
  <div class="card">
    <div class="badge">✓</div>
    <h1>Recall CLI Paired</h1>
    <p><strong>%s</strong> is now connected to <code>%s</code>. You can close this window and return to your terminal.</p>
  </div>
</body>
</html>`, htmlEscape(clientName), htmlEscape(relayURL))
}

func callbackErrorHTML(msg string) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8" /><title>Grexie Recall — Pairing Failed</title></head>
<body style="font-family:-apple-system,BlinkMacSystemFont,sans-serif;display:grid;place-items:center;min-height:100vh;margin:0">
  <div style="max-width:420px;text-align:center;padding:32px;border-radius:18px;border:1px solid #e5e5ea">
    <h1 style="margin:0 0 8px;font-size:20px;color:#d70015">Pairing Declined</h1>
    <p style="margin:0;color:#6e6e73;font-size:14px">%s</p>
  </div>
</body>
</html>`, htmlEscape(msg))
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return r.Replace(s)
}
