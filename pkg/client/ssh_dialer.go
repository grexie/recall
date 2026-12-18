package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DiscoverRemoteSSHSocket probes an SSH host for a user-owned recalld Unix domain socket at standard locations.
// Returns ("", nil) if no Unix socket exists (allowing callers to fall back to TCP forwarding).
func DiscoverRemoteSSHSocket(ctx context.Context, cfg Config, stderrOut io.Writer) (string, error) {
	target := strings.TrimSpace(cfg.SSHTarget)
	if target == "" {
		return "", errors.New("ssh target is required")
	}
	if strings.HasPrefix(target, "-") {
		return "", fmt.Errorf("invalid ssh target %q", target)
	}
	bin := strings.TrimSpace(cfg.SSHBinary)
	if bin == "" {
		bin = "ssh"
	}

	probe := `for p in "${RECALL_SOCKET:-}" "${XDG_RUNTIME_DIR:+$XDG_RUNTIME_DIR/grexie-recall/recalld.sock}" "$HOME/.grexie-recall/recalld.sock" "$HOME/Library/Application Support/Grexie Recall/recalld.sock"; do if [ -n "$p" ] && [ -S "$p" ]; then printf '%s\n' "$p"; exit 0; fi; done; exit 0`
	args := make([]string, 0, len(cfg.SSHArgs)+6)
	args = append(args, "-T")
	args = append(args, cfg.SSHArgs...)
	args = append(args, "--", target, probe)

	cmd := exec.CommandContext(ctx, bin, args...)
	var out bytes.Buffer
	errBuf := &cappedBuffer{max: 2048}
	cmd.Stdout = &out
	if stderrOut != nil {
		cmd.Stderr = io.MultiWriter(stderrOut, errBuf)
	} else {
		cmd.Stderr = errBuf
	}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return "", fmt.Errorf("ssh probe to %s failed: %w (%s)", target, err, msg)
		}
		return "", fmt.Errorf("ssh probe to %s failed: %w", target, err)
	}
	return strings.TrimSpace(out.String()), nil
}

// sshUnixTunnel maintains one OpenSSH Unix-to-Unix forwarded socket (`ssh -T -N -L <local_0700_sock>:<remote_0600_sock>`)
// so all HTTP requests in this Client share a single SSH session without opening any TCP ports on either machine.
type sshUnixTunnel struct {
	binary       string
	target       string
	remoteSocket string
	extraArgs    []string
	stderrOut    io.Writer

	mu        sync.Mutex
	tmpDir    string
	localSock string
	cmd       *exec.Cmd
	done      chan struct{}
	waitErr   error
	errBuf    *cappedBuffer
}

func newSSHUnixTunnel(cfg Config, stderrOut io.Writer) (*sshUnixTunnel, error) {
	target := strings.TrimSpace(cfg.SSHTarget)
	if target == "" {
		return nil, errors.New("ssh target is required")
	}
	if strings.HasPrefix(target, "-") {
		return nil, fmt.Errorf("invalid ssh target %q", target)
	}
	remoteSock := strings.TrimSpace(cfg.SSHRemoteSocket)
	if remoteSock == "" {
		return nil, errors.New("ssh remote socket path is required")
	}
	bin := strings.TrimSpace(cfg.SSHBinary)
	if bin == "" {
		bin = "ssh"
	}
	return &sshUnixTunnel{
		binary:       bin,
		target:       target,
		remoteSocket: remoteSock,
		extraArgs:    append([]string(nil), cfg.SSHArgs...),
		stderrOut:    stderrOut,
	}, nil
}

func (t *sshUnixTunnel) ensureStarted(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	// If already running, reuse it.
	if t.cmd != nil {
		select {
		case <-t.done:
			// Previous tunnel exited; clean up and re-establish.
			t.cleanupLocked()
		default:
			return t.localSock, nil
		}
	}

	tmpDir, err := os.MkdirTemp("", "recall-ssh-*")
	if err != nil {
		return "", fmt.Errorf("create ssh socket temp dir: %w", err)
	}
	_ = os.Chmod(tmpDir, 0o700)
	localSock := filepath.Join(tmpDir, "s")

	args := make([]string, 0, len(t.extraArgs)+12)
	args = append(args,
		"-T",
		"-N",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "StreamLocalBindUnlink=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-L", localSock+":"+t.remoteSocket,
	)
	args = append(args, t.extraArgs...)
	args = append(args, "--", t.target)

	cmd := exec.Command(t.binary, args...)
	errBuf := &cappedBuffer{max: 4096}
	if t.stderrOut != nil {
		cmd.Stderr = io.MultiWriter(t.stderrOut, errBuf)
	} else {
		cmd.Stderr = errBuf
	}

	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", fmt.Errorf("start %s socket forward to %s: %w", t.binary, t.target, err)
	}

	done := make(chan struct{})
	t.tmpDir = tmpDir
	t.localSock = localSock
	t.cmd = cmd
	t.done = done
	t.errBuf = errBuf

	go func() {
		t.waitErr = cmd.Wait()
		close(done)
	}()

	// Wait for OpenSSH to bind the local forwarded socket (also allows interactive Vault approval time!).
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			msg := strings.TrimSpace(errBuf.String())
			err := t.waitErr
			t.cleanupLocked()
			if msg != "" {
				return "", fmt.Errorf("ssh socket forward to %s (%s) failed: %v (%s)", t.target, t.remoteSocket, err, msg)
			}
			return "", fmt.Errorf("ssh socket forward to %s (%s) exited prematurely: %v", t.target, t.remoteSocket, err)
		case <-ctx.Done():
			t.cleanupLocked()
			return "", ctx.Err()
		case <-ticker.C:
			if fi, err := os.Stat(localSock); err == nil && fi.Mode()&os.ModeSocket != 0 {
				return localSock, nil
			}
		}
	}
}

