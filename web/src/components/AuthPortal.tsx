import React, { useEffect, useState } from 'react';
import {
  ArrowLeftRight,
  ArrowRight,
  Check,
  ChevronDown,
  Copy,
  Cpu,
  Database,
  FileSearch,
  Fingerprint,
  HardDrive,
  KeyRound,
  Layers,
  Lock,
  Monitor,
  Moon,
  Network,
  Printer,
  Radio,
  ShieldCheck,
  Sparkles,
  Sun,
  Terminal,
} from 'lucide-react';
import { api } from '../api/client';
import type { AuthConfig, PlanSpec } from '../types';

interface AuthPortalProps {
  config: AuthConfig;
  theme?: 'auto' | 'light' | 'dark';
  onThemeChange?: (t: 'auto' | 'light' | 'dark') => void;
  onAuthenticated: () => void;
}

const PRO_TIERS = ['pro_5x', 'pro_10x', 'pro_20x', 'pro_50x'] as const;

const GB = 1024 * 1024 * 1024;

// Embedded fallback catalog so static pre-rendered HTML includes all plans for crawlers & zero-JS readers.
const DEFAULT_PLANS: PlanSpec[] = [
  {
    tier: 'free',
    name: 'Free (Local)',
    monthly_gbp: 0,
    annual_gbp: 0,
    target: 'Standalone self-hosted & evaluating',
    max_nodes: 1,
    monthly_requests: 5_000,
    monthly_bytes: 1 * GB,
    rate_limit_per_min: 60,
    multimodal_note: '100% free standalone · BYO keys / local',
    features: [
      '1 self-hosted node on relay (unlimited offline)',
      '5,000 relay requests / month',
      '1 GB relay bandwidth / month',
      '60 req/min relay rate limit',
    ],
  },
  {
    tier: 'personal',
    name: 'Personal',
    monthly_gbp: 4,
    annual_gbp: 40,
    target: 'Solo devs & everyday memory graphs',
    max_nodes: 2,
    monthly_requests: 100_000,
    monthly_bytes: 20 * GB,
    rate_limit_per_min: 300,
    multimodal_note: 'BYO API keys / local extractors',
    features: [
      'Up to 2 self-hosted nodes',
      '100,000 relay requests / month',
      '20 GB relay bandwidth / month',
      '300 req/min relay rate limit',
    ],
  },
  {
    tier: 'plus',
    name: 'Plus',
    monthly_gbp: 10,
    annual_gbp: 100,
    target: 'Power users & active multi-agent setups',
    max_nodes: 5,
    monthly_requests: 400_000,
    monthly_bytes: 80 * GB,
    rate_limit_per_min: 1_200,
    multimodal_note: 'BYO API keys / local extractors · Priority routing',
    features: [
      'Up to 5 self-hosted nodes',
      '400,000 relay requests / month',
      '80 GB relay bandwidth / month',
      '1,200 req/min relay rate limit',
    ],
  },
  {
    tier: 'pro_5x',
    name: 'Pro 5×',
    monthly_gbp: 39,
    annual_gbp: 390,
    target: '5× Plus limits for heavy multi-agent workflows',
    max_nodes: 25,
    monthly_requests: 2_000_000,
    monthly_bytes: 400 * GB,
    rate_limit_per_min: 6_000,
    multimodal_note: '5× Plus · Priority yamux routing',
    features: [
      'Up to 25 self-hosted nodes (5× Plus)',
      '2,000,000 relay requests / month (5×)',
      '400 GB relay bandwidth / month (5×)',
      '6,000 req/min relay rate limit (5×)',
    ],
  },
  {
    tier: 'pro_10x',
    name: 'Pro 10×',
    monthly_gbp: 69,
    annual_gbp: 690,
    target: '10× Plus limits for high-concurrency agent fleets',
    max_nodes: 50,
    monthly_requests: 4_000_000,
    monthly_bytes: 800 * GB,
    rate_limit_per_min: 12_000,
    multimodal_note: '10× Plus · Priority yamux routing',
    features: [
      'Up to 50 self-hosted nodes (10× Plus)',
      '4,000,000 relay requests / month (10×)',
      '800 GB relay bandwidth / month (10×)',
      '12,000 req/min relay rate limit (10×)',
    ],
  },
  {
    tier: 'pro_20x',
    name: 'Pro 20×',
    monthly_gbp: 129,
    annual_gbp: 1_290,
    target: '20× Plus limits for continuous automation',
    max_nodes: 100,
    monthly_requests: 8_000_000,
    monthly_bytes: 1_600 * GB,
    rate_limit_per_min: 24_000,
    multimodal_note: '20× Plus · High-throughput relay',
    features: [
      'Up to 100 self-hosted nodes (20× Plus)',
      '8,000,000 relay requests / month (20×)',
      '1.6 TB relay bandwidth / month (20×)',
      '24,000 req/min relay rate limit (20×)',
    ],
  },
  {
    tier: 'pro_50x',
    name: 'Pro 50×',
    monthly_gbp: 279,
    annual_gbp: 2_790,
    target: '50× Plus limits for maximum scale',
    max_nodes: 250,
    monthly_requests: 20_000_000,
    monthly_bytes: 4_000 * GB,
    rate_limit_per_min: 60_000,
    multimodal_note: '50× Plus · Maximum relay capacity',
    features: [
      'Up to 250 self-hosted nodes (50× Plus)',
      '20,000,000 relay requests / month (50×)',
      '4 TB relay bandwidth / month (50×)',
      '60,000 req/min relay rate limit (50×)',
    ],
  },
];

