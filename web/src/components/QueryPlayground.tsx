import React, { useState } from 'react';
import {
  ArrowRight,
  FileSearch,
  History,
  Search,
  Sparkles,
} from 'lucide-react';
import { api } from '../api/client';
import type { RecallHit, RecallResponse } from '../types';
import { ArtifactPreview, formatAnchorBadge } from './ArtifactPreview';

interface QueryPlaygroundProps {
  activeDomain: string;
  domainName: string;
  nodeId?: string;
}

const MEDIA_FILTERS = ['pdf', 'spreadsheet', 'text', 'image', 'audio', 'video'];

export const QueryPlayground: React.FC<QueryPlaygroundProps> = ({ activeDomain, domainName, nodeId }) => {
  const [mode, setMode] = useState<'recall' | 'search_docs'>('recall');
  const [query, setQuery] = useState('');
  const [maxTokens, setMaxTokens] = useState(2048);
  const [includeHistory, setIncludeHistory] = useState(false);
  const [mediaTypes, setMediaTypes] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<RecallResponse | null>(null);
  const [selectedHit, setSelectedHit] = useState<RecallHit | null>(null);

  const runSearch = async (e?: React.FormEvent) => {
    if (e) e.preventDefault();
    setLoading(true);
    setError('');
    try {
      const res =
        mode === 'recall'
          ? await api.recall(
              {
                query,
                namespace: activeDomain,
                max_tokens: maxTokens,
                include_history: includeHistory,
              },
              nodeId,
            )
          : await api.searchDocs(
              {
                query,
                namespace: activeDomain,
                media_types: mediaTypes,
                max_tokens: maxTokens,
              },
              nodeId,
            );
      setResult(res);
      const firstArtifact = res.hits.find((h) => h.node.blob_hash) || res.hits[0] || null;
      setSelectedHit(firstArtifact);
    } catch (err: any) {
      setError(err.message || 'Query failed');
    } finally {
      setLoading(false);
    }
  };

  const toggleMedia = (m: string) => {
    setMediaTypes((prev) => (prev.includes(m) ? prev.filter((x) => x !== m) : [...prev, m]));
  };

  const pct = result ? Math.min(100, Math.round((result.total_tokens / Math.max(1, result.budget_tokens)) * 100)) : 0;

  return (
    <div className="view-scroll">
      <div className="view-container">
        <div className="section-header">
          <div>
            <h1 className="section-title">Query Playground</h1>
            <p className="section-desc">
              Inspect live BM25 (FTS5), embedded vector similarity, 1–2 hop graph expansion, and token-budget packing inside <strong>{domainName}</strong>.
            </p>
          </div>
          <div className="segmented">
            <button type="button" className={mode === 'recall' ? 'active' : ''} onClick={() => setMode('recall')}>
              <Sparkles size={13} /> recall
            </button>
            <button type="button" className={mode === 'search_docs' ? 'active' : ''} onClick={() => setMode('search_docs')}>
              <FileSearch size={13} /> search_docs
            </button>
          </div>
        </div>

        {/* Spotlight-style Search Bar */}
        <form onSubmit={runSearch} className="card" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div style={{ display: 'flex', gap: 10 }}>
            <div style={{ position: 'relative', flex: 1 }}>
              <Search size={16} style={{ position: 'absolute', left: 13, top: '50%', transform: 'translateY(-50%)', color: 'var(--text-tertiary)' }} />
              <input
                className="input"
                style={{ paddingLeft: 38, height: 42, fontSize: 15 }}
                placeholder={mode === 'recall' ? `Ask or recall anything inside "${domainName}"…` : `Search documents, spreadsheets, PDFs, or media inside "${domainName}"…`}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>
            <button type="submit" className="btn btn-primary" style={{ height: 42, padding: '0 22px', fontSize: 14 }} disabled={loading}>
              {loading ? 'Searching…' : 'Run Query'}
            </button>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 14 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 260, flex: 1 }}>
              <span style={{ fontSize: 12.5, fontWeight: 600, color: 'var(--text-secondary)', whiteSpace: 'nowrap' }}>
                max_tokens
              </span>
              <input
                type="range"
                className="apple-slider"
                min={256}
                max={8192}
                step={256}
                value={maxTokens}
                onChange={(e) => setMaxTokens(Number(e.target.value))}
              />
              <span className="pill tabular" style={{ minWidth: 56, justifyContent: 'center' }}>{maxTokens}</span>
            </div>

            {mode === 'recall' ? (
              <button type="button" className={`filter-chip ${includeHistory ? 'active' : ''}`} onClick={() => setIncludeHistory(!includeHistory)}>
                <History size={12} /> Include Superseded History
              </button>
            ) : (
              <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                {MEDIA_FILTERS.map((m) => (
                  <button
                    key={m}
                    type="button"
                    className={`filter-chip ${mediaTypes.includes(m) ? 'active' : ''}`}
                    onClick={() => toggleMedia(m)}
                  >
                    {m}
                  </button>
                ))}
              </div>
            )}
          </div>
        </form>

        {error && (
          <div className="card" style={{ background: 'var(--apple-red-soft)', color: 'var(--apple-red)', borderColor: 'transparent' }}>
            {error}
          </div>
        )}

        {result && (
          <>
            {/* Apple Storage-style Token Packing Bar */}
            <div className="card" style={{ padding: '14px 18px', display: 'flex', flexDirection: 'column', gap: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 12.5 }}>
                <span style={{ fontWeight: 600 }}>
                  Context Window Packing · <span className="tabular">{result.hits.length} hits</span> in{' '}
                  <span className="tabular">{result.duration_ms} ms</span>
                </span>
                <span className="tabular" style={{ color: 'var(--text-secondary)' }}>
                  <strong>{result.total_tokens}</strong> / {result.budget_tokens} tokens ({pct}%)
                  {result.truncated ? ' · Packed to budget' : ''}
                </span>
              </div>
              <div className="meter-track">
                <div className={`meter-fill ${pct > 92 ? 'warn' : ''}`} style={{ width: `${pct}%` }} />
              </div>
            </div>

            {/* Split Results + Side-by-Side Multimodal Preview */}
            <div className="playground-grid">
              <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                {result.hits.length === 0 ? (
                  <div className="card" style={{ textAlign: 'center', padding: 36, color: 'var(--text-secondary)' }}>
                    No matches found in isolated domain <strong>{domainName}</strong>.
                  </div>
                ) : (
                  result.hits.map((hit, idx) => {
                    const active = selectedHit?.node.id === hit.node.id;
                    const anchorBadge = formatAnchorBadge(hit.node.anchor);
                    return (
                      <div
                        key={hit.node.id}
                        className="card"
                        onClick={() => setSelectedHit(hit)}
                        style={{
                          cursor: 'pointer',
                          borderColor: active ? 'var(--apple-blue)' : undefined,
                          boxShadow: active ? '0 0 0 3px var(--apple-blue-soft)' : undefined,
                          transition: 'all 140ms var(--ease-spring)',
                          display: 'flex',
                          flexDirection: 'column',
                          gap: 9,
                        }}
                      >
                        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                            <span className="pill tabular" style={{ fontWeight: 700 }}>#{idx + 1}</span>
                            <strong style={{ fontSize: 14.5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                              {hit.node.title}
                            </strong>
                          </div>
                          <span className="pill blue tabular">Score {hit.final_score.toFixed(3)}</span>
                        </div>

                        <p style={{ margin: 0, fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.5, whiteSpace: 'pre-wrap' }}>
                          {hit.node.content.length > 320 ? hit.node.content.slice(0, 320) + '…' : hit.node.content}
                        </p>

                        {/* Hybrid Score Breakdown Pills */}
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, alignItems: 'center' }}>
                          <span className="pill tabular">BM25 {hit.bm25_score.toFixed(2)}</span>
                          <span className="pill indigo tabular">Vector {hit.vector_score.toFixed(2)}</span>
                          <span className="pill green tabular">Graph {hit.graph_score.toFixed(2)}</span>
                          <span className="pill tabular">{hit.tokens_used} tok</span>
                          <span className="pill">{hit.node.trust_level}</span>
                          {anchorBadge && <span className="pill orange">{anchorBadge}</span>}
                        </div>

                        {/* Graph Hop Path */}
                        {hit.hop_path && hit.hop_path.length > 0 && (
                          <div style={{ display: 'flex', alignItems: 'center', gap: 5, flexWrap: 'wrap', fontSize: 11.5, color: 'var(--text-tertiary)' }}>
                            <span>Graph path:</span>
                            {hit.hop_path.map((step, i) => (
                              <React.Fragment key={i}>
                                {i > 0 && <ArrowRight size={11} />}
                                <span style={{ color: i % 2 === 1 ? 'var(--apple-indigo)' : 'var(--text-secondary)', fontWeight: i % 2 === 1 ? 600 : 500 }}>
                                  {step.length > 26 ? step.slice(0, 24) + '…' : step}
                                </span>
                              </React.Fragment>
                            ))}
                          </div>
                        )}
                      </div>
                    );
                  })
                )}
              </div>

              {/* Side-by-Side Detail & Multimodal Anchor Previewer */}
              <div className="card" style={{ position: 'sticky', top: 16 }}>
                {!selectedHit ? (
                  <div style={{ padding: 28, textAlign: 'center', color: 'var(--text-secondary)', fontSize: 13 }}>
                    Select any hit to inspect provenance and preview matched multimodal anchors.
                  </div>
                ) : (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                    <div>
                      <div style={{ display: 'flex', gap: 6, marginBottom: 6 }}>
                        <span className="pill blue">{selectedHit.node.kind}</span>
                        <span className="pill">{selectedHit.node.trust_level}</span>
                        <span className="pill mono">{selectedHit.node.namespace}</span>
                      </div>
                      <h3 style={{ margin: 0, fontSize: 17, letterSpacing: '-0.02em' }}>{selectedHit.node.title}</h3>
                    </div>

                    {selectedHit.node.blob_hash ? (
                      <ArtifactPreview
                        blobId={selectedHit.node.blob_hash}
                        anchor={selectedHit.node.anchor}
                        nodeId={nodeId}
                      />
                    ) : (
                      <div
                        style={{
                          padding: 14,
                          borderRadius: 12,
                          background: 'var(--bg-subtle)',
                          fontSize: 13.5,
                          lineHeight: 1.55,
                          whiteSpace: 'pre-wrap',
                        }}
                      >
                        {selectedHit.node.content}
                      </div>
                    )}

                    <div style={{ fontSize: 11.5, color: 'var(--text-tertiary)', display: 'flex', justifyContent: 'space-between' }}>
                      <span className="mono">{selectedHit.node.id}</span>
                      <span>Source: {selectedHit.node.source || 'direct'}</span>
                    </div>
                  </div>
                )}
              </div>
            </div>
          </>
        )}
      </div>
    </div>
  );
};
