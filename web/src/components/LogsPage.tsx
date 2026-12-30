import { useEffect, useState } from 'react';
import { Button, Input, Select } from '@fluentui/react-components';
import { IconDownload, IconPlayerPause, IconPlayerPlay, IconSearch, IconTerminal2 } from '@tabler/icons-react';
import type { Logs } from '../types';
import { api, dateTime } from '../api';
import { EmptyState } from './common';
import { GroupedTimeline } from './GroupedTimeline';
import './task-feedback.css';
import './focus-layout.css';

function logLabel(file:string) {
 const m=/backup-(\d{4})(\d{2})(\d{2})-(\d{2})(\d{2})(\d{2})\.log/.exec(file);
 return m?`${dateTime(`${m[1]}-${m[2]}-${m[3]}T${m[4]}:${m[5]}:${m[6]}Z`)} 的备份`:file;
}
export function LogsPage({initial}: {initial:Logs}) {
 const [logs,setLogs]=useState(initial),[file,setFile]=useState(''),[query,setQuery]=useState(''),[level,setLevel]=useState('all'),[paused,setPaused]=useState(false),[error,setError]=useState('');
 useEffect(()=>{
  let cancelled=false;
  const load=async()=>{try{const next=await api.logs(file);if(!cancelled){setLogs(next);setError('')}}catch(e){if(!cancelled)setError((e as Error).message)}};
  void load();const timer=setInterval(()=>{if(!paused&&document.visibilityState==='visible')void load()},4000);
  return ()=>{cancelled=true;clearInterval(timer)};
 },[file,paused]);
 const meaningful=logs.entries.filter(e=>e.kind!=='detail');
 const steps=meaningful.filter(e=>(level==='all'||e.level===level)&&`${e.summary} ${e.detail} ${e.projectName} ${e.message}`.toLowerCase().includes(query.toLowerCase()));
 const final=[...meaningful].reverse().find(e=>e.kind==='result');
 const issues=meaningful.filter(e=>e.level==='ERROR'||e.level==='WARN').length;
 const raw=logs.raw||logs.entries.map(e=>e.raw||`${e.time} ${e.level} [${e.project}] ${e.message}`).join('\n');
 const download=()=>{const blob=new Blob([raw],{type:'text/plain;charset=utf-8'}),url=URL.createObjectURL(blob),link=document.createElement('a');link.href=url;link.download=logs.file||'backup.log';link.click();setTimeout(()=>URL.revokeObjectURL(url),1000)};
 return <div className="logs-focus"><header className="focus-heading"><h1>运行日志</h1><details className="log-more"><summary>更多操作</summary><div><Button appearance="subtle" icon={<IconDownload size={19}/>} disabled={!logs.entries.length} onClick={download}>导出原始日志</Button><Button appearance="subtle" icon={paused?<IconPlayerPlay size={19}/>:<IconPlayerPause size={19}/>} onClick={()=>setPaused(!paused)}>{paused?'继续更新':'暂停更新'}</Button></div></details></header>
  <Select className="focus-log-select" aria-label="选择备份记录" value={file||logs.file} onChange={e=>setFile(e.target.value)}>{logs.files.length?logs.files.map(name=><option key={name} value={name}>{logLabel(name)}</option>):<option>暂无备份记录</option>}</Select>
  {meaningful.length>0&&<section className={`focus-log-result ${issues?'has-issues':''}`} aria-label="本次结果"><h2>{final?.summary||'尚未记录最终结果'}</h2><p>{issues?`${issues} 项需要留意，已展开对应过程。`:'点击项目查看执行过程。'}{paused?' 更新已暂停。':''}</p></section>}
  <details className="log-filter-options"><summary>搜索与筛选{query||level!=='all'?' · 筛选中':''}</summary><div className="tf-log-filters"><Input aria-label="搜索备份步骤" contentBefore={<IconSearch size={20}/>} value={query} onChange={(_e,d)=>setQuery(d.value)} placeholder="搜索项目或步骤"/><Select aria-label="筛选执行结果" value={level} onChange={e=>setLevel(e.target.value)}><option value="all">全部步骤</option><option value="ERROR">错误</option><option value="WARN">提示</option><option value="OK">已完成</option></Select></div></details>
  {error&&<p className="form-error" role="alert">{error}</p>}
  {steps.length?<GroupedTimeline events={steps} expand={Boolean(query)||level!=='all'}/>:<EmptyState title={logs.entries.length?'没有匹配的步骤':'还没有备份记录'} description={logs.entries.length?'试试其他关键词或筛选项。':'第一次执行备份后，这里会显示结果。'}/>}
  {logs.entries.length>0&&<details className="tf-raw"><summary><IconTerminal2 size={20}/>全部原始记录</summary><pre>{raw}</pre></details>}
 </div>;
}
