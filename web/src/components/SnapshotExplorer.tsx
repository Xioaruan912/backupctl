import { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Spinner } from '@fluentui/react-components';
import { IconArchive, IconArrowBackUp, IconChevronRight, IconFile, IconFolder, IconLink, IconListTree, IconRefresh } from '@tabler/icons-react';
import { api, bytes, clockTime, statusLabels } from '../api';
import type { Action, ArchiveListing, Project, Snapshot } from '../types';
import { EmptyState, StateBadge } from './common';
import './usability.css';

type Selection = { runId: string; projectId: string; path: string };
const usable = (project: Snapshot['projects'][number]) => Boolean(project.archive) && project.status !== 'failed' && project.status !== 'skipped';
function defaultSelection(snapshots: Snapshot[], initialRunId?: string): Selection | null {
  const run = snapshots.find(snapshot => snapshot.id === initialRunId) || snapshots.find(snapshot => snapshot.projects.some(usable)) || snapshots[0];
  const project = run?.projects.find(usable) || run?.projects[0];
  return run && project ? { runId: run.id, projectId: project.id, path: '' } : null;
}
function dayLabel(snapshot: Snapshot) {
  if (snapshot.start && !Number.isNaN(Date.parse(snapshot.start))) return new Intl.DateTimeFormat('zh-CN', { timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit' }).format(new Date(snapshot.start));
  return snapshot.date || '日期未知';
}

export function SnapshotExplorer({ snapshots, projects, action, initialRunId }: { snapshots: Snapshot[]; projects: Project[]; action: (action: Action) => void; initialRunId?: string }) {
  const sorted = useMemo(() => [...snapshots].sort((a, b) => (Date.parse(b.start) || 0) - (Date.parse(a.start) || 0) || b.id.localeCompare(a.id)), [snapshots]);
  const [selection, setSelection] = useState<Selection | null>(() => defaultSelection(sorted, initialRunId));
  const [treeOpen, setTreeOpen] = useState(false);
  const [response, setResponse] = useState<{ key: string; data?: ArchiveListing; error?: string } | null>(null);
  const [retry, setRetry] = useState(0);
  const cache = useRef(new Map<string, ArchiveListing>());
  const selectionExists = sorted.some(run => run.id === selection?.runId && run.projects.some(project => project.id === selection.projectId));
  const current = selectionExists ? selection : defaultSelection(sorted, initialRunId);
  const run = sorted.find(snapshot => snapshot.id === current?.runId);
  const archive = run?.projects.find(project => project.id === current?.projectId);
  const project = projects.find(project => project.id === archive?.id);
  const runId = run?.id || '', projectId = archive?.id || '', path = current?.path || '';
  const requestKey = JSON.stringify([runId, projectId, path]);
  const available = Boolean(archive && usable(archive));
  const groups = useMemo(() => {
    const dates = new Map<string, Snapshot[]>();
    for (const snapshot of sorted) { const day = dayLabel(snapshot); const runs = dates.get(day); if (runs) runs.push(snapshot); else dates.set(day, [snapshot]); }
    return [...dates.entries()];
  }, [sorted]);
  useEffect(() => {
    if (!available) return;
    const cached = cache.current.get(requestKey);
    if (cached) { setResponse({ key: requestKey, data: cached }); return; }
    const controller = new AbortController();
    setResponse({ key: requestKey });
    api.snapshotFiles(runId, projectId, path, controller.signal).then(data => {
      if (controller.signal.aborted) return;
      if (cache.current.size >= 100) cache.current.delete(cache.current.keys().next().value!);
      cache.current.set(requestKey, data);
      setResponse({ key: requestKey, data });
    }).catch(error => { if (!controller.signal.aborted) setResponse({ key: requestKey, error: error instanceof Error ? error.message : '无法读取归档，请稍后重试' }); });
    return () => controller.abort();
  }, [available, requestKey, runId, projectId, path, retry]);
  const listing = response?.key === requestKey ? response.data : undefined;
  const error = response?.key === requestKey ? response.error : undefined;
  const entries = useMemo(() => [...(listing?.entries || [])].sort((a,b) => Number(b.type === 'directory') - Number(a.type === 'directory') || a.name.localeCompare(b.name, 'zh-CN')), [listing]);
  const selectPath = (next: string) => { if (run && archive) setSelection({ runId: run.id, projectId: archive.id, path: next }); };
  const parts = path.split('/').filter(Boolean);
  if (!sorted.length) return <EmptyState title="暂无快照" description="完成备份后，这里会显示按日期整理的恢复点和文件副本。" />;
  return <section className="be-explorer" aria-label="快照浏览器">
    <Button appearance="outline" className="be-tree-toggle" icon={<IconListTree size={18} />} aria-expanded={treeOpen} onClick={() => setTreeOpen(!treeOpen)}>{treeOpen ? '收起恢复点列表' : '选择日期和项目'}</Button>
    <aside className={`be-tree ${treeOpen ? 'be-tree-open' : ''}`} aria-label="按日期选择恢复点">
      <h2><IconArchive size={19} />恢复点</h2><p>日期 → 运行时间 → 项目</p>
      {groups.map(([day, runs]) => <details key={day} open={runs.some(item => item.id === runId)} className="be-day"><summary>{day}<span>{runs.length} 次</span></summary>
        {runs.map(snapshot => <details key={snapshot.id} open={snapshot.id === runId} className="be-run"><summary><span>{clockTime(snapshot.start) || snapshot.id}</span><span>{snapshot.projects.length} 项目</span></summary>
          <div className="be-run-meta">{statusLabels[snapshot.status] || snapshot.status}<code title={snapshot.id}>{snapshot.id}</code></div>
          {!snapshot.projects.length && <p className="be-tree-empty">本次没有项目归档</p>}
          {snapshot.projects.map(item => <button key={item.id} className={`be-project ${snapshot.id === runId && item.id === projectId ? 'be-selected' : ''}`} aria-pressed={snapshot.id === runId && item.id === projectId} onClick={() => { setSelection({ runId: snapshot.id, projectId: item.id, path: '' }); setTreeOpen(false); }}><IconFolder size={17} /><span><strong>{item.name || item.id}</strong><small>{statusLabels[item.status] || item.status} · {bytes(item.sizeBytes)}</small></span></button>)}
        </details>)}
      </details>)}
    </aside>
    <div className="be-detail">
      {run && archive ? <>
        <header className="be-detail-header"><div><span className="be-eyebrow">项目恢复点</span><h2>{archive.name || archive.id}</h2></div><StateBadge success={archive.status === 'ok'} neutral={archive.status === 'skipped'} label={statusLabels[archive.status] || archive.status} /></header>
        <p className="be-description">快照是这个项目在备份时刻的文件副本。下方浏览的是归档内容，可用来确认要恢复的版本。</p>
        <dl className="be-facts"><div><dt>备份时间</dt><dd>{dayLabel(run)} {clockTime(run.start) || '时间未知'}</dd></div><div><dt>归档大小</dt><dd>{bytes(archive.sizeBytes)}</dd></div><div className="be-fact-wide"><dt>备份来源</dt><dd>{archive.source || project?.source ? <code>{archive.source || project?.source}</code> : '清单未记录原路径，仍可浏览文件副本'}</dd></div><div className="be-fact-wide"><dt>运行 ID</dt><dd><code>{run.id}</code></dd></div></dl>
        <div className="be-restore-row"><Button appearance="outline" className="secondary-button" icon={<IconArrowBackUp size={17} />} disabled={!available || !project} onClick={() => action({ action: 'restore', projectId: archive.id, runId: run.id })}>恢复此项目</Button><p>{!project ? '配置已删除：仍可浏览已有快照，无法直接恢复到原位置。' : available ? '恢复前会再次确认，目标为当前配置的来源位置。' : '本项目没有可恢复的归档。'}</p></div>
        {archive.error && <div className="be-notice be-error" role="alert">{archive.error}</div>}
        <div className="be-files-heading"><h3>归档内容</h3><Button appearance="subtle" icon={<IconRefresh size={16} />} disabled={!available || (!listing && !error)} onClick={() => { cache.current.delete(requestKey); setResponse(null); setRetry(value => value + 1); }}>刷新</Button></div>
        <nav className="be-breadcrumbs" aria-label="归档目录"><button onClick={() => selectPath('')} aria-current={!path ? 'location' : undefined}>归档根目录</button>{parts.map((part,index) => <span key={index}><IconChevronRight size={14} /><button onClick={() => selectPath(parts.slice(0,index + 1).join('/'))} aria-current={index === parts.length - 1 ? 'location' : undefined}>{part}</button></span>)}</nav>
        {!available ? <div className="be-notice">本恢复点没有可浏览的项目归档。请选择其他时间或项目。</div> : error ? <div className="be-notice be-error" role="alert"><strong>无法读取快照内容</strong><p>{error}</p><Button appearance="outline" onClick={() => setRetry(value => value + 1)}>重试</Button></div> : !listing ? <div className="be-loading" role="status"><Spinner size="small" /><span>正在读取归档目录…</span></div> : <>
          {listing.truncated && <div className="be-notice" role="status">{listing.message || '当前内容未能完整列出，未展示的内容不代表没有备份。'}</div>}
          <div className="be-file-table-wrap"><table className="be-file-table"><thead><tr><th scope="col">名称</th><th scope="col">类型</th><th scope="col">大小</th></tr></thead><tbody>
            {path && <tr><td colSpan={3}><button className="be-directory" onClick={() => selectPath(parts.slice(0,-1).join('/'))}><IconArrowBackUp size={17} />上一级目录</button></td></tr>}
            {entries.map(entry => <tr key={entry.path}><td>{entry.type === 'directory' ? <button className="be-directory" onClick={() => selectPath(entry.path)}><IconFolder size={18} /><span>{entry.name}</span><IconChevronRight size={16} /></button> : <div className="be-file-name">{entry.type === 'symlink' ? <IconLink size={18} /> : <IconFile size={18} />}<span>{entry.name}{entry.linkTarget && <small title={entry.linkTarget}>指向 {entry.linkTarget || '未知位置'}（仅显示链接）</small>}</span></div>}</td><td>{entry.type === 'directory' ? '文件夹' : entry.type === 'symlink' ? '符号链接' : entry.linkTarget ? '硬链接' : '文件'}</td><td>{entry.type === 'directory' ? '按内容' : entry.type === 'symlink' ? '仅链接' : entry.linkTarget ? '共享内容' : bytes(entry.sizeBytes)}</td></tr>)}
            {!entries.length && <tr><td colSpan={3} className="be-empty-directory">{listing.truncated ? '此目录没有已索引的内容。归档索引已截断。' : '这个目录是空的。'}</td></tr>}
          </tbody></table></div>
          <p className="be-file-summary">归档内有 {listing.totalFiles} 个文件 · 内容合计 {bytes(listing.totalBytes)}{listing.truncated ? ' · 部分内容' : ''}。目录可打开，符号链接仅显示目标。</p>
        </>}
      </> : <EmptyState title="此快照没有项目归档" description="从左侧选择其他运行时间和项目查看备份内容。" />}
    </div>
  </section>;
}
