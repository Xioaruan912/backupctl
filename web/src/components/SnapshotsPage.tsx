import { useMemo, useState } from 'react';
import { Input, Select } from '@fluentui/react-components';
import { IconSearch } from '@tabler/icons-react';
import { bytes, dateTime } from '../api';
import type { Action, Detail, Overview } from '../types';
import { EmptyState } from './common';
import { SnapshotExplorer } from './SnapshotExplorer';

export function SnapshotsPage({ data, action }: { data: Overview; showDetail: (detail: Detail) => void; action: (action: Action) => void }) {
  const [query, setQuery] = useState(''), [filter, setFilter] = useState('all');
  const snapshots = useMemo(() => data.snapshots.filter(snapshot => `${snapshot.id} ${snapshot.date} ${dateTime(snapshot.start)} ${snapshot.projects.map(project => project.name).join(' ')}`.toLowerCase().includes(query.toLowerCase()) && (filter === 'all' || (snapshot.status === 'SUCCESS') === (filter === 'success'))), [data.snapshots, query, filter]);
  return <div><div className="page-heading"><div><h1>快照仓库<span className="heading-period">.</span></h1><p>按日期找到文件副本，再选择项目查看内容或恢复。</p></div><span className="page-count">{data.stats.snapshotCount} 个快照 <span>/</span> {bytes(data.stats.totalBytes)}</span></div>
    <div className="list-toolbar"><Input contentBefore={<IconSearch size={17} />} value={query} onChange={(_e,data) => setQuery(data.value)} placeholder="搜索日期、运行 ID 或项目" aria-label="搜索快照" /><Select aria-label="筛选快照状态" value={filter} onChange={event => setFilter(event.target.value)}><option value="all">所有状态</option><option value="success">完整成功</option><option value="other">其他状态</option></Select></div>
    {snapshots.length ? <SnapshotExplorer snapshots={snapshots} projects={data.projects} action={action} /> : <EmptyState title={data.snapshots.length ? '暂无匹配的快照' : '暂无快照'} description={data.snapshots.length ? '尝试其他关键词或状态，查看已保留的备份。' : '已完成并保留的本地备份会显示在这里。'} />}
  </div>;
}