export const AuthPortal: React.FC<AuthPortalProps> = ({
  config,
  theme = 'auto',
  onThemeChange,
  onAuthenticated,
}) => {
  const [tab, setTab] = useState<'signin' | 'signup' | 'recover'>('signin');
  const [recoverMode, setRecoverMode] = useState<'code' | 'sentinel'>('code');
  const [displayName, setDisplayName] = useState('');
  const [passkeyName, setPasskeyName] = useState('MacBook Touch ID');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [createdAccountId, setCreatedAccountId] = useState('');
  const [copiedCodes, setCopiedCodes] = useState(false);

  // Recovery state
  const [recAccountId, setRecAccountId] = useState('');
  const [recCode, setRecCode] = useState('');
  const [recNodeId, setRecNodeId] = useState('');
  const [nodeChallenge, setNodeChallenge] = useState<{ challenge_id: string; nonce: string; command: string } | null>(
    null,
  );
  const [nodeSig, setNodeSig] = useState('');

  // Marketing sections interactive state
  const [deployTab, setDeployTab] = useState<'docker' | 'binary' | 's3'>('docker');
  const [copiedCmd, setCopiedCmd] = useState(false);
  const [billingInterval, setBillingInterval] = useState<'monthly' | 'annual'>('monthly');
  const [proScale, setProScale] = useState<(typeof PRO_TIERS)[number]>('pro_5x');
  const [plans, setPlans] = useState<PlanSpec[]>(DEFAULT_PLANS);

  useEffect(() => {
    fetch('/api/v1/billing/plans')
      .then((r) => (r.ok ? r.json() : null))
      .then((d) => {
        if (d?.plans?.length) setPlans(d.plans);
      })
      .catch(() => {});
  }, []);

  const handleSignIn = async () => {
    setError('');
    setLoading(true);
    try {
      await api.loginPasskey();
      onAuthenticated();
    } catch (e: any) {
      setError(e.message || 'Passkey sign-in failed');
    } finally {
      setLoading(false);
    }
  };

  const handleSignUp = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setLoading(true);
    try {
      const res = await api.registerPasskey(displayName, passkeyName);
      setCreatedAccountId(res.account.id);
      setRecoveryCodes(res.recovery_codes);
    } catch (e: any) {
      setError(e.message || 'Passkey registration failed');
    } finally {
      setLoading(false);
    }
  };

  const handleDevLogin = async () => {
    setError('');
    setLoading(true);
    try {
      await api.devLogin('Local Studio Vault');
      onAuthenticated();
    } catch (e: any) {
      setError(e.message || 'Dev sign-in failed');
    } finally {
      setLoading(false);
    }
  };

  const handleRecoverCode = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setLoading(true);
    try {
      await api.recoverWithCode(recAccountId, recCode);
      onAuthenticated();
    } catch (e: any) {
      setError(e.message || 'Invalid recovery code');
    } finally {
      setLoading(false);
    }
  };

  const handleBeginNodeRecovery = async () => {
    setError('');
    setLoading(true);
    try {
      const ch = await api.beginNodeRecovery(recNodeId);
      setNodeChallenge(ch);
    } catch (e: any) {
      setError(e.message || 'Paired self-hosted node not found');
    } finally {
      setLoading(false);
    }
  };

  const handleFinishNodeRecovery = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!nodeChallenge) return;
    setError('');
    setLoading(true);
    try {
      await api.finishNodeRecovery(recNodeId, nodeChallenge.challenge_id, nodeSig.trim());
      onAuthenticated();
    } catch (e: any) {
      setError(e.message || 'Node Ed25519 signature verification failed');
    } finally {
      setLoading(false);
    }
  };

  const scrollToSignup = () => {
    setTab('signup');
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  // Post-signup printable Recovery Codes sheet
  if (recoveryCodes) {
    const copyAll = () => {
      const payload = `Grexie Recall Recovery Codes\nAccount ID: ${createdAccountId}\n\n${recoveryCodes.join('\n')}`;
      navigator.clipboard.writeText(payload);
      setCopiedCodes(true);
      setTimeout(() => setCopiedCodes(false), 2000);
    };

    return (
      <div className="portal-page">
        <div className="portal-card" style={{ maxWidth: 500 }}>
          <div className="touchid-badge" style={{ background: 'linear-gradient(155deg, #28CD41, #1E9E35)' }}>
            <ShieldCheck size={28} />
          </div>
          <h1 style={{ textAlign: 'center', margin: '0 0 6px', fontSize: 22, letterSpacing: '-0.024em' }}>
            Save Your Recovery Codes
          </h1>
          <p style={{ textAlign: 'center', margin: '0 0 18px', fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.5 }}>
            Because Grexie Recall stores <strong>zero emails or passwords</strong>, these one-time codes (or your paired self-hosted node) are your backup if you lose all Passkey devices.
          </p>

          <div style={{ marginBottom: 14 }}>
            <div className="field-label">Opaque Account ID</div>
            <div className="code-box mono" style={{ fontSize: 12 }}>{createdAccountId}</div>
          </div>

          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(2, 1fr)',
              gap: 8,
              padding: 14,
              borderRadius: 14,
              background: 'var(--bg-subtle)',
              border: '1px solid var(--border-hairline)',
              marginBottom: 18,
            }}
          >
            {recoveryCodes.map((c) => (
              <div key={c} className="mono tabular" style={{ fontSize: 13, fontWeight: 600, textAlign: 'center', padding: '4px 0' }}>
                {c}
              </div>
            ))}
          </div>

          <div style={{ display: 'flex', gap: 10, marginBottom: 12 }}>
            <button type="button" className="btn" style={{ flex: 1 }} onClick={copyAll}>
              {copiedCodes ? <Check size={15} /> : <Copy size={15} />}
              {copiedCodes ? 'Copied' : 'Copy All'}
            </button>
            <button type="button" className="btn" style={{ flex: 1 }} onClick={() => window.print()}>
              <Printer size={15} />
              Print
            </button>
          </div>

          <button type="button" className="btn btn-primary btn-lg" style={{ width: '100%' }} onClick={onAuthenticated}>
            Enter Memory Studio
          </button>
        </div>
      </div>
    );
  }

  const selfHostCommands: Record<'docker' | 'binary' | 's3', string> = {
    docker: `docker run -d --name recall \\\n  -p 7420:7420 \\\n  -v recall-data:/data \\\n  ghcr.io/grexie/recall:latest\n\n# Local Studio & MCP ready at http://127.0.0.1:7420\n# SQLite lives at /data/db, blobs at /data/blobs`,
    binary: `# Standalone & free — zero cloud account required\nrecalld serve --data-dir "/Volumes/ExternalSSD/Recall"\n\n# Optional: pair with recall.grexie.com anytime\nrecalld pair --relay https://recall.grexie.com <CODE>\nrecalld serve --data-dir "/Volumes/ExternalSSD/Recall" --relay wss://recall.grexie.com`,
    s3: `# Store content-addressed blobs on AWS S3, Cloudflare R2, MinIO, or B2\nrecalld serve \\\n  --data-dir "/Volumes/ExternalSSD/Recall" \\\n  --blob-backend s3 \\\n  --s3-bucket my-recall-blobs \\\n  --s3-region eu-west-2`,
  };

  const copySelfHost = () => {
    navigator.clipboard.writeText(selfHostCommands[deployTab]);
    setCopiedCmd(true);
    setTimeout(() => setCopiedCmd(false), 1800);
  };

  const planByTier = (t: string) => plans.find((p) => p.tier === t);
  const freePlan = planByTier('free');
  const personalPlan = planByTier('personal');
  const plusPlan = planByTier('plus');
  const activeProPlan = planByTier(proScale);

  return (
    <div className="marketing-root">
      {/* Translucent macOS Top Navigation */}
      <header className="marketing-nav">
        <div className="marketing-nav-inner">
          <a href="#top" style={{ display: 'flex', alignItems: 'center', gap: 10, textDecoration: 'none', color: 'inherit' }}>
            <div className="brand-mark">
              <Network size={16} strokeWidth={2.2} />
            </div>
            <div>
              <div className="brand-title">Grexie Recall</div>
            </div>
          </a>

          <nav className="marketing-nav-links" aria-label="Primary">
            <a href="#about">About</a>
            <a href="#architecture">Architecture</a>
            <a href="#domains">MCP Domains</a>
            <a href="#self-host">Self-Host Free</a>
            <a href="#pricing">Pricing</a>
          </nav>

          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            {onThemeChange && (
              <div className="segmented">
                <button type="button" className={theme === 'light' ? 'active' : ''} onClick={() => onThemeChange('light')} title="Light">
                  <Sun size={12} />
                </button>
                <button type="button" className={theme === 'auto' ? 'active' : ''} onClick={() => onThemeChange('auto')} title="System">
                  <Monitor size={12} />
                </button>
                <button type="button" className={theme === 'dark' ? 'active' : ''} onClick={() => onThemeChange('dark')} title="Dark">
                  <Moon size={12} />
                </button>
              </div>
            )}
            <a href="#self-host" className="btn btn-sm">
              Self-Host Free
            </a>
          </div>
        </div>
      </header>

      <main>
      {/* Full-Viewport Hero + Live Passkey Signup/Signin Prompt */}
      <section id="top" className="marketing-hero">
        <div className="marketing-hero-grid">
          {/* Left: Product Story & Value */}
          <div>
            <div style={{ display: 'inline-flex', alignItems: 'center', gap: 8, marginBottom: 4 }}>
              <span className="pill blue">Open-Source Client (MIT)</span>
              <span className="pill">Zero-Knowledge Relay</span>
            </div>

            <h1 className="marketing-headline">
              Your memory graph.
              <br />
              <span className="marketing-headline-accent">On your hardware.</span>
            </h1>

            <p className="marketing-lead">
              A single-binary multimodal memory graph and document search engine. Keep your SQLite graph, vectors, and files strictly on your own self-hosted hardware—or S3—while authorized MCP agents and your Passkey-secured Studio query them safely from anywhere.
            </p>

            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, marginBottom: 28 }}>
              <span className="pill">Single Go Binary</span>
              <span className="pill">SQLite FTS5 + Vectors</span>
              <span className="pill indigo">Isolated MCP Domains</span>
              <span className="pill green">Free Standalone Mode</span>
            </div>

            <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap' }}>
              <a href="#self-host" className="btn btn-lg" style={{ textDecoration: 'none' }}>
                <HardDrive size={16} />
                Self-Host Free
              </a>
              <a href="#about" className="btn btn-ghost btn-lg" style={{ textDecoration: 'none' }}>
                Explore Architecture <ArrowRight size={15} />
              </a>
            </div>
          </div>

          {/* Right: Existing Frosted-Glass Passkey Auth Card */}
          <div className="portal-card" style={{ maxWidth: '100%', padding: 28 }}>
            <div className="touchid-badge">
              <Fingerprint size={28} strokeWidth={1.8} />
            </div>

            <h2 style={{ textAlign: 'center', margin: '0 0 6px', fontSize: 22, fontWeight: 700, letterSpacing: '-0.028em' }}>
              {tab === 'signin' ? 'Open Memory Studio' : tab === 'signup' ? 'Create Zero-PII Vault' : 'Recover Access'}
            </h2>
            <p style={{ textAlign: 'center', margin: '0 0 18px', fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.45 }}>
              No emails. No passwords. Secured exclusively by Passkey.
            </p>

            <div style={{ display: 'flex', justifyContent: 'center', marginBottom: 18 }}>
              <div className="segmented">
                <button type="button" className={tab === 'signin' ? 'active' : ''} onClick={() => { setTab('signin'); setError(''); }}>
                  Sign In
                </button>
                <button type="button" className={tab === 'signup' ? 'active' : ''} onClick={() => { setTab('signup'); setError(''); }}>
                  Create Vault
                </button>
                <button type="button" className={tab === 'recover' ? 'active' : ''} onClick={() => { setTab('recover'); setError(''); }}>
                  Recover
                </button>
              </div>
            </div>

            {error && (
              <div
                style={{
                  marginBottom: 14,
                  padding: '10px 12px',
                  borderRadius: 11,
                  background: 'var(--apple-red-soft)',
                  color: 'var(--apple-red)',
                  fontSize: 12.5,
                  fontWeight: 500,
                }}
              >
                {error}
              </div>
            )}

            {tab === 'signin' && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                <button
                  type="button"
                  className="btn btn-primary btn-lg"
                  style={{ width: '100%' }}
                  disabled={loading}
                  onClick={handleSignIn}
                >
                  <Fingerprint size={19} />
                  {loading ? 'Waiting for Touch ID / Passkey…' : 'Sign in with Passkey'}
                </button>
                <p style={{ margin: '2px 0 0', textAlign: 'center', fontSize: 12, color: 'var(--text-tertiary)' }}>
                  Uses Touch ID, Face ID, or a security key on <span className="mono">{config.rp_id || 'recall.grexie.com'}</span>
                </p>
              </div>
            )}

            {tab === 'signup' && (
              <form onSubmit={handleSignUp} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                <div>
                  <label className="field-label">Vault Label (Optional)</label>
                  <input
                    className="input"
                    placeholder="e.g. Studio Memory Vault"
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </div>
                <div>
                  <label className="field-label">Passkey Device Name</label>
                  <input
                    className="input"
                    placeholder="e.g. MacBook Pro Touch ID"
                    value={passkeyName}
                    onChange={(e) => setPasskeyName(e.target.value)}
                  />
                </div>
                <button type="submit" className="btn btn-primary btn-lg" style={{ width: '100%', marginTop: 4 }} disabled={loading}>
                  <Fingerprint size={19} />
                  {loading ? 'Creating Passkey…' : 'Create Vault with Passkey'}
                </button>
              </form>
            )}

            {tab === 'recover' && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 13 }}>
                <div style={{ display: 'flex', justifyContent: 'center' }}>
                  <div className="segmented">
                    <button type="button" className={recoverMode === 'code' ? 'active' : ''} onClick={() => setRecoverMode('code')}>
                      <KeyRound size={13} /> Recovery Code
                    </button>
                    <button type="button" className={recoverMode === 'sentinel' ? 'active' : ''} onClick={() => setRecoverMode('sentinel')}>
                      <Terminal size={13} /> Self-Hosted Node
                    </button>
                  </div>
                </div>

                {recoverMode === 'code' ? (
                  <form onSubmit={handleRecoverCode} style={{ display: 'flex', flexDirection: 'column', gap: 11 }}>
                    <div>
                      <label className="field-label">Account UUID</label>
                      <input className="input mono" required placeholder="xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx" value={recAccountId} onChange={(e) => setRecAccountId(e.target.value)} />
                    </div>
                    <div>
                      <label className="field-label">One-Time Recovery Code</label>
                      <input className="input mono" required placeholder="XXXX-XXXX-XXXX" value={recCode} onChange={(e) => setRecCode(e.target.value)} />
                    </div>
                    <button type="submit" className="btn btn-primary btn-lg" disabled={loading}>
                      Restore Session
                    </button>
                  </form>
                ) : (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 11 }}>
                    <div>
                      <label className="field-label">Paired Node ID</label>
                      <input className="input mono" placeholder="nd_..." value={recNodeId} onChange={(e) => setRecNodeId(e.target.value)} />
                    </div>
                    {!nodeChallenge ? (
                      <button type="button" className="btn btn-primary" disabled={loading || !recNodeId} onClick={handleBeginNodeRecovery}>
                        Issue Ed25519 Challenge
                      </button>
                    ) : (
                      <form onSubmit={handleFinishNodeRecovery} style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                        <div className="field-label">Run on your self-hosted hardware:</div>
                        <div className="code-box">{nodeChallenge.command}</div>
                        <div>
                          <label className="field-label">Paste Signature</label>
                          <input className="input mono" required placeholder="Base64url Ed25519 signature" value={nodeSig} onChange={(e) => setNodeSig(e.target.value)} />
                        </div>
                        <button type="submit" className="btn btn-primary" disabled={loading}>
                          Verify &amp; Restore Access
                        </button>
                      </form>
                    )}
                  </div>
                )}
              </div>
            )}

            {config.dev_mode && (
              <div style={{ marginTop: 16, paddingTop: 14, borderTop: '1px solid var(--border-hairline)' }}>
                <button type="button" className="btn" style={{ width: '100%' }} disabled={loading} onClick={handleDevLogin}>
                  <Sparkles size={15} />
                  Continue in Local Dev Mode
                </button>
              </div>
            )}

            <div style={{ marginTop: 16, textAlign: 'center', fontSize: 11.5, color: 'var(--text-tertiary)' }}>
              Memories &amp; blobs stay strictly on your own self-hosted hardware.
            </div>
          </div>
        </div>

        {/* Signature Bouncing "About" Bottom Navigation (grexie.com / pixitrader.com style) */}
        <div className="splash-explore-wrap">
          <a href="#about" className="splash-explore" aria-label="Scroll to About Grexie Recall">
            <span>About</span>
            <ChevronDown size={22} strokeWidth={1.75} />
          </a>
        </div>
      </section>

      {/* Section 1: About / Bento Capabilities */}
      <section id="about" className="marketing-section">
        <div className="marketing-eyebrow">About Grexie Recall</div>
        <h2 className="marketing-h2">Memory built for privacy, speed, and ownership.</h2>
        <p className="marketing-sub">
          Every fact, entity, document, and media clip belongs to you—indexed locally with zero external database dependencies and streamed live to your devices and AI agents.
        </p>

        <div className="grid-3">
          <div className="card">
            <div className="bento-icon" style={{ background: 'var(--apple-blue-soft)', color: 'var(--apple-blue)' }}>
              <Database size={19} />
            </div>
            <h3 style={{ margin: '0 0 6px', fontSize: 16, letterSpacing: '-0.015em' }}>Single-Binary Engine</h3>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              Embedded SQLite with FTS5 BM25, dense vector similarity, temporal graph edges, and content-addressed blobs—zero Postgres, Redis, or external vector DBs required.
            </p>
          </div>

          <div className="card">
            <div className="bento-icon" style={{ background: 'var(--apple-indigo-soft)', color: 'var(--apple-indigo)' }}>
              <Layers size={19} />
            </div>
            <h3 style={{ margin: '0 0 6px', fontSize: 16, letterSpacing: '-0.015em' }}>Strictly Isolated Domains</h3>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              Separate <strong>work</strong>, <strong>personal</strong>, and custom subjects completely. Graphs, search indices, and blobs never mix across domains, and MCP auth grants explicit domain scopes.
            </p>
          </div>

          <div className="card">
            <div className="bento-icon" style={{ background: 'var(--apple-green-soft)', color: 'var(--apple-green-deep)' }}>
              <FileSearch size={19} />
            </div>
            <h3 style={{ margin: '0 0 6px', fontSize: 16, letterSpacing: '-0.015em' }}>Multimodal Precision Anchors</h3>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              Ingest Markdown, PDFs, slides, spreadsheets, images, audio, and video with exact anchors (<span className="mono">line</span>, <span className="mono">page</span>, <span className="mono">Sheet1!A1:F40</span>, <span className="mono">t_start_ms</span>).
            </p>
          </div>

          <div className="card">
            <div className="bento-icon" style={{ background: 'var(--apple-orange-soft)', color: 'var(--apple-orange)' }}>
              <Radio size={19} />
            </div>
            <h3 style={{ margin: '0 0 6px', fontSize: 16, letterSpacing: '-0.015em' }}>Redundant Outbound Tunnels</h3>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              Dual active-active WebSockets multiplexed with <span className="mono">yamux</span>, 20-second heartbeats, automatic failover, and Ed25519 signatures—no inbound ports to expose.
            </p>
          </div>

          <div className="card">
            <div className="bento-icon" style={{ background: 'var(--apple-blue-soft)', color: 'var(--apple-blue)' }}>
              <Fingerprint size={19} />
            </div>
            <h3 style={{ margin: '0 0 6px', fontSize: 16, letterSpacing: '-0.015em' }}>Zero-PII Passkeys</h3>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              Authenticate with Touch ID, Face ID, or a hardware security key. No email addresses or passwords are ever collected—recover via printed codes or your paired node’s Ed25519 key.
            </p>
          </div>

          <div className="card">
            <div className="bento-icon" style={{ background: 'var(--apple-red-soft)', color: 'var(--apple-red)' }}>
              <ShieldCheck size={19} />
            </div>
            <h3 style={{ margin: '0 0 6px', fontSize: 16, letterSpacing: '-0.015em' }}>Prompt-Injection Defenses</h3>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              Every chunk tracks <span className="mono">trust_level</span> provenance, MCP wraps retrieved content in passive data boundaries, and untrusted agent writes can stage in a Review Queue.
            </p>
          </div>
        </div>
      </section>

      {/* Section 2: Zero-Knowledge Topology */}
      <section id="architecture" className="marketing-section">
        <div className="marketing-eyebrow">Zero-Knowledge Architecture</div>
        <h2 className="marketing-h2">Your hardware holds the data. The relay stays blind.</h2>
        <p className="marketing-sub">
          Closing the Web Memory Studio leaves zero user memories, embeddings, or documents on the central relay—only encrypted tunnel frames in flight.
        </p>

        <div className="topology-card">
          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <span className="pill blue" style={{ alignSelf: 'flex-start' }}>Clients</span>
            <strong style={{ fontSize: 16 }}>Browser &amp; AI Agents</strong>
            <ul style={{ margin: 0, paddingLeft: 18, fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.65 }}>
              <li>Web Memory Studio (Passkey / WebAuthn)</li>
              <li>Claude, Cursor, Antigravity via MCP</li>
              <li>OAuth 2.1 + multi-domain scoped tokens</li>
            </ul>
          </div>

          <div className="topology-arrow" style={{ color: 'var(--text-tertiary)', display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 4 }}>
            <ArrowLeftRight size={20} />
            <span style={{ fontSize: 10.5, fontWeight: 600 }}>HTTPS / MCP</span>
          </div>

          <div className="card" style={{ borderColor: 'rgba(0, 122, 255, 0.35)', display: 'flex', flexDirection: 'column', gap: 10 }}>
            <span className="pill indigo" style={{ alignSelf: 'flex-start' }}>Blind Relay</span>
            <strong style={{ fontSize: 16 }}>recall.grexie.com</strong>
            <ul style={{ margin: 0, paddingLeft: 18, fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.65 }}>
              <li>Zero memory, graph, or blob persistence</li>
              <li>Passkey auth, OAuth 2.1 &amp; rate limits</li>
              <li>Routes streams to healthiest socket</li>
            </ul>
          </div>

          <div className="topology-arrow" style={{ color: 'var(--apple-blue)', display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 4 }}>
            <ArrowLeftRight size={20} />
            <span style={{ fontSize: 10.5, fontWeight: 600 }}>2× yamux WS</span>
          </div>

          <div className="card" style={{ borderColor: 'rgba(40, 205, 65, 0.4)', display: 'flex', flexDirection: 'column', gap: 10 }}>
            <span className="pill green" style={{ alignSelf: 'flex-start' }}>100% Yours</span>
            <strong style={{ fontSize: 16 }}>Self-Hosted Hardware</strong>
            <ul style={{ margin: 0, paddingLeft: 18, fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.65 }}>
              <li>Single Go binary (<span className="mono">recalld</span>)</li>
              <li>SQLite FTS5 + temporal graph + vectors</li>
              <li>Local disk/SSD or S3 blob storage</li>
            </ul>
          </div>
        </div>
      </section>

      {/* Section 3: MCP Multi-Domain & Passkey Creation */}
      <section id="domains" className="marketing-section">
        <div className="marketing-eyebrow">MCP Native</div>
        <h2 className="marketing-h2">Domain-isolated memory for every agent you trust.</h2>
        <p className="marketing-sub">
          Authorize an agent for just <span className="mono">work</span>, or both <span className="mono">work</span> and <span className="mono">personal</span>—with strict memory isolation and Touch ID approval whenever an MCP client asks to create a new domain.
        </p>

        <div className="grid-2">
          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <strong style={{ fontSize: 15.5 }}>Clean 8-Tool MCP Surface</strong>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 7 }}>
              {['list_domains', 'create_domain', 'remember', 'recall', 'search_docs', 'link', 'forget', 'get_artifact'].map((tool) => (
                <span key={tool} className="pill blue mono" style={{ padding: '5px 11px' }}>{tool}</span>
              ))}
            </div>
            <p style={{ margin: '4px 0 0', fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              Supports both Streamable HTTP (<span className="mono">/mcp</span>) and SSE (<span className="mono">/sse</span>), plus standard <span className="mono">/.well-known/oauth-protected-resource</span> discovery for zero-config Passkey sign-in from MCP clients.
            </p>
          </div>

          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <strong style={{ fontSize: 15.5 }}>Passkey-Gated Domain Creation</strong>
              <span className="pill green"><Lock size={11} /> Touch ID Verified</span>
            </div>
            <p style={{ margin: 0, fontSize: 13.5, color: 'var(--text-secondary)', lineHeight: 1.55 }}>
              When an MCP client invokes <span className="mono">create_domain</span> (for example, spinning up <span className="mono">finance</span> or <span className="mono">research</span>), the relay issues a signed Passkey approval sheet—nothing is created or granted until you confirm with Touch ID or Face ID.
            </p>
            <div className="code-box">
              {`create_domain({ domain: "research", display_name: "Research" })\n→ { status: "passkey_required", approval_url: "https://recall.grexie.com/approve/domain/..." }`}
            </div>
          </div>
        </div>
      </section>

      {/* Section 4: Open-Source Self-Hosting (Free Forever) */}
      <section id="self-host" className="marketing-section">
        <div className="marketing-eyebrow">Open Source · Free Forever</div>
        <h2 className="marketing-h2">Run completely standalone, free of charge.</h2>
        <p className="marketing-sub">
          The self-hosted <span className="mono">recalld</span> binary is open-source (MIT) and embeds the full Apple-like Web Memory Studio and local MCP server right out of the box. Connect to the central relay only if you want remote access from anywhere.
        </p>

        <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 10 }}>
            <div className="segmented">
              <button type="button" className={deployTab === 'docker' ? 'active' : ''} onClick={() => setDeployTab('docker')}>
                Docker (ghcr.io)
              </button>
              <button type="button" className={deployTab === 'binary' ? 'active' : ''} onClick={() => setDeployTab('binary')}>
                Single Binary / SSD
              </button>
              <button type="button" className={deployTab === 's3' ? 'active' : ''} onClick={() => setDeployTab('s3')}>
                S3 Blob Backend
              </button>
            </div>
            <button type="button" className="btn btn-sm" onClick={copySelfHost}>
              {copiedCmd ? <Check size={13} /> : <Copy size={13} />}
              {copiedCmd ? 'Copied' : 'Copy Command'}
            </button>
          </div>
          <div className="code-box">{selfHostCommands[deployTab]}</div>
          <p style={{ margin: 0, fontSize: 12.5, color: 'var(--text-secondary)', lineHeight: 1.5 }}>
            Also supports placing databases and blobs anywhere on disk with <span className="mono">--data-dir</span> / <span className="mono">--db-path</span>, or offloading content-addressed blobs to any S3-compatible bucket (AWS S3, Cloudflare R2, MinIO, Backblaze B2) via <span className="mono">--blob-backend s3</span>.
          </p>
        </div>
      </section>

      {/* Section 5: Transparent Relay Pricing */}
      <section id="pricing" className="marketing-section">
        <div style={{ display: 'flex', alignItems: 'flex-end', justifyContent: 'space-between', flexWrap: 'wrap', gap: 16, marginBottom: 30 }}>
          <div>
            <div className="marketing-eyebrow">Relay Pricing</div>
            <h2 className="marketing-h2" style={{ marginBottom: 6 }}>Pay only for relay throughput.</h2>
            <p className="marketing-sub" style={{ marginBottom: 0 }}>
              You bring your own storage and compute, so relay pricing stays low and sustainable. Self-hosted standalone is always £0.
            </p>
          </div>

          <div className="segmented">
            <button type="button" className={billingInterval === 'monthly' ? 'active' : ''} onClick={() => setBillingInterval('monthly')}>
              Monthly
            </button>
            <button type="button" className={billingInterval === 'annual' ? 'active' : ''} onClick={() => setBillingInterval('annual')}>
              Annual (2 months free)
            </button>
          </div>
        </div>

        <div className="grid-4">
          {[freePlan, personalPlan, plusPlan].filter(Boolean).map((p) => {
            const plan = p!;
            const price = billingInterval === 'annual' ? plan.annual_gbp : plan.monthly_gbp;
            return (
              <div key={plan.tier} className="card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                <strong style={{ fontSize: 16 }}>{plan.name}</strong>
                <div className="tabular" style={{ display: 'flex', alignItems: 'baseline', gap: 4 }}>
                  <span style={{ fontSize: 30, fontWeight: 700, letterSpacing: '-0.03em' }}>£{price}</span>
                  <span style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>/{billingInterval === 'annual' ? 'yr' : 'mo'}</span>
                </div>
                <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', minHeight: 34 }}>{plan.target}</div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: 1 }}>
                  {plan.features.map((f) => (
                    <div key={f} style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12.5 }}>
                      <Check size={13} style={{ color: 'var(--apple-green-deep)', flexShrink: 0 }} />
                      <span>{f}</span>
                    </div>
                  ))}
                </div>
                <button type="button" className={`btn ${plan.tier === 'plus' ? 'btn-primary' : ''}`} onClick={scrollToSignup}>
                  {plan.tier === 'free' ? 'Start Free with Passkey' : `Get ${plan.name}`}
                </button>
              </div>
            );
          })}

          {activeProPlan && (
            <div
              className="card"
              style={{
                display: 'flex',
                flexDirection: 'column',
                gap: 12,
                borderColor: 'rgba(88, 86, 214, 0.35)',
                background: 'linear-gradient(180deg, rgba(88, 86, 214, 0.06) 0%, transparent 45%), var(--bg-card)',
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <strong style={{ fontSize: 16 }}>Pro</strong>
                <span className="pill indigo">Scales from Plus</span>
              </div>
              <div className="segmented" style={{ width: '100%' }}>
                {PRO_TIERS.map((tier) => {
                  const mult = tier.replace('pro_', '').toUpperCase().replace('X', '×');
                  return (
                    <button
                      key={tier}
                      type="button"
                      className={proScale === tier ? 'active' : ''}
                      style={{ flex: 1, justifyContent: 'center', padding: '4px 4px' }}
                      onClick={() => setProScale(tier)}
                    >
                      {mult}
                    </button>
                  );
                })}
              </div>
              <div className="tabular" style={{ display: 'flex', alignItems: 'baseline', gap: 4 }}>
                <span style={{ fontSize: 30, fontWeight: 700, letterSpacing: '-0.03em' }}>
                  £{billingInterval === 'annual' ? activeProPlan.annual_gbp.toLocaleString('en-GB') : activeProPlan.monthly_gbp}
                </span>
                <span style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>/{billingInterval === 'annual' ? 'yr' : 'mo'}</span>
              </div>
              <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', minHeight: 34 }}>{activeProPlan.target}</div>
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: 1 }}>
                {activeProPlan.features.map((f) => (
                  <div key={f} style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12.5 }}>
                    <Check size={13} style={{ color: 'var(--apple-indigo)', flexShrink: 0 }} />
                    <span>{f}</span>
                  </div>
                ))}
              </div>
              <button type="button" className="btn btn-primary" onClick={scrollToSignup}>
                Get {activeProPlan.name}
              </button>
            </div>
          )}
        </div>
        <p style={{ margin: '18px 0 0', fontSize: 12.5, color: 'var(--text-tertiary)', textAlign: 'center' }}>
          Pro tiers scale directly from Plus at 5× (£39/mo), 10× (£69/mo), 20× (£129/mo), and 50× (£279/mo) limits. Standalone self-hosted usage never expires and never locks you out of your data.
        </p>
      </section>
      </main>

      {/* Minimal Apple Footer */}
      <footer className="marketing-footer">
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <Cpu size={14} />
          <span>Grexie Recall · Open-source self-hosted client · Zero-knowledge relay</span>
        </div>
        <div style={{ display: 'flex', gap: 18 }}>
          <a href="https://grexie.com" style={{ color: 'inherit', textDecoration: 'none' }}>grexie.com</a>
          <a href="https://github.com/grexie/recall" style={{ color: 'inherit', textDecoration: 'none' }}>GitHub</a>
          <a href="#top" style={{ color: 'inherit', textDecoration: 'none' }}>Back to top ↑</a>
        </div>
      </footer>
    </div>
  );
};
