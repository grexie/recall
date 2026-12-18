package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/grexie/recall/pkg/protocol"
)

const (
	ModeUnix  = "unix"
	ModeLocal = "local"
	ModeSSH   = "ssh"
	ModeRelay = "relay"

	DefaultLocalURL      = "http://127.0.0.1:7420"
	DefaultRelayURL      = "https://recall.grexie.com"
	DefaultSSHRemoteAddr = "127.0.0.1:7420"
)

// Config stores connection settings for the connected recall CLI and Go client library.
// Supports four clean modes:
//   - "unix":  user-owned 0600 local Unix domain socket (default ~/.grexie-recall/recalld.sock)
//   - "local": direct loopback HTTP connection to a local recalld daemon (http://127.0.0.1:7420)
//   - "ssh":   OpenSSH tunnel to a self-hosted recalld (Unix socket forwarding preferred, or TCP -W fallback)
//   - "relay": authenticated connection to a central relay (e.g. https://recall.grexie.com) paired via Passkey OAuth or scoped token
type Config struct {
	Mode            string   `json:"mode"`
	SocketPath      string   `json:"socket_path,omitempty"`
	URL             string   `json:"url,omitempty"`
	Token           string   `json:"token,omitempty"`
	SSHTarget       string   `json:"ssh_target,omitempty"`
	SSHRemoteSocket string   `json:"ssh_remote_socket,omitempty"`
	SSHRemoteAddr   string   `json:"ssh_remote_addr,omitempty"`
	SSHArgs         []string `json:"ssh_args,omitempty"`
	SSHBinary       string   `json:"ssh_binary,omitempty"`
	DefaultDomain   string   `json:"default_domain,omitempty"`
	Domains         []string `json:"domains,omitempty"`
	NodeID          string   `json:"node_id,omitempty"`
	NodeName        string   `json:"node_name,omitempty"`
	PairedAt        int64    `json:"paired_at,omitempty"`
}

// DefaultConfigPath returns the standard per-user CLI config path (~/.config/grexie-recall/cli.json).
func DefaultConfigPath() string {
	if env := strings.TrimSpace(os.Getenv("RECALL_CONFIG")); env != "" {
		return env
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "grexie-recall", "cli.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".grexie-recall-cli.json")
	}
	return filepath.Join(home, ".config", "grexie-recall", "cli.json")
}

