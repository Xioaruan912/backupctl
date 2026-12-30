import { useState } from 'react';
import { Dialog, DialogBody, DialogContent, DialogSurface, DialogTitle, Input } from '@fluentui/react-components';
import { IconArrowRight, IconSearch } from '@tabler/icons-react';
import { navigation } from './Shell';
import type { Detail, Overview, Page } from '../types';
import { ProjectIcon } from './common';

export function CommandPalette({ data, close, navigate, showDetail }: { data: Overview; close: () => void; navigate: (page: Page) => void; showDetail: (detail: Detail) => void }) {
  const [query,setQuery] = useState('');
  const pages = navigation.filter(n => n.title.includes(query));
  const projects = data.projects.filter(p => `${p.name} ${p.source}`.toLowerCase().includes(query.toLowerCase())).slice(0,5);
  const snapshots = query ? data.snapshots.filter(s => s.id.includes(query)).slice(0,3) : [];
  return <Dialog open onOpenChange={(_e,d) => { if (!d.open) close(); }}><DialogSurface className="palette-surface"><DialogBody><DialogTitle className="visually-hidden">搜索页面、项目或快照</DialogTitle><DialogContent><Input autoFocus value={query} onChange={(_e,d) => setQuery(d.value)} placeholder="搜索页面、项目或快照..." contentBefore={<IconSearch size={20} />} aria-label="搜索页面、项目或快照" size="large" /><div className="palette-results">{pages.length > 0 && <span className="palette-label">页面</span>}{pages.map(p => <button key={p.id} onClick={() => { close(); navigate(p.id); }}><p.icon size={19} /><span>{p.title}</span><IconArrowRight size={15} /></button>)}{projects.length > 0 && <span className="palette-label">备份项目</span>}{projects.map(p => <button key={p.id} onClick={() => { close(); showDetail({ kind: 'project', project: p }); }}><ProjectIcon id={p.id} /><span>{p.name}<small>{p.source}</small></span><IconArrowRight size={15} /></button>)}{snapshots.map(s => <button key={s.id} onClick={() => { close(); showDetail({ kind: 'snapshot', snapshot: s }); }}><span>{s.id}</span><IconArrowRight size={15} /></button>)}{!pages.length && !projects.length && !snapshots.length && <p className="palette-empty">没有找到相关内容</p>}</div><div className="palette-footer"><span>Tab 选择 / Enter 打开</span><span>Esc 关闭</span></div></DialogContent></DialogBody></DialogSurface></Dialog>;
}
