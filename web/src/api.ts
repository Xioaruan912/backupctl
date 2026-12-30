import type { Action, ArchiveListing, ConfigPatch, Job, Logs, Overview } from './types';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, { ...init, headers: { 'Content-Type': 'application/json', ...init?.headers } });
  const body = await response.json();
  if (!response.ok) throw Object.assign(new Error(body.error || '请求失败，请稍后重试'), { status: response.status });
  return body as T;
}
export const api = {
  session: () => request<{ required: boolean; authenticated: boolean }>('/api/session'),
  overview: () => request<Overview>('/api/overview'),
  snapshotFiles: (runId: string, projectId: string, path = '', signal?: AbortSignal) => request<ArchiveListing>(`/api/snapshots/${encodeURIComponent(runId)}/projects/${encodeURIComponent(projectId)}/files?path=${encodeURIComponent(path)}`, { signal }),
  logs: (file = '') => request<Logs>(`/api/logs${file ? `?file=${encodeURIComponent(file)}` : ''}`),
  job: (id: string) => request<Job>(`/api/jobs/${encodeURIComponent(id)}`),
  action: (action: Action, csrf: string) => request<Job>('/api/actions', { method: 'POST', headers: { 'x-csrf-token': csrf }, body: JSON.stringify(action) }),
  save: (patch: ConfigPatch, csrf: string) => request<{ revision: string; message: string }>('/api/config', { method: 'POST', headers: { 'x-csrf-token': csrf }, body: JSON.stringify(patch) }),
  shutdown: (csrf: string) => request<{ message: string }>('/api/shutdown', { method: 'POST', headers: { 'x-csrf-token': csrf }, body: '{}' }),
  login: (token: string) => request<{ authenticated: boolean }>('/api/login', { method: 'POST', body: JSON.stringify({ token }) }),
  rcloneStatus: () => request<RcloneStatus>('/api/rclone/status'),
  rcloneStart: (name: string, csrf: string) => request<RcloneQuestion>('/api/rclone/config/start', { method: 'POST', headers: { 'x-csrf-token': csrf }, body: JSON.stringify({ name }) }),
  rcloneContinue: (sessionId: string, result: string, authorizationId: string, csrf: string) => request<RcloneQuestion>('/api/rclone/config/continue', { method: 'POST', headers: { 'x-csrf-token': csrf }, body: JSON.stringify({ sessionId, result, authorizationId }) }),
  authorize: (csrf: string) => request<Authorization>('/api/rclone/authorize', { method: 'POST', headers: { 'x-csrf-token': csrf }, body: '{}' }),
  authorization: (id: string) => request<Authorization>(`/api/rclone/authorize/${encodeURIComponent(id)}`),
  verify: (remote: string, upload: boolean, csrf: string) => request<Verification>('/api/rclone/verify', { method: 'POST', headers: { 'x-csrf-token': csrf }, body: JSON.stringify({ remote, upload }) }),
};
export interface RcloneStatus { installed: boolean; version: string; remotes: string[]; configPath: string; headless: boolean }
export interface RcloneQuestion { sessionId: string; remote: string; state: string; name: string; help: string; default: string | boolean | number; examples: { Value: string; Help: string }[]; required: boolean; password: boolean; error: string; complete: boolean }
export interface Authorization { id: string; url: string; ready: boolean; error?: string }
export interface Verification { connected: boolean; capacity: { total?: number; used?: number; free?: number }; uploadVerified: boolean; checkedAt: string; cleanupWarning?: string }
export function bytes(value: number, digits = 1) {
  if (!value) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  const i = Math.min(4, Math.floor(Math.log(value) / Math.log(1024)));
  return `${(value / 1024 ** i).toFixed(i ? digits : 0)} ${units[i]}`;
}
export function dateTime(value: string, compact = false) {
  if (!value || Number.isNaN(Date.parse(value))) return '暂无记录';
  return new Intl.DateTimeFormat('zh-CN', { timeZone: 'Asia/Shanghai', month: '2-digit', day: '2-digit', ...(compact ? {} : { hour: '2-digit', minute: '2-digit', hour12: false }) }).format(new Date(value));
}
export function clockTime(value: string) {
  if (!value || Number.isNaN(Date.parse(value))) return '';
  return new Intl.DateTimeFormat('zh-CN', { timeZone: 'Asia/Shanghai', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false }).format(new Date(value));
}
export function relativeTime(value: string) {
  if (!value || Number.isNaN(Date.parse(value))) return '暂无记录';
  const minutes = Math.max(0, Math.floor((Date.now() - Date.parse(value)) / 60000));
  return minutes < 1 ? '刚刚' : minutes < 60 ? `${minutes} 分钟前` : minutes < 1440 ? `${Math.floor(minutes / 60)} 小时前` : `${Math.floor(minutes / 1440)} 天前`;
}
export const statusLabels: Record<string, string> = { SUCCESS: '备份成功', SUCCESS_WITH_WARNINGS: '备份完成，有清理提示', UPLOAD_ERROR: '云端上传未完成', VERIFY_ERROR: '云端校验未通过', CAPACITY_ERROR: '云盘空间不足', INTERRUPTED: '任务已中断', PARTIAL: '部分完成', PROJECT_ONLY: '单项目完成', FAILED: '备份失败', UNKNOWN: '暂无记录', ok: '备份成功', failed: '备份失败', skipped: '已跳过' };