// LoadConfig reads the saved CLI config file. Missing files return an empty Config and nil error.
func LoadConfig(path string) (Config, error) {
	if path == "" {
		path = DefaultConfigPath()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, nil
}

// SaveConfig writes the CLI config with strict 0600 permissions (tokens are stored inside).
func SaveConfig(path string, cfg Config) error {
	if path == "" {
		path = DefaultConfigPath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return os.Rename(tmp, path)
}

// DeleteConfig removes the saved CLI config file if present.
func DeleteConfig(path string) error {
	if path == "" {
		path = DefaultConfigPath()
	}
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ResolveConfig combines saved config file, environment variables, and explicit overrides.
// Precedence: explicit overrides > environment variables > saved config > local user-owned Unix socket > local HTTP default.
func ResolveConfig(configPath string, overrides Config) (Config, error) {
	saved, err := LoadConfig(configPath)
	if err != nil {
		return Config{}, err
	}

	cfg := saved

	// Apply environment variables.
	if v := strings.TrimSpace(os.Getenv("RECALL_MODE")); v != "" {
		cfg.Mode = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_SOCKET")); v != "" {
		cfg.SocketPath = v
		if cfg.Mode == "" || cfg.Mode == ModeLocal {
			cfg.Mode = ModeUnix
		}
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_SSH")); v != "" {
		cfg.Mode = ModeSSH
		cfg.SSHTarget = v
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_REMOTE_SOCKET")); v != "" {
		cfg.SSHRemoteSocket = v
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_REMOTE_ADDR")); v != "" {
		cfg.SSHRemoteAddr = v
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_SSH_ARGS")); v != "" {
		cfg.SSHArgs = strings.Fields(v)
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_URL")); v != "" {
		cfg.URL = v
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_TOKEN")); v != "" {
		cfg.Token = v
		if cfg.Mode == "" || cfg.Mode == ModeLocal || cfg.Mode == ModeUnix {
			cfg.Mode = ModeRelay
		}
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_DOMAIN")); v != "" {
		cfg.DefaultDomain = v
	}

	// Apply explicit flag overrides.
	if overrides.SocketPath != "" {
		cfg.Mode = ModeUnix
		cfg.SocketPath = overrides.SocketPath
	}
	if overrides.SSHTarget != "" {
		cfg.Mode = ModeSSH
		cfg.SSHTarget = overrides.SSHTarget
	}
	if overrides.SSHRemoteSocket != "" {
		cfg.SSHRemoteSocket = overrides.SSHRemoteSocket
	}
	if overrides.SSHRemoteAddr != "" {
		cfg.SSHRemoteAddr = overrides.SSHRemoteAddr
	}
	if len(overrides.SSHArgs) > 0 {
		cfg.SSHArgs = overrides.SSHArgs
	}
	if overrides.SSHBinary != "" {
		cfg.SSHBinary = overrides.SSHBinary
	}
	if overrides.Token != "" {
		cfg.Token = overrides.Token
		if overrides.Mode == "" && overrides.SSHTarget == "" && overrides.SocketPath == "" {
			cfg.Mode = ModeRelay
		}
	}
	if overrides.URL != "" {
		cfg.URL = overrides.URL
		if overrides.Mode == "" && overrides.SSHTarget == "" && overrides.SocketPath == "" {
			if isLoopbackURL(overrides.URL) && overrides.Token == "" {
				cfg.Mode = ModeLocal
			} else {
				cfg.Mode = ModeRelay
			}
		}
	}
	if overrides.Mode != "" {
		cfg.Mode = strings.ToLower(overrides.Mode)
	}
	if overrides.DefaultDomain != "" {
		cfg.DefaultDomain = overrides.DefaultDomain
	}

	// Zero-config smart default: prefer user-owned Unix domain socket if present, else local HTTP.
	if cfg.Mode == "" {
		switch {
		case cfg.SSHTarget != "":
			cfg.Mode = ModeSSH
		case cfg.Token != "":
			cfg.Mode = ModeRelay
		case cfg.SocketPath != "":
			cfg.Mode = ModeUnix
		case socketExists(protocol.DefaultSocketPath()):
			cfg.Mode = ModeUnix
			cfg.SocketPath = protocol.DefaultSocketPath()
		default:
			cfg.Mode = ModeLocal
		}
	}

	switch cfg.Mode {
	case ModeUnix:
		if cfg.SocketPath == "" {
			cfg.SocketPath = protocol.DefaultSocketPath()
		}
		cfg.URL = "http://recalld.local"
	case ModeLocal:
		if cfg.URL == "" {
			cfg.URL = DefaultLocalURL
		}
		cfg.URL = normalizeHTTPURL(cfg.URL)
	case ModeSSH:
		if cfg.SSHTarget == "" {
			return Config{}, errors.New("ssh mode requires an SSH target (e.g. --ssh user@host)")
		}
		if cfg.SSHRemoteSocket != "" {
			cfg.URL = "http://recalld.ssh"
		} else {
			if cfg.SSHRemoteAddr == "" {
				cfg.SSHRemoteAddr = DefaultSSHRemoteAddr
			}
			cfg.URL = "http://" + cfg.SSHRemoteAddr
		}
	case ModeRelay:
		if cfg.URL == "" {
			cfg.URL = DefaultRelayURL
		}
		cfg.URL = normalizeHTTPURL(cfg.URL)
		if cfg.Token == "" {
			return Config{}, fmt.Errorf("remote relay %s requires pairing first — run: recall pair --relay %s", cfg.URL, cfg.URL)
		}
	default:
		return Config{}, fmt.Errorf("unknown connection mode %q (expected unix, local, ssh, or relay)", cfg.Mode)
	}

	return cfg, nil
}

func socketExists(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode()&os.ModeSocket != 0
}

func normalizeHTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return s
	}
	if !strings.Contains(s, "://") {
		if strings.HasPrefix(s, "127.0.0.1") || strings.HasPrefix(s, "localhost") || strings.HasPrefix(s, "[::1]") {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	return strings.TrimRight(s, "/")
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(normalizeHTTPURL(raw))
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}
