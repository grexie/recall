# Grexie Recall (`recalld` & `recall`)

> **Open-Source, Single-Binary Multimodal Memory Graph & Document Search Engine.**
> Run 100% standalone & free on your own hardware (Mac mini, Linux, or Docker)—or pair optionally with Grexie Central (`recall.grexie.com`) over redundant, self-repairing `yamux` WebSockets.

## Highlights
- **100% Standalone & Free:** Built-in SQLite (FTS5 BM25 + embedded vectors + temporal graph edges), content-addressed blob storage, local MCP server (`stdio` + Streamable HTTP / SSE), user-owned `0600` Unix domain socket, and an embedded **Apple-like Local Web Memory Studio** on `http://127.0.0.1:7420`.
- **Connected `recall` CLI & Go Client (`pkg/client`):** Operate on your memory graph from local tools, scripts, and agents over:
  1. **Local user-owned Unix socket** (`~/.grexie-recall/recalld.sock` or `$XDG_RUNTIME_DIR/grexie-recall/recalld.sock`, mode `0600` inside a `0700` dir)
  2. **SSH socket forwarding** (`recall connect --ssh <user@host>`) — zero open ports, inherits `~/.ssh/config` & Grexie Vault SSH
  3. **Paired Central Relay** (`recall pair --relay https://recall.grexie.com`) — Passkey OAuth 2.1 + PKCE multi-domain authorization or headless `--token`
- **Strict Per-Domain Memory Isolation:** Organize memories into separate domains (`personal`, `work`, custom subjects). Nodes, edges, vectors, FTS5 hits, and blobs never leak across domains.
- **Flexible Storage Locations & Optional S3 Blobs:**
  - Defaults to `~/Library/Application Support/Grexie Recall` on macOS and `~/.grexie-recall` on Linux.
  - Override anywhere on disk (e.g. an external SSD): `--data-dir "/Volumes/ExternalSSD/Recall"`, or explicitly split `--db-path /data/db --blobs-dir /data/blobs`.
  - Optionally offload content-addressed blobs to any S3-compatible bucket (AWS S3, Cloudflare R2, MinIO, Backblaze B2) with `--blob-backend s3 --s3-bucket <bucket>`.
- **Multimodal Anchoring:** Text/Markdown (`line_start..line_end`), CSV/XLSX (`Sheet1!A1:F40`), PDF (`page`), PPTX (`slide`), Images (`bbox` + OCR), Audio & Video (`t_start_ms..t_end_ms` + `keyframe_id`).
- **Zero-Trust Security:** Ed25519 identity, strict allow-listed directory watcher (blocks `~/.ssh`, `.env`, `.aws`, keys), and `<recall_memory_data>` prompt-injection data boundaries on every MCP response.

## Quickstart (Standalone & Free)

### Build & Install (`recalld` + `recall`)
```bash
make build
# Builds ./bin/recalld and ./bin/recall
# Or install both into ~/.local/bin:
make install
```

### Start the Daemon (`recalld`)
```bash
./bin/recalld serve --seed-demo
# User-owned 0600 Unix socket: ~/.grexie-recall/recalld.sock (or $XDG_RUNTIME_DIR/grexie-recall/recalld.sock)
# Local Web Memory Studio & MCP: http://127.0.0.1:7420 (pass --mcp-addr "" for Unix-socket-only mode)
```

### Connected `recall` CLI (Local, SSH, or Central Relay)
```bash
# 1. Local host (connects automatically via recalld's user-owned 0600 Unix socket)
recall status
recall domains
recall remember -d work --title "Deploy notes" "Zero-downtime rollout converged cleanly"
recall search -d work "rollout" --json
recall ingest -d work ./report.pdf --wait

# 2. Over SSH to a self-hosted recalld node (uses OpenSSH Unix-socket forwarding, zero exposed ports)
recall connect --ssh user@my-node
recall search -d work "rollout"
# Or one-shot without saving config:
recall --ssh user@my-node search -d work "rollout"

# 3. Remote via Central Relay (Passkey OAuth 2.1 + PKCE multi-domain pairing)
recall pair --relay https://recall.grexie.com --domains work,personal
# Or headless with a scoped agent token:
recall pair --relay https://recall.grexie.com --token gxr_...
```

### Go Client Package (`github.com/grexie/recall/pkg/client`)
```go
cfg, _ := client.ResolveConfig("", client.Config{}) // honors local Unix socket, saved SSH/relay profile, and env vars
c, _ := client.New(cfg)
defer c.Close()

hits, _ := c.Recall(ctx, protocol.RecallRequest{
    Namespace: "work",
    Query:     "deployment topology",
    MaxTokens: 1500,
})
```

### Public Docker Image (`ghcr.io/grexie/recall`)
Ships both `recalld` and `recall`. Mount a `/data` volume—SQLite lives at `/data/db` and blobs at `/data/blobs`:
```bash
docker run -d --name recall \
  -p 7420:7420 \
  -v recall-data:/data \
  ghcr.io/grexie/recall:latest

# Operate on memory directly inside the container via the Unix socket:
docker exec recall recall status
```

### With S3 Blob Storage
```bash
recalld serve \
  --data-dir "/Volumes/ExternalSSD/Recall" \
  --blob-backend s3 \
  --s3-bucket my-recall-blobs \
  --s3-region eu-west-2
```

### Optional: Pair `recalld` with Grexie Central (`recall.grexie.com`)
```bash
recalld pair --relay https://recall.grexie.com <PAIRING-CODE>
recalld serve --data-dir "/Volumes/ExternalSSD/Recall" --relay wss://recall.grexie.com --connections 2
```

See [CODEX.md](CODEX.md) for the complete Version 1 architecture specification and [deploy/com.grexie.recalld.plist](deploy/com.grexie.recalld.plist) for the macOS `launchd` service.

## License
MIT — see [LICENSE](LICENSE).
