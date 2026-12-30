import { useEffect, useRef } from 'react';
import { animate, motion, useReducedMotion } from 'motion/react';
import type { Snapshot } from '../types';
import { bytes, dateTime } from '../api';
export { ProtectionVisual } from './SpatialVault';

export function Count({ value, pad = false }: { value: number; pad?: boolean }) {
  const ref = useRef<HTMLSpanElement>(null);
  const reduced = useReducedMotion();
  useEffect(() => {
    if (!ref.current) return;
    if (reduced) { ref.current.textContent = pad ? String(value).padStart(2, '0') : String(value); return; }
    const controls = animate(0, value, { duration: 0.9, ease: [0.16, 1, 0.3, 1], onUpdate: latest => {
      if (ref.current) ref.current.textContent = pad ? String(Math.round(latest)).padStart(2, '0') : String(Math.round(latest));
    }});
    return () => controls.stop();
  }, [value, pad, reduced]);
  return <span ref={ref}>{pad ? String(value).padStart(2, '0') : value}</span>;
}

export function SnapshotChart({ snapshots, onSelect }: { snapshots: Snapshot[]; onSelect: (snapshot: Snapshot) => void }) {
  const reduced = useReducedMotion();
  const values = snapshots.slice(0, 7).reverse();
  const max = Math.max(...values.map(s => s.sizeBytes), 1024) * 1.2;
  const points = values.map((s, i) => ({ x: values.length === 1 ? 270 : 38 + i * (484 / (values.length - 1)), y: 152 - s.sizeBytes / max * 112, snapshot: s }));
  const line = points.map((p, i) => `${i ? 'L' : 'M'} ${p.x} ${p.y}`).join(' ');
  return <div className="chart-wrap">
    <svg viewBox="0 0 560 190" role="img" aria-label="已保留快照的归档体积趋势" className="snapshot-chart">
      <defs><linearGradient id="chart-fill" x1="0" x2="0" y1="0" y2="1"><stop offset="0%" stopColor="var(--accent)" stopOpacity=".17" /><stop offset="100%" stopColor="var(--accent)" stopOpacity="0" /></linearGradient></defs>
      {[40, 96, 152].map((y, i) => <g key={y}><line x1="38" x2="522" y1={y} y2={y} stroke="var(--border)" strokeDasharray="3 6" /><text x="4" y={y - 7} className="chart-axis">{bytes(max * (1 - i / 2), 0)}</text></g>)}
      {points.length > 0 && <><path d={`${line} L ${points.at(-1)!.x} 152 L ${points[0].x} 152 Z`} fill="url(#chart-fill)" /><motion.path d={line} fill="none" stroke="var(--accent)" strokeWidth="2" initial={reduced ? false : { pathLength: 0 }} animate={{ pathLength: 1 }} transition={{ duration: 1.2, ease: 'easeOut' }} /></>}
      {points.map((p, i) => <g key={p.snapshot.id}><circle cx={p.x} cy={p.y} r="4" fill="var(--surface)" stroke="var(--accent)" strokeWidth="2" /><text x={p.x} y="180" textAnchor="middle" className="chart-axis">{dateTime(p.snapshot.start, true)}{i && values[i - 1].date === p.snapshot.date ? ` ${dateTime(p.snapshot.start).split(' ')[1] || ''}` : ''}</text></g>)}
    </svg>
    <div className="chart-interactions">{points.map(p => <button key={p.snapshot.id} style={{ left: `${p.x / 560 * 100}%`, top: `${p.y / 190 * 100}%` }} onClick={() => onSelect(p.snapshot)} aria-label={`${dateTime(p.snapshot.start)}，${bytes(p.snapshot.sizeBytes)}，查看快照`}><span>{dateTime(p.snapshot.start)}<strong>{bytes(p.snapshot.sizeBytes)}</strong></span></button>)}</div>
    {!values.length && <span className="chart-empty">暂无快照数据</span>}
  </div>;
}
