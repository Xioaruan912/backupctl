import { Spinner } from '@fluentui/react-components';
import { IconAlertCircle, IconCheck, IconClock, IconTerminal2 } from '@tabler/icons-react';
import type { Job } from '../types';
import { dateTime } from '../api';
import { GroupedTimeline } from './GroupedTimeline';

export function JobProgress({job}: {job:Job}) {
 const events=job.events||[];
 const steps=events.filter(e=>e.kind!=='detail');
 const warnings=steps.filter(e=>e.level==='WARN'||e.level==='ERROR');
 const seconds=job.endedAt?Math.max(0,Math.round((Date.parse(job.endedAt)-Date.parse(job.startedAt))/1000)):null;
 const title=job.title||'管理任务';
 return <div className="tf-job">
  <div className={`tf-job-result ${job.status}`}><span className="tf-job-symbol">{job.status==='running'?<Spinner size="medium"/>:job.status==='success'?<IconCheck size={29}/>:<IconAlertCircle size={29}/>}</span><div><h2>{title}</h2><p>{job.status==='running'?job.currentStep||'正在启动':job.summary||'请查看执行步骤'}</p></div></div>
  <div className="tf-job-facts"><span><IconClock size={19}/>{dateTime(job.startedAt)}</span>{seconds!==null&&<span>用时 {seconds} 秒</span>}<span>{steps.length} 项步骤记录</span>{warnings.length>0&&<span className="tf-warning">{warnings.length} 项需要留意</span>}</div>
  {job.status==='running'&&<div className="tf-running-note">任务会继续运行，下面的步骤实时更新。可以关闭详情稍后查看。</div>}
  {steps.length?<GroupedTimeline events={events} runningProject={job.status === 'running' ? steps.at(-1)?.project : undefined}/>:<div className="tf-awaiting">{job.status==='running'?'正在等待第一项步骤结果…':job.status==='success'?'操作已经完成，未产生逐步记录。':'没有可整理的步骤，请展开原始记录查看原因。'}</div>}
  <details className="tf-raw"><summary><IconTerminal2 size={20}/>原始输出与命令（排查问题时使用）</summary><code>backupctl {job.args.join(' ')}</code><pre>{job.output||'未记录原始输出'}</pre></details>
 </div>;
}
