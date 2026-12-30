import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { Button, Field, FluentProvider, Input, Spinner } from '@fluentui/react-components';
import { AnimatePresence, MotionConfig, motion, useReducedMotion } from 'motion/react';
import { IconAlertCircle, IconCheck, IconPower, IconRefresh, IconShieldCheck, IconX } from '@tabler/icons-react';
import { api } from './api';
import type { Action, ConfigPatch, Detail, Overview as OverviewData, Page, Project } from './types';
import { darkTheme, lightTheme } from './theme';
import { navigation, Shell } from './components/Shell';
import { Setup } from './components/Setup';

const Overview = lazy(() => import('./components/Overview').then(module => ({ default: module.Overview })));
const RcloneSetup = lazy(() => import('./components/RcloneSetup').then(module => ({ default: module.RcloneSetup })));
const LogsPage = lazy(() => import('./components/LogsPage').then(module => ({ default: module.LogsPage })));
const ProjectsPage = lazy(() => import('./components/Pages').then(module => ({ default: module.ProjectsPage })));
const SchedulePage = lazy(() => import('./components/Pages').then(module => ({ default: module.SchedulePage })));
const SettingsPage = lazy(() => import('./components/Pages').then(module => ({ default: module.SettingsPage })));
const SnapshotsPage = lazy(() => import('./components/SnapshotsPage').then(module => ({ default: module.SnapshotsPage })));
const ProjectEditor = lazy(() => import('./components/ProjectEditor').then(module => ({ default: module.ProjectEditor })));
const DetailPanel = lazy(() => import('./components/DetailPanel').then(module => ({ default: module.DetailPanel })));
const ActionDialog = lazy(() => import('./components/ActionDialog').then(module => ({ default: module.ActionDialog })));
const CommandPalette = lazy(() => import('./components/CommandPalette').then(module => ({ default: module.CommandPalette })));

function PageLoading() {
  return <div className="page-skeleton" role="status"><p className="visually-hidden">正在打开页面...</p><span /><span /><div><span /><span /></div></div>;
}

const currentPage = (): Page => navigation.find(n => n.id === window.location.hash.slice(1))?.id || 'setup';