func (t *sshUnixTunnel) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	localSock, err := t.ensureStarted(ctx)
	if err != nil {
		return nil, err
	}
	return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", localSock)
}

func (t *sshUnixTunnel) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanupLocked()
	return nil
}

func (t *sshUnixTunnel) cleanupLocked() {
	if t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	if t.done != nil {
		select {
		case <-t.done:
		case <-time.After(300 * time.Millisecond):
		}
	}
	if t.tmpDir != "" {
		_ = os.RemoveAll(t.tmpDir)
	}
	t.cmd = nil
	t.done = nil
	t.tmpDir = ""
	t.localSock = ""
}

// sshStdioDialer dials a remote TCP host:port on an SSH host via OpenSSH stdio forwarding (`ssh -T -W host:port target`).
// Used as fallback when targeting a remote recalld TCP address explicitly (--remote-addr 127.0.0.1:7420).
type sshStdioDialer struct {
	binary     string
	target     string
	remoteAddr string
	extraArgs  []string
	stderrOut  io.Writer
}

func newSSHStdioDialer(cfg Config, stderrOut io.Writer) (*sshStdioDialer, error) {
	target := strings.TrimSpace(cfg.SSHTarget)
	if target == "" {
		return nil, errors.New("ssh target is required")
	}
	if strings.HasPrefix(target, "-") {
		return nil, fmt.Errorf("invalid ssh target %q", target)
	}
	remoteAddr := strings.TrimSpace(cfg.SSHRemoteAddr)
	if remoteAddr == "" {
		remoteAddr = DefaultSSHRemoteAddr
	}
	host, port, err := net.SplitHostPort(remoteAddr)
	if err != nil || host == "" || port == "" {
		return nil, fmt.Errorf("invalid ssh remote address %q (expected host:port, e.g. 127.0.0.1:7420)", remoteAddr)
	}
	bin := strings.TrimSpace(cfg.SSHBinary)
	if bin == "" {
		bin = "ssh"
	}
	return &sshStdioDialer{
		binary:     bin,
		target:     target,
		remoteAddr: net.JoinHostPort(host, port),
		extraArgs:  append([]string(nil), cfg.SSHArgs...),
		stderrOut:  stderrOut,
	}, nil
}

func (d *sshStdioDialer) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	args := make([]string, 0, len(d.extraArgs)+8)
	args = append(args,
		"-T",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"-W", d.remoteAddr,
	)
	args = append(args, d.extraArgs...)
	args = append(args, "--", d.target)

	cmd := exec.Command(d.binary, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("ssh stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("ssh stdout pipe: %w", err)
	}

	errBuf := &cappedBuffer{max: 4096}
	if d.stderrOut != nil {
		cmd.Stderr = io.MultiWriter(d.stderrOut, errBuf)
	} else {
		cmd.Stderr = errBuf
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("start %s to %s: %w", d.binary, d.target, err)
	}

	conn := &sshPipeConn{
		cmd:        cmd,
		stdin:      stdin,
		stdout:     stdout,
		stderrBuf:  errBuf,
		target:     d.target,
		remoteAddr: d.remoteAddr,
		done:       make(chan struct{}),
	}

	go func() {
		conn.waitErr = cmd.Wait()
		close(conn.done)
	}()

	select {
	case <-ctx.Done():
		_ = conn.Close()
		return nil, ctx.Err()
	default:
	}

	return conn, nil
}

type sshPipeConn struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdout     io.ReadCloser
	stderrBuf  *cappedBuffer
	target     string
	remoteAddr string

	closeOnce sync.Once
	done      chan struct{}
	waitErr   error
}

func (c *sshPipeConn) Read(p []byte) (int, error) {
	n, err := c.stdout.Read(p)
	if err != nil && n == 0 {
		select {
		case <-c.done:
			if c.waitErr != nil {
				msg := strings.TrimSpace(c.stderrBuf.String())
				if msg != "" {
					return 0, fmt.Errorf("ssh tunnel to %s (%s) closed: %w (%s)", c.target, c.remoteAddr, c.waitErr, msg)
				}
				return 0, fmt.Errorf("ssh tunnel to %s (%s) closed: %w", c.target, c.remoteAddr, c.waitErr)
			}
		default:
		}
	}
	return n, err
}

func (c *sshPipeConn) Write(p []byte) (int, error) {
	n, err := c.stdin.Write(p)
	if err != nil {
		msg := strings.TrimSpace(c.stderrBuf.String())
		if msg != "" {
			return n, fmt.Errorf("ssh tunnel write to %s failed: %w (%s)", c.target, err, msg)
		}
	}
	return n, err
}

func (c *sshPipeConn) Close() error {
	c.closeOnce.Do(func() {
		_ = c.stdin.Close()
		_ = c.stdout.Close()
		select {
		case <-c.done:
		case <-time.After(300 * time.Millisecond):
			if c.cmd.Process != nil {
				_ = c.cmd.Process.Kill()
			}
			<-c.done
		}
	})
	return nil
}

type sshAddr string

func (a sshAddr) Network() string { return "ssh-stdio" }
func (a sshAddr) String() string  { return string(a) }

func (c *sshPipeConn) LocalAddr() net.Addr                { return sshAddr("local") }
func (c *sshPipeConn) RemoteAddr() net.Addr               { return sshAddr(c.target + "->" + c.remoteAddr) }
func (c *sshPipeConn) SetDeadline(t time.Time) error      { return nil }
func (c *sshPipeConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *sshPipeConn) SetWriteDeadline(t time.Time) error { return nil }

type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len() < b.max {
		rem := b.max - b.buf.Len()
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
