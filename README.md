# Grexie Recall (`recalld`)

> **Open-Source, Single-Binary Multimodal Memory Graph & Document Search Engine.**
> Run 100% standalone & free on your own hardware (Mac mini, Linux, or Docker)—or pair optionally with Grexie Central (`recall.grexie.com`) over redundant, self-repairing `yamux` WebSockets.

## Highlights
- **100% Standalone & Free:** Built-in SQLite (FTS5 BM25 + embedded vectors + temporal graph edges), content-addressed blob storage, local MCP server (`stdio` + Streamable HTTP / SSE), and an embedded **Apple-like Local Web Memory Studio** on `http://127.0.0.1:7420`.
- **Strict Per-Domain Memory Isolation:** Organize memories into separate domains (`personal`, `work`, custom subjects). Nodes, edges, vectors, FTS5 hits, and blobs never leak across domains.
- **Flexible Storage Locations & Optional S3 Blobs:**
  - Defaults to `~/Library/Application Support/Grexie Recall` on macOS and `~/.grexie-recall` on Linux.
  - Override anywhere on disk (e.g. an external SSD): `--data-dir "/Volumes/ExternalSSD/Recall"`, or explicitly split `--db-path /data/db --blobs-dir /data/blobs`.
  - Optionally offload content-addressed blobs to any S3-compatible bucket (AWS S3, Cloudflare R2, MinIO, Backblaze B2) with `--blob-backend s3 --s3-bucket <bucket>`.
- **Multimodal Anchoring:** Text/Markdown (`line_start..line_end`), CSV/XLSX (`Sheet1!A1:F40`), PDF (`page`), PPTX (`slide`), Images (`bbox` + OCR), Audio & Video (`t_start_ms..t_end_ms` + `keyframe_id`).
- **Zero-Trust Security:** Ed25519 identity, strict allow-listed directory watcher (blocks `~/.ssh`, `.env`, `.aws`, keys), and `<recall_memory_data>` prompt-injection data boundaries on every MCP response.

## Quickstart (Standalone & Free)

### Native Single Binary
```bash
make build
./bin/recalld serve --seed-demo
# Open http://127.0.0.1:7420 for the Apple-like Local Web Memory Studio
# MCP Streamable HTTP: http://127.0.0.1:7420/mcp
```

### Public Docker Image (`ghcr.io/grexie/recall`)
Just mount a `/data` volume—SQLite lives at `/data/db` and blobs at `/data/blobs`:
```bash
docker run -d --name recall \
  -p 7420:7420 \
  -v recall-data:/data \
  ghcr.io/grexie/recall:latest
```

### With S3 Blob Storage
```bash
recalld serve \
  --data-dir "/Volumes/ExternalSSD/Recall" \
  --blob-backend s3 \
  --s3-bucket my-recall-blobs \
  --s3-region eu-west-2
```

### Optional: Pair with Grexie Central (`recall.grexie.com`)
```bash
recalld pair --relay https://recall.grexie.com <PAIRING-CODE>
recalld serve --data-dir "/Volumes/ExternalSSD/Recall" --relay wss://recall.grexie.com --connections 2
```

See [CODEX.md](CODEX.md) for the complete Version 1 architecture specification and [deploy/com.grexie.recalld.plist](deploy/com.grexie.recalld.plist) for the macOS `launchd` service.

## License
MIT — see [LICENSE](LICENSE).
