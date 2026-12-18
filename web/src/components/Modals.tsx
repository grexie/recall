import React, { useEffect, useState } from 'react';
import { Layers, Plus, Search, Sparkles, X } from 'lucide-react';
import { api } from '../api/client';
import type { DomainConfig, DomainPolicy, NodeKind, RecallHit, StudioView } from '../types';

const DOMAIN_COLORS = ['#007AFF', '#5856D6', '#34C759', '#FF9500', '#AF52DE', '#30B0C7', '#FF2D55'];

export const CreateNodeModal: React.FC<{
  activeDomain: string;
  domains: DomainConfig[];
  nodeId?: string;
  onClose: () => void;
  onCreated: (msg: string) => void;
}> = ({ activeDomain, domains, nodeId, onClose, onCreated }) => {
  const [domain, setDomain] = useState(activeDomain);
  const [title, setTitle] = useState('');
  const [text, setText] = useState('');
  const [kind, setKind] = useState<NodeKind>('memory');
  const [entities, setEntities] = useState('');
  const [source, setSource] = useState('studio');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!text.trim()) return;
    setSaving(true);
    setError('');
    try {
      await api.remember(
        {
          namespace: domain,
          title: title.trim() || undefined,
          text: text.trim(),
          kind,
          entities: entities
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean),
          source: source.trim() || 'studio',
          trust_level: 'user_verified',
        },
        nodeId,
      );
      onCreated(`Remembered in isolated domain "${domain}"`);
      onClose();
    } catch (err: any) {
      setError(err.message || 'Failed to store memory');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal-sheet" onSubmit={submit} onClick={(e) => e.stopPropagation()} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <Sparkles size={17} style={{ color: 'var(--apple-blue)' }} />
            <strong style={{ fontSize: 17 }}>Remember Fact or Entity</strong>
          </div>
          <button type="button" className="icon-btn" onClick={onClose}>
            <X size={16} />
          </button>
        </div>

        <div className="grid-2" style={{ gap: 10 }}>
          <div>
            <label className="field-label">Isolated Domain</label>
            <select className="select" value={domain} onChange={(e) => setDomain(e.target.value)}>
              {domains.map((d) => (
                <option key={d.name} value={d.name}>
                  {d.display_name || d.name}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label className="field-label">Kind</label>
            <select className="select" value={kind} onChange={(e) => setKind(e.target.value as NodeKind)}>
              <option value="memory">Memory</option>
              <option value="entity">Entity</option>
              <option value="document">Document Note</option>
            </select>
          </div>
        </div>

        <div>
          <label className="field-label">Title (Optional)</label>
          <input className="input" placeholder="Short summary headline" value={title} onChange={(e) => setTitle(e.target.value)} />
        </div>

        <div>
          <label className="field-label">Content</label>
          <textarea
            className="textarea"
            required
            autoFocus
            rows={4}
            placeholder="Write a fact, decision, preference, or note…"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </div>

        <div className="grid-2" style={{ gap: 10 }}>
          <div>
            <label className="field-label">Linked Entities (comma-separated)</label>
            <input className="input" placeholder="e.g. Traefik, Mac mini, MongoDB" value={entities} onChange={(e) => setEntities(e.target.value)} />
          </div>
          <div>
            <label className="field-label">Source</label>
            <input className="input" placeholder="studio" value={source} onChange={(e) => setSource(e.target.value)} />
          </div>
        </div>

        {error && (
          <div style={{ padding: '9px 12px', borderRadius: 10, background: 'var(--apple-red-soft)', color: 'var(--apple-red)', fontSize: 12.5 }}>
            {error}
          </div>
        )}

        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <button type="button" className="btn" onClick={onClose}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={saving}>
            <Plus size={14} /> {saving ? 'Saving…' : 'Remember'}
          </button>
        </div>
      </form>
    </div>
  );
};

export const CreateDomainModal: React.FC<{
  onClose: () => void;
  onCreated: (slug: string) => void;
}> = ({ onClose, onCreated }) => {
  const [name, setName] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [description, setDescription] = useState('');
  const [color, setColor] = useState(DOMAIN_COLORS[0]);
  const [policy, setPolicy] = useState<DomainPolicy>('open');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setError('');
    try {
      const res = await api.createDomain({
        name: name.trim(),
        display_name: displayName.trim() || undefined,
        description: description.trim() || undefined,
        color,
        policy,
      });
      onCreated(res.domain.name);
      onClose();
    } catch (err: any) {
      setError(err.message || 'Could not create domain');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="modal-sheet" onSubmit={submit} onClick={(e) => e.stopPropagation()} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <Layers size={17} style={{ color }} />
            <strong style={{ fontSize: 17 }}>New Isolated Memory Domain</strong>
          </div>
          <button type="button" className="icon-btn" onClick={onClose}>
            <X size={16} />
          </button>
        </div>

        <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.45 }}>
          Memories, graph edges, search indices, and ingested blobs inside this domain remain strictly separated from every other domain.
        </p>

        <div className="grid-2" style={{ gap: 10 }}>
          <div>
            <label className="field-label">Domain Slug</label>
            <input className="input mono" required autoFocus placeholder="e.g. finance, fitness, client-acme" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div>
            <label className="field-label">Display Name</label>
            <input className="input" placeholder="e.g. Finance" value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
          </div>
        </div>

        <div>
          <label className="field-label">Description</label>
          <input className="input" placeholder="What subject or context lives in this domain?" value={description} onChange={(e) => setDescription(e.target.value)} />
        </div>

        <div>
          <label className="field-label">Accent Color</label>
          <div style={{ display: 'flex', gap: 8 }}>
            {DOMAIN_COLORS.map((c) => (
              <button
                key={c}
                type="button"
                onClick={() => setColor(c)}
                style={{
                  width: 26,
                  height: 26,
                  borderRadius: '50%',
                  background: c,
                  border: color === c ? '2.5px solid var(--text-primary)' : '2px solid transparent',
                  cursor: 'pointer',
                }}
              />
            ))}
          </div>
        </div>

        <div>
          <label className="field-label">Agent Write Moderation</label>
          <select className="select" value={policy} onChange={(e) => setPolicy(e.target.value as DomainPolicy)}>
            <option value="open">Open — Authorized MCP agents can write directly</option>
            <option value="write_requires_review">Review Queue — Untrusted writes stage for approval</option>
            <option value="read_only">Read-Only — External MCP writes blocked</option>
          </select>
        </div>

        {error && (
          <div style={{ padding: '9px 12px', borderRadius: 10, background: 'var(--apple-red-soft)', color: 'var(--apple-red)', fontSize: 12.5 }}>
            {error}
          </div>
        )}

        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <button type="button" className="btn" onClick={onClose}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={saving}>
            {saving ? 'Creating…' : 'Create Domain'}
          </button>
        </div>
      </form>
    </div>
  );
};

