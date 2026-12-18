import React from 'react';
import {
  CheckSquare,
  Cpu,
  Key,
  Layers,
  LogOut,
  Monitor,
  Moon,
  Network,
  Plus,
  Search,
  Settings,
  Sun,
  UploadCloud,
} from 'lucide-react';
import type { AuthConfig, DomainConfig, NodeView, StudioView } from '../types';

interface SidebarProps {
  config: AuthConfig;
  view: StudioView;
  onSelectView: (v: StudioView) => void;
  domains: DomainConfig[];
  activeDomain: string;
  onSelectDomain: (slug: string) => void;
  onOpenNewDomain: () => void;
  pendingReviews: number;
  pendingDomainApprovals: number;
  nodes: NodeView[];
  theme: 'auto' | 'light' | 'dark';
  onThemeChange: (t: 'auto' | 'light' | 'dark') => void;
  onLogout?: () => void;
}

export const Sidebar: React.FC<SidebarProps> = ({
  config,
  view,
  onSelectView,
  domains,
  activeDomain,
  onSelectDomain,
  onOpenNewDomain,
  pendingReviews,
  pendingDomainApprovals,
  nodes,
  theme,
  onThemeChange,
  onLogout,
}) => {
  const isStandalone = config.mode === 'standalone';
  const onlineNode = nodes.find((n) => n.telemetry?.online);
  const totalSockets = onlineNode?.telemetry?.socket_count || 0;

  return (
    <aside className="sidebar">
      <div className="brand-row">
        <div className="brand-mark">
          <Network size={16} strokeWidth={2.2} />
        </div>
        <div style={{ minWidth: 0 }}>
          <div className="brand-title">Grexie Recall</div>
          <div className="brand-sub">{isStandalone ? 'Local Studio · Free' : 'Memory Studio'}</div>
        </div>
      </div>

      {/* Strictly Isolated Memory Domains */}
      <div>
        <div className="sidebar-section-label">
          <span>DOMAINS</span>
          <button type="button" className="icon-btn" style={{ width: 20, height: 20 }} title="New Isolated Domain" onClick={onOpenNewDomain}>
            <Plus size={13} />
          </button>
        </div>
        <div className="domain-list">
          {domains.map((d) => {
            const isActive = activeDomain === d.name;
            return (
              <button
                key={d.name}
                type="button"
                className={`nav-item ${isActive ? 'active' : ''}`}
                onClick={() => onSelectDomain(d.name)}
              >
                <span className="domain-dot" style={{ background: d.color || '#007AFF' }} />
                <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {d.display_name || d.name}
                </span>
                {typeof d.node_count === 'number' && (
                  <span className={`nav-badge ${isActive ? 'blue' : ''}`}>{d.node_count}</span>
                )}
              </button>
            );
          })}
        </div>
      </div>

      {/* Studio Views */}
      <div>
        <div className="sidebar-section-label">STUDIO</div>
        <div className="domain-list">
          <button type="button" className={`nav-item ${view === 'graph' ? 'active' : ''}`} onClick={() => onSelectView('graph')}>
            <Network size={16} className="nav-icon" />
            Graph Explorer
          </button>
          <button type="button" className={`nav-item ${view === 'playground' ? 'active' : ''}`} onClick={() => onSelectView('playground')}>
            <Search size={16} className="nav-icon" />
            Query Playground
          </button>
          <button type="button" className={`nav-item ${view === 'review' ? 'active' : ''}`} onClick={() => onSelectView('review')}>
            <CheckSquare size={16} className="nav-icon" />
            Review Queue
            {pendingReviews > 0 && <span className="nav-badge amber">{pendingReviews}</span>}
          </button>
          <button type="button" className={`nav-item ${view === 'ingest' ? 'active' : ''}`} onClick={() => onSelectView('ingest')}>
            <UploadCloud size={16} className="nav-icon" />
            Ingest &amp; Assets
          </button>
        </div>
      </div>

      {/* Control Plane & Hardware */}
      <div>
        <div className="sidebar-section-label">CONTROL</div>
        <div className="domain-list">
          <button type="button" className={`nav-item ${view === 'domains' ? 'active' : ''}`} onClick={() => onSelectView('domains')}>
            <Layers size={16} className="nav-icon" />
            Domains &amp; Policies
            {pendingDomainApprovals > 0 && <span className="nav-badge amber">{pendingDomainApprovals}</span>}
          </button>
          <button type="button" className={`nav-item ${view === 'nodes' ? 'active' : ''}`} onClick={() => onSelectView('nodes')}>
            <Cpu size={16} className="nav-icon" />
            Self-Hosted Nodes
          </button>
          <button type="button" className={`nav-item ${view === 'tokens' ? 'active' : ''}`} onClick={() => onSelectView('tokens')}>
            <Key size={16} className="nav-icon" />
            MCP &amp; Tokens
          </button>
          {!isStandalone && (
            <button type="button" className={`nav-item ${view === 'settings' ? 'active' : ''}`} onClick={() => onSelectView('settings')}>
              <Settings size={16} className="nav-icon" />
              Security &amp; Billing
            </button>
          )}
        </div>
      </div>

      <div className="sidebar-footer">
        {/* Live Self-Hosted Node Status Pill */}
        <div className="node-pill" onClick={() => onSelectView('nodes')}>
          <span className={`pulse-dot ${!isStandalone && !onlineNode ? 'offline' : ''}`} />
          <div style={{ minWidth: 0, flex: 1 }}>
            <div style={{ fontSize: 12.5, fontWeight: 600, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
              {isStandalone
                ? config.node_name || 'Local Node'
                : onlineNode
                  ? onlineNode.node_name
                  : 'No nodes online'}
            </div>
            <div className="tabular" style={{ fontSize: 11, color: 'var(--text-secondary)' }}>
              {isStandalone
                ? 'Direct SQLite · Zero egress'
                : onlineNode
                  ? `${totalSockets} WS · ${onlineNode.telemetry.avg_rtt_ms} ms`
                  : 'Pair a node to connect'}
            </div>
          </div>
        </div>

        {/* Appearance Segmented Toggle & Sign Out */}
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
          <div className="segmented" style={{ flex: 1 }}>
            <button type="button" className={theme === 'light' ? 'active' : ''} style={{ flex: 1, justifyContent: 'center' }} onClick={() => onThemeChange('light')} title="Light">
              <Sun size={12} />
            </button>
            <button type="button" className={theme === 'auto' ? 'active' : ''} style={{ flex: 1, justifyContent: 'center' }} onClick={() => onThemeChange('auto')} title="System">
              <Monitor size={12} />
            </button>
            <button type="button" className={theme === 'dark' ? 'active' : ''} style={{ flex: 1, justifyContent: 'center' }} onClick={() => onThemeChange('dark')} title="Dark">
              <Moon size={12} />
            </button>
          </div>
          {!isStandalone && onLogout && (
            <button type="button" className="icon-btn" title="Sign Out" onClick={onLogout}>
              <LogOut size={15} />
            </button>
          )}
        </div>
      </div>
    </aside>
  );
};
