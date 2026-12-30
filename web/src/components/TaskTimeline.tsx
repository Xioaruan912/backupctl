import { IconAlertCircle, IconCheck, IconChevronDown, IconClock, IconCircle } from '@tabler/icons-react';
import type { TaskEvent } from '../types';
import { clockTime } from '../api';
import './task-feedback.css';

export const phaseNames: Record<string,string> = { prepare:'准备项目',analyze:'分析内容',archive:'打包文件',verify:'核对文件',upload:'同步云端',cleanup:'清理旧备份',restore:'恢复文件',check:'检查环境',schedule:'定时计划',config:'保存配置',result:'任务结果',detail:'补充记录' };
export function TaskTimeline({events,compact=false}: {events:TaskEvent[];compact?:boolean}) {
 const steps=events.filter(e=>e.kind!=='detail');
 return <ol className={`tf-timeline ${compact?'tf-compact':''}`}>
  {steps.map((event,index)=><li key={`${event.time}-${event.project}-${index}`} className={`tf-event tf-${event.level.toLowerCase()}`}>
   <span className="tf-event-symbol">{event.level==='ERROR'?<IconAlertCircle size={22}/>:event.level==='WARN'?<IconClock size={21}/>:event.level==='OK'?<IconCheck size={22}/>:<IconCircle size={15}/>}</span>
   <div className="tf-event-content"><div className="tf-event-meta"><span>{event.projectName || '本次任务'} · {phaseNames[event.phase]||'执行步骤'}</span>{event.time&&<time>{clockTime(event.time)}</time>}</div><h3>{event.summary || '程序记录了一项操作'}</h3>{event.detail && event.detail!==event.message && <p>{event.detail}</p>}<details className="tf-event-details"><summary>查看这一步的原始记录<IconChevronDown size={16}/></summary><pre>{event.raw||event.message}</pre></details></div>
  </li>)}
 </ol>;
}
