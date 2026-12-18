import React, { useEffect, useState } from 'react';
import {
  Check,
  CreditCard,
  ExternalLink,
  Fingerprint,
  KeyRound,
  Plus,
  RefreshCw,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { MeResponse, PasskeyRecord, PlanSpec, UsageRecord } from '../types';
import { formatBytes } from './ArtifactPreview';

interface SettingsBillingProps {
  me: MeResponse | null;
  onRefreshMe: () => void;
  onNotify: (msg: string, isErr?: boolean) => void;
}

const PRO_TIERS = ['pro_5x', 'pro_10x', 'pro_20x', 'pro_50x'] as const;

export const SettingsBilling: React.FC<SettingsBillingProps> = ({ me, onRefreshMe, onNotify }) => {
  const [passkeys, setPasskeys] = useState<PasskeyRecord[]>([]);
  const [newPasskeyName, setNewPasskeyName] = useState('');
  const [addingKey, setAddingKey] = useState(false);
  const [regenCodes, setRegenCodes] = useState<string[] | null>(null);

  const [interval, setInterval] = useState<'monthly' | 'annual'>('monthly');
  const [proScale, setProScale] = useState<typeof PRO_TIERS[number]>('pro_5x');
  const [billing, setBilling] = useState<{
    account_plan: string;
    effective_plan: PlanSpec;
    billing_status: string;
    grace_until: number;
    has_customer: boolean;
    paired_nodes: number;
    usage: UsageRecord;
    plans: PlanSpec[];
    stripe_configured: boolean;
  } | null>(null);
  const [checkingOut, setCheckingOut] = useState('');

  const load = () => {
    api.listPasskeys().then((r) => setPasskeys(r.passkeys || [])).catch(() => {});
    api
      .getBillingStatus()
      .then((b) => {
        setBilling(b);
        if (PRO_TIERS.includes(b.account_plan as any)) {
          setProScale(b.account_plan as any);
        }
      })
      .catch(() => {});
  };

  useEffect(() => {
    load();
  }, []);

  const addPasskey = async (e: React.FormEvent) => {
    e.preventDefault();
    setAddingKey(true);
    try {
      await api.addPasskey(newPasskeyName.trim() || 'Backup Passkey');
      setNewPasskeyName('');
      onNotify('New passkey registered');
      load();
      onRefreshMe();
    } catch (err: any) {
      onNotify(err.message || 'Passkey registration cancelled', true);
    } finally {
      setAddingKey(false);
    }
  };

  const removePasskey = async (id: string) => {
    try {
      await api.deletePasskey(id);
      onNotify('Passkey removed');
      load();
      onRefreshMe();
    } catch (err: any) {
      onNotify(err.message, true);
    }
  };

  const regenerateCodes = async () => {
    try {
      const res = await api.regenerateRecoveryCodes();
      setRegenCodes(res.recovery_codes);
      onRefreshMe();
    } catch (err: any) {
      onNotify(err.message, true);
    }
  };

  const startCheckout = async (tier: string) => {
    setCheckingOut(tier);
    try {
      const res = await api.createCheckout(tier, interval);
      window.location.href = res.url;
    } catch (err: any) {
      onNotify(err.message || 'Stripe Checkout unavailable', true);
    } finally {
      setCheckingOut('');
    }
  };

  const openPortal = async () => {
    try {
      const res = await api.createBillingPortal();
      window.location.href = res.url;
    } catch (err: any) {
      onNotify(err.message, true);
    }
  };

  const planByTier = (t: string) => billing?.plans.find((p) => p.tier === t);
  const freePlan = planByTier('free');
  const personalPlan = planByTier('personal');
  const plusPlan = planByTier('plus');
  const activeProPlan = planByTier(proScale);

  const reqPct = billing
    ? Math.min(100, Math.round((billing.usage.requests / Math.max(1, billing.effective_plan.monthly_requests)) * 100))
    : 0;
  const bwPct = billing
    ? Math.min(100, Math.round((billing.usage.bytes / Math.max(1, billing.effective_plan.monthly_bytes)) * 100))
    : 0;

  return (
    <div className="view-scroll">
      <div className="view-container">
        <div className="section-header">
          <div>
            <h1 className="section-title">Security &amp; Billing</h1>
            <p className="section-desc">
              Manage WebAuthn Passkeys, one-time recovery codes, relay quotas, and Stripe plans. Zero emails or passwords stored.
            </p>
          </div>
          {billing?.has_customer && (
            <button type="button" className="btn" onClick={openPortal}>
              <CreditCard size={14} /> Stripe Customer Portal <ExternalLink size={12} />
            </button>
          )}
        </div>

        {/* Account Identity & Passkeys */}
        <div className="grid-2">
          <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <Fingerprint size={18} style={{ color: 'var(--apple-blue)' }} />
                <strong style={{ fontSize: 15 }}>Registered Passkeys ({passkeys.length})</strong>
              </div>
              <span className="pill green"><ShieldCheck size={11} /> Zero PII</span>
            </div>

            {me && (
              <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                Opaque Account ID: <span className="mono">{me.account.id}</span>
              </div>
            )}

            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              {passkeys.map((pk) => (
                <div
                  key={pk.id}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    padding: '9px 12px',
                    borderRadius: 11,
                    background: 'var(--bg-subtle)',
                    fontSize: 13,
                  }}
                >
                  <div>
                    <div style={{ fontWeight: 600 }}>{pk.name}</div>
                    <div style={{ fontSize: 11.5, color: 'var(--text-tertiary)' }}>
                      Added {new Date(pk.created_at * 1000).toLocaleDateString()}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="icon-btn"
                    disabled={passkeys.length <= 1}
                    title={passkeys.length <= 1 ? 'Cannot remove your last passkey' : 'Remove passkey'}
                    onClick={() => removePasskey(pk.id)}
                  >
                    <Trash2 size={14} />
                  </button>
                </div>
              ))}
            </div>

            <form onSubmit={addPasskey} style={{ display: 'flex', gap: 8, marginTop: 4 }}>
              <input
                className="input"
                placeholder="New device label (e.g. iPhone Face ID, YubiKey)"
                value={newPasskeyName}
                onChange={(e) => setNewPasskeyName(e.target.value)}
              />
              <button type="submit" className="btn btn-primary" disabled={addingKey}>
                <Plus size={14} /> Add
              </button>
            </form>
          </div>

          {/* Recovery & Monthly Usage Meters */}
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <KeyRound size={17} style={{ color: 'var(--apple-indigo)' }} />
                  <strong style={{ fontSize: 15 }}>Backup Recovery Codes</strong>
                </div>
                <span className="pill tabular">{me?.unused_recovery_codes ?? 0} unused</span>
              </div>
              <p style={{ margin: 0, fontSize: 12.5, color: 'var(--text-secondary)', lineHeight: 1.45 }}>
                Keep printed codes safe—or recover anytime by signing a challenge with your paired self-hosted node’s Ed25519 key.
              </p>
              <button type="button" className="btn" style={{ alignSelf: 'flex-start' }} onClick={regenerateCodes}>
                <RefreshCw size={13} /> Regenerate 8 One-Time Codes
              </button>
            </div>

            {billing && (
              <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                  <strong style={{ fontSize: 15 }}>Relay Usage ({billing.usage.period})</strong>
                  <span className="pill blue">
                    {billing.effective_plan.name} · {billing.effective_plan.rate_limit_per_min.toLocaleString()} req/min
                  </span>
                </div>

                <div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, marginBottom: 5 }}>
                    <span style={{ color: 'var(--text-secondary)' }}>Monthly Requests</span>
                    <span className="tabular">
                      <strong>{billing.usage.requests.toLocaleString()}</strong> / {billing.effective_plan.monthly_requests.toLocaleString()}
                    </span>
                  </div>
                  <div className="meter-track">
                    <div className={`meter-fill ${reqPct > 85 ? 'warn' : ''}`} style={{ width: `${reqPct}%` }} />
                  </div>
                </div>

                <div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, marginBottom: 5 }}>
                    <span style={{ color: 'var(--text-secondary)' }}>Relay Bandwidth</span>
                    <span className="tabular">
                      <strong>{formatBytes(billing.usage.bytes)}</strong> / {formatBytes(billing.effective_plan.monthly_bytes)}
                    </span>
                  </div>
                  <div className="meter-track">
                    <div className={`meter-fill ${bwPct > 85 ? 'warn' : ''}`} style={{ width: `${bwPct}%` }} />
                  </div>
                </div>
              </div>
            )}
          </div>
        </div>

        {/* Plans Header */}
        <div className="section-header" style={{ marginTop: 8 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 20, fontWeight: 700, letterSpacing: '-0.025em' }}>Relay Plans</h2>
            <p className="section-desc">
              Self-hosted standalone is always free. Upgrade only for cloud relay capacity and higher rate limits—never data lock-in.
            </p>
          </div>
          <div className="segmented">
            <button type="button" className={interval === 'monthly' ? 'active' : ''} onClick={() => setInterval('monthly')}>
              Monthly
            </button>
            <button type="button" className={interval === 'annual' ? 'active' : ''} onClick={() => setInterval('annual')}>
              Annual (2 months free)
            </button>
          </div>
        </div>

        {/* 4 Apple-Style Pricing Cards: Free | Personal (300/m) | Plus (1,200/m) | Pro (5x–50x Plus) */}
        <div className="grid-4">
          {[freePlan, personalPlan, plusPlan].filter(Boolean).map((plan) => {
            const p = plan!;
            const isCurrent = billing?.effective_plan.tier === p.tier;
            const price = interval === 'annual' ? p.annual_gbp : p.monthly_gbp;
            return (
              <div
                key={p.tier}
                className="card"
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 12,
                  borderColor: isCurrent ? 'var(--apple-blue)' : undefined,
                  boxShadow: isCurrent ? '0 0 0 2.5px var(--apple-blue-soft)' : undefined,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <strong style={{ fontSize: 16 }}>{p.name}</strong>
                  {isCurrent && <span className="pill blue">Current</span>}
                </div>
                <div className="tabular" style={{ display: 'flex', alignItems: 'baseline', gap: 4 }}>
                  <span style={{ fontSize: 30, fontWeight: 700, letterSpacing: '-0.03em' }}>£{price}</span>
                  <span style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>
                    /{interval === 'annual' ? 'yr' : 'mo'}
                  </span>
                </div>
                <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', minHeight: 34 }}>{p.target}</div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: 1 }}>
                  {p.features.map((f) => (
                    <div key={f} style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12.5 }}>
                      <Check size={13} style={{ color: 'var(--apple-green-deep)', flexShrink: 0 }} />
                      <span>{f}</span>
                    </div>
                  ))}
                </div>
                {p.tier !== 'free' ? (
                  <button
                    type="button"
                    className={`btn ${isCurrent ? '' : 'btn-primary'}`}
                    disabled={isCurrent || checkingOut === p.tier}
                    onClick={() => startCheckout(p.tier)}
                  >
                    {isCurrent ? 'Active Plan' : checkingOut === p.tier ? 'Redirecting…' : `Upgrade to ${p.name}`}
                  </button>
                ) : (
                  <button type="button" className="btn" disabled>
                    Always Included
                  </button>
                )}
              </div>
            );
          })}

          {/* Pro Card with iCloud+-style 5x / 10x / 20x / 50x Plus Scale Selector */}
          {activeProPlan && (
            <div
              className="card"
              style={{
                display: 'flex',
                flexDirection: 'column',
                gap: 12,
                borderColor: PRO_TIERS.includes((billing?.effective_plan.tier || '') as any) ? 'var(--apple-indigo)' : 'rgba(88, 86, 214, 0.35)',
                background:
                  'linear-gradient(180deg, rgba(88, 86, 214, 0.06) 0%, transparent 45%), var(--bg-card)',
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
                  £{interval === 'annual' ? activeProPlan.annual_gbp.toLocaleString() : activeProPlan.monthly_gbp}
                </span>
                <span style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>
                  /{interval === 'annual' ? 'yr' : 'mo'}
                </span>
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

              <button
                type="button"
                className={`btn ${billing?.effective_plan.tier === activeProPlan.tier ? '' : 'btn-primary'}`}
                disabled={billing?.effective_plan.tier === activeProPlan.tier || checkingOut === activeProPlan.tier}
                onClick={() => startCheckout(activeProPlan.tier)}
              >
                {billing?.effective_plan.tier === activeProPlan.tier
                  ? 'Active Plan'
                  : checkingOut === activeProPlan.tier
                    ? 'Redirecting…'
                    : `Select ${activeProPlan.name}`}
              </button>
            </div>
          )}
        </div>
      </div>

      {/* Regenerated Recovery Codes Modal */}
      {regenCodes && (
        <div className="modal-backdrop" onClick={() => setRegenCodes(null)}>
          <div className="modal-sheet" onClick={(e) => e.stopPropagation()} style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <strong style={{ fontSize: 17 }}>New One-Time Recovery Codes</strong>
              <button type="button" className="icon-btn" onClick={() => setRegenCodes(null)}>
                <X size={16} />
              </button>
            </div>
            <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)' }}>
              Previous codes have been invalidated. Print or store these safely offline.
            </p>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, 1fr)', gap: 8, padding: 14, borderRadius: 14, background: 'var(--bg-subtle)' }}>
              {regenCodes.map((c) => (
                <div key={c} className="mono tabular" style={{ fontSize: 13, fontWeight: 600, textAlign: 'center', padding: '4px 0' }}>
                  {c}
                </div>
              ))}
            </div>
            <button type="button" className="btn btn-primary" onClick={() => setRegenCodes(null)}>
              I’ve Saved These Codes
            </button>
          </div>
        </div>
      )}
    </div>
  );
};
