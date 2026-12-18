import React, { useEffect, useState } from 'react';
import { Check, CheckCircle2, ShieldAlert, X } from 'lucide-react';
import { api } from '../api/client';
import type { GraphEdge, GraphNode } from '../types';

interface ReviewQueueProps {
  nodeId?: string;
  onChanged: (msg: string) => void;
}

export const ReviewQueue: React.FC<ReviewQueueProps> = ({ nodeId, onChanged }) => {
  const [nodes, setNodes] = useState<GraphNode[]>([]);
  const [edges, setEdges] = useState<GraphEdge[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);

  const load = () => {
    setLoading(true);
    api
      .listReviewQueue(nodeId)
      .then((res) => {
        setNodes(res.nodes || []);
        setEdges(res.edges || []);
      })
      .catch(() => {})
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    load();
  }, [nodeId]);

  const decide = async (itemType: 'node' | 'edge', id: string, approve: boolean) => {
    setBusyId(id);
    try {
      await api.decideReview(itemType, id, approve, nodeId);
      onChanged(approve ? 'Approved into core memory graph' : 'Rejected pending write');
      load();
    } catch (e: any) {
      onChanged(`Error: ${e.message}`);
    } finally {
      setBusyId(null);
    }
  };

  const total = nodes.length + edges.length;

  return (
    <div className="view-scroll">
      <div className="view-container">
        <div className="section-header">
          <div>
            <h1 className="section-title">Review Queue</h1>
            <p className="section-desc">
              Approve or reject untrusted agent writes staged by domains locked to <span className="mono">write_requires_review</span>.
            </p>
          </div>
          <span className={`pill ${total > 0 ? 'orange' : 'green'}`}>
            {total} pending
          </span>
        </div>

        {loading ? (
          <div className="card" style={{ textAlign: 'center', padding: 36, color: 'var(--text-secondary)' }}>
            Loading pending writes from self-hosted hardware…
          </div>
        ) : total === 0 ? (
          <div className="card" style={{ textAlign: 'center', padding: 48 }}>
            <CheckCircle2 size={34} style={{ color: 'var(--apple-green)', marginBottom: 10 }} />
            <div style={{ fontSize: 16, fontWeight: 600 }}>All Clear</div>
            <p style={{ margin: '6px 0 0', fontSize: 13.5, color: 'var(--text-secondary)' }}>
              No untrusted agent writes are waiting for moderation.
            </p>
          </div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            {nodes.map((n) => (
              <div key={n.id} className="card" style={{ display: 'flex', gap: 16, alignItems: 'flex-start', justifyContent: 'space-between' }}>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginBottom: 6 }}>
                    <span className="pill orange"><ShieldAlert size={11} /> Pending Memory</span>
                    <span className="pill blue">{n.namespace}</span>
                    <span className="pill">{n.trust_level}</span>
                    {n.source && <span className="pill mono">{n.source}</span>}
                  </div>
                  <div style={{ fontSize: 15, fontWeight: 600, marginBottom: 4 }}>{n.title}</div>
                  <div style={{ fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.5, whiteSpace: 'pre-wrap' }}>
                    {n.content}
                  </div>
                </div>
                <div style={{ display: 'flex', gap: 8, flexShrink: 0 }}>
                  <button type="button" className="btn btn-primary" disabled={busyId === n.id} onClick={() => decide('node', n.id, true)}>
                    <Check size={14} /> Approve
                  </button>
                  <button type="button" className="btn btn-danger" disabled={busyId === n.id} onClick={() => decide('node', n.id, false)}>
                    <X size={14} /> Reject
                  </button>
                </div>
              </div>
            ))}

            {edges.map((e) => (
              <div key={e.id} className="card" style={{ display: 'flex', gap: 16, alignItems: 'center', justifyContent: 'space-between' }}>
                <div>
                  <div style={{ display: 'flex', gap: 6, marginBottom: 6 }}>
                    <span className="pill orange">Pending Edge</span>
                    <span className="pill blue">{e.namespace}</span>
                  </div>
                  <div className="mono" style={{ fontSize: 13 }}>
                    {e.from_node} <strong>—[{e.relation}]→</strong> {e.to_node}
                  </div>
                </div>
                <div style={{ display: 'flex', gap: 8 }}>
                  <button type="button" className="btn btn-primary" disabled={busyId === e.id} onClick={() => decide('edge', e.id, true)}>
                    <Check size={14} /> Approve
                  </button>
                  <button type="button" className="btn btn-danger" disabled={busyId === e.id} onClick={() => decide('edge', e.id, false)}>
                    <X size={14} /> Reject
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};
