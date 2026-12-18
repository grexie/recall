export type TrustLevel = 'user_verified' | 'agent_inferred' | 'web_scrape' | 'blob_ocr';
export type NodeKind = 'memory' | 'entity' | 'document' | 'media';
export type DomainPolicy = 'open' | 'read_only' | 'write_requires_review';

export interface AuthConfig {
  mode: 'standalone' | 'central';
  rp_id?: string;
  public_url: string;
  dev_mode?: boolean;
  stripe_configured?: boolean;
  node_id?: string;
  node_name?: string;
  paired?: boolean;
  relay_url?: string;
  version: string;
}

export interface Account {
  id: string;
  display_name: string;
  plan_tier: string;
  billing_status: string;
  grace_until?: number;
  created_at: number;
}

export interface PlanSpec {
  tier: string;
  name: string;
  monthly_gbp: number;
  annual_gbp: number;
  target: string;
  max_nodes: number;
  monthly_requests: number;
  monthly_bytes: number;
  rate_limit_per_min: number;
  multimodal_note: string;
  features: string[];
}

export interface UsageRecord {
  account_id: string;
  period: string;
  requests: number;
  bytes: number;
}

export interface MeResponse {
  authenticated: boolean;
  account: Account;
  effective_plan: PlanSpec;
  passkey_count: number;
  unused_recovery_codes: number;
  paired_node_count: number;
  usage: UsageRecord;
  public_url: string;
  stripe_configured: boolean;
}

export interface Anchor {
  line_start?: number;
  line_end?: number;
  page?: number;
  slide?: number;
  sheet_range?: string;
  t_start_ms?: number;
  t_end_ms?: number;
  keyframe_id?: string;
  bbox?: number[];
}

export interface BlobMeta {
  hash: string;
  filename?: string;
  mime_type: string;
  size_bytes: number;
  namespace: string;
  trust_level: TrustLevel;
  created_at: number;
}

export interface GraphNode {
  id: string;
  namespace: string;
  kind: NodeKind;
  title: string;
  content: string;
  blob_hash?: string;
  anchor?: Anchor;
  trust_level: TrustLevel;
  source?: string;
  valid_from: number;
  valid_to?: number | null;
  superseded_by?: string;
  review_status: 'approved' | 'pending' | 'rejected';
  created_at: number;
}

export interface GraphEdge {
  id: string;
  namespace: string;
  from_node: string;
  to_node: string;
  relation: string;
  weight: number;
  valid_from: number;
  valid_to?: number | null;
  review_status: 'approved' | 'pending' | 'rejected';
  created_at: number;
}

export interface DomainConfig {
  name: string;
  display_name: string;
  description?: string;
  color: string;
  policy: DomainPolicy;
  node_count?: number;
  edge_count?: number;
  blob_count?: number;
  created_at?: number;
  updated_at?: number;
}

export interface DomainApprovalRequest {
  id: string;
  account_id: string;
  token_id?: string;
  requested_by: string;
  domain: string;
  display_name: string;
  description?: string;
  color: string;
  policy: DomainPolicy;
  grant_to_current_token: boolean;
  status: 'pending' | 'approved' | 'rejected';
  expires_at: string;
  created_at: number;
}

export interface GraphSnapshotResponse {
  nodes: GraphNode[];
  edges: GraphEdge[];
  blobs?: Record<string, BlobMeta>;
  namespaces: { namespace: string; display_name?: string; color?: string; policy: DomainPolicy; node_count?: number }[];
  min_time: number;
  max_time: number;
}

export interface RecallHit {
  node: GraphNode;
  blob?: BlobMeta;
  bm25_score: number;
  vector_score: number;
  graph_score: number;
  final_score: number;
  hop_depth: number;
  hop_path?: string[];
  tokens_used: number;
}

export interface RecallResponse {
  query: string;
  namespace?: string;
  hits: RecallHit[];
  total_tokens: number;
  budget_tokens: number;
  truncated: boolean;
  duration_ms: number;
}

export interface ArtifactResponse {
  blob: BlobMeta;
  anchor?: Anchor;
  mime_type: string;
  slice_text?: string;
  data_base64?: string;
  truncated: boolean;
  total_bytes: number;
}

export interface IngestJob {
  id: string;
  blob_hash: string;
  filename?: string;
  mime_type?: string;
  namespace?: string;
  status: 'queued' | 'processing' | 'done' | 'failed';
  extractor: string;
  error?: string;
  chunks_created: number;
  created_at: number;
  updated_at: number;
}

export interface SocketTelemetry {
  socket_id: string;
  conn_index: number;
  remote_addr: string;
  version: string;
  connected_at: number;
  latency_ms: number;
  open_streams: number;
  healthy: boolean;
}

export interface NodeView {
  node_id: string;
  account_id: string;
  node_name: string;
  public_key: string;
  paired_at: number;
  last_seen_at?: number;
  telemetry: {
    node_id: string;
    node_name: string;
    online: boolean;
    socket_count: number;
    avg_rtt_ms: number;
    sockets: SocketTelemetry[];
  };
}

export interface APITokenRecord {
  id: string;
  name: string;
  prefix: string;
  namespace?: string;
  domains: string[];
  permissions: string[];
  expires_at?: number | null;
  revoked_at?: number | null;
  last_used_at?: number | null;
  created_at: number;
}

export interface PasskeyRecord {
  id: string;
  account_id: string;
  name: string;
  created_at: number;
  last_used_at?: number;
}

export interface SentinelStats {
  node_id: string;
  node_name: string;
  version: string;
  uptime_sec: number;
  node_count: number;
  edge_count: number;
  blob_count: number;
  blob_bytes: number;
  pending_reviews: number;
  queued_jobs: number;
  watched_dirs?: string[];
  extractor_mode: string;
}

export type StudioView =
  | 'graph'
  | 'playground'
  | 'review'
  | 'ingest'
  | 'domains'
  | 'nodes'
  | 'tokens'
  | 'settings';
