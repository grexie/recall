# Grexie Recall — Version 1 Codex

> **Vision:** A secure, single-binary multimodal memory graph and document search engine. Your data lives on your own self-hosted hardware, optionally connected outbound over redundant, self-repairing WebSockets to a blind central relay (`recall.grexie.com`) so any authorized agent—and you, via a Passkey-secured web UI—can query, visualize, and modify it safely from anywhere.

---

## 1. Core Topology

```text
[ You (Browser) ]              [ External Agents ]
  Passkey / WebAuthn             Scoped API Tokens / OAuth 2.1
         │                              │
         ▼  HTTPS (UI + API)            ▼  HTTPS / MCP (Streamable HTTP / SSE)
┌──────────────────────────────────────────────────────────────────────┐
│                   Central Relay (recall.grexie.com)                  │
│  • Passkey / WebAuthn Auth (no emails/passwords) + Session Cookies   │
│  • Web Memory Studio proxying live RPCs to your self-hosted node     │
│  • Auth, Rate Limits, Stripe Quota • Never persists memories/blobs   │
│  • Multi-socket Session Registry   • Routes to healthy agent tunnel  │
└──────────────────────────────────────────────────────────────────────┘
         ▲  ▲  Outbound Redundant WebSockets (TLS 1.3 / Ed25519 + yamux)
         │  │  (Active-Active / Standby with auto-reconnect + jitter)
┌──────────────────────────────────────────────────────────────────────┐
│                   Self-Hosted Hardware (recalld)                     │
│  • Self-contained Go executable     • Content-addressed blob store   │
│  • SQLite (FTS5 + Graph + Vectors)  • Local disk or S3 blobs         │
│  • Strictly isolated MCP domains    • Async Multimodal Ingest Worker │
│  • Allow-listed directory watch     • Embedded Local Memory Studio   │
└──────────────────────────────────────────────────────────────────────┘
```

### Node Roles
* **Self-Hosted Node (`recalld`):** Owns 100% of the storage, isolated memory domains, graph edges, vector/BM25 indices, and raw binary blobs (local disk/SSD or S3-compatible object storage). Runs standalone and free forever with an embedded Apple-like Web Memory Studio and local MCP server, or pairs optionally with the central relay. Can also invoke local CLI/sidecar extractors (`ffmpeg`, `whisper.cpp`, `poppler`) for zero-egress privacy.
* **Central Relay & Web Portal (`recall.grexie.com`):** Lightweight blind relay running on public infrastructure. Serves the Passkey-authenticated **Web Memory Studio**, terminates public MCP/REST traffic, validates OAuth 2.1 / scoped domain API tokens and Stripe plan entitlements, enforces rate/bandwidth limits, and multiplexes frames down the healthiest WebSocket connected from your self-hosted hardware. **No memory content, graph data, or blobs are stored on the central relay.**

---

## 2. Single-Binary Architecture (`recalld`)

The Go executable ships with zero external database dependencies:

1. **Storage Layer:**
   * **Database:** Embedded SQLite (`modernc.org/sqlite` with FTS5 enabled), configurable anywhere on disk (`--data-dir`, `--db-path`).
   * **Isolated Domains:** Separate memory graphs (`work`, `personal`, custom subjects) with strict domain boundaries across nodes, edges, vectors, FTS5 search, and blobs.
   * **Graph Engine:** Adjacency/edge table with temporal columns (`valid_from`, `valid_to`, `superseded_by`) so facts can be updated without losing audit history.
   * **Hybrid Search:** BM25 (FTS5) + embedded vector similarity + 1–2 hop graph expansion, constrained by a caller-supplied `max_tokens` budget.
   * **Blob Store:** Content-addressed local filesystem (`blobs/sha256/<ab>/<cd>/<hash>`) or S3-compatible bucket (`--blob-backend s3`), giving free deduplication across uploads.
2. **Async Ingest Queue:**
   * SQLite-backed job table (`ingest_jobs`). Uploads immediately return `202 Accepted` with a `blob_id`.
   * Pluggable **Extractor Providers**:
     * *Cloud API Mode:* OpenAI/Deepgram/Gemini for OCR, vision captioning, and speech-to-text.
     * *Local Mode:* Shells out to local `ffmpeg`, `whisper.cpp`, `pdftotext`, or macOS helpers when strict offline privacy is enabled.