export const CommandPalette: React.FC<{
  activeDomain: string;
  domains: DomainConfig[];
  nodeId?: string;
  onClose: () => void;
  onNavigate: (v: StudioView) => void;
  onSelectDomain: (slug: string) => void;
  onOpenNode: (id: string) => void;
}> = ({ activeDomain, domains, nodeId, onClose, onNavigate, onSelectDomain, onOpenNode }) => {
  const [query, setQuery] = useState('');
  const [hits, setHits] = useState<RecallHit[]>([]);

  useEffect(() => {
    const q = query.trim();
    if (q.length < 2) {
      setHits([]);
      return;
    }
    const t = window.setTimeout(() => {
      api
        .recall({ query: q, namespace: activeDomain, max_tokens: 600 }, nodeId)
        .then((r) => setHits(r.hits.slice(0, 6)))
        .catch(() => {});
    }, 180);
    return () => window.clearTimeout(t);
  }, [query, activeDomain, nodeId]);

  return (
    <div className="modal-backdrop" style={{ alignItems: 'flex-start', paddingTop: '12vh' }} onClick={onClose}>
      <div className="modal-sheet" style={{ maxWidth: 560, padding: 0, overflow: 'hidden' }} onClick={(e) => e.stopPropagation()}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '14px 16px', borderBottom: '1px solid var(--border-hairline)' }}>
          <Search size={18} style={{ color: 'var(--apple-blue)' }} />
          <input
            autoFocus
            placeholder={`Spotlight Recall in "${activeDomain}" or jump anywhere…`}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            style={{ flex: 1, border: 'none', background: 'transparent', fontSize: 15, outline: 'none' }}
          />
          <span className="kbd">ESC</span>
        </div>

        <div style={{ maxHeight: 380, overflowY: 'auto', padding: 10, display: 'flex', flexDirection: 'column', gap: 4 }}>
          {hits.length > 0 && (
            <>
              <div className="sidebar-section-label">LIVE RECALL IN {activeDomain.toUpperCase()}</div>
              {hits.map((h) => (
                <button
                  key={h.node.id}
                  type="button"
                  className="nav-item"
                  onClick={() => {
                    onOpenNode(h.node.id);
                    onClose();
                  }}
                >
                  <span className="pill blue">{h.node.kind}</span>
                  <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {h.node.title}
                  </span>
                  <span className="tabular" style={{ fontSize: 11.5, color: 'var(--text-tertiary)' }}>
                    {h.final_score.toFixed(2)}
                  </span>
                </button>
              ))}
            </>
          )}

          <div className="sidebar-section-label">SWITCH ISOLATED DOMAIN</div>
          {domains.map((d) => (
            <button
              key={d.name}
              type="button"
              className="nav-item"
              onClick={() => {
                onSelectDomain(d.name);
                onClose();
              }}
            >
              <span className="domain-dot" style={{ background: d.color }} />
              <span>{d.display_name || d.name}</span>
              <span className="mono" style={{ marginLeft: 'auto', fontSize: 11.5, color: 'var(--text-tertiary)' }}>{d.name}</span>
            </button>
          ))}

          <div className="sidebar-section-label">JUMP TO VIEW</div>
          {(
            [
              ['graph', 'Graph Explorer'],
              ['playground', 'Query Playground'],
              ['review', 'Review Queue'],
              ['ingest', 'Ingest & Multimodal Assets'],
              ['domains', 'Domains & Policies'],
              ['nodes', 'Self-Hosted Nodes & Tunnel Health'],
              ['tokens', 'MCP & Multi-Domain Tokens'],
            ] as [StudioView, string][]
          ).map(([v, label]) => (
            <button
              key={v}
              type="button"
              className="nav-item"
              onClick={() => {
                onNavigate(v);
                onClose();
              }}
            >
              <span>{label}</span>
            </button>
          ))}
        </div>
      </div>
    </div>
  );
};
