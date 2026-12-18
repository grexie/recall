import React, { useCallback, useEffect, useState } from 'react';
import { Plus, Search, UploadCloud } from 'lucide-react';
import { api } from './api/client';
import { AuthPortal } from './components/AuthPortal';
import { DomainsView } from './components/DomainsView';
import { GraphExplorer } from './components/GraphExplorer';
import { IngestView } from './components/IngestView';
import { InspectorDrawer } from './components/InspectorDrawer';
import { CommandPalette, CreateDomainModal, CreateNodeModal } from './components/Modals';
import { NodesView } from './components/NodesView';
import { PasskeyApprovalView } from './components/PasskeyApprovalView';
import { QueryPlayground } from './components/QueryPlayground';
import { ReviewQueue } from './components/ReviewQueue';
import { SettingsBilling } from './components/SettingsBilling';
import { Sidebar } from './components/Sidebar';
import { TokensView } from './components/TokensView';
import type {
  AuthConfig,
  DomainApprovalRequest,
  DomainConfig,
  GraphEdge,
  GraphNode,
  MeResponse,
  NodeKind,
  NodeView,
  SentinelStats,
  StudioView,
  TrustLevel,
} from './types';

export const App: React.FC = () => {
  const [theme, setTheme] = useState<'auto' | 'light' | 'dark'>(
    () => (typeof window !== 'undefined' ? (localStorage.getItem('recall_theme') as any) : null) || 'auto',
  );
  const [config, setConfig] = useState<AuthConfig | null>(null);
  const [me, setMe] = useState<MeResponse | null>(null);
  const [authChecked, setAuthChecked] = useState(false);

  const [view, setView] = useState<StudioView>('graph');
  const [domains, setDomains] = useState<DomainConfig[]>([]);
  const [activeDomain, setActiveDomain] = useState<string>('work');
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [stats, setStats] = useState<SentinelStats | null>(null);
  const [pendingApprovals, setPendingApprovals] = useState<DomainApprovalRequest[]>([]);

  // Graph Explorer state (strictly scoped to activeDomain)
  const [graphNodes, setGraphNodes] = useState<GraphNode[]>([]);
  const [graphEdges, setGraphEdges] = useState<GraphEdge[]>([]);
  const [minTime, setMinTime] = useState<number>(Math.floor(Date.now() / 1000) - 86400);
  const [maxTime, setMaxTime] = useState<number>(Math.floor(Date.now() / 1000));
  const [atTime, setAtTime] = useState<number | null>(null);
  const [includeSuperseded, setIncludeSuperseded] = useState(true);
  const [kindFilter, setKindFilter] = useState<NodeKind[]>([]);
  const [trustFilter, setTrustFilter] = useState<TrustLevel[]>([]);
  const [selectedNode, setSelectedNode] = useState<GraphNode | null>(null);

  // Modals & Toasts
  const [showCreateNode, setShowCreateNode] = useState(false);
  const [showCreateDomain, setShowCreateDomain] = useState(false);
  const [showPalette, setShowPalette] = useState(false);
  const [toasts, setToasts] = useState<{ id: number; msg: string; err?: boolean }[]>([]);

  const notify = useCallback((msg: string, err = false) => {
    const id = Date.now() + Math.random();
    setToasts((prev) => [...prev, { id, msg, err }]);
    setTimeout(() => setToasts((prev) => prev.filter((t) => t.id !== id)), 3400);
  }, []);

  // Apply Apple light/dark theme cleanly
  useEffect(() => {
    localStorage.setItem('recall_theme', theme);
    const apply = () => {
      const dark =
        theme === 'dark' ||
        (theme === 'auto' && window.matchMedia('(prefers-color-scheme: dark)').matches);
      document.documentElement.setAttribute('data-theme', dark ? 'dark' : 'light');
    };
    apply();
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    mq.addEventListener('change', apply);
    return () => mq.removeEventListener('change', apply);
  }, [theme]);

  // Global macOS keyboard shortcuts: ⌘K Spotlight, ⌘N Remember, Escape
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setShowPalette((p) => !p);
      } else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'n') {
        e.preventDefault();
        setShowCreateNode(true);
      } else if (e.key === 'Escape') {
        setShowPalette(false);
        setShowCreateNode(false);
        setShowCreateDomain(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const loadSession = useCallback(async () => {
    try {
      const cfg = await api.getAuthConfig();
      setConfig(cfg);
      if (cfg.mode === 'standalone') {
        setMe(null);
        setAuthChecked(true);
        return;
      }
      try {
        const m = await api.getMe();
        setMe(m);
      } catch {
        setMe(null);
      }
    } catch {
      setConfig({ mode: 'central', public_url: window.location.origin, version: '1.0.0' });
    } finally {
      setAuthChecked(true);
    }
  }, []);

  useEffect(() => {
    loadSession();
  }, [loadSession]);

  const isStudioReady = config?.mode === 'standalone' || Boolean(me?.authenticated);

  const loadControlData = useCallback(async () => {
    if (!isStudioReady || !config) return;
    try {
      const [domRes, statsRes] = await Promise.allSettled([api.listDomains(), api.sentinelStats()]);
      if (domRes.status === 'fulfilled' && domRes.value.domains?.length) {
        const list = domRes.value.domains;
        setDomains(list);
        setActiveDomain((cur) => (list.some((d) => d.name === cur) ? cur : list[0].name));
      }
      if (statsRes.status === 'fulfilled') {
        setStats(statsRes.value);
      }
      if (config.mode === 'central') {
        const [nRes, appRes] = await Promise.allSettled([api.listNodes(), api.listPendingDomainApprovals()]);
        if (nRes.status === 'fulfilled') setNodes(nRes.value.nodes || []);
        if (appRes.status === 'fulfilled') setPendingApprovals(appRes.value.approvals || []);
      }
    } catch {
      // handled per-view
    }
  }, [isStudioReady, config]);

  const loadGraph = useCallback(async () => {
    if (!isStudioReady || !activeDomain) return;
    try {
      const snap = await api.graphSnapshot({
        namespace: activeDomain,
        kinds: kindFilter,
        trust_levels: trustFilter,
        at_time: atTime ?? undefined,
        include_superseded: includeSuperseded,
      });
      setGraphNodes(snap.nodes || []);
      setGraphEdges(snap.edges || []);
      setMinTime(snap.min_time);
      setMaxTime(snap.max_time);
      if (selectedNode) {
        const updated = (snap.nodes || []).find((n) => n.id === selectedNode.id);
        setSelectedNode(updated || null);
      }
    } catch {
      setGraphNodes([]);
      setGraphEdges([]);
    }
  }, [isStudioReady, activeDomain, kindFilter, trustFilter, atTime, includeSuperseded]);

  useEffect(() => {
    loadControlData();
  }, [loadControlData]);

  useEffect(() => {
    loadGraph();
  }, [loadGraph]);

  // Gentle background poll for live tunnel telemetry & pending MCP passkey domain approvals (paused when tab is hidden)
  useEffect(() => {
    if (!isStudioReady) return;
    const t = window.setInterval(() => {
      if (!document.hidden) loadControlData();
    }, 20000);
    return () => window.clearInterval(t);
  }, [isStudioReady, loadControlData]);

  // Check special Passkey Consent / Domain Approval routes
  const pathname = window.location.pathname;
  if (config && pathname.startsWith('/approve/domain/')) {
    const approvalId = pathname.replace('/approve/domain/', '').replace(/\/$/, '');
    return (
      <PasskeyApprovalView
        kind="domain"
        approvalId={approvalId}
        config={config}
        onDone={() => {
          window.history.pushState({}, '', '/');
          loadSession();
        }}
      />
    );
  }
  if (config && pathname.startsWith('/oauth/authorize')) {
    return (
      <PasskeyApprovalView
        kind="oauth"
        config={config}
        onDone={() => {
          window.history.pushState({}, '', '/');
          loadSession();
        }}
      />
    );
  }

  if (!authChecked || !config) {
    const host = typeof window !== 'undefined' ? window.location.hostname : '';
    const isLocalHost = host === 'localhost' || host === '127.0.0.1' || host === '::1';
    const isConsentPath = pathname.startsWith('/approve/domain/') || pathname.startsWith('/oauth/authorize');
    if (!isLocalHost && !isConsentPath) {
      return (
        <AuthPortal
          config={{
            mode: 'central',
            rp_id: host || 'recall.grexie.com',
            public_url: typeof window !== 'undefined' ? window.location.origin : 'https://recall.grexie.com',
            version: '1.0.0',
          }}
          theme={theme}
          onThemeChange={setTheme}
          onAuthenticated={loadSession}
        />
      );
    }
    return (
      <div className="portal-page">
        <div style={{ fontSize: 14, color: 'var(--text-secondary)' }}>Connecting to Grexie Recall…</div>
      </div>
    );
  }

  if (config.mode === 'central' && !me?.authenticated) {
    return <AuthPortal config={config} theme={theme} onThemeChange={setTheme} onAuthenticated={loadSession} />;
  }

  const activeDomainObj = domains.find((d) => d.name === activeDomain) || {
    name: activeDomain,
    display_name: activeDomain,
    color: '#007AFF',
    policy: 'open',
  };

  const viewTitles: Record<StudioView, string> = {
    graph: 'Graph Explorer',
    playground: 'Query Playground',
    review: 'Review Queue',
    ingest: 'Ingest & Assets',
    domains: 'Domains & Policies',
    nodes: 'Self-Hosted Nodes',
    tokens: 'MCP & Tokens',
    settings: 'Security & Billing',
  };

  return (
    <div className="studio-shell">
      <Sidebar
        config={config}
        view={view}
        onSelectView={setView}
        domains={domains}
        activeDomain={activeDomain}
        onSelectDomain={(slug) => {
          setActiveDomain(slug);
          setSelectedNode(null);
          setAtTime(null);
        }}
        onOpenNewDomain={() => setShowCreateDomain(true)}
        pendingReviews={stats?.pending_reviews || 0}
        pendingDomainApprovals={pendingApprovals.length}
        nodes={nodes}
        theme={theme}
        onThemeChange={setTheme}
        onLogout={async () => {
          await api.logout();
          setMe(null);
        }}
      />

      <main className="main-stage">
        {/* Unified macOS Toolbar */}
        <header className="topbar">
          <div className="topbar-left">
            <span className="topbar-title">{viewTitles[view]}</span>
            <span className="pill" style={{ gap: 6 }}>
              <span className="domain-dot" style={{ width: 7, height: 7, background: activeDomainObj.color }} />
              {activeDomainObj.display_name || activeDomainObj.name}
            </span>
          </div>

          <div className="topbar-actions">
            <button type="button" className="spotlight-trigger" onClick={() => setShowPalette(true)}>
              <Search size={14} />
              <span>Spotlight Recall…</span>
              <span className="kbd">⌘K</span>
            </button>
            <button type="button" className="btn" onClick={() => setView('ingest')}>
              <UploadCloud size={14} /> Ingest
            </button>
            <button type="button" className="btn btn-primary" onClick={() => setShowCreateNode(true)}>
              <Plus size={14} /> Remember
            </button>
          </div>
        </header>

        {/* Active View */}
        <div style={{ flex: 1, minHeight: 0, display: 'flex', overflow: 'hidden' }}>
          {view === 'graph' && (
            <>
              <GraphExplorer
                nodes={graphNodes}
                edges={graphEdges}
                minTime={minTime}
                maxTime={maxTime}
                atTime={atTime}
                onAtTimeChange={setAtTime}
                includeSuperseded={includeSuperseded}
                onToggleSuperseded={() => setIncludeSuperseded((v) => !v)}
                kindFilter={kindFilter}
                onToggleKind={(k) =>
                  setKindFilter((prev) => (prev.includes(k) ? prev.filter((x) => x !== k) : [...prev, k]))
                }
                trustFilter={trustFilter}
                onToggleTrust={(t) =>
                  setTrustFilter((prev) => (prev.includes(t) ? prev.filter((x) => x !== t) : [...prev, t]))
                }
                selectedNodeId={selectedNode?.id || null}
                onSelectNode={setSelectedNode}
                domainColor={activeDomainObj.color}
                domainName={activeDomainObj.display_name || activeDomainObj.name}
              />
              {selectedNode && (
                <InspectorDrawer
                  node={selectedNode}
                  allNodes={graphNodes}
                  edges={graphEdges}
                  onClose={() => setSelectedNode(null)}
                  onSelectNode={setSelectedNode}
                  onChanged={(msg) => {
                    notify(msg, msg.startsWith('Error:'));
                    loadGraph();
                    loadControlData();
                  }}
                />
              )}
            </>
          )}

          {view === 'playground' && (
            <QueryPlayground
              activeDomain={activeDomain}
              domainName={activeDomainObj.display_name || activeDomainObj.name}
            />
          )}

          {view === 'review' && (
            <ReviewQueue
              onChanged={(msg) => {
                notify(msg, msg.startsWith('Error:'));
                loadGraph();
                loadControlData();
              }}
            />
          )}

          {view === 'ingest' && (
            <IngestView activeDomain={activeDomain} domains={domains} onNotify={notify} />
          )}

          {view === 'domains' && (
            <DomainsView
              config={config}
              domains={domains}
              activeDomain={activeDomain}
              pendingApprovals={pendingApprovals}
              onSelectDomain={(slug) => {
                setActiveDomain(slug);
                setView('graph');
              }}
              onOpenCreate={() => setShowCreateDomain(true)}
              onRefresh={() => {
                loadControlData();
                loadGraph();
              }}
              onNotify={notify}
            />
          )}

          {view === 'nodes' && (
            <NodesView
              config={config}
              nodes={nodes}
              stats={stats}
              onRefresh={loadControlData}
              onNotify={notify}
            />
          )}

          {view === 'tokens' && <TokensView config={config} domains={domains} onNotify={notify} />}

          {view === 'settings' && config.mode === 'central' && (
            <SettingsBilling me={me} onRefreshMe={loadSession} onNotify={notify} />
          )}
        </div>
      </main>

      {showCreateNode && (
        <CreateNodeModal
          activeDomain={activeDomain}
          domains={domains}
          onClose={() => setShowCreateNode(false)}
          onCreated={(msg) => {
            notify(msg);
            loadGraph();
            loadControlData();
          }}
        />
      )}

      {showCreateDomain && (
        <CreateDomainModal
          onClose={() => setShowCreateDomain(false)}
          onCreated={(slug) => {
            notify(`Created strictly isolated domain "${slug}"`);
            setActiveDomain(slug);
            loadControlData();
            loadGraph();
          }}
        />
      )}

      {showPalette && (
        <CommandPalette
          activeDomain={activeDomain}
          domains={domains}
          onClose={() => setShowPalette(false)}
          onNavigate={setView}
          onSelectDomain={(slug) => {
            setActiveDomain(slug);
            setSelectedNode(null);
          }}
          onOpenNode={(id) => {
            setView('graph');
            const found = graphNodes.find((n) => n.id === id);
            if (found) setSelectedNode(found);
          }}
        />
      )}

      <div className="toast-stack">
        {toasts.map((t) => (
          <div key={t.id} className={`toast ${t.err ? 'error' : ''}`}>
            {t.msg}
          </div>
        ))}
      </div>
    </div>
  );
};
