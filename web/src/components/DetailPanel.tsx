import { useEffect, useState } from 'react';
import { Button, Dialog, DialogBody, DialogContent, DialogSurface, DialogTitle } from '@fluentui/react-components';
import { motion, useReducedMotion } from 'motion/react';
import { IconEdit, IconPlayerPlay, IconX } from '@tabler/icons-react';
import type { Action, Detail, Job, Overview, Project } from '../types';
import { api, bytes, dateTime } from '../api';
import { IconButton, StateBadge } from './common';
import { SnapshotExplorer } from './SnapshotExplorer';
import { JobProgress } from './JobProgress';
import './task-feedback.css';
import './focus-layout.css';

export function DetailPanel({ detail, data, close, action, editProject, onJobComplete }: { detail: Detail; data: Overview; close: () => void; action: (action: Action) => void; editProject: (project: Project) => void; onJobComplete: () => void }) {
 const reduced=useReducedMotion();
 const [job,setJob]=useState<Job|null>(detail.kind==='job'?detail.job:null),[error,setError]=useState('');
 useEffect(()=>{
  if(detail.kind!=='job'||detail.job.status!=='running')return;
  let cancelled=false,notified=false;
  const timer=setInterval(async()=>{try{const next=await api.job(detail.job.id);if(cancelled)return;setJob(next);setError('');if(next.status!=='running'&&!notified){notified=true;clearInterval(timer);onJobComplete()}}catch(e){if(!cancelled)setError((e as Error).message)}},1200);
  return()=>{cancelled=true;clearInterval(timer)};
 },[detail,onJobComplete]);
 const title=detail.kind==='project'?detail.project.name:detail.kind==='snapshot'?'浏览快照内容':'任务执行过程';
 const surface=detail.kind==='snapshot'?'snapshot-detail-surface':detail.kind==='job'?'job-detail-surface':'project-detail-surface';
 return <Dialog open onOpenChange={(_e,d)=>{if(!d.open)close()}}><DialogSurface className={`detail-surface ${surface}`}><motion.div className="detail-panel-content" initial={reduced?false:{y:18,opacity:0}} animate={{y:0,opacity:1}} transition={{type:'spring',stiffness:260,damping:28}}><DialogBody><DialogTitle action={<IconButton label="关闭详情" onClick={close}><IconX size={22}/></IconButton>}>{title}</DialogTitle><DialogContent>
  {detail.kind==='project'&&<div className="project-detail-focus"><StateBadge success={detail.project.enabled} neutral={!detail.project.enabled} label={detail.project.enabled?'已加入自动备份':'自动备份已停用'}/><dl className="project-focus-facts"><div><dt>备份来源</dt><dd><code>{detail.project.source}</code></dd></div><div><dt>最近备份</dt><dd>{detail.project.latest?`${dateTime(detail.project.latest.time)} · ${bytes(detail.project.latest.sizeBytes)}`:'尚无备份记录'}</dd></div></dl><div className="project-focus-actions"><Button appearance="primary" className="primary-button" icon={<IconPlayerPlay size={18}/>} onClick={()=>action({action:'backup',projectId:detail.project.id})}>备份这个项目</Button><Button appearance="outline" className="secondary-button" icon={<IconEdit size={18}/>} onClick={()=>editProject(detail.project)}>编辑或删除配置</Button></div><details className="project-focus-rules"><summary>内容类型与排除规则</summary><p>{detail.project.type==='file'?'备份单个文件':'备份整个文件夹'}</p><h3>跳过的内容</h3><div className="rule-list">{detail.project.excludes.length?detail.project.excludes.map((r,i)=><code key={i}>{r}</code>):<p>未设置排除规则</p>}</div><h3>始终保留的内容</h3><div className="rule-list">{detail.project.protects.length?detail.project.protects.map((r,i)=><code key={i}>{r}</code>):<p>使用默认保护规则</p>}</div></details></div>}
  {detail.kind==='snapshot'&&<SnapshotExplorer snapshots={[detail.snapshot]} projects={data.projects} initialRunId={detail.snapshot.id} action={action}/>}
  {detail.kind==='job'&&job&&<JobProgress job={job}/>}
  {error&&<p className="form-error" role="alert">{error}</p>}
 </DialogContent></DialogBody></motion.div></DialogSurface></Dialog>;
}
