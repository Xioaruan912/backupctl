import { motion } from 'motion/react';
import { Button } from '@fluentui/react-components';
import { IconActivity, IconAdjustmentsHorizontal, IconArchive, IconChevronRight, IconClock, IconCloud, IconCommand, IconLayoutDashboard, IconMenu2, IconMoon, IconSearch, IconServer, IconSettings, IconShieldCheck, IconSun, IconTerminal2, IconX } from '@tabler/icons-react';
import { bytes } from '../api';
import type { Overview, Page, Project } from '../types';
import type { ReactNode } from 'react';
import { IconButton } from './common';
import { BackupTree } from './BackupTree';

export const navigation = [
  { id: 'setup' as Page, title: '快速配置', icon: IconAdjustmentsHorizontal },
  { id: 'rclone' as Page, title: '云盘连接', icon: IconCloud },
  { id: 'projects' as Page, title: '备份项目', icon: IconArchive },
  { id: 'logs' as Page, title: '运行日志', icon: IconTerminal2 },
  { id: 'overview' as Page, title: '备份状态', icon: IconLayoutDashboard },
  { id: 'snapshots' as Page, title: '快照仓库', icon: IconActivity },
  { id: 'schedule' as Page, title: '定时计划', icon: IconClock },
  { id: 'settings' as Page, title: '系统设置', icon: IconSettings },
];

export function Shell({ children, page, onNavigate, data, theme, toggleTheme, onSearch, sidebarOpen, setSidebarOpen, onProjectSelect }: {
  children: ReactNode; page: Page; onNavigate: (page: Page) => void; data: Overview | null;
  theme: 'dark' | 'light'; toggleTheme: () => void; onSearch: () => void;
  sidebarOpen: boolean; setSidebarOpen: (open: boolean) => void;
  onProjectSelect?: (project: Project) => void;
}) {
  const disk = data?.disk;
  const diskPercent = disk && disk.totalBytes > 0 ? Math.max(0, Math.min(100, Math.round(disk.usedBytes / disk.totalBytes * 100))) : null;
  return <div className="app-shell">
    <a className="skip-link" href="#main-content">跳到主要内容</a>
    {sidebarOpen && <button className="sidebar-backdrop" aria-label="关闭导航" onClick={() => setSidebarOpen(false)} />}
    <aside className={`sidebar ${sidebarOpen ? 'open' : ''}`}>
      <a className="brand" href="#setup" onClick={event => { event.preventDefault(); onNavigate('setup'); }}><span className="brand-mark"><IconShieldCheck size={24} stroke={1.7} /></span><span>backup<span className="brand-dot">.</span><small>MANAGER</small></span></a>
      <IconButton label="关闭导航" onClick={() => setSidebarOpen(false)}><IconX className="mobile-close" size={20} /></IconButton>
      <div className="workspace-selector" title={data?.host}><span className="workspace-icon"><IconServer size={20} stroke={1.6} /></span><div><strong>我的服务器</strong><small>{data ? '已连接' : '正在连接'}</small></div><span className={`connection-dot ${data ? 'online' : ''}`} /></div>
      <nav aria-label="主导航">{navigation.map(item => <button key={item.id} aria-current={page === item.id ? 'page' : undefined} onClick={() => { onNavigate(item.id); setSidebarOpen(false); }} className={`nav-item ${page === item.id ? 'active' : ''}`}>
        {page === item.id && <motion.span layoutId="active-navigation" className="nav-highlight" transition={{ type: 'spring', stiffness: 360, damping: 28 }} />}
        <item.icon size={21} stroke={1.65} /><span>{item.title}</span>{item.id === 'projects' && data && <small>{data.projects.length}</small>}
      </button>)}</nav>
      {data && <BackupTree projects={data.projects} onProjectSelect={project => { onProjectSelect?.(project); setSidebarOpen(false); }} />}
      <div className="sidebar-bottom">
        <div className="disk-summary"><div><IconServer size={18} stroke={1.5} /><span>本地磁盘</span><strong>{diskPercent !== null ? `${diskPercent}%` : '未知'}</strong></div><div className="storage-track" role="meter" aria-label="本地磁盘已用空间" aria-valuemin={0} aria-valuemax={100} aria-valuenow={diskPercent ?? undefined}><div style={{ transform: `scaleX(${(diskPercent ?? 0) / 100})` }} /></div><p>{disk && diskPercent !== null ? `${bytes(disk.freeBytes)} 可用，共 ${bytes(disk.totalBytes)}` : '暂无磁盘信息'}</p></div>
      </div>
    </aside>
    <div className="workspace-main">
      <header className="topbar"><div className="breadcrumb"><span className="mobile-menu"><IconButton label="打开导航" onClick={() => setSidebarOpen(true)}><IconMenu2 size={21} /></IconButton></span><span className="breadcrumb-home">工作空间</span><IconChevronRight size={13} /><strong>{navigation.find(n => n.id === page)?.title}</strong></div>
        <div className="topbar-actions"><Button appearance="subtle" className="search-trigger" aria-label="搜索项目或快照" onClick={onSearch}><IconSearch size={20} stroke={1.6} /><span>搜索项目或快照</span><kbd><IconCommand size={14} /> K</kbd></Button><div className="topbar-divider" /><IconButton label={theme === 'dark' ? '切换浅色主题' : '切换深色主题'} onClick={toggleTheme}>{theme === 'dark' ? <IconSun size={21} stroke={1.5} /> : <IconMoon size={21} stroke={1.5} />}</IconButton><span className="avatar" title="本地管理员">本</span></div>
      </header>
      <main id="main-content" className="main-content">{children}</main>
      <footer className="main-footer"><span>Backup Manager {data?.version || ''}</span><span>时间显示为 Asia/Shanghai</span></footer>
    </div>
  </div>;
}
