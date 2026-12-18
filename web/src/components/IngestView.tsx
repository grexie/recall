import React, { useEffect, useRef, useState } from 'react';
import {
  CheckCircle2,
  Clock,
  Eye,
  FileUp,
  Loader2,
  RefreshCw,
  UploadCloud,
  X,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import type { DomainConfig, IngestJob } from '../types';
import { ArtifactPreview } from './ArtifactPreview';

interface IngestViewProps {
  activeDomain: string;
  domains: DomainConfig[];
  nodeId?: string;
  onNotify: (msg: string, isErr?: boolean) => void;
}

export const IngestView: React.FC<IngestViewProps> = ({ activeDomain, domains, nodeId, onNotify }) => {
  const [targetDomain, setTargetDomain] = useState(activeDomain);
  const [extractor, setExtractor] = useState<'local' | 'cloud'>('local');
  const [dragging, setDragging] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [jobs, setJobs] = useState<IngestJob[]>([]);
  const [previewJob, setPreviewJob] = useState<IngestJob | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setTargetDomain(activeDomain);
  }, [activeDomain]);

  const loadJobs = () => {
    api
      .listIngestJobs('', nodeId)
      .then((res) => setJobs(res.jobs || []))
      .catch(() => {});
  };

  useEffect(() => {
    loadJobs();
    const t = window.setInterval(() => {
      if (!document.hidden) loadJobs();
    }, 8000);
    return () => window.clearInterval(t);
  }, [nodeId]);

  const uploadFiles = async (fileList: FileList | File[]) => {
    const files = Array.from(fileList);
    if (!files.length) return;
    setUploading(true);
    try {
      for (const f of files) {
        const res = await api.uploadIngest(f, targetDomain, extractor, nodeId);
        onNotify(
          res.deduplicated
            ? `${f.name} already stored (deduplicated SHA-256)`
            : `202 Accepted: ${f.name} queued in "${targetDomain}"`,
        );
      }
      loadJobs();
    } catch (e: any) {
      onNotify(e.message || 'Upload failed', true);
    } finally {
      setUploading(false);
    }
  };

  return (
    <div className="view-scroll">
      <div className="view-container">
        <div className="section-header">
          <div>
            <h1 className="section-title">Ingest &amp; Multimodal Assets</h1>
            <p className="section-desc">
              Upload text, Markdown, PDFs, slides, spreadsheets, images, audio, or video. Files stream directly to your self-hosted blob store (local disk or S3) with SHA-256 deduplication.
            </p>
          </div>
          <button type="button" className="btn" onClick={loadJobs}>
            <RefreshCw size={14} /> Refresh Queue
          </button>
        </div>

        {/* Upload Settings + Dropzone */}
        <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div style={{ display: 'flex', gap: 14, flexWrap: 'wrap', alignItems: 'center', justifyContent: 'space-between' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
              <span className="field-label" style={{ margin: 0 }}>Target Domain</span>
              <select className="select" style={{ width: 180 }} value={targetDomain} onChange={(e) => setTargetDomain(e.target.value)}>
                {domains.map((d) => (
                  <option key={d.name} value={d.name}>
                    {d.display_name || d.name}
                  </option>
                ))}
              </select>
            </div>

            <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
              <span className="field-label" style={{ margin: 0 }}>Extractor</span>
              <div className="segmented">
                <button type="button" className={extractor === 'local' ? 'active' : ''} onClick={() => setExtractor('local')}>
                  Local (Zero-Egress)
                </button>
                <button type="button" className={extractor === 'cloud' ? 'active' : ''} onClick={() => setExtractor('cloud')}>
                  Cloud API
                </button>
              </div>
            </div>
          </div>

          <div
            className={`dropzone ${dragging ? 'dragging' : ''}`}
            onClick={() => inputRef.current?.click()}
            onDragOver={(e) => {
              e.preventDefault();
              setDragging(true);
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={(e) => {
              e.preventDefault();
              setDragging(false);
              if (e.dataTransfer.files) uploadFiles(e.dataTransfer.files);
            }}
          >
            <input
              ref={inputRef}
              type="file"
              multiple
              style={{ display: 'none' }}
              onChange={(e) => e.target.files && uploadFiles(e.target.files)}
            />
            <div
              style={{
                width: 48,
                height: 48,
                borderRadius: 14,
                margin: '0 auto 12px',
                background: 'var(--apple-blue-soft)',
                color: 'var(--apple-blue)',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              {uploading ? <Loader2 size={24} /> : <UploadCloud size={24} />}
            </div>
            <div style={{ fontSize: 15, fontWeight: 600 }}>
              {uploading ? 'Streaming to self-hosted hardware…' : 'Drop files here or click to browse'}
            </div>
            <div style={{ fontSize: 12.5, color: 'var(--text-secondary)', marginTop: 4 }}>
              Supports Markdown, TXT, CSV, XLSX, PDF, PPTX, PNG/JPEG, MP3/WAV, MP4/MOV · Instant HTTP 202 async extraction
            </div>
          </div>
        </div>

        {/* Live Ingest Jobs Table */}
        <div className="card" style={{ padding: 0, overflow: 'hidden' }}>
          <div style={{ padding: '14px 18px', borderBottom: '1px solid var(--border-hairline)', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <strong style={{ fontSize: 14 }}>Ingest Jobs Queue ({jobs.length})</strong>
            <span style={{ fontSize: 12, color: 'var(--text-tertiary)' }}>Auto-refreshes every 3s</span>
          </div>
          {jobs.length === 0 ? (
            <div style={{ padding: 36, textAlign: 'center', color: 'var(--text-secondary)', fontSize: 13 }}>
              <FileUp size={24} style={{ opacity: 0.4, marginBottom: 8 }} />
              <div>No ingest jobs yet. Upload a document or media file above.</div>
            </div>
          ) : (
            <div style={{ overflowX: 'auto' }}>
              <table className="sheet-table" style={{ border: 'none' }}>
                <thead>
                  <tr>
                    <th>Asset</th>
                    <th>Domain</th>
                    <th>Status</th>
                    <th>Extractor</th>
                    <th>Anchors</th>
                    <th>SHA-256</th>
                    <th style={{ width: 90 }}>Preview</th>
                  </tr>
                </thead>
                <tbody>
                  {jobs.map((j) => (
                    <tr key={j.id}>
                      <td style={{ fontWeight: 600 }}>{j.filename || j.blob_hash.slice(0, 12)}</td>
                      <td><span className="pill">{j.namespace || 'personal'}</span></td>
                      <td>
                        {j.status === 'done' ? (
                          <span className="pill green"><CheckCircle2 size={11} /> Done</span>
                        ) : j.status === 'failed' ? (
                          <span className="pill red" title={j.error}><XCircle size={11} /> Failed</span>
                        ) : (
                          <span className="pill blue"><Clock size={11} /> {j.status}</span>
                        )}
                      </td>
                      <td><span className="pill">{j.extractor}</span></td>
                      <td className="tabular">{j.chunks_created} chunks</td>
                      <td className="mono" style={{ fontSize: 11.5, color: 'var(--text-tertiary)' }}>{j.blob_hash.slice(0, 12)}</td>
                      <td>
                        <button type="button" className="btn btn-sm" onClick={() => setPreviewJob(j)}>
                          <Eye size={12} /> View
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </div>

      {/* Inline Artifact Preview Modal */}
      {previewJob && (
        <div className="modal-backdrop" onClick={() => setPreviewJob(null)}>
          <div className="modal-sheet" style={{ maxWidth: 680 }} onClick={(e) => e.stopPropagation()}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 14 }}>
              <strong style={{ fontSize: 16 }}>{previewJob.filename || 'Artifact Preview'}</strong>
              <button type="button" className="icon-btn" onClick={() => setPreviewJob(null)}>
                <X size={16} />
              </button>
            </div>
            <ArtifactPreview blobId={previewJob.blob_hash} nodeId={nodeId} />
          </div>
        </div>
      )}
    </div>
  );
};
