import React, { useEffect, useState } from 'react';
import {
  GitCompare,
  GitMerge,
  Link2,
  Save,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { GraphEdge, GraphNode, NodeKind, TrustLevel } from '../types';
import { ArtifactPreview, formatAnchorBadge } from './ArtifactPreview';

interface InspectorDrawerProps {
  node: GraphNode;
  allNodes: GraphNode[];
  edges: GraphEdge[];
  nodeId?: string;
  onClose: () => void;
  onChanged: (msg: string) => void;
  onSelectNode: (node: GraphNode) => void;
}

export const InspectorDrawer: React.FC<InspectorDrawerProps> = ({
  node,
  allNodes,
  edges,
  nodeId,
  onClose,
  onChanged,
  onSelectNode,
}) => {
  const [title, setTitle] = useState(node.title);
  const [content, setContent] = useState(node.content);
  const [kind, setKind] = useState<NodeKind>(node.kind);
  const [trust, setTrust] = useState<TrustLevel>(node.trust_level);
  const [source, setSource] = useState(node.source || '');
  const [saving, setSaving] = useState(false);

  // Action sub-panels
  const [actionMode, setActionMode] = useState<'none' | 'link' | 'supersede' | 'merge'>('none');
  const [targetId, setTargetId] = useState('');
  const [relation, setRelation] = useState('relates_to');

  useEffect(() => {
    setTitle(node.title);
    setContent(node.content);
    setKind(node.kind);
    setTrust(node.trust_level);
    setSource(node.source || '');
    setActionMode('none');
    setTargetId('');
  }, [node]);

  const sameDomainPeers = allNodes.filter((n) => n.id !== node.id && n.namespace === node.namespace && !n.valid_to);
  const connectedEdges = edges.filter((e) => e.from_node === node.id || e.to_node === node.id);

  const handleSave = async () => {
    setSaving(true);
    try {
      await api.updateNode(
        { id: node.id, title, content, kind, trust_level: trust, source },
        nodeId,
      );
      onChanged('Memory updated on self-hosted hardware');
    } catch (e: any) {
      onChanged(`Error: ${e.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleLink = async () => {
    if (!targetId || !relation.trim()) return;
    setSaving(true);
    try {
      await api.linkNodes(
        { from_id: node.id, to_id: targetId, relation: relation.trim(), namespace: node.namespace },
        nodeId,
      );
      setActionMode('none');
      onChanged(`Linked via "${relation.trim()}"`);
    } catch (e: any) {
      onChanged(`Error: ${e.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleSupersede = async () => {
    if (!targetId) return;
    setSaving(true);
    try {
      await api.supersedeNode(targetId, node.id, nodeId);
      setActionMode('none');
      onChanged('Marked older node as superseded');
    } catch (e: any) {
      onChanged(`Error: ${e.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleMerge = async () => {
    if (!targetId) return;
    setSaving(true);
    try {
      await api.mergeNodes(node.id, targetId, nodeId);
      setActionMode('none');
      onClose();
      onChanged('Merged node into target');
    } catch (e: any) {
      onChanged(`Error: ${e.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleForget = async (hard: boolean) => {
    setSaving(true);
    try {
      await api.forget(node.id, hard, node.namespace, nodeId);
      onClose();
      onChanged(hard ? 'Node permanently deleted' : 'Node invalidated (soft-forgotten)');
    } catch (e: any) {
      onChanged(`Error: ${e.message}`);
    } finally {
      setSaving(false);
    }
  };

  return (
    <aside className="inspector-drawer">
      <div className="inspector-header">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
          <span className="pill blue">{node.kind}</span>
          <span className="mono" style={{ fontSize: 11.5, color: 'var(--text-tertiary)', overflow: 'hidden', textOverflow: 'ellipsis' }}>
            {node.id}
          </span>
        </div>
        <button type="button" className="icon-btn" onClick={onClose}>
          <X size={16} />
        </button>
      </div>

      <div className="inspector-body">
        {node.valid_to && (
          <div className="pill orange" style={{ width: '100%', justifyContent: 'center', padding: '7px 10px' }}>
            Historical · Invalidated {new Date(node.valid_to * 1000).toLocaleDateString()}
            {node.superseded_by ? ` → ${node.superseded_by}` : ''}
          </div>
        )}

        <div>
          <label className="field-label">Title</label>
          <input className="input" value={title} onChange={(e) => setTitle(e.target.value)} />
        </div>

        <div>
          <label className="field-label">Content</label>
          <textarea className="textarea" rows={5} value={content} onChange={(e) => setContent(e.target.value)} />
        </div>

        <div className="grid-2" style={{ gap: 10 }}>
          <div>
            <label className="field-label">Kind</label>
            <select className="select" value={kind} onChange={(e) => setKind(e.target.value as NodeKind)}>
              <option value="memory">Memory</option>
              <option value="entity">Entity</option>
              <option value="document">Document</option>
              <option value="media">Media</option>
            </select>
          </div>
          <div>
            <label className="field-label">Trust Level</label>
            <select className="select" value={trust} onChange={(e) => setTrust(e.target.value as TrustLevel)}>
              <option value="user_verified">user_verified</option>
              <option value="agent_inferred">agent_inferred</option>
              <option value="web_scrape">web_scrape</option>
              <option value="blob_ocr">blob_ocr</option>
            </select>
          </div>
        </div>

        <div>
          <label className="field-label">Source Provenance</label>
          <input className="input" placeholder="e.g. codex-v1, meeting, agent" value={source} onChange={(e) => setSource(e.target.value)} />
        </div>

        <div style={{ display: 'flex', gap: 8 }}>
          <button type="button" className="btn btn-primary" style={{ flex: 1 }} disabled={saving} onClick={handleSave}>
            <Save size={14} /> Save Changes
          </button>
          <button type="button" className="btn btn-danger" disabled={saving} onClick={() => handleForget(false)} title="Soft-delete (preserves audit history)">
            <Trash2 size={14} /> Forget
          </button>
        </div>

        {/* Graph Actions (strictly within same domain) */}
        <div style={{ paddingTop: 8, borderTop: '1px solid var(--border-hairline)' }}>
          <div className="field-label">Temporal Graph Actions (Domain: {node.namespace})</div>
          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
            <button type="button" className={`btn btn-sm ${actionMode === 'link' ? 'btn-primary' : ''}`} onClick={() => setActionMode(actionMode === 'link' ? 'none' : 'link')}>
              <Link2 size={13} /> Link
            </button>
            <button type="button" className={`btn btn-sm ${actionMode === 'supersede' ? 'btn-primary' : ''}`} onClick={() => setActionMode(actionMode === 'supersede' ? 'none' : 'supersede')}>
              <GitCompare size={13} /> Supersede Old
            </button>
            <button type="button" className={`btn btn-sm ${actionMode === 'merge' ? 'btn-primary' : ''}`} onClick={() => setActionMode(actionMode === 'merge' ? 'none' : 'merge')}>
              <GitMerge size={13} /> Merge Into
            </button>
          </div>

          {actionMode !== 'none' && (
            <div style={{ marginTop: 10, padding: 12, borderRadius: 12, background: 'var(--bg-subtle)', display: 'flex', flexDirection: 'column', gap: 8 }}>
              <select className="select" value={targetId} onChange={(e) => setTargetId(e.target.value)}>
                <option value="">Select peer node in “{node.namespace}”…</option>
                {sameDomainPeers.map((p) => (
                  <option key={p.id} value={p.id}>
                    [{p.kind}] {p.title || p.id}
                  </option>
                ))}
              </select>
              {actionMode === 'link' && (
                <input className="input" placeholder="Relation (e.g. mentions, depends_on, tunnels_to)" value={relation} onChange={(e) => setRelation(e.target.value)} />
              )}
              <button
                type="button"
                className="btn btn-primary btn-sm"
                disabled={!targetId || saving}
                onClick={actionMode === 'link' ? handleLink : actionMode === 'supersede' ? handleSupersede : handleMerge}
              >
                {actionMode === 'link' ? 'Create Directed Edge' : actionMode === 'supersede' ? 'Mark Target Superseded By This' : 'Merge & Archive This Node'}
              </button>
            </div>
          )}
        </div>

        {/* Connected Edges */}
        {connectedEdges.length > 0 && (
          <div style={{ paddingTop: 8, borderTop: '1px solid var(--border-hairline)' }}>
            <div className="field-label">Connected Edges ({connectedEdges.length})</div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              {connectedEdges.map((e) => {
                const outgoing = e.from_node === node.id;
                const peerId = outgoing ? e.to_node : e.from_node;
                const peer = allNodes.find((n) => n.id === peerId);
                return (
                  <button
                    key={e.id}
                    type="button"
                    onClick={() => peer && onSelectNode(peer)}
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 6,
                      padding: '7px 10px',
                      borderRadius: 10,
                      border: '1px solid var(--border-hairline)',
                      background: 'var(--bg-card)',
                      cursor: peer ? 'pointer' : 'default',
                      fontSize: 12,
                      textAlign: 'left',
                    }}
                  >
                    <span className="pill indigo">{outgoing ? `${e.relation} →` : `← ${e.relation}`}</span>
                    <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', flex: 1 }}>
                      {peer ? peer.title : peerId}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* Multimodal Blob Artifact Preview */}
        {node.blob_hash && (
          <div style={{ paddingTop: 10, borderTop: '1px solid var(--border-hairline)' }}>
            <div className="field-label">
              Anchored Multimodal Artifact {formatAnchorBadge(node.anchor) ? `· ${formatAnchorBadge(node.anchor)}` : ''}
            </div>
            <ArtifactPreview blobId={node.blob_hash} anchor={node.anchor} nodeId={nodeId} />
          </div>
        )}

        {/* Metadata footer */}
        <div style={{ paddingTop: 10, borderTop: '1px solid var(--border-hairline)', fontSize: 11.5, color: 'var(--text-tertiary)', display: 'flex', flexDirection: 'column', gap: 4 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <ShieldCheck size={13} />
            Domain: <strong style={{ color: 'var(--text-secondary)' }}>{node.namespace}</strong> · Valid from {new Date(node.valid_from * 1000).toLocaleString()}
          </div>
        </div>
      </div>
    </aside>
  );
};
