export interface Archive {
  id: string; name: string; status: string; sizeBytes: number; archive: string; sha256: string; error: string;
  source?: string;
}
export interface ArchiveFile {
  name: string; path: string; type: 'directory' | 'file' | 'symlink'; sizeBytes: number; modifiedAt?: string; linkTarget?: string;
}
export interface ArchiveListing {
  runId: string; projectId: string; path: string; entries: ArchiveFile[]; totalFiles: number; totalBytes: number; truncated: boolean;
  message?: string;
}
export interface Project {
  id: string; name: string; source: string; type: string; enabled: boolean; heuristic: boolean;
  excludes: string[]; protects: string[];
  latest: (Archive & { runId: string; time: string }) | null;
}
export interface Snapshot {
  id: string; date: string; start: string; end: string; status: string; mode: string;
  durationSeconds: number; sizeBytes: number; projects: Archive[]; hasChecksum: boolean;
}
export interface TaskEvent { time: string; level: string; project: string; projectName: string; message: string; summary: string; detail: string; phase: string; kind: string; raw: string }
export interface LogEntry extends TaskEvent { id: string }
export interface Logs { files: string[]; file: string; entries: LogEntry[]; raw?: string }
export interface Job {
  id: string; action: string; status: 'running' | 'success' | 'failed';
  startedAt: string; endedAt: string; exitCode: number | null; output: string; args: string[];
  events: TaskEvent[]; title: string; currentStep: string; summary: string;
}
export interface Overview {
  host: string; version: string; generatedAt: string; csrf: string; revision: string;
  projects: Project[]; snapshots: Snapshot[]; logs: Logs; jobs: Job[];
  schedule: { time: string; timezone: string; enabled: boolean | null; state: string; nextRun: string; configured: boolean; backend?: string };
  lastRun: { id: string; start: string; end: string; status: string; durationSeconds: number; warnings: number; sizeBytes: number; successProjects: string[]; failedProjects: string[] };
  lastSuccess: { id: string; time: string };
  stats: { totalBytes: number; snapshotCount: number; enabledProjects: number; successfulSnapshots: number };
  settings: { backupDir: string; remotePath: string; localRetentionDays: number; remoteRetentionDays: number; minLocalSnapshots: number; minRemoteSnapshots: number; heuristicMode: string; retryCount: number; reservedSpaceGb: number };
  disk: { totalBytes: number; freeBytes: number; usedBytes: number } | null;
  remote: { path: string; lastUploadedBytes: number; lastRecordedFreeBytes: number; recordedAt: string; lastSyncSucceeded: boolean; capacityLabel: string };
  lockActive: boolean;
}
export type Page = 'setup' | 'rclone' | 'overview' | 'projects' | 'snapshots' | 'schedule' | 'logs' | 'settings';
export type Action = { action: 'backup' | 'check' | 'remote-status' | 'rclone-install' | 'project-toggle' | 'schedule' | 'restore'; projectId?: string; runId?: string; dryRun?: boolean; enabled?: boolean; time?: string; confirmation?: string };
export type Detail = { kind: 'project'; project: Project } | { kind: 'snapshot'; snapshot: Snapshot } | { kind: 'job'; job: Job };
export interface ConfigPatch { revision: string; deleteProject?: { id: string; confirmation: string }; global?: { backupDir?: string; remotePath?: string; localRetentionDays?: number; remoteRetentionDays?: number; heuristicMode?: string; retryCount?: number }; project?: { id?: string; name?: string; source?: string; type?: string; enabled?: boolean; heuristic?: boolean; excludes?: string[]; protects?: string[] } }
