import type {
  APITokenRecord,
  ArtifactResponse,
  AuthConfig,
  DomainApprovalRequest,
  DomainConfig,
  GraphEdge,
  GraphNode,
  GraphSnapshotResponse,
  IngestJob,
  MeResponse,
  NodeView,
  PasskeyRecord,
  PlanSpec,
  RecallResponse,
  SentinelStats,
  UsageRecord,
} from '../types';
import { runPasskeyAssertion, runPasskeyCreation } from './webauthn';

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'include',
    ...init,
    headers: {
      ...(init?.body instanceof FormData ? {} : { 'Content-Type': 'application/json' }),
      ...(init?.headers || {}),
    },
  });
  const text = await res.text();
  let data: any = {};
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { error: text };
  }
  if (!res.ok) {
    throw new Error(data.error || `Request failed (${res.status})`);
  }
  return data as T;
}

export const api = {
  // Config & Session
  getAuthConfig: () => request<AuthConfig>('/api/v1/auth/config'),
  getMe: () => request<MeResponse>('/api/v1/auth/me'),
  logout: () => request<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),

  // Zero-PII Passkey Auth
  registerPasskey: async (displayName: string, passkeyName: string) => {
    const start = await request<{ challenge_id: string; account_id: string; options: any }>(
      '/api/v1/auth/register/begin',
      { method: 'POST', body: JSON.stringify({ display_name: displayName }) },
    );
    const credential = await runPasskeyCreation(start.options);
    const q = new URLSearchParams({
      challenge_id: start.challenge_id,
      passkey_name: passkeyName || 'Primary Passkey',
    });
    return request<{ account: any; recovery_codes: string[] }>(
      `/api/v1/auth/register/finish?${q.toString()}`,
      { method: 'POST', body: JSON.stringify(credential) },
    );
  },

  loginPasskey: async () => {
    const start = await request<{ challenge_id: string; options: any }>('/api/v1/auth/login/begin', {
      method: 'POST',
    });
    const assertion = await runPasskeyAssertion(start.options);
    return request<{ account: any }>(
      `/api/v1/auth/login/finish?challenge_id=${encodeURIComponent(start.challenge_id)}`,
      { method: 'POST', body: JSON.stringify(assertion) },
    );
  },

  devLogin: (displayName?: string) =>
    request<{ account: any }>('/api/v1/auth/dev-login', {
      method: 'POST',
      body: JSON.stringify({ display_name: displayName || 'Local Vault' }),
    }),

  // Recovery
  recoverWithCode: (accountId: string, code: string) =>
    request<{ account: any }>('/api/v1/auth/recover/code', {
      method: 'POST',
      body: JSON.stringify({ account_id: accountId, code }),
    }),

  beginNodeRecovery: (nodeId: string) =>
    request<{ challenge_id: string; nonce: string; command: string }>('/api/v1/auth/recover/node/begin', {
      method: 'POST',
      body: JSON.stringify({ node_id: nodeId }),
    }),

  finishNodeRecovery: (nodeId: string, challengeId: string, signature: string) =>
    request<{ account: any }>('/api/v1/auth/recover/node/finish', {
      method: 'POST',
      body: JSON.stringify({ node_id: nodeId, challenge_id: challengeId, signature }),
    }),

  // Multi-device Passkey Management
  listPasskeys: () => request<{ passkeys: PasskeyRecord[] }>('/api/v1/auth/passkeys'),
  addPasskey: async (name: string) => {
    const start = await request<{ challenge_id: string; options: any }>('/api/v1/auth/passkeys/begin', {
      method: 'POST',
    });
    const credential = await runPasskeyCreation(start.options);
    const q = new URLSearchParams({ challenge_id: start.challenge_id, passkey_name: name || 'Device Passkey' });
    return request<{ passkey: PasskeyRecord }>(`/api/v1/auth/passkeys/finish?${q.toString()}`, {
      method: 'POST',
      body: JSON.stringify(credential),
    });
  },
  deletePasskey: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/auth/passkeys/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  regenerateRecoveryCodes: () =>
    request<{ recovery_codes: string[] }>('/api/v1/auth/recovery-codes/regenerate', { method: 'POST' }),

  // Isolated Domains & Passkey MCP Domain Approvals
  listDomains: () => request<{ domains: DomainConfig[] }>('/api/v1/domains'),
  createDomain: (payload: { name: string; display_name?: string; description?: string; color?: string; policy?: string }) =>
    request<{ domain: DomainConfig }>('/api/v1/domains', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  listPendingDomainApprovals: () =>
    request<{ approvals: DomainApprovalRequest[] }>('/api/v1/approvals/domain'),
  getDomainApproval: (id: string) =>
    request<{ approval: DomainApprovalRequest; expired: boolean; dev_mode: boolean }>(
      `/api/v1/approvals/domain/${encodeURIComponent(id)}`,
    ),
  approveDomainWithPasskey: async (id: string, grantToToken: boolean, devApprove = false) => {
    if (devApprove) {
      return request<{ status: string; domain: DomainConfig; granted_to_token: boolean }>(
        `/api/v1/approvals/domain/${encodeURIComponent(id)}/finish?dev_approve=true&grant=${grantToToken}`,
        { method: 'POST' },
      );
    }
    const start = await request<{ challenge_id: string; options: any }>(
      `/api/v1/approvals/domain/${encodeURIComponent(id)}/begin`,
      { method: 'POST' },
    );
    const assertion = await runPasskeyAssertion(start.options);
    const q = new URLSearchParams({
      challenge_id: start.challenge_id,
      grant: String(grantToToken),
    });
    return request<{ status: string; domain: DomainConfig; granted_to_token: boolean }>(
      `/api/v1/approvals/domain/${encodeURIComponent(id)}/finish?${q.toString()}`,
      { method: 'POST', body: JSON.stringify(assertion) },
    );
  },
  rejectDomainApproval: (id: string) =>
    request<{ status: string }>(`/api/v1/approvals/domain/${encodeURIComponent(id)}/reject`, { method: 'POST' }),

  // MCP OAuth 2.1 Multi-Domain Passkey Authorization
  approveOAuthWithPasskey: async (
    params: {
      client_id: string;
      client_name: string;
      redirect_uri: string;
      state: string;
      code_challenge: string;
      code_challenge_method: string;
      domains: string[];
      permissions: string[];
    },
    devApprove = false,
  ) => {
    const q = new URLSearchParams({
      client_id: params.client_id,
      client_name: params.client_name,
      redirect_uri: params.redirect_uri,
      state: params.state,
      code_challenge: params.code_challenge,
      code_challenge_method: params.code_challenge_method || 'S256',
      domains: params.domains.join(','),
      permissions: params.permissions.join(','),
    });
    if (devApprove) {
      q.set('dev_approve', 'true');
      return request<{ redirect_url: string; domains: string[] }>(`/api/v1/oauth/approve/finish?${q.toString()}`, {
        method: 'POST',
      });
    }
    const start = await request<{ challenge_id: string; options: any }>('/api/v1/oauth/approve/begin', {
      method: 'POST',
    });
    const assertion = await runPasskeyAssertion(start.options);
    q.set('challenge_id', start.challenge_id);
    return request<{ redirect_url: string; domains: string[] }>(`/api/v1/oauth/approve/finish?${q.toString()}`, {
      method: 'POST',
      body: JSON.stringify(assertion),
    });
  },

  // Paired Sentinel Nodes
  listNodes: () => request<{ nodes: NodeView[] }>('/api/v1/nodes'),
  createPairingCode: () =>
    request<{ code: string; expires_at: number; command: string }>('/api/v1/nodes/pair', { method: 'POST' }),
  deleteNode: (nodeId: string) =>
    request<{ ok: boolean }>(`/api/v1/nodes/${encodeURIComponent(nodeId)}`, { method: 'DELETE' }),

  // Scoped Multi-Domain Agent Tokens
  listTokens: () => request<{ tokens: APITokenRecord[] }>('/api/v1/tokens'),
  createToken: (payload: {
    name: string;
    node_id?: string;
    domains: string[];
    permissions: string[];
    expires_days: number;
  }) =>
    request<{ token: APITokenRecord; secret: string; mcp_url: string; sse_url: string; ingest_url: string }>(
      '/api/v1/tokens',
      { method: 'POST', body: JSON.stringify(payload) },
    ),
  revokeToken: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  // Billing
  getBillingStatus: () =>
    request<{
      account_plan: string;
      effective_plan: PlanSpec;
      billing_status: string;
      grace_until: number;
      has_customer: boolean;
      paired_nodes: number;
      usage: UsageRecord;
      plans: PlanSpec[];
      stripe_configured: boolean;
    }>('/api/v1/billing/status'),
  createCheckout: (tier: string, interval: 'monthly' | 'annual') =>
    request<{ url: string }>('/api/v1/billing/checkout', {
      method: 'POST',
      body: JSON.stringify({ tier, interval }),
    }),
  createBillingPortal: () => request<{ url: string }>('/api/v1/billing/portal', { method: 'POST' }),

  // Live Sentinel Studio RPCs (proxied over yamux on central, direct on standalone)
  rpc: <T>(method: string, params: any = {}, nodeId?: string) =>
    request<T>('/api/v1/studio/rpc', {
      method: 'POST',
      body: JSON.stringify({ node_id: nodeId || '', method, params }),
    }),

  uploadIngest: async (file: File, domain: string, extractor: string, nodeId?: string) => {
    const fd = new FormData();
    fd.append('file', file);
    fd.append('domain', domain);
    fd.append('namespace', domain);
    fd.append('extractor', extractor);
    const q = nodeId ? `?node_id=${encodeURIComponent(nodeId)}` : '';
    return request<{ blob_id: string; job_id: string; status: string; deduplicated: boolean }>(
      `/api/v1/studio/ingest${q}`,
      { method: 'POST', body: fd },
    );
  },

  // Convenience typed Studio RPC helpers
  graphSnapshot: (params: any, nodeId?: string) => api.rpc<GraphSnapshotResponse>('graph.snapshot', params, nodeId),
  recall: (params: any, nodeId?: string) => api.rpc<RecallResponse>('recall', params, nodeId),
  searchDocs: (params: any, nodeId?: string) => api.rpc<RecallResponse>('search_docs', params, nodeId),
  remember: (params: any, nodeId?: string) => api.rpc<{ node: GraphNode; pending_review?: boolean }>('remember', params, nodeId),
  updateNode: (params: any, nodeId?: string) => api.rpc<GraphNode>('node.update', params, nodeId),
  linkNodes: (params: any, nodeId?: string) => api.rpc<{ edge: GraphEdge }>('link', params, nodeId),
  supersedeNode: (oldId: string, newId: string, nodeId?: string) =>
    api.rpc<GraphEdge>('node.supersede', { old_id: oldId, new_id: newId }, nodeId),
  mergeNodes: (sourceId: string, targetId: string, nodeId?: string) =>
    api.rpc<GraphNode>('node.merge', { source_id: sourceId, target_id: targetId }, nodeId),
  forget: (id: string, hardDelete = false, domain?: string, nodeId?: string) =>
    api.rpc<{ id: string }>('forget', { id, hard_delete: hardDelete, namespace: domain }, nodeId),
  getArtifact: (blobId: string, anchor?: any, raw = false, nodeId?: string) =>
    api.rpc<ArtifactResponse>('get_artifact', { blob_id: blobId, anchor, raw }, nodeId),
  listReviewQueue: (nodeId?: string) =>
    api.rpc<{ nodes: GraphNode[]; edges: GraphEdge[] }>('review.list', {}, nodeId),
  decideReview: (itemType: 'node' | 'edge', id: string, approve: boolean, nodeId?: string) =>
    api.rpc<{ ok: boolean }>('review.decide', { item_type: itemType, id, approve }, nodeId),
  listIngestJobs: (domain?: string, nodeId?: string) =>
    api.rpc<{ jobs: IngestJob[] }>('ingest.jobs', { namespace: domain || '', limit: 80 }, nodeId),
  setDomainPolicy: (domain: string, policy: string, nodeId?: string) =>
    api.rpc<any>('namespace.set_policy', { namespace: domain, policy }, nodeId),
  sentinelStats: (nodeId?: string) => api.rpc<SentinelStats>('sentinel.stats', {}, nodeId),
};