3. **Multimodal Anchoring:**
   * Every file type is normalized into text chunks with **exact anchors** pointing back to the raw blob:
     * Text/Markdown: `line_start..line_end`
     * Images: whole-image caption/OCR + optional `bbox`
     * PDFs & Slides: `page_num` / `slide_num`
     * Spreadsheets: `sheet_name!A1:F40`
     * Audio & Video: `t_start_ms..t_end_ms` (+ `keyframe_id` for video)

---

## 3. Passkey Authentication (No Emails / No Passwords)

The central relay eliminates passwords, magic links, and email storage entirely by using **WebAuthn / Passkeys**:

* **Zero PII Registration:** An account is identified by an opaque `account_id` (UUID) and a list of registered WebAuthn credential public keys—no email address or password required.
* **Login Flow:** Touch ID / Face ID / hardware security key signs a server-issued challenge. The relay verifies the signature and issues an `HttpOnly`, `Secure`, `SameSite=Lax` session cookie.
* **Multi-Device & Recovery:** Users can register multiple passkeys (e.g., MacBook Touch ID + iPhone + backup security key) from Settings. Account recovery works via a signed challenge from an already-paired self-hosted node (using its Ed25519 key) or one-time printed recovery codes generated at signup.
* **Node Pairing:** Once signed in with a passkey, click **Add Node** to generate a short-lived pairing code, run `recalld pair --relay https://recall.grexie.com <code>` on your self-hosted hardware, and bind your node's Ed25519 public key directly to your `account_id`.
* **Stripe Without Emails:** Stripe Checkout supports optional email entry solely for receipts if desired, while the relay maps subscriptions strictly by `account_id` ↔ `stripe_customer_id`.

---

## 4. Web Memory Studio (Visualize, Query & Modify)

Served both embedded inside standalone `recalld` and via the blind central relay (which sends all read/write RPCs live over the WebSocket tunnel to your self-hosted hardware). **Closing the tab leaves zero user data on the relay.**

* **Interactive Graph Explorer:**
  * Pan/zoom force-directed graph showing memories, entities, documents, and multimodal assets scoped to the selected domain.
  * Filter by `domain`, `kind`, `trust_level`, and a **temporal time-travel slider** (view the graph as it existed at any past date, showing active vs. superseded edges).
* **Live Query Playground:**
  * Run `recall` and `search_docs` queries directly in the browser with live inspection of BM25 score, vector score, graph-hop path, and `max_tokens` packing.
  * Side-by-side preview of matched multimodal anchors (highlight PDF page/slide, spreadsheet cell range, or seek directly to an audio/video timestamp).
* **Inline Editor & Moderation:**
  * Create, edit, merge, or soft-delete (`forget`) nodes and edges directly in the inspector drawer.
  * Manually link or supersede conflicting facts (mark an old decision `superseded_by` a new one).
  * Review queue for `write_requires_review` domains so untrusted agent writes can be approved or rejected before entering the core graph.
* **Node, Domain & Token Control:**
  * Create/manage isolated domains, approve MCP Passkey domain creation requests, mint/revoke multi-domain scoped agent tokens, monitor tunnel health/latency, inspect the `ingest_jobs` queue, and manage Stripe billing.

---

## 5. Redundant WebSocket Tunnel Protocol

* **Connections:** Each paired self-hosted node maintains at least 2 outbound WebSocket connections to the relay.
* **Multiplexing:** `hashicorp/yamux` over WebSocket allows concurrent MCP queries, Web UI RPCs, streaming responses, and chunked blob fetches with no head-of-line blocking.
* **Self-Repair:**
  * Ping/pong heartbeat every `20s` (below typical NAT/proxy timeouts).
  * Reconnect with exponential backoff + random jitter (`1s` → `30s` cap).
  * Idempotency keys on `remember` and `ingest` mutations so mid-flight drops never duplicate graph nodes.

---

## 6. Security & Zero-Trust Model

1. **Identity & Pairing:**
   * On first run, `recalld` generates an **Ed25519 keypair**. Pairing uses a short-lived one-time code to register the public key. No static master secrets are sent over the wire.
