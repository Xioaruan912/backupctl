import { useState } from 'react';
import { Button, Dialog, DialogBody, DialogContent, DialogSurface, DialogTitle, Field, Input, Select, Spinner, Switch, Textarea } from '@fluentui/react-components';
import { motion, useReducedMotion } from 'motion/react';
import { IconChevronDown, IconDeviceFloppy, IconFolder, IconTrash, IconX } from '@tabler/icons-react';
import type { ConfigPatch, Project } from '../types';
import { IconButton } from './common';
import './usability.css';

export function ProjectEditor({ project, onClose, onSave }: { project?: Project; onClose: () => void; onSave: (patch: Omit<ConfigPatch, 'revision'>) => Promise<boolean> }) {
  const [name, setName] = useState(project?.name || '');
  const [source, setSource] = useState(project?.source || '');
  const [type, setType] = useState(project?.type || 'dir');
  const [enabled, setEnabled] = useState(project?.enabled ?? true);
  const [heuristic, setHeuristic] = useState(project?.heuristic ?? true);
  const [excludes, setExcludes] = useState(project?.excludes.join('\n') || '');
  const [protects, setProtects] = useState(project?.protects.join('\n') || '');
  const [advanced, setAdvanced] = useState(false);
  const [saving, setSaving] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [error, setError] = useState('');
  const reduced = useReducedMotion();
  const persist = async (patch: Omit<ConfigPatch, 'revision'>) => {
    if (saving) return;
    setError(''); setSaving(true);
    try {
      const success = await onSave(patch);
      if (success) onClose();
      else setError(confirmDelete ? '未能删除配置，请查看提示后重试。' : '未能保存项目，请查看提示后重试。');
    } catch (e) { setError(e instanceof Error ? e.message : '操作失败，请稍后重试'); }
    finally { setSaving(false); }
  };
  const submit = () => {
    if (!name.trim() || !source.startsWith('/')) { setError('请填写项目名称和服务器上的完整路径'); return; }
    void persist({ project: { id: project?.id, name: name.trim(), source, type, enabled, heuristic,
      excludes: excludes.split('\n').map(s => s.trim()).filter(Boolean), protects: protects.split('\n').map(s => s.trim()).filter(Boolean) } });
  };
  return <Dialog open onOpenChange={(_event, data) => { if (!data.open && !saving) onClose(); }}>
    <DialogSurface className="editor-surface editor-fix-surface">
      <DialogBody className="editor-fix-body">
        <DialogTitle action={<IconButton label="关闭项目编辑" onClick={onClose} disabled={saving}><IconX size={19} /></IconButton>}><span className="dialog-title-icon"><IconFolder size={21} /></span>{confirmDelete ? '删除项目配置' : project ? '编辑备份项目' : '添加备份项目'}</DialogTitle>
        <DialogContent className="editor-fix-content">
          {confirmDelete && project ? <div className="editor-fix-confirm">
            <IconTrash size={32} /><h3>删除「{project.name}」的配置？</h3>
            <p>这个项目将从备份列表中移除，也不再加入自动备份。已有快照会保留，可以继续浏览。</p>
            <p>删除后无法直接恢复到原位置。如需恢复，请先重新添加对应项目配置。</p>
            <code>{project.source}</code>
          </div> : <><p className="dialog-description">告诉程序要备份什么，不必理解配置文件格式。</p>
            <fieldset className="editor-fields editor-fix-fields" disabled={saving}>
              <Field label="项目名称" required hint="起一个方便辨认的名字。"><Input value={name} onChange={(_e,d) => setName(d.value)} placeholder="例如 我的相册" maxLength={120} /></Field>
              <Field label="需要备份的位置" required hint="当前服务器上的完整路径。"><Input value={source} onChange={(_e,d) => setSource(d.value)} placeholder="例如 /root/photos" /></Field>
              <Field label="备份内容类型"><Select value={type} onChange={e => setType(e.target.value)}><option value="dir">整个文件夹</option><option value="file">单个文件</option></Select></Field>
              <div className="setting-switch-row"><div><strong>加入自动备份</strong><p>完整备份时会包含这个项目。</p></div><Switch checked={enabled} onChange={(_e,d) => setEnabled(d.checked)} aria-label="加入自动备份" /></div>
              <button type="button" className="advanced-toggle" onClick={() => setAdvanced(!advanced)} aria-expanded={advanced}><IconChevronDown size={16} style={{ transform: advanced ? 'rotate(180deg)' : '' }} />{advanced ? '收起高级设置' : '高级设置（可选）'}</button>
              {advanced && <motion.div className="advanced-fields" initial={reduced ? false : { opacity: 0, y: -6 }} animate={{ opacity: 1, y: 0 }}>
                <Field label="不用备份的内容" hint="每行一个相对路径，例如 cache、logs、*.tmp。"><Textarea value={excludes} onChange={(_e,d) => setExcludes(d.value)} rows={3} placeholder={'cache\nlogs'} /></Field>
                <Field label="始终保留的内容" hint="这些路径不会被智能排除，每行一个相对路径。"><Textarea value={protects} onChange={(_e,d) => setProtects(d.value)} rows={2} placeholder={'data\nconfig'} /></Field>
                <Switch label="允许程序分析可排除的缓存" checked={heuristic} onChange={(_e,d) => setHeuristic(d.checked)} /><p className="field-helper">现有的备份前后钩子会完整保留。</p>
              </motion.div>}
            </fieldset>
          </>}
          {error && <div className="form-error" role="alert">{error}</div>}
        </DialogContent>
        <div className="dialog-actions editor-fix-actions">
          {project && !confirmDelete && <Button appearance="subtle" className="editor-fix-delete" icon={<IconTrash size={17} />} disabled={saving} onClick={() => { setError(''); setConfirmDelete(true); }}>删除配置</Button>}
          <div className="editor-fix-action-pair">
            <Button appearance="outline" disabled={saving} onClick={() => { if (confirmDelete) { setConfirmDelete(false); setError(''); } else onClose(); }}>{confirmDelete ? '保留配置' : '取消'}</Button>
            {confirmDelete && project ? <Button appearance="outline" className="editor-fix-delete" disabled={saving} icon={saving ? <Spinner size="tiny" /> : <IconTrash size={16} />} onClick={() => void persist({ deleteProject: { id: project.id, confirmation: project.name } })}>{saving ? '正在删除' : '确认删除配置'}</Button> : <Button className="primary-button" appearance="primary" onClick={submit} disabled={saving} icon={saving ? <Spinner size="tiny" /> : <IconDeviceFloppy size={16} />}>{saving ? '正在保存' : '保存项目'}</Button>}
          </div>
        </div>
      </DialogBody>
    </DialogSurface>
  </Dialog>;
}
