import React, { useState } from 'react';
import {
  Activity,
  Check,
  Copy,
  Cpu,
  HardDrive,
  Plus,
  RefreshCw,
  Terminal,
  Trash2,
  Wifi,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { AuthConfig, NodeView, SentinelStats } from '../types';
import { formatBytes } from './ArtifactPreview';

interface NodesViewProps {
  config: AuthConfig;
  nodes: NodeView[];
  stats: SentinelStats | null;
  onRefresh: () => void;
  onNotify: (msg: string, isErr?: boolean) => void;
}

export const NodesView: React.FC<NodesViewProps> = ({ config, nodes, stats, onRefresh, onNotify }) => {
  const [pairing, setPairing] = useState<{ code: string; command: string; expires_at: number } | null>(null);
  const [copied, setCopied] = useState(false);
  const [creating, setCreating] = useState(false);
  const isStandalone = config.mode === 'standalone';

  const startPairing = async () => {
    setCreating(true);
    try {
      const res = await api.createPairingCode();
      setPairing(res);
    } catch (e: any) {
      onNotify(e.message || 'Could not generate pairing code', true);
    } finally {
      setCreating(false);
    }
  };

  const removeNode = async (id: string, name: string) => {
    try {
      await api.deleteNode(id);
      onNotify(`Unpaired ${name}`);
      onRefresh();
    } catch (e: any) {
      onNotify(e.message, true);
    }
  };

  const copyText = (text: string) => {
    navigator.clipboard.writeText(text);
    setCopied(true);
    setTimeout(() => setCopied(false), 1800);
  };

  return (
    <div className="view-scroll">
      <div className="view-container">
        <div className="section-header">
          <div>
            <h1 className="section-title">Self-Hosted Nodes &amp; Tunnel Health</h1>
            <p className="section-desc">
              {isStandalone
                ? 'Running 100% standalone & free on your self-hosted hardware. All memories, vectors, and blobs live strictly on your filesystem or S3 bucket.'
                : 'Monitor active-active redundant WebSocket tunnels (Ed25519 + yamux) from your self-hosted hardware.'}
            </p>
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <button type="button" className="btn" onClick={onRefresh}>
              <RefreshCw size={14} /> Refresh
            </button>
            {!isStandalone && (
              <button type="button" className="btn btn-primary" disabled={creating} onClick={startPairing}>
                <Plus size={15} /> Add Node
              </button>
            )}
          </div>
        </div>

        {/* Live Local Sentinel Storage Telemetry */}
        {stats && (
          <div className="grid-4">
            <div className="card">
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 4 }}>Active Graph Nodes</div>
              <div className="tabular" style={{ fontSize: 26, fontWeight: 700, letterSpacing: '-0.03em' }}>{stats.node_count}</div>
              <div style={{ fontSize: 12, color: 'var(--text-tertiary)', marginTop: 2 }}>{stats.edge_count} temporal edges</div>
            </div>
            <div className="card">
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 4 }}>Content-Addressed Blobs</div>
              <div className="tabular" style={{ fontSize: 26, fontWeight: 700, letterSpacing: '-0.03em' }}>{stats.blob_count}</div>
              <div className="tabular" style={{ fontSize: 12, color: 'var(--text-tertiary)', marginTop: 2 }}>{formatBytes(stats.blob_bytes)} stored</div>
            </div>
            <div className="card">
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 4 }}>Extractor Pipeline</div>
              <div style={{ fontSize: 22, fontWeight: 700, letterSpacing: '-0.02em', textTransform: 'capitalize' }}>{stats.extractor_mode}</div>
              <div className="tabular" style={{ fontSize: 12, color: 'var(--text-tertiary)', marginTop: 4 }}>{stats.queued_jobs} queued jobs</div>
            </div>
            <div className="card">
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 4 }}>Node Uptime</div>
              <div className="tabular" style={{ fontSize: 26, fontWeight: 700, letterSpacing: '-0.03em' }}>
                {formatUptime(stats.uptime_sec)}
              </div>
              <div className="mono" style={{ fontSize: 11.5, color: 'var(--text-tertiary)', marginTop: 2 }}>{stats.node_id}</div>
            </div>
          </div>
        )}

        {/* Standalone Mode Optional Pairing Card */}
        {isStandalone ? (
          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <div style={{ width: 42, height: 42, borderRadius: 12, background: 'var(--apple-green-soft)', color: 'var(--apple-green-deep)', display: 'flex', alignItems: 'center', justifyContent: 'center' }}>
                <HardDrive size={20} />
              </div>
              <div>
                <div style={{ fontSize: 16, fontWeight: 600 }}>Standalone Mode · Always Free</div>
                <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
                  Your self-hosted node <span className="mono">{config.node_name}</span> (<span className="mono">{config.node_id}</span>) is serving this Studio and MCP directly with zero cloud dependency.
                </div>
              </div>
            </div>
            <div style={{ padding: 14, borderRadius: 12, background: 'var(--bg-subtle)', fontSize: 13, lineHeight: 1.55 }}>
              <strong>Optional Remote Relay:</strong> Want Passkey access from anywhere and external MCP OAuth 2.1 at <span className="mono">recall.grexie.com</span>? Generate a pairing code on the central portal and run:
              <div className="code-box" style={{ marginTop: 8 }}>recalld pair --relay https://recall.grexie.com &lt;CODE&gt;</div>
            </div>
          </div>
        ) : nodes.length === 0 ? (
          <div className="card" style={{ textAlign: 'center', padding: 44 }}>
            <Cpu size={32} style={{ color: 'var(--apple-blue)', marginBottom: 10 }} />
            <div style={{ fontSize: 16, fontWeight: 600 }}>No Self-Hosted Nodes Paired Yet</div>
            <p style={{ fontSize: 13.5, color: 'var(--text-secondary)', maxWidth: 420, margin: '6px auto 16px' }}>
              Click <strong>Add Node</strong> to generate a short-lived pairing code, then run <span className="mono">recalld pair</span> on your self-hosted hardware or Docker host.
            </p>
            <button type="button" className="btn btn-primary" onClick={startPairing}>
              <Plus size={15} /> Pair Your First Node
            </button>
          </div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            {nodes.map((n) => (
              <div key={n.node_id} className="card" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 11 }}>
                    <span className={`pulse-dot ${n.telemetry.online ? '' : 'offline'}`} />
                    <div>
                      <div style={{ fontSize: 16, fontWeight: 600 }}>{n.node_name}</div>
                      <div className="mono" style={{ fontSize: 12, color: 'var(--text-tertiary)' }}>{n.node_id}</div>
                    </div>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                    <span className={`pill ${n.telemetry.online ? 'green' : 'orange'}`}>
                      <Wifi size={11} /> {n.telemetry.online ? `${n.telemetry.socket_count} Redundant Sockets` : 'Offline'}
                    </span>
                    {n.telemetry.online && (
                      <span className="pill blue tabular">
                        <Activity size={11} /> {n.telemetry.avg_rtt_ms} ms RTT
                      </span>
                    )}
                    <button type="button" className="btn btn-danger btn-sm" onClick={() => removeNode(n.node_id, n.node_name)}>
                      <Trash2 size={13} /> Unpair
                    </button>
                  </div>
                </div>

                {n.telemetry.sockets.length > 0 && (
                  <div className="grid-2" style={{ gap: 10 }}>
                    {n.telemetry.sockets.map((s) => (
                      <div
                        key={s.socket_id}
                        style={{
                          padding: '10px 13px',
                          borderRadius: 12,
                          background: 'var(--bg-subtle)',
                          border: '1px solid var(--border-hairline)',
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          fontSize: 12.5,
                        }}
                      >
                        <div>
                          <div style={{ fontWeight: 600 }}>WebSocket Channel #{s.conn_index + 1}</div>
                          <div className="mono" style={{ fontSize: 11, color: 'var(--text-tertiary)' }}>
                            yamux · {s.open_streams} active streams · v{s.version}
                          </div>
                        </div>
                        <span className={`pill tabular ${s.healthy ? 'green' : 'orange'}`}>{s.latency_ms} ms</span>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Pairing Code Modal */}
      {pairing && (
        <div className="modal-backdrop" onClick={() => setPairing(null)}>
          <div className="modal-sheet" onClick={(e) => e.stopPropagation()}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 14 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <Terminal size={18} style={{ color: 'var(--apple-blue)' }} />
                <strong style={{ fontSize: 17 }}>Pair Self-Hosted Node</strong>
              </div>
              <button type="button" className="icon-btn" onClick={() => setPairing(null)}>
                <X size={16} />
              </button>
            </div>
            <p style={{ margin: '0 0 14px', fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.5 }}>
              Run this command on your self-hosted hardware. It signs the one-time code with your node’s Ed25519 key—no master secret is ever transmitted.
            </p>
            <div
              className="mono tabular"
              style={{
                textAlign: 'center',
                fontSize: 28,
                fontWeight: 700,
                letterSpacing: '0.14em',
                padding: '14px 0',
                borderRadius: 14,
                background: 'var(--apple-blue-soft)',
                color: 'var(--apple-blue)',
                marginBottom: 14,
              }}
            >
              {pairing.code}
            </div>
            <div className="code-box" style={{ marginBottom: 14 }}>{pairing.command}</div>
            <div style={{ display: 'flex', gap: 8 }}>
              <button type="button" className="btn btn-primary" style={{ flex: 1 }} onClick={() => copyText(pairing.command)}>
                {copied ? <Check size={14} /> : <Copy size={14} />}
                {copied ? 'Command Copied' : 'Copy Pair Command'}
              </button>
              <button type="button" className="btn" onClick={() => { setPairing(null); onRefresh(); }}>
                Done
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

function formatUptime(sec: number): string {
  if (sec < 60) return `${sec}s`;
  if (sec < 3600) return `${Math.floor(sec / 60)}m`;
  if (sec < 86400) return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`;
  return `${Math.floor(sec / 86400)}d ${Math.floor((sec % 86400) / 3600)}h`;
}
