import { useState } from 'react';
import { IconArchive, IconChevronDown, IconChevronRight, IconFolder } from '@tabler/icons-react';
import { dateTime, statusLabels } from '../api';
import type { Project } from '../types';
import './usability.css';

export function BackupTree({ projects, onProjectSelect }: { projects: Project[]; onProjectSelect?: (project: Project) => void }) {
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  return <section className="bt-section" aria-label="备份树"><details open className="bt-root"><summary><IconFolder size={17} /><strong>备份树</strong><span>{projects.length}</span></summary>
    {!projects.length && <p className="bt-empty">尚未添加备份项目</p>}
    <ul className="bt-projects">{projects.map(project => <li key={project.id}>
      <div className="bt-row">
        <button className="bt-expand" aria-label={`${expanded.has(project.id) ? '收起' : '展开'} ${project.name}`} aria-expanded={expanded.has(project.id)} onClick={() => setExpanded(previous => { const next = new Set(previous); if (next.has(project.id)) next.delete(project.id); else next.add(project.id); return next; })}>{expanded.has(project.id) ? <IconChevronDown size={16} /> : <IconChevronRight size={16} />}</button>
        <button className="bt-project" onClick={() => onProjectSelect?.(project)} title={project.name}><strong>{project.name}</strong><span>{project.enabled ? '已启用' : '已停用'} · {project.latest ? project.latest.status === 'ok' ? dateTime(project.latest.time) : statusLabels[project.latest.status] || '需检查' : '尚无快照'}</span></button>
      </div>
      {expanded.has(project.id) && <div className="bt-children"><div><span>来源</span><code title={project.source}>{project.source}</code></div><div><span><IconArchive size={14} />最新恢复点</span>{project.latest ? <><time>{dateTime(project.latest.time)}</time><code title={project.latest.runId}>{project.latest.runId}</code></> : <p>首次备份后会显示在这里</p>}</div></div>}
    </li>)}</ul>
  </details></section>;
}
