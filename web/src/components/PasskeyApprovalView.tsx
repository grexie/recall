import React, { useEffect, useState } from 'react';
import {
  Check,
  CheckCircle2,
  Fingerprint,
  Layers,
  Lock,
  Plus,
  ShieldCheck,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import type { AuthConfig, DomainApprovalRequest, DomainConfig } from '../types';

const DOMAIN_COLORS = ['#007AFF', '#5856D6', '#34C759', '#FF9500', '#AF52DE', '#30B0C7', '#FF2D55'];

interface PasskeyApprovalViewProps {
  kind: 'domain' | 'oauth';
  approvalId?: string;
  config: AuthConfig;
  onDone: () => void;
}

export const PasskeyApprovalView: React.FC<PasskeyApprovalViewProps> = ({
  kind,
  approvalId,
  config,
  onDone,
}) => {
  if (kind === 'domain' && approvalId) {
    return <MCPDomainCreateSheet approvalId={approvalId} config={config} onDone={onDone} />;
  }
  return <MCPOAuthConsentSheet config={config} />;
};

// Sheet 1: MCP client requested `create_domain` -> requires live Passkey authentication!
const MCPDomainCreateSheet: React.FC<{ approvalId: string; config: AuthConfig; onDone: () => void }> = ({
  approvalId,
  config,
  onDone,
}) => {
  const [approval, setApproval] = useState<DomainApprovalRequest | null>(null);
  const [expired, setExpired] = useState(false);
  const [grantToToken, setGrantToToken] = useState(true);
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [completed, setCompleted] = useState<'approved' | 'rejected' | null>(null);

  useEffect(() => {
    api
      .getDomainApproval(approvalId)
      .then((res) => {
        setApproval(res.approval);
        setExpired(res.expired);
        setGrantToToken(res.approval.grant_to_current_token);
        if (res.approval.status === 'approved') setCompleted('approved');
        if (res.approval.status === 'rejected') setCompleted('rejected');
      })
      .catch((e) => setError(e.message))
      .finally(() => setLoading(false));
  }, [approvalId]);

  const handleApprove = async (devBypass = false) => {
    setError('');
    setSubmitting(true);
    try {
      await api.approveDomainWithPasskey(approvalId, grantToToken, devBypass);
      setCompleted('approved');
    } catch (e: any) {
      setError(e.message || 'Passkey verification failed');
    } finally {
      setSubmitting(false);
    }
  };

  const handleReject = async () => {
    setSubmitting(true);
    try {
      await api.rejectDomainApproval(approvalId);
      setCompleted('rejected');
    } catch (e: any) {
      setError(e.message);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="portal-page">
      <div className="portal-card" style={{ maxWidth: 480 }}>
        <div
          className="touchid-badge"
          style={{
            background:
              completed === 'approved'
                ? 'linear-gradient(155deg, #28CD41, #1E9E35)'
                : completed === 'rejected'
                  ? 'linear-gradient(155deg, #FF3B30, #D70015)'
                  : 'linear-gradient(155deg, var(--apple-blue), var(--apple-indigo))',
          }}
        >
          {completed === 'approved' ? (
            <CheckCircle2 size={30} />
          ) : completed === 'rejected' ? (
            <XCircle size={30} />
          ) : (
            <Fingerprint size={30} />
          )}
        </div>

        {loading ? (
          <p style={{ textAlign: 'center', color: 'var(--text-secondary)' }}>Loading passkey approval request…</p>
        ) : !approval ? (
          <div style={{ textAlign: 'center' }}>
            <h2 style={{ margin: '0 0 8px', fontSize: 20 }}>Approval Not Found</h2>
            <p style={{ color: 'var(--text-secondary)', fontSize: 13.5 }}>{error || 'This link may have expired.'}</p>
            <button type="button" className="btn btn-primary" onClick={onDone}>
              Open Memory Studio
            </button>
          </div>
        ) : completed === 'approved' ? (
          <div style={{ textAlign: 'center' }}>
            <h2 style={{ margin: '0 0 6px', fontSize: 22, letterSpacing: '-0.02em' }}>Domain Created</h2>
            <p style={{ color: 'var(--text-secondary)', fontSize: 13.5, lineHeight: 1.5, marginBottom: 20 }}>
              The isolated domain <strong>{approval.display_name}</strong> (<span className="mono">{approval.domain}</span>) was verified with your Passkey. You can return to your MCP client now.
            </p>
            <button type="button" className="btn btn-primary btn-lg" style={{ width: '100%' }} onClick={onDone}>
              Open in Memory Studio
            </button>
          </div>
        ) : completed === 'rejected' ? (
          <div style={{ textAlign: 'center' }}>
            <h2 style={{ margin: '0 0 6px', fontSize: 22 }}>Request Declined</h2>
            <p style={{ color: 'var(--text-secondary)', fontSize: 13.5, marginBottom: 20 }}>
              No domain was created and the MCP client was not granted access.
            </p>
            <button type="button" className="btn" onClick={onDone}>
              Return to Studio
            </button>
          </div>
        ) : (
          <>
            <h1 style={{ textAlign: 'center', margin: '0 0 6px', fontSize: 22, fontWeight: 700, letterSpacing: '-0.025em' }}>
              Approve New Memory Domain
            </h1>
            <p style={{ textAlign: 'center', margin: '0 0 20px', fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.45 }}>
              <strong>{approval.requested_by}</strong> requested creating a new strictly isolated domain on your self-hosted hardware.
            </p>

            <div
              style={{
                padding: 16,
                borderRadius: 16,
                background: 'var(--bg-subtle)',
                border: '1px solid var(--border-hairline)',
                marginBottom: 16,
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                <span className="domain-dot" style={{ width: 12, height: 12, background: approval.color || '#007AFF' }} />
                <span style={{ fontSize: 16, fontWeight: 600 }}>{approval.display_name}</span>
                <span className="pill mono" style={{ marginLeft: 'auto' }}>{approval.domain}</span>
              </div>
              {approval.description && (
                <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>{approval.description}</div>
              )}
              <div style={{ display: 'flex', gap: 8, marginTop: 4 }}>
                <span className="pill blue">
                  <Lock size={11} /> Strictly Isolated Memory
                </span>
                <span className="pill">Policy: {approval.policy}</span>
              </div>
            </div>

            <label
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 10,
                padding: '10px 12px',
                borderRadius: 12,
                background: 'var(--bg-card)',
                border: '1px solid var(--border-hairline)',
                marginBottom: 16,
                cursor: 'pointer',
                fontSize: 13,
              }}
            >
              <input
                type="checkbox"
                checked={grantToToken}
                onChange={(e) => setGrantToToken(e.target.checked)}
                style={{ accentColor: 'var(--apple-blue)', width: 16, height: 16 }}
              />
              <span>Also authorize <strong>{approval.requested_by}</strong> to access this new domain</span>
            </label>

            {error && (
              <div style={{ marginBottom: 12, padding: '9px 12px', borderRadius: 10, background: 'var(--apple-red-soft)', color: 'var(--apple-red)', fontSize: 12.5 }}>
                {error}
              </div>
            )}

            {expired ? (
              <div className="pill red" style={{ width: '100%', justifyContent: 'center', padding: 10 }}>
                This approval request expired. Ask your MCP client to request again.
              </div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 9 }}>
                <button
                  type="button"
                  className="btn btn-primary btn-lg"
                  disabled={submitting}
                  onClick={() => handleApprove(false)}
                >
                  <Fingerprint size={19} />
                  {submitting ? 'Verifying Passkey…' : 'Approve with Touch ID / Passkey'}
                </button>
                {config.dev_mode && (
                  <button type="button" className="btn" disabled={submitting} onClick={() => handleApprove(true)}>
                    Dev-Mode Quick Approve
                  </button>
                )}
                <button type="button" className="btn btn-ghost" disabled={submitting} onClick={handleReject}>
                  Decline Request
                </button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
};

// Sheet 2: MCP OAuth 2.1 Multi-Domain Passkey Authorization (/oauth/authorize)
const MCPOAuthConsentSheet: React.FC<{ config: AuthConfig }> = ({ config }) => {
  const qs = new URLSearchParams(window.location.search);
  const clientId = qs.get('client_id') || '';
  const clientName = qs.get('client_name') || clientId || 'External MCP Client';
  const redirectUri = qs.get('redirect_uri') || '';
  const state = qs.get('state') || '';
  const codeChallenge = qs.get('code_challenge') || '';
  const codeChallengeMethod = qs.get('code_challenge_method') || 'S256';
  const requestedDomains = (qs.get('domains') || '')
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);

  const [domains, setDomains] = useState<DomainConfig[]>([
    { name: 'personal', display_name: 'Personal', description: 'Private everyday memory', color: '#007AFF', policy: 'open' },
    { name: 'work', display_name: 'Work', description: 'Projects & engineering memory', color: '#5856D6', policy: 'open' },
  ]);
  const [selectedDomains, setSelectedDomains] = useState<string[]>(
    requestedDomains.length > 0 ? requestedDomains : ['work'],
  );
  const [selectedPerms, setSelectedPerms] = useState<string[]>([
    'read:memory',
    'write:memory',
    'read:blobs',
    'ingest:blobs',
    'domains:create',
  ]);
  const [addingDomain, setAddingDomain] = useState(false);
  const [newSlug, setNewSlug] = useState('');
  const [newColor, setNewColor] = useState(DOMAIN_COLORS[2]);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    api
      .listDomains()
      .then((res) => {
        if (res.domains?.length) {
          setDomains(res.domains);
          setSelectedDomains((prev) => (prev.length ? prev : [res.domains[0].name]));
        }
      })
      .catch(() => {
        // User may not have a session cookie yet; fresh Passkey assertion authenticates them directly!
      });
  }, []);

  const toggleDomain = (slug: string) => {
    setSelectedDomains((prev) => (prev.includes(slug) ? prev.filter((d) => d !== slug) : [...prev, slug]));
  };

  const togglePerm = (perm: string) => {
    setSelectedPerms((prev) => (prev.includes(perm) ? prev.filter((p) => p !== perm) : [...prev, perm]));
  };

  const addInlineDomain = () => {
    const slug = newSlug
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9-]+/g, '-')
      .replace(/^-|-$/g, '');
    if (slug.length < 2) return;
    if (!domains.some((d) => d.name === slug)) {
      setDomains((prev) => [
        ...prev,
        {
          name: slug,
          display_name: slug.charAt(0).toUpperCase() + slug.slice(1),
          description: 'Created during Passkey authorization',
          color: newColor,
          policy: 'open',
        },
      ]);
    }
    if (!selectedDomains.includes(slug)) {
      setSelectedDomains((prev) => [...prev, slug]);
    }
    setNewSlug('');
    setAddingDomain(false);
  };

  const handleAuthorize = async (devBypass = false) => {
    if (selectedDomains.length === 0) {
      setError('Select at least one isolated domain to authorize.');
      return;
    }
    setError('');
    setSubmitting(true);
    try {
      const res = await api.approveOAuthWithPasskey(
        {
          client_id: clientId,
          client_name: clientName,
          redirect_uri: redirectUri,
          state,
          code_challenge: codeChallenge,
          code_challenge_method: codeChallengeMethod,
          domains: selectedDomains,
          permissions: selectedPerms,
        },
        devBypass,
      );
      window.location.href = res.redirect_url;
    } catch (e: any) {
      setError(e.message || 'Passkey authorization failed');
      setSubmitting(false);
    }
  };

  return (
    <div className="portal-page">
      <div className="portal-card" style={{ maxWidth: 520 }}>
        <div className="touchid-badge">
          <ShieldCheck size={30} />
        </div>
        <h1 style={{ textAlign: 'center', margin: '0 0 6px', fontSize: 22, fontWeight: 700, letterSpacing: '-0.025em' }}>
          Authorize MCP Domains
        </h1>
        <p style={{ textAlign: 'center', margin: '0 0 20px', fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.45 }}>
          <strong>{clientName}</strong> wants to connect to your Grexie Recall memory graph. Choose which strictly isolated domains to authorize:
        </p>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8 }}>
          <span className="field-label" style={{ margin: 0 }}>
            <Layers size={12} style={{ verticalAlign: -1, marginRight: 5 }} />
            Authorized Domains ({selectedDomains.length} selected)
          </span>
          <button type="button" className="btn btn-sm btn-ghost" onClick={() => setAddingDomain(!addingDomain)}>
            <Plus size={13} /> New Domain
          </button>
        </div>

        {addingDomain && (
          <div style={{ display: 'flex', gap: 8, marginBottom: 10, padding: 10, borderRadius: 12, background: 'var(--bg-subtle)' }}>
            <input
              className="input"
              placeholder="e.g. finance, fitness, project-x"
              value={newSlug}
              onChange={(e) => setNewSlug(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && (e.preventDefault(), addInlineDomain())}
            />
            <select className="select" style={{ width: 90 }} value={newColor} onChange={(e) => setNewColor(e.target.value)}>
              {DOMAIN_COLORS.map((c) => (
                <option key={c} value={c}>{c}</option>
              ))}
            </select>
            <button type="button" className="btn btn-primary" onClick={addInlineDomain}>Add</button>
          </div>
        )}

        <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginBottom: 16 }}>
          {domains.map((d) => {
            const active = selectedDomains.includes(d.name);
            return (
              <button
                key={d.name}
                type="button"
                onClick={() => toggleDomain(d.name)}
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 12,
                  padding: '11px 14px',
                  borderRadius: 13,
                  border: active ? '1.5px solid var(--apple-blue)' : '1px solid var(--border-hairline)',
                  background: active ? 'var(--apple-blue-soft)' : 'var(--bg-card)',
                  cursor: 'pointer',
                  textAlign: 'left',
                  transition: 'all 140ms var(--ease-spring)',
                }}
              >
                <span className="domain-dot" style={{ width: 11, height: 11, background: d.color || '#007AFF' }} />
                <div style={{ flex: 1 }}>
                  <div style={{ fontSize: 14, fontWeight: 600 }}>{d.display_name || d.name}</div>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                    <span className="mono">{d.name}</span>
                    {d.description ? ` · ${d.description}` : ' · Strictly isolated memory'}
                  </div>
                </div>
                <div
                  style={{
                    width: 22,
                    height: 22,
                    borderRadius: '50%',
                    background: active ? 'var(--apple-blue)' : 'var(--bg-subtle)',
                    color: '#fff',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                  }}
                >
                  {active && <Check size={13} strokeWidth={3} />}
                </div>
              </button>
            );
          })}
        </div>

        <div className="field-label">Capabilities</div>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 18 }}>
          {['read:memory', 'write:memory', 'read:blobs', 'ingest:blobs', 'domains:create'].map((perm) => (
            <button
              key={perm}
              type="button"
              className={`filter-chip ${selectedPerms.includes(perm) ? 'active' : ''}`}
              onClick={() => togglePerm(perm)}
            >
              {perm}
            </button>
          ))}
        </div>

        {error && (
          <div style={{ marginBottom: 12, padding: '9px 12px', borderRadius: 10, background: 'var(--apple-red-soft)', color: 'var(--apple-red)', fontSize: 12.5 }}>
            {error}
          </div>
        )}

        <div style={{ display: 'flex', flexDirection: 'column', gap: 9 }}>
          <button
            type="button"
            className="btn btn-primary btn-lg"
            disabled={submitting || !redirectUri}
            onClick={() => handleAuthorize(false)}
          >
            <Fingerprint size={19} />
            {submitting ? 'Verifying Passkey…' : `Authorize ${selectedDomains.length} Domain${selectedDomains.length === 1 ? '' : 's'} with Passkey`}
          </button>
          {config.dev_mode && (
            <button type="button" className="btn" disabled={submitting} onClick={() => handleAuthorize(true)}>
              Dev-Mode Quick Authorize
            </button>
          )}
        </div>
      </div>
    </div>
  );
};
