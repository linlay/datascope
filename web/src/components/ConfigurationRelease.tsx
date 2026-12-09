import { useState } from 'react';
import { Alert, Button, Checkbox, Modal, Space, Table, Tabs, Typography, message } from 'antd';
import { platformRequest, type Database } from '../api';
import { useI18n } from '../ui/preferences';
import { FilePicker } from './FilePicker';

const scopes = { query: '表、字段及查询权限', actions: 'Actions 与公共库', views: '视图配置', knowledge: '知识条目' };
const statuses = { added: '新增', modified: '修改', unchanged: '无变化', target_only: '仅目标环境存在' };
const kinds: Record<string, string> = { action: 'Action', library: '公共函数', view: '视图', knowledge: '知识条目', field: '字段配置', relationship: '表关系', policy: '表查询权限', scheme: '权限方案', default_view: '默认查询视图' };
type ConfigPackage = { source: string; revision: number; version: number };
type Change = { kind: string; id: string; status: keyof typeof statuses; before?: unknown; after?: unknown };
type Preview = { changes: Change[]; issues: string[]; confirmation: string; applied: boolean };

function releaseCall<T>(action: string, args: Record<string, unknown>) {
 return platformRequest<T>('/api/management/release', { method: 'POST', body: JSON.stringify({ action, arguments: args }) });
}

export function ConfigurationRelease({ db, onSaved }: { db: Database; onSaved: () => void }) {
 const t = useI18n();
 const [open, setOpen] = useState(false);
 const [busy, setBusy] = useState(false);
 const [selected, setSelected] = useState<string[]>(Object.keys(scopes));
 const [pkg, setPackage] = useState<ConfigPackage>();
 const [preview, setPreview] = useState<Preview>();
 const [error, setError] = useState('');
 const [fileName, setFileName] = useState('');
 const changed = preview?.changes.some(c => c.status === 'modified' || c.status === 'added');
 const close = () => { if (!busy) { setOpen(false); setPreview(undefined); setPackage(undefined); setFileName(''); setError(''); } };
 const run = async (fn: () => Promise<void>) => {
  setBusy(true); setError('');
  try { await fn(); } catch (e) { setError((e as Error).message); } finally { setBusy(false); }
 };
 const download = () => run(async () => {
  const data = await releaseCall<ConfigPackage>('export_release', { database_id: db.id, release_scope: Object.fromEntries(selected.map(k => [k, true])) });
  const url = URL.createObjectURL(new Blob([JSON.stringify(data)], { type: 'application/json' }));
  const a = document.createElement('a'); a.href = url; a.download = db.id + '-r' + data.revision + '.datascope.json'; a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
 });
 const inspect = async (data: ConfigPackage) => {
  setPreview(await releaseCall<Preview>('preview_release', { database_id: db.id, release_package: data }));
 };
 const loadFile = (file: File) => run(async () => {
  setPreview(undefined); setPackage(undefined); setFileName(file.name);
  if (file.size > 16 * 1024 * 1024) throw Error(t('配置包超过 16 MiB'));
  const contents = await file.text();
  let data: ConfigPackage;
  try { data = JSON.parse(contents); } catch { throw Error(t('文件不是有效的 JSON 配置包')); }
  if (data?.version !== 1 || typeof data.source !== 'string' || !Number.isSafeInteger(data.revision)) throw Error(t('配置包格式或版本无效'));
  setPackage(data); await inspect(data);
 });
 const publish = () => run(async () => {
  if (!pkg || !preview || preview.issues.length || !changed) return;
  const confirmation = preview.confirmation;
  setPreview(undefined);
  await releaseCall('publish_release', { database_id: db.id, release_package: pkg, confirmation });
  message.success(t('配置已发布')); onSaved(); setOpen(false); setPackage(undefined); setFileName('');
 });
 const showValue = (value: unknown) => <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', maxHeight: 320, overflow: 'auto' }}>{typeof value === 'string' ? value : JSON.stringify(value, null, 2)}</pre>;
 const details = (r: Change) => {
  if (r.status === 'modified' && r.before && r.after && typeof r.before === 'object' && typeof r.after === 'object') {
   const a = r.before as Record<string, unknown>, b = r.after as Record<string, unknown>;
   return Array.from(new Set([...Object.keys(a), ...Object.keys(b)])).filter(k => JSON.stringify(a[k]) !== JSON.stringify(b[k])).map(k =>
    <div key={k}><strong>{k}</strong><div>{t('发布前')}{showValue(a[k])}</div><div>{t('发布后')}{showValue(b[k])}</div></div>);
  }
  return <>{r.before !== undefined && <><strong>{t('发布前')}</strong>{showValue(r.before)}</>}<strong>{t('发布后')}</strong>{showValue(r.after)}</>;
 };
 return <>
  <Button onClick={() => setOpen(true)}>{t('配置发布')}</Button>
  <Modal title={t('配置发布') + ' · ' + db.name} open={open} onCancel={close} closable={!busy} maskClosable={!busy} footer={null} width={900} destroyOnHidden>
   {error && <Alert showIcon type="error" title={error} />}
   <Tabs items={[
    { key: 'export', label: t('导出配置包'), children: <Space orientation="vertical">
     <Checkbox.Group disabled={busy} value={selected} options={Object.entries(scopes).map(([value, label]) => ({ value, label: t(label) }))} onChange={v => setSelected(v.map(String))} />
     <Button loading={busy} disabled={!selected.length} onClick={() => void download()}>{t('下载配置包')}</Button>
    </Space> },
    { key: 'publish', label: t('导入并发布'), children: <Space orientation="vertical" style={{ width: '100%' }}>
     <Typography.Text>{t('选择开发环境导出的 JSON 配置包。仅目标环境存在的配置会保留。')}</Typography.Text>
     <FilePicker label={t('选择配置包')} accept=".json" disabled={busy} names={fileName ? [fileName] : []} onChange={([file]) => void loadFile(file)} />
     {pkg && <Typography.Text>{t('来源库')} {pkg.source} (r{pkg.revision}) → {db.name} ({db.id})</Typography.Text>}
     {preview && <>
      <Table<Change> size="small" rowKey={r => JSON.stringify([r.kind, r.id])} dataSource={preview.changes} pagination={{ pageSize: 8 }} expandable={{
       rowExpandable: r => r.status === 'added' || r.status === 'modified',
       expandedRowRender: details,
      }} columns={[{ title: t('类型'), dataIndex: 'kind', render: (k: string) => t(kinds[k] || k) }, { title: t('标识'), dataIndex: 'id' },
       { title: t('变更'), dataIndex: 'status', render: (s: keyof typeof statuses) => t(statuses[s]), filters: Object.entries(statuses).map(([value,label])=>({value,text:t(label)})), onFilter: (v,r)=>r.status===v }]} />
      {!!preview.issues.length && <Alert type="error" showIcon title={t('无法发布')} description={<ul>{preview.issues.map((v,i) => <li key={i}>{v}</li>)}</ul>} />}
     </>}
     <Space wrap>
      <Button disabled={!pkg || busy} onClick={() => pkg && void run(async () => { setPreview(undefined); await inspect(pkg); })}>{t('重新预览')}</Button>
      <Button type="primary" loading={busy} disabled={!changed || !!preview?.issues.length} onClick={() => void publish()}>{t('确认发布到当前数据源')}</Button>
     </Space>
    </Space> },
   ]} />
  </Modal>
 </>;
}
