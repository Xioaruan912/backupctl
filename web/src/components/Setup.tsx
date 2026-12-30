import { useEffect, useState } from 'react';
import { Button, Field, Input, Select, Spinner } from '@fluentui/react-components';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { IconArrowLeft, IconArrowRight, IconCheck, IconDeviceFloppy, IconPlus } from '@tabler/icons-react';
import type { ConfigPatch, Overview, Page, Project } from '../types';
import { ProjectIcon } from './common';
import './setup.css';
import './focus-layout.css';

const steps = ['备份内容', '保存位置', '保留时间'];
export function Setup({ data, navigate, save, editProject, onDirty }: { data: Overview; navigate: (page: Page) => void; save: (patch: Omit<ConfigPatch, 'revision'>) => Promise<boolean>; editProject: (project?: Project) => void; onDirty: (value: boolean) => void }) {
  const [step, setStep] = useState(0);
  const [backupDir, setBackupDir] = useState(data.settings.backupDir);
  const [remote, setRemote] = useState(data.settings.remotePath.split(':')[0]);
  const [remoteFolder, setRemoteFolder] = useState(data.settings.remotePath.split(':').slice(1).join(':'));
  const [localDays, setLocalDays] = useState(data.settings.localRetentionDays);
  const [remoteDays, setRemoteDays] = useState(data.settings.remoteRetentionDays);
  const [saving, setSaving] = useState(false), [error, setError] = useState('');
  const reduced = useReducedMotion();
  const selected = data.projects.filter(p => p.enabled);
  const inactive = data.projects.filter(p => !p.enabled);
  const remotePath = remote || remoteFolder ? `${remote}:${remoteFolder}` : '';
  const dirty = backupDir !== data.settings.backupDir || remotePath !== data.settings.remotePath || localDays !== data.settings.localRetentionDays || remoteDays !== data.settings.remoteRetentionDays;
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  useEffect(() => {
    setBackupDir(data.settings.backupDir); setRemote(data.settings.remotePath.split(':')[0]); setRemoteFolder(data.settings.remotePath.split(':').slice(1).join(':')); setLocalDays(data.settings.localRetentionDays); setRemoteDays(data.settings.remoteRetentionDays);
  }, [data.settings.backupDir, data.settings.remotePath, data.settings.localRetentionDays, data.settings.remoteRetentionDays]);
  const submit = async () => {
    setError('');
    if (!backupDir.startsWith('/') || !remote.trim()) { setStep(1); setError('请填写完整的本地路径和已连接的云盘名称。'); return; }
    setSaving(true);
    try { if (!await save({ global: { backupDir, remotePath, localRetentionDays: localDays, remoteRetentionDays: remoteDays } })) setError('保存未完成，请根据提示修改后重试。'); }
    finally { setSaving(false); }
  };
  return <div className="setup-focus">
    <header className="focus-heading"><h1>快速配置</h1><span className="setup-saved-state">{dirty ? '有未保存的修改' : '已读取现有配置'}</span></header>
    <nav className="setup-steps" aria-label="配置步骤">{steps.map((label,index) => <button key={label} aria-current={step === index ? 'step' : undefined} onClick={() => { setStep(index); setError(''); }}><span>{index + 1}</span>{label}{step === index && <motion.i layoutId="setup-step-marker" transition={{ type:'spring', stiffness:300, damping:30 }} />}</button>)}</nav>
    <section className="setup-stage"><AnimatePresence mode="wait" initial={false}><motion.div key={step} initial={reduced ? false : { opacity:0, x:18 }} animate={{ opacity:1, x:0 }} exit={reduced ? undefined : { opacity:0, x:-12 }} transition={{ duration:.2 }}>
      {step === 0 && <><div className="setup-stage-heading"><h2>备份哪些内容</h2><p>{selected.length ? `${selected.length} 个项目已加入自动备份，点击项目可编辑。` : '添加一个文件夹，开始备份。'}</p></div><div className="setup-project-list">{selected.map(project => <button key={project.id} onClick={() => editProject(project)}><ProjectIcon id={project.id} /><span><strong>{project.name}</strong><code>{project.source}</code></span><IconCheck size={20} /></button>)}</div><div className="setup-project-actions"><Button appearance="outline" icon={<IconPlus size={20} />} onClick={() => editProject()}>添加项目</Button><Button appearance="subtle" onClick={() => navigate('projects')}>管理全部项目<IconArrowRight size={18} /></Button></div>{inactive.length > 0 && <details className="setup-inactive"><summary>{inactive.length} 个未启用项目</summary>{inactive.map(project => <button key={project.id} onClick={() => editProject(project)}>{project.name}<span>编辑配置</span></button>)}</details>}</>}
      {step === 1 && <><div className="setup-stage-heading"><h2>保存到哪里</h2><p>设置本地文件夹与已连接的云盘。</p></div><div className="setup-field-stack"><Field label="本地备份文件夹" required><Input value={backupDir} onChange={(_e,d) => setBackupDir(d.value)} placeholder="例如 /root/backups" /></Field><div className="setup-cloud-fields"><Field label="云盘名称" required><Input value={remote} onChange={(_e,d) => setRemote(d.value)} placeholder="例如 myonedrive" /></Field><Field label="云端文件夹"><Input value={remoteFolder} onChange={(_e,d) => setRemoteFolder(d.value)} placeholder="例如 backup" /></Field></div></div><Button appearance="subtle" className="setup-cloud-link" onClick={() => navigate('rclone')}>管理云盘连接<IconArrowRight size={18} /></Button></>}
      {step === 2 && <><div className="setup-stage-heading"><h2>保留多长时间</h2><p>新备份成功后，自动清理超过保留期的旧快照。</p></div><div className="setup-retention-fields">{[{label:'本地保留',value:localDays,set:setLocalDays,min:data.settings.minLocalSnapshots},{label:'云端保留',value:remoteDays,set:setRemoteDays,min:data.settings.minRemoteSnapshots}].map(item => <Field key={item.label} label={item.label} hint={`至少保留 ${item.min} 份成功快照`}><Select value={String(item.value)} onChange={e => item.set(Number(e.target.value))}>{[...new Set([1,2,7,14,30,90,item.value])].sort((a,b) => a-b).map(day => <option key={day} value={day}>{day} 天</option>)}</Select></Field>)}</div><p className="setup-final-note">保存后，命令行和定时任务会使用这份配置。</p></>}
    </motion.div></AnimatePresence></section>
    {error && <p className="form-error" role="alert">{error}</p>}
    <footer className="setup-step-actions"><Button appearance="subtle" disabled={step === 0 || saving} icon={<IconArrowLeft size={18} />} onClick={() => setStep(step - 1)}>上一步</Button><div>{dirty && step !== 2 && <Button appearance="outline" disabled={saving} onClick={submit}>保存修改</Button>}{step < 2 ? <Button appearance="primary" className="primary-button" icon={<IconArrowRight size={18} />} onClick={() => setStep(step + 1)}>下一步</Button> : <Button appearance="primary" className="primary-button" icon={saving ? <Spinner size="tiny" /> : <IconDeviceFloppy size={19} />} disabled={saving || !dirty} onClick={submit}>{saving ? '正在保存' : dirty ? '保存配置' : '配置已保存'}</Button>}</div></footer>
  </div>;
}