export default function App() {
  const reducedMotion = useReducedMotion();
  const [page,setPage] = useState<Page>(currentPage), [data,setData] = useState<OverviewData | null>(null), [error,setError] = useState('');
  const [theme,setTheme] = useState<'dark'|'light'>(() => {
    try { const saved = localStorage.getItem('backup-console-theme-v1'); if (saved === 'dark' || saved === 'light') return saved; } catch { /* Storage is optional. */ }
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  });
  const [detail,setDetail] = useState<Detail | null>(null), [requested,setRequested] = useState<Action | null>(null);
  const [editor,setEditor] = useState<{ project?: Project } | null>(null), [palette,setPalette] = useState(false), [sidebarOpen,setSidebarOpen] = useState(false), [closed,setClosed] = useState(false);
  const [toast,setToast] = useState<{ text: string; success: boolean } | null>(null), [dirty,setDirty] = useState(false);
  const [needsLogin,setNeedsLogin] = useState(false), [token,setToken] = useState(''), [loginBusy,setLoginBusy] = useState(false);
  const dataRef = useRef(data), dirtyRef = useRef(dirty), savingRef = useRef(false);
  dataRef.current = data; dirtyRef.current = dirty;
  const refresh = useCallback(async () => {
    try { const session = await api.session(); if (session.required && !session.authenticated) { setNeedsLogin(true); setError(''); return; } const next = await api.overview(); setData(next); setError(''); }
    catch (e) { if ((e as Error & {status?: number}).status === 401) setNeedsLogin(true); setError((e as Error).message); }
  }, []);
  useEffect(() => { void refresh(); const timer = setInterval(() => { if (document.visibilityState === 'visible' && !dirtyRef.current) void refresh(); },15000); return () => clearInterval(timer); }, [refresh]);
  useLayoutEffect(() => { document.documentElement.dataset.theme = theme; try { localStorage.setItem('backup-console-theme-v1',theme); } catch { /* Storage is optional. */ } },[theme]);
  useLayoutEffect(() => { window.scrollTo({ top: 0, behavior: 'instant' }); }, [page]);
  useEffect(() => { if (!toast) return; const timer = setTimeout(() => setToast(null),7000); return () => clearTimeout(timer); },[toast]);
  useEffect(() => {
    const keyboard = (event: KeyboardEvent) => { if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') { event.preventDefault(); setPalette(p => !p); } };
    const hash = () => { const target = navigation.find(n=>n.id===window.location.hash.slice(1)); if (target) setPage(target.id); };
    const beforeUnload = (event: BeforeUnloadEvent) => { if (dirtyRef.current) { event.preventDefault(); event.returnValue = ''; } };
    window.addEventListener('keydown',keyboard); window.addEventListener('hashchange',hash); window.addEventListener('beforeunload',beforeUnload);
    return () => { window.removeEventListener('keydown',keyboard); window.removeEventListener('hashchange',hash); window.removeEventListener('beforeunload',beforeUnload); };
  }, []);
  const navigate = (next: Page) => {
    if (next !== page && dirtyRef.current && !window.confirm('配置还有未保存的修改。离开会丢弃这些修改，是否继续？')) return;
    setDirty(false); setPage(next); window.location.hash = next;
  };
  const toggleTheme = () => {
    if (reducedMotion || !document.startViewTransition) { setTheme(t => t === 'dark' ? 'light' : 'dark'); return; }
    const anchor = document.activeElement?.getBoundingClientRect();
    const x = anchor ? anchor.left + anchor.width / 2 : window.innerWidth - 52;
    const y = anchor ? anchor.top + anchor.height / 2 : 45;
    document.documentElement.style.setProperty('--theme-reveal-x', `${x}px`);
    document.documentElement.style.setProperty('--theme-reveal-y', `${y}px`);
    document.startViewTransition(() => flushSync(() => setTheme(t => t === 'dark' ? 'light' : 'dark')));
  };
  const save = async (patch: Omit<ConfigPatch,'revision'>): Promise<boolean> => {
    if (!dataRef.current || savingRef.current) return false;
    savingRef.current = true;
    try { const result = await api.save({ ...patch, revision: dataRef.current.revision },dataRef.current.csrf); setDirty(false); await refresh(); setToast({ text: result.message, success: true }); return true; }
    catch (e) { setToast({ text: (e as Error).message, success: false }); return false; }
    finally { savingRef.current = false; }
  };
  const editProject = (project?: Project) => {
    if (dirtyRef.current) { setToast({ text: '请先保存快速配置中的修改，再编辑项目。', success: false }); return; }
    setDirty(false); setDetail(null); setEditor({ project });
  };
  const execute = async (action: Action) => {
    if (!dataRef.current) throw new Error('尚未连接备份程序');
    const job = await api.action(action,dataRef.current.csrf);
    setRequested(null); setDetail({ kind: 'job', job }); void refresh();
  };
  const requestAction = (action: Action) => {
    setDetail(null);
    if (action.action === 'check' || action.action === 'remote-status' || action.action === 'rclone-install') void execute(action).catch(e => setToast({ text: (e as Error).message, success: false }));
    else setRequested(action);
  };
  const shutdown = async () => {
    if (!data || (dirty && !window.confirm('有未保存的修改。关闭会丢弃这些修改，是否继续？'))) return;
    try { await api.shutdown(data.csrf); setDirty(false); setClosed(true); }
    catch (e) { setToast({ text: (e as Error).message, success: false }); }
  };
  const running = data?.jobs.find(j => j.status === 'running');
  if (needsLogin) return <FluentProvider theme={theme === 'dark' ? darkTheme : lightTheme} className="console-theme"><div className="login-screen" role="main"><span className="brand-mark"><IconShieldCheck size={30}/></span><h1>你的备份，由你掌控。</h1><p>输入部署时设置的访问密码，进入配置界面。</p><form className="panel login-panel" onSubmit={async event=>{event.preventDefault();setLoginBusy(true);try{await api.login(token);setNeedsLogin(false);setToken('');await refresh()}catch(e){setError((e as Error).message)}finally{setLoginBusy(false)}}}><Field label="访问密码"><Input type="password" autoComplete="current-password" value={token} onChange={(_e,d)=>setToken(d.value)} required/></Field>{error&&<p className="form-error" role="alert">{error}</p>}<Button appearance="primary" className="primary-button" type="submit" disabled={loginBusy}>{loginBusy?'正在登录':'进入配置界面'}</Button></form></div></FluentProvider>;
  if (closed) return <FluentProvider theme={theme === 'dark' ? darkTheme : lightTheme} className="console-theme"><div className="closed-screen" role="main"><IconShieldCheck size={54} stroke={1.2} /><h1>配置界面已关闭。</h1><p>已保存的配置会继续生效。<br />你可以关闭此页面，回到终端使用备份程序。</p><code>./backup.sh run</code><span>再次打开：./backup.sh -web</span></div></FluentProvider>;
  return <FluentProvider theme={theme === 'dark' ? darkTheme : lightTheme} className="console-theme"><MotionConfig reducedMotion="user" transition={{ duration: .3, ease: [.16,1,.3,1] }}><Shell page={page} onNavigate={navigate} data={data} theme={theme} toggleTheme={toggleTheme} onSearch={() => setPalette(true)} sidebarOpen={sidebarOpen} setSidebarOpen={setSidebarOpen} onProjectSelect={project => { if (dirtyRef.current) { setToast({ text: '请先保存配置，再查看其他项目。', success: false }); return; } setDetail({ kind: 'project', project }); }}>
    {error && data && <div className="connection-warning" role="alert"><IconAlertCircle size={17} />{error}<Button appearance="subtle" onClick={() => void refresh()}>重试</Button></div>}
    {!data ? <div className="initial-state">{error ? <><IconAlertCircle size={40} stroke={1.3} /><h1>暂时无法读取配置</h1><p>{error}</p><Button appearance="primary" className="primary-button" onClick={() => void refresh()} icon={<IconRefresh size={17} />}>重新连接</Button></> : <><Spinner size="large" /><p>正在读取备份配置和日志...</p></>}</div> : <>
      <AnimatePresence mode="wait"><motion.div key={page} initial={reducedMotion ? false : { opacity: 0, x: 24 }} animate={{ opacity: 1, x: 0 }} exit={reducedMotion ? undefined : { opacity: 0, x: -18 }} transition={{ type: 'spring', stiffness: 155, damping: 23 }}><Suspense fallback={<PageLoading />}>
        {page === 'setup' && <Setup data={data} navigate={navigate} save={save} editProject={editProject} onDirty={setDirty} />}
        {page === 'rclone' && <RcloneSetup data={data} action={requestAction} save={save} />}
        {page === 'overview' && <Overview data={data} navigate={navigate} showDetail={setDetail} backup={dryRun => requestAction({ action: 'backup', dryRun })} />}
        {page === 'projects' && <ProjectsPage data={data} showDetail={setDetail} editProject={editProject} save={save} backup={projectId => requestAction({ action: 'backup', projectId })} />}
        {page === 'snapshots' && <SnapshotsPage data={data} showDetail={setDetail} action={requestAction} />}
        {page === 'schedule' && <SchedulePage data={data} action={requestAction} />}
        {page === 'logs' && <LogsPage initial={data.logs} />}
        {page === 'settings' && <SettingsPage data={data} theme={theme} toggleTheme={toggleTheme} action={requestAction} save={save} />}
      </Suspense></motion.div></AnimatePresence>
      <div className="session-bar"><Button appearance="subtle" icon={<IconPower size={15} />} onClick={() => void shutdown()}>关闭配置界面</Button></div>
      {running && !detail && <button className="running-job" onClick={() => setDetail({ kind: 'job', job: running })}><Spinner size="tiny" />任务执行中<IconRefresh size={15} /></button>}
    </>}
    </Shell>
    <Suspense fallback={null}>{data && editor && <ProjectEditor key={editor.project?.id || 'new'} project={editor.project} onClose={() => setEditor(null)} onSave={save} />}
    {data && detail && <DetailPanel key={detail.kind === 'job' ? detail.job.id : detail.kind === 'project' ? detail.project.id : detail.snapshot.id} detail={detail} data={data} close={() => setDetail(null)} action={requestAction} editProject={editProject} onJobComplete={refresh} />}
    {data && requested && <ActionDialog requested={requested} data={data} close={() => setRequested(null)} execute={execute} />}
    {data && palette && <CommandPalette data={data} close={() => setPalette(false)} navigate={navigate} showDetail={setDetail} />}</Suspense>
    <AnimatePresence>{toast && <motion.div className={`toast ${toast.success ? 'success' : 'error'}`} role="status" initial={{ opacity: 0, y: 24, scale: .95 }} animate={{ opacity: 1, y: 0, scale: 1 }} exit={{ opacity: 0, y: 12 }}><span>{toast.success ? <IconCheck size={19} /> : <IconAlertCircle size={19} />}</span><p>{toast.text}</p><button aria-label="关闭提示" onClick={() => setToast(null)}><IconX size={17} /></button></motion.div>}</AnimatePresence>
  </MotionConfig></FluentProvider>;
}
