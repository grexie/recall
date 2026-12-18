import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Clock,
  History,
  Maximize2,
  Pause,
  Play,
  RotateCcw,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import type { GraphEdge, GraphNode, NodeKind, TrustLevel } from '../types';

interface GraphExplorerProps {
  nodes: GraphNode[];
  edges: GraphEdge[];
  minTime: number;
  maxTime: number;
  atTime: number | null;
  onAtTimeChange: (t: number | null) => void;
  includeSuperseded: boolean;
  onToggleSuperseded: () => void;
  kindFilter: NodeKind[];
  onToggleKind: (k: NodeKind) => void;
  trustFilter: TrustLevel[];
  onToggleTrust: (t: TrustLevel) => void;
  selectedNodeId: string | null;
  onSelectNode: (node: GraphNode | null) => void;
  domainColor: string;
  domainName: string;
}

interface SimNode {
  node: GraphNode;
  x: number;
  y: number;
  vx: number;
  vy: number;
  radius: number;
}

const KIND_STYLES: Record<NodeKind, { fill: string; ring: string; label: string }> = {
  memory: { fill: '#007AFF', ring: 'rgba(0,122,255,0.22)', label: 'Memory' },
  entity: { fill: '#5856D6', ring: 'rgba(88,86,214,0.22)', label: 'Entity' },
  document: { fill: '#28CD41', ring: 'rgba(40,205,65,0.22)', label: 'Document' },
  media: { fill: '#FF9500', ring: 'rgba(255,149,0,0.22)', label: 'Media' },
};

const TRUST_LABELS: Record<TrustLevel, string> = {
  user_verified: 'Verified',
  agent_inferred: 'Agent',
  web_scrape: 'Web',
  blob_ocr: 'OCR / Media',
};

