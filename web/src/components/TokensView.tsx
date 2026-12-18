import React, { useEffect, useState } from 'react';
import {
  Check,
  Copy,
  Key,
  Layers,
  Plus,
  Shield,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { APITokenRecord, AuthConfig, DomainConfig } from '../types';

interface TokensViewProps {
  config: AuthConfig;
  domains: DomainConfig[];
  onNotify: (msg: string, isErr?: boolean) => void;
}

const ALL_PERMS = ['read:memory', 'write:memory', 'read:blobs', 'ingest:blobs', 'domains:create'];

export const TokensView: React.FC<TokensViewProps> = ({ config, domains, onNotify }) => {
  const isStandalone = config.mode === 'standalone';
  const [tokens, setTokens] = useState<APITokenRecord[]>([]);
  const [showCreate, setShowCreate] = useState(false);
  const [name, setName] = useState('');
  const [selectedDomains, setSelectedDomains] = useState<string[]>(['work']);
  const [selectedPerms, setSelectedPerms] = useState<string[]>(ALL_PERMS);
  const [expiresDays, setExpiresDays] = useState(90);
  const [createdSecret, setCreatedSecret] = useState<{ secret: string; mcp_url: string; sse_url: string; domains: string[] } | null>(null);
  const [copiedKey, setCopiedKey] = useState('');

  const load = () => {
    if (isStandalone) return;
    api
      .listTokens()
      .then((res) => setTokens(res.tokens || []))
      .catch(() => {});
  };

  useEffect(() => {
    load();
  }, [isStandalone]);

  const toggleDomain = (slug: string) => {
    setSelectedDomains((prev) => (prev.includes(slug) ? prev.filter((d) => d !== slug) : [...prev, slug]));
  };

  const togglePerm = (p: string) => {
    setSelectedPerms((prev) => (prev.includes(p) ? prev.filter((x) => x !== p) : [...prev, p]));
  };

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    if (selectedDomains.length === 0) {
      onNotify('Select at least one isolated domain', true);
      return;
    }
    try {
      const res = await api.createToken({
        name: name.trim() || 'MCP Agent',
        domains: selectedDomains,
        permissions: selectedPerms,
        expires_days: expiresDays,
      });
      setCreatedSecret({ secret: res.secret, mcp_url: res.mcp_url, sse_url: res.sse_url, domains: res.token.domains });
      setShowCreate(false);
      setName('');
      load();
    } catch (err: any) {
      onNotify(err.message || 'Could not create token', true);
    }
  };

  const revoke = async (id: string) => {
    try {
      await api.revokeToken(id);
      onNotify('Agent token revoked');
      load();
    } catch (e: any) {
      onNotify(e.message, true);
    }
  };

  const copy = (id: string, text: string) => {
    navigator.clipboard.writeText(text);
    setCopiedKey(id);
    setTimeout(() => setCopiedKey(''), 1800);
  };

  const pubBase = (config.public_url || window.location.origin).replace(/\/$/, '');
  const localMCPConfig = JSON.stringify(
    {
      mcpServers: {
        'grexie-recall-local': {
          command: 'recalld',
          args: ['mcp'],
        },
      },
    },
    null,
    2,
  );

  const remoteMCPConfig = JSON.stringify(
    {
      mcpServers: {
        'grexie-recall': {
          url: `${pubBase}/mcp`,
          headers: {
            Authorization: `Bearer ${createdSecret?.secret || 'gxr_YOUR_SCOPED_TOKEN'}`,
          },
        },
      },
    },
    null,
    2,
  );

  return (
    <div className="view-scroll">
      <div className="view-container">
        <div className="section-header">
          <div>
            <h1 className="section-title">MCP &amp; Multi-Domain Agent Tokens</h1>
            <p className="section-desc">
              {isStandalone
                ? 'Connect Claude, Cursor, or Antigravity directly to your self-hosted hardware via stdio or Streamable HTTP with full isolated domain support.'
                : 'Issue revocable bearer tokens authorizing one or more isolated domains—or let MCP clients sign in natively via Passkey OAuth 2.1.'}
            </p>
          </div>
          {!isStandalone && (
            <button type="button" className="btn btn-primary" onClick={() => setShowCreate(true)}>
              <Plus size={15} /> Create Scoped Token
            </button>
          )}
        </div>

        {/* MCP Connection Snippets */}
        <div className="grid-2">
          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <strong style={{ fontSize: 14.5 }}>
                {isStandalone ? 'Local Streamable HTTP / SSE MCP' : 'Remote MCP (Streamable HTTP + OAuth 2.1)'}
              </strong>
              <button type="button" className="btn btn-sm" onClick={() => copy('remote', remoteMCPConfig)}>
                {copiedKey === 'remote' ? <Check size={12} /> : <Copy size={12} />} Copy
              </button>
            </div>
            <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>
              Endpoint: <span className="mono">{pubBase}/mcp</span> · Discovery: <span className="mono">/.well-known/oauth-protected-resource</span>
            </div>
            <div className="code-box">{remoteMCPConfig}</div>
          </div>

          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <strong style={{ fontSize: 14.5 }}>
                {isStandalone ? 'Local stdio MCP (Zero Network)' : 'Passkey Domain Creation in MCP'}
              </strong>
              {isStandalone && (
                <button type="button" className="btn btn-sm" onClick={() => copy('stdio', localMCPConfig)}>
                  {copiedKey === 'stdio' ? <Check size={12} /> : <Copy size={12} />} Copy
                </button>
              )}
            </div>
            {isStandalone ? (
              <>
                <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>
                  Runs directly against your local SQLite FTS5 graph on your self-hosted hardware.
                </div>
                <div className="code-box">{localMCPConfig}</div>
              </>
            ) : (
              <div style={{ fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
                <p style={{ margin: '0 0 10px' }}>
                  Connected MCP clients see <strong>8 tools</strong>: <span className="mono">list_domains</span>,{' '}
                  <span className="mono">create_domain</span>, <span className="mono">remember</span>,{' '}
                  <span className="mono">recall</span>, <span className="mono">search_docs</span>,{' '}
                  <span className="mono">link</span>, <span className="mono">forget</span>, and{' '}
                  <span className="mono">get_artifact</span>.
                </p>
                <p style={{ margin: 0 }}>
                  When an MCP client calls <span className="mono">create_domain</span>, the central relay returns an Apple Passkey approval link (<span className="mono">{pubBase}/approve/domain/...</span>) so you verify new isolated domains with Touch ID / Face ID before granting access.
                </p>
              </div>
            )}
          </div>
        </div>

        {/* Scoped Agent Tokens List (Central Mode) */}
        {!isStandalone && (
          <div className="card" style={{ padding: 0, overflow: 'hidden' }}>
            <div style={{ padding: '14px 18px', borderBottom: '1px solid var(--border-hairline)', fontWeight: 600, fontSize: 14 }}>
              Issued Agent Tokens ({tokens.length})
            </div>
            {tokens.length === 0 ? (
              <div style={{ padding: 36, textAlign: 'center', color: 'var(--text-secondary)', fontSize: 13 }}>
                <Key size={24} style={{ opacity: 0.4, marginBottom: 8 }} />
                <div>No scoped tokens issued yet. Create one above or authorize an MCP client via Passkey OAuth 2.1.</div>
              </div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column' }}>
                {tokens.map((t) => {
                  const revoked = Boolean(t.revoked_at);
                  const doms = t.domains?.length ? t.domains : t.namespace ? [t.namespace] : ['personal'];
                  return (
                    <div
                      key={t.id}
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 14,
                        padding: '14px 18px',
                        borderBottom: '1px solid var(--border-hairline)',
                        opacity: revoked ? 0.5 : 1,
                        flexWrap: 'wrap',
                      }}
                    >
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                          <strong style={{ fontSize: 14 }}>{t.name}</strong>
                          <span className="pill mono">{t.prefix}…</span>
                          {revoked && <span className="pill red">Revoked</span>}
                        </div>
                        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                          {doms.map((d) => (
                            <span key={d} className="pill blue"><Layers size={10} /> {d}</span>
                          ))}
                          {t.permissions.map((p) => (
                            <span key={p} className="pill">{p}</span>
                          ))}
                        </div>
                      </div>
                      {!revoked && (
                        <button type="button" className="btn btn-danger btn-sm" onClick={() => revoke(t.id)}>
                          <Trash2 size={13} /> Revoke
                        </button>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        )}
      </div>

      {/* Create Multi-Domain Scoped Token Modal */}
      {showCreate && (
        <div className="modal-backdrop" onClick={() => setShowCreate(false)}>
          <form className="modal-sheet" onSubmit={create} onClick={(e) => e.stopPropagation()} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <strong style={{ fontSize: 17 }}>Create Multi-Domain MCP Token</strong>
              <button type="button" className="icon-btn" onClick={() => setShowCreate(false)}>
                <X size={16} />
              </button>
            </div>
            <div>
              <label className="field-label">Token Name</label>
              <input className="input" required placeholder="e.g. Claude Work Assistant" value={name} onChange={(e) => setName(e.target.value)} />
            </div>

            <div>
              <label className="field-label">Authorized Isolated Domains (Select One or More)</label>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                {domains.map((d) => (
                  <button
                    key={d.name}
                    type="button"
                    className={`filter-chip ${selectedDomains.includes(d.name) ? 'active' : ''}`}
                    onClick={() => toggleDomain(d.name)}
                  >
                    <span className="domain-dot" style={{ width: 7, height: 7, background: selectedDomains.includes(d.name) ? '#fff' : d.color }} />
                    {d.display_name || d.name}
                  </button>
                ))}
              </div>
            </div>

            <div>
              <label className="field-label">Permissions</label>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                {ALL_PERMS.map((p) => (
                  <button
                    key={p}
                    type="button"
                    className={`filter-chip ${selectedPerms.includes(p) ? 'active' : ''}`}
                    onClick={() => togglePerm(p)}
                  >
                    {p}
                  </button>
                ))}
              </div>
            </div>

            <div>
              <label className="field-label">Expiration</label>
              <select className="select" value={expiresDays} onChange={(e) => setExpiresDays(Number(e.target.value))}>
                <option value={7}>7 days</option>
                <option value={30}>30 days</option>
                <option value={90}>90 days</option>
                <option value={365}>1 year</option>
                <option value={0}>No expiry</option>
              </select>
            </div>

            <button type="submit" className="btn btn-primary btn-lg">
              <Shield size={16} /> Generate Scoped Token
            </button>
          </form>
        </div>
      )}

      {/* Reveal-Once Token Secret Sheet */}
      {createdSecret && (
        <div className="modal-backdrop" onClick={() => setCreatedSecret(null)}>
          <div className="modal-sheet" onClick={(e) => e.stopPropagation()} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <strong style={{ fontSize: 17 }}>Copy Your Agent Token</strong>
              <button type="button" className="icon-btn" onClick={() => setCreatedSecret(null)}>
                <X size={16} />
              </button>
            </div>
            <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)' }}>
              This token is displayed <strong>once</strong>. Only its SHA-256 hash is stored on the central relay. Authorized domains:{' '}
              <strong>{createdSecret.domains.join(', ')}</strong>.
            </p>
            <div className="code-box">{createdSecret.secret}</div>
            <button type="button" className="btn btn-primary" onClick={() => copy('secret', createdSecret.secret)}>
              {copiedKey === 'secret' ? <Check size={14} /> : <Copy size={14} />}
              {copiedKey === 'secret' ? 'Copied to Clipboard' : 'Copy Bearer Token'}
            </button>
          </div>
        </div>
      )}
    </div>
  );
};
