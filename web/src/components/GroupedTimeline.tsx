import { IconAlertCircle, IconCheck, IconChevronDown, IconClock } from '@tabler/icons-react';
import type { TaskEvent } from '../types';
import { TaskTimeline } from './TaskTimeline';
import './focus-layout.css';

const systemScopes = new Set(['run','check','capacity','upload','cleanup','state','meta','restore','dry-run','schedule','config']);
export function GroupedTimeline({ events, expand = false, runningProject }: { events: TaskEvent[]; expand?: boolean; runningProject?: string }) {
  const groups = new Map<string,{ name:string; events:TaskEvent[] }>();
  for (const event of events) {
    if (event.kind === 'detail') continue;
    const key = systemScopes.has(event.project) ? '__system' : event.project;
    const group = groups.get(key);
    if (group) group.events.push(event);
    else groups.set(key, { name:key === '__system' ? '整体流程' : event.projectName || event.project || '本次任务', events:[event] });
  }
  const sorted = [...groups].sort(([a],[b]) => Number(a === '__system') - Number(b === '__system'));
  return <div className="grouped-timeline">{sorted.map(([key,group]) => {
    const issues = group.events.filter(event => event.level === 'ERROR' || event.level === 'WARN');
    const last = group.events.at(-1)!;
    const completedArchive = group.events.filter(event => (event.phase === 'archive' || event.phase === 'verify') && event.level === 'OK').at(-1);
    const headline = issues.at(-1) || (key !== '__system' && !runningProject ? completedArchive : undefined) || last;
    const running = runningProject === key;
    return <details key={key} className={`step-group ${issues.length ? 'has-issues' : ''}`} open={expand || issues.length > 0 || running}>
      <summary><span className="step-group-icon">{issues.length ? <IconAlertCircle size={23} /> : running || last.level !== 'OK' ? <IconClock size={23} /> : <IconCheck size={23} />}</span><span className="step-group-copy"><strong>{group.name}</strong><span>{headline.summary}</span></span><span className="step-group-count">{group.events.length} 步</span><IconChevronDown size={20} /></summary>
      <div className="step-group-content"><TaskTimeline events={group.events} compact /></div>
    </details>;
  })}</div>;
}