2. **Multi-Domain Scoped Agent Auth:**
   * External agents authenticate via OAuth 2.1 + PKCE (Passkey consent) or revocable bearer tokens scoped by:
     * `domains` (one or more strictly isolated domains, e.g., `["work", "personal"]`)
     * `permissions` (`read:memory`, `write:memory`, `read:blobs`, `ingest:blobs`)
     * `expires_at`
   * MCP clients requesting `create_domain` receive a Passkey-gated approval URL so no domain is created or granted without live biometric/security-key verification.
3. **Data Protection:**
   * TLS 1.3 on all external, UI, and tunnel connections.
   * Strict filesystem allow-list for watched directories (prevents reading `~/.ssh`, `.env`, etc.).
4. **Prompt-Injection Defenses:**
   * All stored chunks and graph nodes carry a `trust_level` (`user_verified`, `agent_inferred`, `web_scrape`, `blob_ocr`).
   * MCP responses wrap retrieved content in clearly delimited data blocks with source provenance so consuming LLMs distinguish memory *data* from system *instructions*.
   * Domains can be locked to `read_only` or `write_requires_review` for untrusted agents.

---

## 7. Minimal MCP Tool Surface

| Tool | Purpose | Key Parameters |
| :--- | :--- | :--- |
| `list_domains` | List authorized isolated memory domains | — |
| `create_domain` | Request creation of a new isolated domain (Passkey-gated) | `domain`, `display_name?`, `description?`, `policy?` |
| `remember` | Store a fact/memory and extract entity links | `text`, `domain`, `entities?`, `valid_from?`, `supersedes_id?`, `source` |
| `recall` | Hybrid search (BM25 + vector + graph hops) | `query`, `domain`, `max_tokens`, `include_history?` |
| `search_docs` | Search ingested documents & multimodal anchors | `query`, `media_types?`, `domain`, `max_tokens` |
| `link` | Explicitly create or supersede a graph edge | `from_id`, `relation`, `to_id`, `domain`, `valid_from?` |
| `forget` | Soft-delete/invalidate a node or edge | `id`, `domain`, `reason?`, `hard_delete?` |
| `get_artifact` | Progressive fetch of a blob or slice | `blob_id`, `domain`, `anchor?` (page, sheet range, time clip) |

A companion REST API handles bulk document uploads (`POST /v1/ingest` → `202 Accepted`), Web UI graph queries/mutations, token management, and health checks.

---

## 8. SQLite Schema Blueprint (v1)

See [`pkg/store/db.go`](pkg/store/db.go).

---

## 9. Relay Billing Plans (Optional — Standalone Self-Hosting is Always Free)

Because users bring their own storage and compute on self-hosted hardware, relay pricing reflects only relay bandwidth, connection overhead, and ongoing development. Pro scales cleanly at **5×, 10×, 20×, and 50× of Plus**.

| Plan | Price | Target | Nodes | Relay Requests / mo | Relay Bandwidth | Rate Limit |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **Free (Local)** | **£0 / mo** | Standalone & evaluating | 1 node (unlimited offline) | 5,000 reqs/mo | 1 GB / mo | 60 req/min |
| **Personal** | **£4 / mo** *(£40/yr)* | Solo devs & everyday graphs | Up to 2 nodes | 100,000 reqs/mo | 20 GB / mo | 300 req/min |
| **Plus** | **£10 / mo** *(£100/yr)* | Power users & multi-agent | Up to 5 nodes | 400,000 reqs/mo | 80 GB / mo | 1,200 req/min |
| **Pro 5×** | **£39 / mo** *(£390/yr)* | Heavy multi-agent workflows | Up to 25 nodes | 2,000,000 reqs/mo | 400 GB / mo | 6,000 req/min |
| **Pro 10×** | **£69 / mo** *(£690/yr)* | High-concurrency agent fleets | Up to 50 nodes | 4,000,000 reqs/mo | 800 GB / mo | 12,000 req/min |
| **Pro 20×** | **£129 / mo** *(£1,290/yr)* | Continuous automation | Up to 100 nodes | 8,000,000 reqs/mo | 1.6 TB / mo | 24,000 req/min |
| **Pro 50×** | **£279 / mo** *(£2,790/yr)* | Maximum relay scale | Up to 250 nodes | 20,000,000 reqs/mo | 4 TB / mo | 60,000 req/min |
