package protocol

import (
	"os"
	"path/filepath"
	"strings"
)

// DefaultSocketPath returns the standard user-owned Unix domain socket path for recalld.
// Priority: $RECALL_SOCKET -> $XDG_RUNTIME_DIR/grexie-recall/recalld.sock -> ~/.grexie-recall/recalld.sock.
func DefaultSocketPath() string {
	if env := strings.TrimSpace(os.Getenv("RECALL_SOCKET")); env != "" {
		return env
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
		return filepath.Join(xdg, "grexie-recall", "recalld.sock")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "grexie-recalld.sock")
	}
	return filepath.Join(home, ".grexie-recall", "recalld.sock")
}
