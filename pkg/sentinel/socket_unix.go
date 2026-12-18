//go:build !windows

package sentinel

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

var umaskMu sync.Mutex

// listenSecureUnixSocket creates a user-owned, 0600 Unix domain socket inside a 0700 user-owned directory.
// It guards against stale sockets, refuses to overwrite non-sockets or live sockets, and avoids TOCTOU permission races.
func listenSecureUnixSocket(sockPath string) (net.Listener, func(), error) {
	if sockPath == "" {
		return nil, func() {}, fmt.Errorf("empty unix socket path")
	}
	// macOS sun_path max is 104 bytes (103 + NUL); Linux is 108.
	if len(sockPath) >= 103 {
		return nil, func() {}, fmt.Errorf("unix socket path too long (%d bytes, max 102): %s", len(sockPath), sockPath)
	}

	dir := filepath.Dir(sockPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, func() {}, fmt.Errorf("create socket dir %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, func() {}, fmt.Errorf("chmod socket dir %s to 0700: %w", dir, err)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		return nil, func() {}, fmt.Errorf("stat socket dir %s: %w", dir, err)
	}
	if st, ok := dirInfo.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return nil, func() {}, fmt.Errorf("socket directory %s is owned by uid %d, expected current user uid %d", dir, st.Uid, os.Geteuid())
	}

	if fi, err := os.Lstat(sockPath); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, func() {}, fmt.Errorf("refusing to overwrite non-socket file at %s", sockPath)
		}
		// Check whether another recalld process is actively listening on this socket.
		if conn, dialErr := net.DialTimeout("unix", sockPath, 300*time.Millisecond); dialErr == nil {
			_ = conn.Close()
			return nil, func() {}, fmt.Errorf("unix socket %s is already active (another recalld process may be running)", sockPath)
		}
		if err := os.Remove(sockPath); err != nil {
			return nil, func() {}, fmt.Errorf("remove stale socket %s: %w", sockPath, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, func() {}, fmt.Errorf("stat socket %s: %w", sockPath, err)
	}

	umaskMu.Lock()
	oldMask := syscall.Umask(0o177)
	ln, err := net.Listen("unix", sockPath)
	syscall.Umask(oldMask)
	umaskMu.Unlock()
	if err != nil {
		return nil, func() {}, fmt.Errorf("listen unix socket %s: %w", sockPath, err)
	}

	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, func() {}, fmt.Errorf("chmod socket %s to 0600: %w", sockPath, err)
	}

	cleanup := func() {
		_ = ln.Close()
		_ = os.Remove(sockPath)
	}
	return ln, cleanup, nil
}
