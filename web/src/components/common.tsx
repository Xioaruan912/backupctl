import { Button, Tooltip } from '@fluentui/react-components';
import { IconChevronRight, IconCircleCheck, IconAlertCircle, IconClock, IconDatabase, IconFolder, IconPlayerPlay, IconShieldLock, IconVideo } from '@tabler/icons-react';
import type { ReactNode } from 'react';
import type { Project } from '../types';

export function IconButton({ label, children, onClick, disabled = false }: { label: string; children: ReactNode; onClick?: () => void; disabled?: boolean }) {
  return <Tooltip content={label} relationship="label"><Button className="icon-button" appearance="subtle" aria-label={label} onClick={onClick} disabled={disabled}>{children}</Button></Tooltip>;
}
export function ProjectIcon({ id, large = false }: { id: string; large?: boolean }) {
  const Icon = id.includes('vault') ? IconShieldLock : id.includes('player') ? IconPlayerPlay : id.includes('telegram') ? IconVideo : id.includes('ppee') ? IconDatabase : IconFolder;
  return <span className={`project-icon ${large ? 'large' : ''}`}><Icon size={large ? 26 : 18} stroke={1.6} /></span>;
}
export function StateBadge({ success, label, neutral = false }: { success: boolean; label: string; neutral?: boolean }) {
  const Icon = neutral ? IconClock : success ? IconCircleCheck : IconAlertCircle;
  return <span className={`state-badge ${neutral ? 'neutral' : success ? 'success' : 'warning'}`}><Icon size={17} stroke={1.8} />{label}</span>;
}
export function ProjectName({ project }: { project: Project }) {
  return <div className="project-name"><ProjectIcon id={project.id} /><div><strong>{project.name}</strong><span title={project.source}>{project.source}</span></div></div>;
}
export function EmptyState({ title, description, children }: { title: string; description: string; children?: ReactNode }) {
  return <div className="empty-state"><IconDatabase size={32} stroke={1.2} /><h3>{title}</h3><p>{description}</p>{children}</div>;
}
export function SectionHeader({ title, subtitle, action, onAction }: { title: string; subtitle?: string; action?: string; onAction?: () => void }) {
  return <div className="section-header"><div><h2>{title}</h2>{subtitle && <p>{subtitle}</p>}</div>{action && <Button appearance="subtle" className="text-button" onClick={onAction}>{action}<IconChevronRight size={18} /></Button>}</div>;
}
