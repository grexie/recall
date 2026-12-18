package ingest

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"
	"github.com/grexie/recall/pkg/store"
)

// Denied path segments and file patterns enforced by the zero-trust directory watcher (Codex Section 6).
var deniedDirNames = map[string]bool{
	".ssh":        true,
	".aws":        true,
	".gnupg":      true,
	".git":        true,
	".kube":       true,
	".config":     true,
	"node_modules": true,
	"Keychains":   true,
}

var deniedFilePatterns = []string{
	".env",
	"id_rsa",
	"id_ed25519",
	"id_ecdsa",
	"credentials",
	"secret",
	".pem",
	".key",
	".p12",
	".kdbx",
}

// Watcher monitors strictly allow-listed directories on sentinel and enqueues changed files.
type Watcher struct {
	store     *store.Store
	worker    *Worker
	dirs      []string
	namespace string
}

// ValidateAllowedDir ensures a directory is safe and never exposes sensitive credential locations.
func ValidateAllowedDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err == nil {
		abs = realPath
	}
	home, _ := os.UserHomeDir()
	if abs == "/" || abs == home {
		return "", fmt.Errorf("refusing to watch broad root or home directory %q; choose a dedicated subdirectory", abs)
	}
	for _, seg := range strings.Split(abs, string(os.PathSeparator)) {
		if deniedDirNames[seg] {
			return "", fmt.Errorf("refusing to watch sensitive directory segment %q", seg)
		}
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", abs)
	}
	return abs, nil
}

// IsFileAllowed checks that a file inside an allow-listed directory is not a secret/dotfile.
func IsFileAllowed(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, ".") {
		return false
	}
	lower := strings.ToLower(base)
	for _, pat := range deniedFilePatterns {
		if strings.Contains(lower, pat) {
			return false
		}
	}
	for _, seg := range strings.Split(path, string(os.PathSeparator)) {
		if deniedDirNames[seg] {
			return false
		}
	}
	return true
}

func NewWatcher(st *store.Store, worker *Worker, dirs []string, namespace string) (*Watcher, error) {
	if namespace == "" {
		namespace = "personal"
	}
	valid := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		abs, err := ValidateAllowedDir(d)
		if err != nil {
			return nil, err
		}
		valid = append(valid, abs)
	}
	return &Watcher{
		store:     st,
		worker:    worker,
		dirs:      valid,
		namespace: namespace,
	}, nil
}

func (w *Watcher) Dirs() []string {
	return append([]string(nil), w.dirs...)
}

// Run watches allow-listed directories until ctx is canceled.
func (w *Watcher) Run(ctx context.Context) error {
	if len(w.dirs) == 0 {
		return nil
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fw.Close()

	for _, dir := range w.dirs {
		if err := fw.Add(dir); err != nil {
			return fmt.Errorf("watch %s: %w", dir, err)
		}
		log.Printf("[watcher] allow-listed directory active: %s (ns=%s)", dir, w.namespace)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-fw.Events:
			if !ok {
				return nil
			}
			if ev.Op&(fsnotify.Create|fsnotify.Write) == 0 {
				continue
			}
			if !IsFileAllowed(ev.Name) {
				continue
			}
			info, err := os.Stat(ev.Name)
			if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > 50<<20 {
				continue
			}
			res, err := IngestFile(w.store, w.worker, ev.Name, w.namespace, "")
			if err != nil {
				log.Printf("[watcher] ingest %s error: %v", ev.Name, err)
			} else if !res.Deduplicated {
				log.Printf("[watcher] queued %s -> blob=%s job=%s", filepath.Base(ev.Name), res.BlobID[:12], res.JobID)
			}
		case err, ok := <-fw.Errors:
			if !ok {
				return nil
			}
			log.Printf("[watcher] fsnotify error: %v", err)
		}
	}
}