export const GraphExplorer: React.FC<GraphExplorerProps> = ({
  nodes,
  edges,
  minTime,
  maxTime,
  atTime,
  onAtTimeChange,
  includeSuperseded,
  onToggleSuperseded,
  kindFilter,
  onToggleKind,
  trustFilter,
  onToggleTrust,
  selectedNodeId,
  onSelectNode,
  domainColor,
  domainName,
}) => {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const simRef = useRef<Map<string, SimNode>>(new Map());
  const camRef = useRef({ x: 0, y: 0, zoom: 1 });
  const dragRef = useRef<{
    mode: 'none' | 'pan' | 'node';
    nodeId?: string;
    startX: number;
    startY: number;
    origX: number;
    origY: number;
    moved: boolean;
  }>({ mode: 'none', startX: 0, startY: 0, origX: 0, origY: 0, moved: false });
  const hoverRef = useRef<string | null>(null);
  const [playing, setPlaying] = useState(false);

  // Temporal playback animation
  useEffect(() => {
    if (!playing) return;
    const span = Math.max(60, maxTime - minTime);
    const step = Math.max(1, Math.floor(span / 80));
    const timer = window.setInterval(() => {
      onAtTimeChange(
        atTime == null
          ? minTime
          : atTime + step >= maxTime
            ? null
            : atTime + step,
      );
      if (atTime != null && atTime + step >= maxTime) {
        setPlaying(false);
      }
    }, 110);
    return () => window.clearInterval(timer);
  }, [playing, atTime, minTime, maxTime, onAtTimeChange]);

  // Synchronize nodes into persistent spring simulation map
  useEffect(() => {
    const prev = simRef.current;
    const next = new Map<string, SimNode>();
    const count = Math.max(1, nodes.length);
    nodes.forEach((n, idx) => {
      const existing = prev.get(n.id);
      const radius = n.kind === 'entity' ? 16 : n.kind === 'document' ? 20 : 18;
      if (existing) {
        existing.node = n;
        existing.radius = radius;
        next.set(n.id, existing);
      } else {
        const angle = (idx / count) * Math.PI * 2;
        const dist = 70 + Math.sqrt(idx) * 44;
        next.set(n.id, {
          node: n,
          x: Math.cos(angle) * dist,
          y: Math.sin(angle) * dist,
          vx: 0,
          vy: 0,
          radius,
        });
      }
    });
    simRef.current = next;
  }, [nodes]);

  const edgeIndex = useMemo(() => edges, [edges]);

  // High-DPI Retina physics & render loop
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    let raf = 0;

    const render = () => {
      const dpr = window.devicePixelRatio || 1;
      const rect = canvas.getBoundingClientRect();
      if (canvas.width !== Math.floor(rect.width * dpr) || canvas.height !== Math.floor(rect.height * dpr)) {
        canvas.width = Math.floor(rect.width * dpr);
        canvas.height = Math.floor(rect.height * dpr);
      }

      const simNodes = Array.from(simRef.current.values());
      const byId = simRef.current;

      // Gentle Apple-like spring physics
      for (let i = 0; i < simNodes.length; i++) {
        const a = simNodes[i];
        // Centering gravity
        a.vx += -a.x * 0.0006;
        a.vy += -a.y * 0.0006;

        for (let j = i + 1; j < simNodes.length; j++) {
          const b = simNodes[j];
          let dx = b.x - a.x;
          let dy = b.y - a.y;
          const distSq = dx * dx + dy * dy + 0.01;
          const dist = Math.sqrt(distSq);
          if (dist < 260) {
            const repulse = 1450 / distSq;
            const fx = (dx / dist) * repulse;
            const fy = (dy / dist) * repulse;
            a.vx -= fx;
            a.vy -= fy;
            b.vx += fx;
            b.vy += fy;
          }
        }
      }

      for (const e of edgeIndex) {
        const a = byId.get(e.from_node);
        const b = byId.get(e.to_node);
        if (!a || !b) continue;
        const dx = b.x - a.x;
        const dy = b.y - a.y;
        const dist = Math.sqrt(dx * dx + dy * dy) || 1;
        const target = 135;
        const force = (dist - target) * 0.0075;
        const fx = (dx / dist) * force;
        const fy = (dy / dist) * force;
        a.vx += fx;
        a.vy += fy;
        b.vx -= fx;
        b.vy -= fy;
      }

      for (const sn of simNodes) {
        if (dragRef.current.mode === 'node' && dragRef.current.nodeId === sn.node.id) {
          sn.vx = 0;
          sn.vy = 0;
          continue;
        }
        sn.vx *= 0.84;
        sn.vy *= 0.84;
        sn.x += Math.max(-8, Math.min(8, sn.vx));
        sn.y += Math.max(-8, Math.min(8, sn.vy));
      }

      const isDark = document.documentElement.getAttribute('data-theme') === 'dark';
      ctx.save();
      ctx.scale(dpr, dpr);
      ctx.clearRect(0, 0, rect.width, rect.height);

      // Subtle dot grid
      const cam = camRef.current;
      const spacing = 32 * cam.zoom;
      if (spacing >= 12) {
        const offX = ((rect.width / 2 + cam.x * cam.zoom) % spacing + spacing) % spacing;
        const offY = ((rect.height / 2 + cam.y * cam.zoom) % spacing + spacing) % spacing;
        ctx.fillStyle = isDark ? 'rgba(255,255,255,0.05)' : 'rgba(0,0,0,0.045)';
        for (let gx = offX; gx < rect.width; gx += spacing) {
          for (let gy = offY; gy < rect.height; gy += spacing) {
            ctx.beginPath();
            ctx.arc(gx, gy, 1, 0, Math.PI * 2);
            ctx.fill();
          }
        }
      }

      ctx.translate(rect.width / 2 + cam.x * cam.zoom, rect.height / 2 + cam.y * cam.zoom);
      ctx.scale(cam.zoom, cam.zoom);

      // Draw directed edges
      for (const e of edgeIndex) {
        const a = byId.get(e.from_node);
        const b = byId.get(e.to_node);
        if (!a || !b) continue;
        const isSuperseded = Boolean(e.valid_to || e.relation === 'supersedes');
        const isFocused =
          selectedNodeId === e.from_node ||
          selectedNodeId === e.to_node ||
          hoverRef.current === e.from_node ||
          hoverRef.current === e.to_node;

        ctx.save();
        ctx.beginPath();
        if (isSuperseded) {
          ctx.setLineDash([5, 4]);
        }
        ctx.strokeStyle = isFocused
          ? e.relation === 'supersedes'
            ? '#FF9500'
            : '#007AFF'
          : isDark
            ? 'rgba(255,255,255,0.16)'
            : 'rgba(0,0,0,0.14)';
        ctx.lineWidth = isFocused ? 2 : 1.25;
        ctx.moveTo(a.x, a.y);
        ctx.lineTo(b.x, b.y);
        ctx.stroke();

        // Arrowhead near target node
        const angle = Math.atan2(b.y - a.y, b.x - a.x);
        const tipX = b.x - Math.cos(angle) * (b.radius + 5);
        const tipY = b.y - Math.sin(angle) * (b.radius + 5);
        ctx.setLineDash([]);
        ctx.fillStyle = ctx.strokeStyle;
        ctx.beginPath();
        ctx.moveTo(tipX, tipY);
        ctx.lineTo(tipX - Math.cos(angle - 0.4) * 7, tipY - Math.sin(angle - 0.4) * 7);
        ctx.lineTo(tipX - Math.cos(angle + 0.4) * 7, tipY - Math.sin(angle + 0.4) * 7);
        ctx.closePath();
        ctx.fill();

        // Relation pill on focused edge
        if (isFocused) {
          const mx = (a.x + b.x) / 2;
          const my = (a.y + b.y) / 2;
          ctx.font = '600 10.5px -apple-system, BlinkMacSystemFont, sans-serif';
          const textW = ctx.measureText(e.relation).width;
          ctx.fillStyle = isDark ? 'rgba(28,28,34,0.92)' : 'rgba(255,255,255,0.94)';
          roundRect(ctx, mx - textW / 2 - 6, my - 9, textW + 12, 18, 9);
          ctx.fill();
          ctx.strokeStyle = isDark ? 'rgba(255,255,255,0.14)' : 'rgba(0,0,0,0.08)';
          ctx.lineWidth = 0.8;
          ctx.stroke();
          ctx.fillStyle = isDark ? '#F5F5F7' : '#1D1D1F';
          ctx.textAlign = 'center';
          ctx.textBaseline = 'middle';
          ctx.fillText(e.relation, mx, my);
        }
        ctx.restore();
      }

      // Draw nodes
      for (const sn of simNodes) {
        const st = KIND_STYLES[sn.node.kind] || KIND_STYLES.memory;
        const isSelected = sn.node.id === selectedNodeId;
        const isHovered = sn.node.id === hoverRef.current;
        const isSuperseded = Boolean(sn.node.valid_to);

        ctx.save();
        if (isSuperseded) {
          ctx.globalAlpha = 0.48;
        }

        // Halo for selected / hovered node
        if (isSelected || isHovered) {
          ctx.beginPath();
          ctx.arc(sn.x, sn.y, sn.radius + 9, 0, Math.PI * 2);
          ctx.fillStyle = st.ring;
          ctx.fill();
        }

        // Soft drop shadow
        ctx.shadowColor = isDark ? 'rgba(0,0,0,0.55)' : 'rgba(0,0,0,0.14)';
        ctx.shadowBlur = isSelected ? 16 : 8;
        ctx.shadowOffsetY = 3;

        // Node body
        ctx.beginPath();
        ctx.arc(sn.x, sn.y, sn.radius, 0, Math.PI * 2);
        const grad = ctx.createRadialGradient(
          sn.x - sn.radius * 0.35,
          sn.y - sn.radius * 0.35,
          2,
          sn.x,
          sn.y,
          sn.radius,
        );
        grad.addColorStop(0, lighten(st.fill, 24));
        grad.addColorStop(1, st.fill);
        ctx.fillStyle = grad;
        ctx.fill();

        ctx.shadowColor = 'transparent';
        ctx.lineWidth = isSelected ? 2.5 : 1.5;
        ctx.strokeStyle = isSelected ? '#FFFFFF' : isDark ? 'rgba(255,255,255,0.22)' : 'rgba(255,255,255,0.85)';
        if (isSuperseded) ctx.setLineDash([4, 3]);
        ctx.stroke();
        ctx.setLineDash([]);

        // Center glyph letter
        ctx.fillStyle = '#FFFFFF';
        ctx.font = '700 11px -apple-system, BlinkMacSystemFont, sans-serif';
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        const glyph = sn.node.kind === 'entity' ? 'E' : sn.node.kind === 'document' ? 'D' : sn.node.kind === 'media' ? 'A' : 'M';
        ctx.fillText(glyph, sn.x, sn.y + 0.5);

        // Crisp label below node
        const rawLabel = sn.node.title || sn.node.id;
        const label = rawLabel.length > 26 ? rawLabel.slice(0, 24) + '…' : rawLabel;
        ctx.font = `${isSelected ? 600 : 500} 11.5px -apple-system, BlinkMacSystemFont, sans-serif`;
        const lw = ctx.measureText(label).width;
        const ly = sn.y + sn.radius + 14;

        ctx.fillStyle = isDark ? 'rgba(22,22,26,0.78)' : 'rgba(255,255,255,0.84)';
        roundRect(ctx, sn.x - lw / 2 - 6, ly - 9, lw + 12, 18, 7);
        ctx.fill();
        ctx.fillStyle = isDark ? '#F5F5F7' : '#1D1D1F';
        ctx.fillText(label, sn.x, ly);

        ctx.restore();
      }

      ctx.restore();
      raf = requestAnimationFrame(render);
    };

    raf = requestAnimationFrame(render);
    return () => cancelAnimationFrame(raf);
  }, [edgeIndex, selectedNodeId]);

  const screenToWorld = (clientX: number, clientY: number) => {
    const canvas = canvasRef.current!;
    const rect = canvas.getBoundingClientRect();
    const cam = camRef.current;
    return {
      x: (clientX - rect.left - rect.width / 2) / cam.zoom - cam.x,
      y: (clientY - rect.top - rect.height / 2) / cam.zoom - cam.y,
    };
  };

  const hitTest = (wx: number, wy: number): SimNode | null => {
    const arr = Array.from(simRef.current.values());
    for (let i = arr.length - 1; i >= 0; i--) {
      const sn = arr[i];
      const dx = wx - sn.x;
      const dy = wy - sn.y;
      if (dx * dx + dy * dy <= (sn.radius + 5) * (sn.radius + 5)) {
        return sn;
      }
    }
    return null;
  };

  const handlePointerDown = (e: React.PointerEvent<HTMLCanvasElement>) => {
    e.currentTarget.setPointerCapture(e.pointerId);
    const pt = screenToWorld(e.clientX, e.clientY);
    const hit = hitTest(pt.x, pt.y);
    if (hit) {
      dragRef.current = {
        mode: 'node',
        nodeId: hit.node.id,
        startX: e.clientX,
        startY: e.clientY,
        origX: hit.x,
        origY: hit.y,
        moved: false,
      };
    } else {
      dragRef.current = {
        mode: 'pan',
        startX: e.clientX,
        startY: e.clientY,
        origX: camRef.current.x,
        origY: camRef.current.y,
        moved: false,
      };
    }
  };

  const handlePointerMove = (e: React.PointerEvent<HTMLCanvasElement>) => {
    const d = dragRef.current;
    if (d.mode === 'none') {
      const pt = screenToWorld(e.clientX, e.clientY);
      const hit = hitTest(pt.x, pt.y);
      hoverRef.current = hit ? hit.node.id : null;
      if (canvasRef.current) {
        canvasRef.current.style.cursor = hit ? 'pointer' : 'grab';
      }
      return;
    }
    const dx = e.clientX - d.startX;
    const dy = e.clientY - d.startY;
    if (Math.hypot(dx, dy) > 4) d.moved = true;
    if (d.mode === 'pan') {
      camRef.current.x = d.origX + dx / camRef.current.zoom;
      camRef.current.y = d.origY + dy / camRef.current.zoom;
    } else if (d.mode === 'node' && d.nodeId) {
      const sn = simRef.current.get(d.nodeId);
      if (sn) {
        sn.x = d.origX + dx / camRef.current.zoom;
        sn.y = d.origY + dy / camRef.current.zoom;
      }
    }
  };

  const handlePointerUp = () => {
    const d = dragRef.current;
    if (!d.moved) {
      if (d.mode === 'node' && d.nodeId) {
        const sn = simRef.current.get(d.nodeId);
        if (sn) onSelectNode(sn.node);
      } else if (d.mode === 'pan') {
        onSelectNode(null);
      }
    }
    dragRef.current.mode = 'none';
  };

  const handleWheel = (e: React.WheelEvent<HTMLCanvasElement>) => {
    e.preventDefault();
    const factor = e.deltaY < 0 ? 1.1 : 0.91;
    camRef.current.zoom = Math.max(0.35, Math.min(2.8, camRef.current.zoom * factor));
  };

  const sliderVal = atTime ?? maxTime;
  const formattedTime = atTime == null
    ? 'Live Now'
    : new Date(atTime * 1000).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });

  return (
    <div className="graph-stage">
      {/* Top Floating Filter Bar */}
      <div className="graph-toolbar-float">
        <div className="card-glass graph-toolbar-group">
          <span className="pill" style={{ background: 'transparent', paddingLeft: 4 }}>
            <span className="domain-dot" style={{ background: domainColor }} />
            <strong style={{ color: 'var(--text-primary)' }}>{domainName}</strong>
            <span className="tabular">· {nodes.length} nodes · {edges.length} edges</span>
          </span>
          <div style={{ width: 1, height: 18, background: 'var(--border-hairline)', margin: '0 2px' }} />
          {(['memory', 'entity', 'document', 'media'] as NodeKind[]).map((k) => (
            <button
              key={k}
              type="button"
              className={`filter-chip ${kindFilter.includes(k) ? 'active' : ''}`}
              onClick={() => onToggleKind(k)}
            >
              <span className="domain-dot" style={{ width: 7, height: 7, background: kindFilter.includes(k) ? '#fff' : KIND_STYLES[k].fill }} />
              {KIND_STYLES[k].label}
            </button>
          ))}
        </div>

        <div className="card-glass graph-toolbar-group">
          {(['user_verified', 'agent_inferred', 'blob_ocr'] as TrustLevel[]).map((tl) => (
            <button
              key={tl}
              type="button"
              className={`filter-chip ${trustFilter.includes(tl) ? 'active' : ''}`}
              onClick={() => onToggleTrust(tl)}
            >
              {TRUST_LABELS[tl]}
            </button>
          ))}
          <button
            type="button"
            className={`filter-chip ${includeSuperseded ? 'active' : ''}`}
            onClick={onToggleSuperseded}
          >
            <History size={12} /> History
          </button>
          <div style={{ width: 1, height: 18, background: 'var(--border-hairline)', margin: '0 2px' }} />
          <button type="button" className="icon-btn" title="Zoom In" onClick={() => (camRef.current.zoom = Math.min(2.8, camRef.current.zoom * 1.2))}>
            <ZoomIn size={15} />
          </button>
          <button type="button" className="icon-btn" title="Zoom Out" onClick={() => (camRef.current.zoom = Math.max(0.35, camRef.current.zoom * 0.82))}>
            <ZoomOut size={15} />
          </button>
          <button type="button" className="icon-btn" title="Reset View" onClick={() => (camRef.current = { x: 0, y: 0, zoom: 1 })}>
            <Maximize2 size={14} />
          </button>
        </div>
      </div>

      <canvas
        ref={canvasRef}
        style={{ width: '100%', height: '100%', display: 'block' }}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        onWheel={handleWheel}
      />

      {nodes.length === 0 && (
        <div
          style={{
            position: 'absolute',
            inset: 0,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            pointerEvents: 'none',
          }}
        >
          <div className="card-glass" style={{ padding: '24px 32px', textAlign: 'center', maxWidth: 380 }}>
            <div style={{ fontSize: 16, fontWeight: 600, marginBottom: 6 }}>
              No memories in “{domainName}” yet
            </div>
            <div style={{ fontSize: 13, color: 'var(--text-secondary)', lineHeight: 1.5 }}>
              Each domain has strictly separate memory. Click <strong>Remember</strong> or drop files in <strong>Ingest</strong> to start building this domain’s graph.
            </div>
          </div>
        </div>
      )}

      {/* Temporal Time-Travel Scrubber Dock */}
      <div className="card-glass timeline-dock">
        <button
          type="button"
          className="icon-btn"
          title={playing ? 'Pause Time-Travel' : 'Replay Graph History'}
          onClick={() => {
            if (!playing && atTime == null) onAtTimeChange(minTime);
            setPlaying(!playing);
          }}
        >
          {playing ? <Pause size={15} /> : <Play size={15} />}
        </button>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 118 }}>
          <Clock size={14} style={{ color: atTime == null ? 'var(--apple-green-deep)' : 'var(--apple-orange)' }} />
          <span className="tabular" style={{ fontSize: 12, fontWeight: 600 }}>
            {formattedTime}
          </span>
        </div>
        <input
          type="range"
          className="apple-slider"
          min={minTime}
          max={Math.max(minTime + 60, maxTime)}
          value={Math.min(Math.max(sliderVal, minTime), Math.max(minTime + 60, maxTime))}
          onChange={(e) => {
            setPlaying(false);
            const v = Number(e.target.value);
            onAtTimeChange(v >= maxTime - 2 ? null : v);
          }}
        />
        {atTime != null && (
          <button type="button" className="btn btn-sm" onClick={() => { setPlaying(false); onAtTimeChange(null); }}>
            <RotateCcw size={12} /> Live
          </button>
        )}
      </div>
    </div>
  );
};

function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.arcTo(x + w, y, x + w, y + h, r);
  ctx.arcTo(x + w, y + h, x, y + h, r);
  ctx.arcTo(x, y + h, x, y, r);
  ctx.arcTo(x, y, x + w, y, r);
  ctx.closePath();
}

function lighten(hex: string, amount: number): string {
  const num = parseInt(hex.replace('#', ''), 16);
  const r = Math.min(255, (num >> 16) + amount);
  const g = Math.min(255, ((num >> 8) & 0xff) + amount);
  const b = Math.min(255, (num & 0xff) + amount);
  return `rgb(${r},${g},${b})`;
}
