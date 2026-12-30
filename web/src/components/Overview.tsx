import { motion, useReducedMotion } from 'motion/react';
import { Button } from '@fluentui/react-components';
import { IconArrowRight, IconArchive, IconClock, IconFolder, IconPlayerPlay } from '@tabler/icons-react';
import type { Detail, Overview as OverviewData, Page } from '../types';
import { bytes, dateTime, statusLabels } from '../api';
import { ProtectionVisual } from './visuals';
import './overview-refresh.css';

export function Overview({ data, navigate, showDetail, backup }: { data: OverviewData; navigate: (page: Page) => void; showDetail: (detail: Detail) => void; backup: (dryRun?: boolean) => void }) {
  const reduced = useReducedMotion();
  const latest = data.snapshots[0];
  const running = data.jobs.find(job => job.status === 'running');
  const hasRun = Boolean(data.lastRun.id);
  const healthy = data.lastRun.status === 'SUCCESS';
  const matchingSnapshot = data.snapshots.find(snapshot => snapshot.id === data.lastRun.id);
  const runSize = data.lastRun.sizeBytes || matchingSnapshot?.sizeBytes;
  const title = running ? '任务正在进行' : hasRun ? statusLabels[data.lastRun.status] || '查看最近备份结果' : '还没有备份记录';
  return <div className="overview-focus">
    <header className="focus-heading"><h1>备份状态</h1><Button appearance="subtle" onClick={() => navigate('setup')}>修改备份方案<IconArrowRight size={18} /></Button></header>
    <motion.section className="focus-result" initial={reduced ? false : { opacity: 0, y: 18 }} animate={{ opacity: 1, y: 0 }} transition={{ type: 'spring', stiffness: 130, damping: 24 }} aria-label="最近备份结果">
      <div className="focus-result-copy"><span className={`focus-status ${healthy ? 'is-healthy' : ''}`}><span className="connection-dot" />{running ? '当前任务' : '最近一次备份'}</span><h2>{title}</h2>
        <p>{running ? running.currentStep || '正在准备项目' : hasRun ? `${dateTime(data.lastRun.start)} · ${runSize === undefined ? '体积未记录' : bytes(runSize)} · 用时 ${data.lastRun.durationSeconds} 秒` : '先添加项目，再创建第一份文件副本。'}</p>
        {hasRun && !running && <p className="focus-sync">{healthy ? data.remote.lastSyncSucceeded ? '本地备份与云端同步已完成。' : '本地备份已完成，请在日志中确认云端同步结果。' : '打开日志查看本次结果和需要处理的问题。'}</p>}
        <div className="focus-result-actions"><Button appearance="primary" className="primary-button" disabled={Boolean(running) || data.lockActive} icon={<IconPlayerPlay size={19} />} onClick={() => backup(false)}>立即备份</Button><Button appearance="subtle" onClick={() => running ? showDetail({ kind: 'job', job: running }) : navigate('logs')}>{running ? '查看进度' : '查看运行日志'}<IconArrowRight size={18} /></Button></div>
        <details className="focus-extra"><summary>其他操作</summary><Button appearance="subtle" disabled={Boolean(running) || data.lockActive} onClick={() => backup(true)}>预演检查</Button>{latest && <Button appearance="subtle" onClick={() => showDetail({ kind: 'snapshot', snapshot: latest })}>打开最近快照</Button>}</details>
      </div><div className="focus-result-art"><ProtectionVisual data={data} /></div>
    </motion.section>
    <nav className="focus-destinations" aria-label="备份管理入口">
      <button onClick={() => navigate('projects')}><IconFolder size={25} /><span><strong>备份项目</strong><span>{data.projects.filter(p => p.enabled).length} 个已启用 · 管理来源与排除规则</span></span><IconArrowRight size={21} /></button>
      <button onClick={() => navigate('snapshots')}><IconArchive size={25} /><span><strong>快照仓库</strong><span>浏览历史文件，选择需要恢复的版本</span></span><IconArrowRight size={21} /></button>
      <button onClick={() => navigate('schedule')}><IconClock size={25} /><span><strong>自动备份</strong><span>{data.schedule.enabled ? `每日 ${data.schedule.time} · ${data.schedule.timezone}` : data.schedule.enabled === false ? '尚未启用定时计划' : '计划状态未知，点击检查'}</span></span><IconArrowRight size={21} /></button>
    </nav>
  </div>;
}
