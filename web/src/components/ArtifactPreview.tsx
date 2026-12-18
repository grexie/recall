import React, { useEffect, useRef, useState } from 'react';
import { FileSpreadsheet, FileText, Film, Image as ImageIcon, Music, Sparkles } from 'lucide-react';
import { api } from '../api/client';
import type { Anchor, ArtifactResponse } from '../types';

interface ArtifactPreviewProps {
  blobId: string;
  anchor?: Anchor;
  nodeId?: string;
}

export const ArtifactPreview: React.FC<ArtifactPreviewProps> = ({ blobId, anchor, nodeId }) => {
  const [artifact, setArtifact] = useState<ArtifactResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const mediaRef = useRef<HTMLVideoElement & HTMLAudioElement>(null);

  useEffect(() => {
    if (!blobId) return;
    let active = true;
    setLoading(true);
    setError('');
    api
      .getArtifact(blobId, anchor, true, nodeId)
      .then((res) => {
        if (active) setArtifact(res);
      })
      .catch((e) => {
        if (active) setError(e.message || 'Could not fetch artifact preview');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [blobId, JSON.stringify(anchor || {}), nodeId]);

  useEffect(() => {
    if (artifact && anchor?.t_start_ms != null && mediaRef.current) {
      const targetSec = anchor.t_start_ms / 1000;
      const el = mediaRef.current;
      const seek = () => {
        try {
          el.currentTime = targetSec;
        } catch {
          // ignore if metadata not ready
        }
      };
      if (el.readyState >= 1) seek();
      el.addEventListener('loadedmetadata', seek, { once: true });
    }
  }, [artifact, anchor?.t_start_ms]);

  if (loading) {
    return (
      <div style={{ padding: 18, borderRadius: 14, background: 'var(--bg-subtle)', fontSize: 13, color: 'var(--text-secondary)' }}>
        Streaming artifact from self-hosted hardware…
      </div>
    );
  }
  if (error) {
    return (
      <div style={{ padding: 14, borderRadius: 12, background: 'var(--apple-red-soft)', color: 'var(--apple-red)', fontSize: 12.5 }}>
        {error}
      </div>
    );
  }
  if (!artifact) return null;

  const mime = (artifact.mime_type || '').toLowerCase();
  const dataURI = artifact.data_base64 ? `data:${artifact.mime_type};base64,${artifact.data_base64}` : '';

  const anchorLabel = formatAnchorBadge(anchor);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
          {mime.startsWith('image/') ? (
            <ImageIcon size={15} />
          ) : mime.startsWith('audio/') ? (
            <Music size={15} />
          ) : mime.startsWith('video/') ? (
            <Film size={15} />
          ) : mime.includes('csv') || mime.includes('sheet') ? (
            <FileSpreadsheet size={15} />
          ) : (
            <FileText size={15} />
          )}
          <span>{artifact.blob.filename || artifact.blob.hash.slice(0, 12)}</span>
        </div>
        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
          {anchorLabel && (
            <span className="pill blue">
              <Sparkles size={11} /> {anchorLabel}
            </span>
          )}
          <span className="pill tabular">{formatBytes(artifact.total_bytes)}</span>
        </div>
      </div>

      {/* Image Preview with Optional Normalized Bounding Box */}
      {mime.startsWith('image/') && dataURI && (
        <div style={{ position: 'relative', borderRadius: 14, overflow: 'hidden', border: '1px solid var(--border-hairline)', background: '#000' }}>
          <img src={dataURI} alt={artifact.blob.filename} style={{ width: '100%', display: 'block', maxHeight: 320, objectFit: 'contain' }} />
          {anchor?.bbox && anchor.bbox.length === 4 && (
            <div
              style={{
                position: 'absolute',
                left: `${anchor.bbox[0] * 100}%`,
                top: `${anchor.bbox[1] * 100}%`,
                width: `${anchor.bbox[2] * 100}%`,
                height: `${anchor.bbox[3] * 100}%`,
                border: '2px solid var(--apple-blue)',
                background: 'rgba(0, 122, 255, 0.14)',
                borderRadius: 6,
                pointerEvents: 'none',
              }}
            />
          )}
        </div>
      )}

      {/* Audio Preview seeking directly to t_start_ms */}
      {mime.startsWith('audio/') && dataURI && (
        <div style={{ padding: 14, borderRadius: 14, background: 'var(--bg-subtle)', border: '1px solid var(--border-hairline)' }}>
          <audio ref={mediaRef as any} controls src={dataURI} style={{ width: '100%' }} />
        </div>
      )}

      {/* Video Preview seeking directly to t_start_ms */}
      {mime.startsWith('video/') && dataURI && (
        <div style={{ borderRadius: 14, overflow: 'hidden', border: '1px solid var(--border-hairline)', background: '#000' }}>
          <video ref={mediaRef as any} controls src={dataURI} style={{ width: '100%', maxHeight: 320, display: 'block' }} />
        </div>
      )}

      {/* PDF Frame Preview */}
      {mime.includes('pdf') && dataURI && (
        <iframe
          title="PDF Preview"
          src={`${dataURI}${anchor?.page ? `#page=${anchor.page}` : ''}`}
          style={{ width: '100%', height: 340, borderRadius: 14, border: '1px solid var(--border-hairline)', background: '#fff' }}
        />
      )}

      {/* CSV Spreadsheet Grid Preview */}
      {(mime === 'text/csv' || (artifact.blob.filename || '').endsWith('.csv')) && artifact.slice_text && (
        <div style={{ overflowX: 'auto', borderRadius: 12, border: '1px solid var(--border-hairline)', background: 'var(--bg-card)' }}>
          <table className="sheet-table">
            <tbody>
              {artifact.slice_text
                .split('\n')
                .slice(0, 25)
                .map((row, rIdx) => {
                  const cells = row.split(',');
                  return (
                    <tr key={rIdx} className={rIdx > 0 && anchor?.sheet_range ? 'highlighted' : ''}>
                      {rIdx === 0
                        ? cells.map((c, cIdx) => <th key={cIdx}>{c}</th>)
                        : cells.map((c, cIdx) => <td key={cIdx}>{c}</td>)}
                    </tr>
                  );
                })}
            </tbody>
          </table>
        </div>
      )}

      {/* Line-numbered Text / Markdown Preview */}
      {artifact.slice_text &&
        !mime.includes('csv') &&
        !(artifact.blob.filename || '').endsWith('.csv') && (
          <div
            className="mono"
            style={{
              borderRadius: 12,
              border: '1px solid var(--border-hairline)',
              background: 'var(--bg-subtle)',
              padding: '10px 0',
              fontSize: 12,
              lineHeight: 1.55,
              maxHeight: 280,
              overflowY: 'auto',
            }}
          >
            {artifact.slice_text.split('\n').map((line, i) => {
              const lineNo = (anchor?.line_start || 1) + i;
              const inAnchor =
                anchor?.line_start != null &&
                lineNo >= anchor.line_start &&
                (anchor.line_end == null || lineNo <= anchor.line_end);
              return (
                <div
                  key={i}
                  style={{
                    display: 'flex',
                    gap: 12,
                    padding: '1px 12px',
                    background: inAnchor ? 'var(--apple-blue-soft)' : 'transparent',
                  }}
                >
                  <span className="tabular" style={{ color: 'var(--text-tertiary)', minWidth: 28, textAlign: 'right', userSelect: 'none' }}>
                    {lineNo}
                  </span>
                  <span style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{line || ' '}</span>
                </div>
              );
            })}
          </div>
        )}
    </div>
  );
};

export function formatAnchorBadge(anchor?: Anchor): string {
  if (!anchor) return '';
  if (anchor.line_start != null) {
    return `Lines ${anchor.line_start}–${anchor.line_end ?? anchor.line_start}`;
  }
  if (anchor.page != null) return `Page ${anchor.page}`;
  if (anchor.slide != null) return `Slide ${anchor.slide}`;
  if (anchor.sheet_range) return anchor.sheet_range;
  if (anchor.t_start_ms != null) {
    const f = (ms: number) => `${Math.floor(ms / 60000)}:${String(Math.floor((ms % 60000) / 1000)).padStart(2, '0')}`;
    return `${f(anchor.t_start_ms)}–${f(anchor.t_end_ms ?? anchor.t_start_ms)}`;
  }
  if (anchor.bbox) return 'Image BBox';
  return '';
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}
