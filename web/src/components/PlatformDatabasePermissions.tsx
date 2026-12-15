import { useSaveModalProps } from './IconButton';
import { useEffect, useRef, useState } from 'react';
import { Alert, Button, Checkbox, Form, InputNumber, Modal, Space, Table, Tag, Typography, message } from 'antd';
import { databases, managementCall, type Database } from '../api';
import type { PlatformUser } from '../Auth';
import { useI18n } from '../ui/preferences';

export const permissionLabels: Record<string, string> = {
 'connection.maintain':'维护网络连接', 'config.read': '查看配置', 'config.write': '修改库配置与说明', 'policy.write': '修改访问策略',
 'source.write': '管理数据来源与导入任务（可读写库）',
 'ddl.write': '修改 SQLite 数据库结构',
 'action.execute': '通过空间 MCP 执行业务动作', 'action.write': '编写业务操作（可写库）', 'mcp.write': '配置 MCP', 'knowledge.write': '管理业务知识', 'view.write': '管理视图',
 query: '权限查询', raw_query: '全量只读查询', 'knowledge.read': '读取业务知识',
 impersonate: '模拟业务身份', 'audit.read': '查看审计', grant: '分配权限',
};
interface Grant { user_id: number; database_id: string; permissions: string[]; business_user_id: number }
interface Entry { database: Database; grant?: Grant; error?: string }

export function PlatformDatabasePermissions({ user, onClose }: { user?: PlatformUser; onClose: () => void }) {
 const saveModalProps = useSaveModalProps();
 const t = useI18n();
 const [entries, setEntries] = useState<Entry[]>([]);
 const [loading, setLoading] = useState(false);
 const [saving, setSaving] = useState(false);
 const [error, setError] = useState('');
 const [checking,setChecking]=useState<Entry>();
 const [checks,setChecks]=useState<string[]>([]);
 const [rowID,setRowID]=useState<number|null>(null);
 const sequence=useRef(0);
 const inspect=async(entry:Entry,row:number|null)=>{
  if(!user)return;
  const current=++sequence.current;setChecking(entry);setChecks([]);
  try{const result=await managementCall<string[]>('check_space_access',{user_id:user.id,database_id:entry.database.id,organization_id:entry.database.organization_id,business_user_id:row??0});if(current===sequence.current)setChecks(result)}catch(e){if(current===sequence.current)setChecks([(e as Error).message])}
 };
 const [editing, setEditing] = useState<Entry>();
 const [form] = Form.useForm();
 useEffect(() => {
  sequence.current++;setChecking(undefined);setEntries([]); setEditing(undefined); setError('');
  if (!user) return;
  let live = true;
  setLoading(true);
  void databases.list().then(async items => {
   const rows = await Promise.all(items.map(async database => {
    try {
     const grants = await managementCall<Grant[]>('list_database_grants', { database_id: database.id });
     return { database, grant: grants.find(grant => grant.user_id === user.id) };
    } catch (e) { return { database, error: (e as Error).message }; }
   }));
   if (live) setEntries(rows);
  }).catch(e => { if (live) setError(e.message); }).finally(() => { if (live) setLoading(false); });
  return () => { live = false; };
 }, [user?.id]);
 const edit = (entry: Entry) => {
  setError(''); setEditing(entry);
  form.setFieldsValue({ business_user_id: entry.grant?.business_user_id || null, permissions: entry.grant?.permissions || [] });
 };
 const save = async () => {
  if (!user || !editing) return;
  try {
   const values = await form.validateFields(); setSaving(true); setError('');
   const grant: Grant = { ...values, business_user_id: values.business_user_id || 0, user_id: user.id, database_id: editing.database.id };
   await managementCall('grant_database_permissions', grant as unknown as Record<string, unknown>);
   setEntries(old => old.map(row => row.database.id === grant.database_id ? { ...row, grant } : row));
   setEditing(undefined); message.success(t('已保存'));
  } catch (e) { setError((e as Error).message); } finally { setSaving(false); }
 };
 return <>
  <Modal title={t('数据库权限 · {0}', { '0': user?.username || '' })} open={!!user} onCancel={onClose} width={1040} footer={<Button onClick={onClose}>{t('关闭')}</Button>} styles={{ body: { maxHeight: '72vh', overflowY: 'auto' } }}>
   <Space orientation="vertical" style={{ width: '100%' }} size="middle">
    {error && !editing && <Alert type="error" showIcon title={error} />}
    {user?.system_admin && <Alert type="info" showIcon title={t('系统管理权限用于控制台；空间个人身份按显式数据库授权访问。')} />}
    <Table rowKey={row => row.database.id} loading={loading} dataSource={entries} scroll={{ x: 760 }} columns={[
     { title: t('数据库'), render: (_, row: Entry) => row.database.name, width: 200 },
     { title: t('业务身份'), render: (_, row: Entry) => row.error ? '—' : row.grant ? row.grant.business_user_id || user?.username : '—', width: 120 },
     { title: t('已授予权限'), render: (_, row: Entry) => row.error ? <Typography.Text type="danger">{row.error}</Typography.Text> : row.grant?.permissions.length
      ? <Space size={[2,4]} wrap>{row.grant.permissions.map(permission => <Tag key={permission}>{t(permissionLabels[permission] || permission)}</Tag>)}</Space>
      : <Typography.Text type="secondary">{t('未授权')}</Typography.Text> },
     { title: t('操作'), width: 220, render: (_, row: Entry) => <Space><Button onClick={()=>{setRowID(null);void inspect(row,null)}}>{t('检查有效访问')}</Button><Button disabled={!!row.error} onClick={() => edit(row)}>{t('设置权限')}</Button></Space> },
    ]} />
   </Space>
  </Modal>
  <Modal open={!!checking&&!!user} onCancel={()=>{sequence.current++;setChecking(undefined)}} title={t('检查有效访问')} footer={null}>
   <Space orientation="vertical"><Typography.Text>{user?.username} · {checking?.database.name}</Typography.Text>
    <Space><InputNumber min={1} precision={0} placeholder={t('令牌中的业务身份编号')} value={rowID} onChange={setRowID}/><Button onClick={()=>checking&&inspect(checking,rowID)}>{t('检查')}</Button></Space>
    {checks.map(line=><Typography.Text key={line}>{line}</Typography.Text>)}
   </Space></Modal>
  <Modal {...saveModalProps} title={t('设置权限 · {0}', { '0': editing?.database.name || '' })} open={!!editing} onCancel={() => setEditing(undefined)} onOk={() => void save()} confirmLoading={saving} width={640}>
   {error && <Alert type="error" showIcon title={error} style={{ marginBottom: 16 }} />}
   <Form className="configuration-form" form={form} layout="horizontal" labelAlign="left" labelWrap>
    <Form.Item name="business_user_id" label={<span className="configuration-label-text">{t('业务身份')}</span>}><InputNumber placeholder={user?.username} min={1} precision={0} /></Form.Item>
    <Form.Item name="permissions" label={<span className="configuration-label-text">{t('授予能力')}</span>}><Checkbox.Group options={Object.entries(permissionLabels).map(([value, label]) => ({ value, label: t(label) }))} /></Form.Item>
   </Form>
  </Modal>
 </>;
}
