'use client';

import { memo, useEffect, useId, useRef, useState } from 'react';
import { motion, useInView, useMotionValue, useReducedMotion, useSpring, useTransform } from 'motion/react';
import { IconArrowsDiagonal, IconArrowsDiagonalMinimize2, IconShieldCheck } from '@tabler/icons-react';
import type { Overview } from '../types';
import { bytes, dateTime } from '../api';
import './spatial-vault.css';

// The moving traces explain the storage structure; they do not represent a live transfer.
export const ProtectionVisual = memo(function ProtectionVisual({ data }: { data: Overview }) {
  const ref = useRef<HTMLDivElement>(null);
  const sceneId = useId();
  const inView = useInView(ref, { amount: 0.2 });
  const reduced = useReducedMotion();
  const [expanded, setExpanded] = useState(false);
  const [pageVisible, setPageVisible] = useState(() => !document.hidden);
  const pointerX = useMotionValue(0);
  const pointerY = useMotionValue(0);
  const rotateX = useSpring(useTransform(pointerY, [-1, 1], [7, -7]), { stiffness: 110, damping: 22 });
  const rotateY = useSpring(useTransform(pointerX, [-1, 1], [-9, 9]), { stiffness: 110, damping: 22 });
  const recent = data.snapshots.slice(0, 4).reverse();
  const hasSnapshots = recent.length > 0;
  const active = inView && pageVisible && !reduced;
  const total = data.stats.snapshotCount;
  const topZ = 31 + recent.length * (expanded ? 47 : 25);

  useEffect(() => {
    const onVisibilityChange = () => setPageVisible(!document.hidden);
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => document.removeEventListener('visibilitychange', onVisibilityChange);
  }, []);

  useEffect(() => {
    if (!inView || reduced) { pointerX.set(0); pointerY.set(0); }
  }, [inView, reduced, pointerX, pointerY]);

  return <div ref={ref} className="sv-vault" data-active={active} data-expanded={expanded} data-empty={!hasSnapshots}
    onPointerMove={event => {
      if (reduced || event.pointerType !== 'mouse') return;
      const rect = event.currentTarget.getBoundingClientRect();
      pointerX.set((event.clientX - rect.left) / rect.width * 2 - 1);
      pointerY.set((event.clientY - rect.top) / rect.height * 2 - 1);
    }}
    onPointerLeave={() => { pointerX.set(0); pointerY.set(0); }}>
    <div className="sv-heading"><h3>快照留存</h3><span>结构示意</span></div>

    <div className="sv-stage" id={sceneId} role="img"
      aria-label={hasSnapshots
        ? `本地留存 ${total} 个快照，合计 ${bytes(data.stats.totalBytes)}。雕塑展示最近 ${recent.length} 个快照，${expanded ? '已展开' : '已收拢'}。动态光线是结构示意。`
        : '本地暂无快照。空置的存储结构示意。'}>
      <div className="sv-aura" />
      <svg className="sv-traces" viewBox="0 0 480 380" fill="none" aria-hidden="true">
        <path className="sv-trace-base" d="M14 234H55Q77 234 91 218L149 160M466 121H420Q401 121 387 137L334 191M65 308H117Q137 308 151 291L185 251" />
        {hasSnapshots && <>
          <path className="sv-trace-flow sv-flow-one" d="M14 234H55Q77 234 91 218L149 160" />
          <path className="sv-trace-flow sv-flow-two" d="M466 121H420Q401 121 387 137L334 191" />
          <path className="sv-trace-flow sv-flow-three" d="M65 308H117Q137 308 151 291L185 251" />
        </>}
        <circle cx="14" cy="234" r="4" className="sv-trace-terminal" /><circle cx="466" cy="121" r="4" className="sv-trace-terminal" /><circle cx="65" cy="308" r="4" className="sv-trace-terminal" />
      </svg>

      <motion.div className="sv-parallax" style={reduced ? undefined : { rotateX, rotateY }} aria-hidden="true">
        <div className="sv-rig">
          <div className="sv-floor"><div className="sv-floor-grid" /></div>
          <div className="sv-orbit sv-orbit-outer"><span className="sv-orbit-marker" /><span className="sv-orbit-marker sv-marker-second" /></div>
          <div className="sv-orbit sv-orbit-inner"><span className="sv-orbit-marker" /></div>
          <div className="sv-shadow" />

          <motion.div className="sv-slab sv-foundation" initial={reduced ? false : { z: -25 }} animate={{ z: inView ? 0 : -25 }} transition={{ duration: reduced ? 0 : 0.8 }}>
            <div className="sv-face sv-face-top"><div className="sv-base-inset" /><div className="sv-base-rail sv-rail-one" /><div className="sv-base-rail sv-rail-two" /></div>
            <div className="sv-face sv-face-front"><div className="sv-vent" /><div className="sv-port" /><div className="sv-port" /></div>
            <div className="sv-face sv-face-right"><div className="sv-vent" /></div>
            <div className="sv-face sv-face-back" /><div className="sv-face sv-face-left" />
          </motion.div>

          {recent.map((snapshot, index) => <motion.div key={snapshot.id} className={`sv-slab sv-snapshot ${index === recent.length - 1 ? 'sv-latest' : ''}`}
            initial={reduced ? false : { z: 8 }}
            animate={{ z: inView ? 29 + index * (expanded ? 47 : 25) : 8 }}
            transition={{ type: 'spring', stiffness: reduced ? 1000 : 75, damping: reduced ? 100 : 17, delay: reduced || expanded ? 0 : index * 0.09 }}>
            <div className="sv-face sv-face-top"><div className="sv-snapshot-inset" /><div className="sv-circuit sv-circuit-one" /><div className="sv-circuit sv-circuit-two" />
              <div className="sv-storage-cells">{Array.from({ length: 9 }, (_, cell) => <i key={cell} />)}</div><div className="sv-contact-strip">{Array.from({ length: 8 }, (_, contact) => <i key={contact} />)}</div>
            </div>
            <div className="sv-face sv-face-front"><span className={`sv-status-light ${snapshot.status === 'FAILED' ? 'sv-light-failed' : ''}`} /><div className="sv-drive-groove" /><div className="sv-drive-seam" /></div>
            <div className="sv-face sv-face-right"><div className="sv-vent" /></div>
            <div className="sv-face sv-face-back" /><div className="sv-face sv-face-left" />
          </motion.div>)}

          <motion.div className="sv-slab sv-lid" initial={reduced ? false : { z: 36 }}
            animate={{ z: inView ? topZ : 36 }} transition={{ type: 'spring', stiffness: reduced ? 1000 : 65, damping: reduced ? 100 : 17, delay: reduced || expanded ? 0 : recent.length * 0.09 }}>
            <div className="sv-face sv-face-top"><div className="sv-lid-frame" /><div className="sv-lid-grain" /><div className="sv-emblem"><IconShieldCheck size={68} stroke={1.1} /></div><span className="sv-lid-corner sv-corner-one" /><span className="sv-lid-corner sv-corner-two" /><span className="sv-lid-corner sv-corner-three" /><span className="sv-lid-corner sv-corner-four" /><div className="sv-surface-scan" /></div>
            <div className="sv-face sv-face-front"><div className="sv-lid-line" /></div><div className="sv-face sv-face-right"><div className="sv-lid-line" /></div>
            <div className="sv-face sv-face-back" /><div className="sv-face sv-face-left" />
          </motion.div>
        </div>
      </motion.div>
    </div>

    <div className="sv-summary">
      <div className="sv-summary-data"><strong>{total}<span> 个快照</span></strong><span>{hasSnapshots ? bytes(data.stats.totalBytes) : '等待首次备份'}</span></div>
      <button className="sv-expand" type="button" disabled={!hasSnapshots} aria-expanded={expanded} aria-controls={sceneId} onClick={() => setExpanded(value => !value)}>
        {expanded ? <IconArrowsDiagonalMinimize2 size={20} stroke={1.7} /> : <IconArrowsDiagonal size={20} stroke={1.7} />}{expanded ? '收拢快照' : '展开快照'}
      </button>
    </div>
    <div className="sv-description" aria-live="polite">{expanded && recent.length > 0 ? `最近 ${recent.length} 个快照 · ${dateTime(recent[recent.length - 1].start)}` : hasSnapshots ? '本地恢复点，独立留存' : '完成备份后，快照将在这里留存'}</div>
  </div>;
});
