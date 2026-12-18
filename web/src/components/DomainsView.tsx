import React, { useState } from 'react';
import {
  Fingerprint,
  Layers,
  Lock,
  Plus,
  ShieldAlert,
  ShieldCheck,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { AuthConfig, DomainApprovalRequest, DomainConfig, DomainPolicy } from '../types';

interface DomainsViewProps {
  config: AuthConfig;
  domains: DomainConfig[];
  activeDomain: string;
  pendingApprovals: DomainApprovalRequest[];
  nodeId?: string;
  onSelectDomain: (slug: string) => void;
  onOpenCreate: () => void;
  onRefresh: () => void;
  onNotify: (msg: string, isErr?: boolean) => void;
}

export const DomainsView: React.FC<DomainsViewProps> = ({
  config,
  domains,
  activeDomain,
  pendingApprovals,
  nodeId,
  onSelectDomain,
  onOpenCreate,
  onRefresh,
  onNotify,
}) => {
  const [busyId, setBusyId] = useState<string | null>(null);

  const changePolicy = async (domain: string, policy: DomainPolicy) => {
    setBusyId(domain);
    try {
      await api.setDomainPolicy(domain, policy, nodeId);
      onNotify(`Updated "${domain}" policy to ${policy}`);
      onRefresh();
    } catch (e: any) {
      onNotify(e.message || 'Failed to update policy', true);
    } finally {
      setBusyId(null);
    }
  };

  const approveMCPDomain = async (req: DomainApprovalRequest, devBypass = false) => {
    setBusyId(req.id);
    try {
      await api.approveDomainWithPasskey(req.id, req.grant_to_current_token, devBypass);
      onNotify(`Approved & created isolated domain "${req.domain}"`);
      onRefresh();
    } catch (e: any) {
      onNotify(e.message || 'Passkey verification failed', true);
    } finally {
      setBusyId(null);
    }
  };

  const rejectMCPDomain = async (req: DomainApprovalRequest) => {
    setBusyId(req.id);
    try {
      await api.rejectDomainApproval(req.id);
      onNotify(`Declined request for domain "${req.domain}"`);
      onRefresh();
    } catch (e: any) {
      onNotify(e.message, true);
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="view-scroll">
      <div className="view-container">
        <div className="section-header">
          <div>
            <h1 className="section-title">Isolated Memory Domains</h1>
            <p className="section-desc">
              Every domain (e.g. <strong>personal</strong>, <strong>work</strong>, custom subjects) keeps its nodes, edges, vectors, and blobs strictly separate. MCP tokens authorize one or more domains explicitly.
            </p>
          </div>
          <button type="button" className="btn btn-primary" onClick={onOpenCreate}>
            <Plus size={15} /> New Domain
          </button>
        </div>

        {/* Pending MCP Client Passkey Domain Creation Approvals */}
        {pendingApprovals.length > 0 && (
          <div className="card" style={{ borderColor: 'rgba(255, 149, 0, 0.35)', background: 'var(--apple-orange-soft)' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 12 }}>
              <Fingerprint size={18} style={{ color: 'var(--apple-orange)' }} />
              <strong style={{ fontSize: 15 }}>Pending Passkey Domain Requests from MCP Clients</strong>
              <span className="pill orange" style={{ marginLeft: 'auto' }}>{pendingApprovals.length} awaiting Touch ID</span>
            </div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              {pendingApprovals.map((req) => (
                <div
                  key={req.id}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 14,
                    padding: '12px 14px',
                    borderRadius: 13,
                    background: 'var(--bg-card)',
                    border: '1px solid var(--border-hairline)',
                    flexWrap: 'wrap',
                  }}
                >
                  <div style={{ display: 'flex', alignItems: 'center', gap: 11 }}>
                    <span className="domain-dot" style={{ width: 11, height: 11, background: req.color || '#007AFF' }} />
                    <div>
                      <div style={{ fontSize: 14, fontWeight: 600 }}>
                        {req.display_name} <span className="mono" style={{ fontSize: 12, color: 'var(--text-tertiary)' }}>({req.domain})</span>
                      </div>
                      <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>
                        Requested by <strong>{req.requested_by}</strong>
                        {req.description ? ` · ${req.description}` : ''}
                      </div>
                    </div>
                  </div>

                  <div style={{ display: 'flex', gap: 8 }}>
                    <button
                      type="button"
                      className="btn btn-primary btn-sm"
                      disabled={busyId === req.id}
                      onClick={() => approveMCPDomain(req, false)}
                    >
                      <Fingerprint size={13} /> Approve with Passkey
                    </button>
                    {config.dev_mode && (
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={busyId === req.id}
                        onClick={() => approveMCPDomain(req, true)}
                      >
                        Dev Approve
                      </button>
                    )}
                    <button
                      type="button"
                      className="btn btn-danger btn-sm"
                      disabled={busyId === req.id}
                      onClick={() => rejectMCPDomain(req)}
                    >
                      <X size={13} /> Decline
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {/* Domain Cards Grid */}
        <div className="grid-2">
          {domains.map((d) => {
            const isCurrent = d.name === activeDomain;
            return (
              <div
                key={d.name}
                className="card"
                style={{
                  borderColor: isCurrent ? 'var(--apple-blue)' : undefined,
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 14,
                }}
              >
                <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 10 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 11 }}>
                    <div
                      style={{
                        width: 38,
                        height: 38,
                        borderRadius: 11,
                        background: `${d.color || '#007AFF'}22`,
                        color: d.color || '#007AFF',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                      }}
                    >
                      <Layers size={18} />
                    </div>
                    <div>
                      <div style={{ fontSize: 16, fontWeight: 600, display: 'flex', alignItems: 'center', gap: 7 }}>
                        {d.display_name || d.name}
                        {isCurrent && <span className="pill blue">Active</span>}
                      </div>
                      <div className="mono" style={{ fontSize: 12, color: 'var(--text-tertiary)' }}>{d.name}</div>
                    </div>
                  </div>
                  {!isCurrent && (
                    <button type="button" className="btn btn-sm" onClick={() => onSelectDomain(d.name)}>
                      Switch To
                    </button>
                  )}
                </div>

                {d.description && (
                  <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.45 }}>
                    {d.description}
                  </p>
                )}

                <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                  <span className="pill tabular">{d.node_count ?? 0} nodes</span>
                  {typeof d.edge_count === 'number' && <span className="pill tabular">{d.edge_count} edges</span>}
                  {typeof d.blob_count === 'number' && <span className="pill tabular">{d.blob_count} blobs</span>}
                  <span className="pill green"><Lock size={11} /> Memory Isolated</span>
                </div>

                <div style={{ paddingTop: 10, borderTop: '1px solid var(--border-hairline)', display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 5 }}>
                    {d.policy === 'write_requires_review' ? <ShieldAlert size={13} /> : <ShieldCheck size={13} />}
                    Agent Write Policy
                  </span>
                  <div className="segmented">
                    {(['open', 'write_requires_review', 'read_only'] as DomainPolicy[]).map((p) => (
                      <button
                        key={p}
                        type="button"
                        className={d.policy === p ? 'active' : ''}
                        disabled={busyId === d.name}
                        onClick={() => changePolicy(d.name, p)}
                      >
                        {p === 'open' ? 'Open' : p === 'write_requires_review' ? 'Review' : 'Read-Only'}
                      </button>
                    ))}
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
};
