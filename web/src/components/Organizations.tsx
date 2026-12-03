import { useEffect, useState } from 'react';
import { Alert, Button, Card, Divider, Input, InputNumber, Modal, Popconfirm, Select, Segmented, Space, Table } from 'antd';
import { managementCall } from '../api';
import { useI18n } from '../ui/preferences';
import { permissionLabels } from './PlatformDatabasePermissions';
import { SpaceBusinessAccounts, type SpaceAccount, type SpaceAuthSettings } from '../pages/BusinessAccounts';
import { SpaceCredentials } from './SpaceCredentials';
import { useAuth } from '../Auth';
import './space-settings.css';

export interface Organization { id: string; name: string; description?:string; owner_id: number; personal: boolean; owner_username?:string; owner_name?:string }
interface Member {id:number; username:string; name:string}
interface Source {creator?:string;bytes:number;id:string; name:string; grants:{user_id:number; permissions:string[]; business_user_id:number}[]}
interface Settings extends SpaceAuthSettings {business_accounts:SpaceAccount[];mcp_endpoint:string;members:Member[]; sources:Source[]; permissions:string[]}

export function SpaceSettings({org,initialSource,permissionsTab,onSectionChange,reload}:{org:Organization;initialSource?:string;permissionsTab:boolean;onSectionChange:(permissions:boolean)=>void;reload:(id?:string)=>Promise<void>}) {
 const t=useI18n();
 const {user}=useAuth();
 const [actionGrants,setActionGrants]=useState<{database:string;username:string;kind:string;active:boolean}[]>();
 const [settings,setSettings]=useState<Settings>();
 const section=permissionsTab?'permissions':'mcp';
 const [account,setAccount]=useState('');
 const [member,setMember]=useState<number>();
 const [db,setDB]=useState<string|undefined>(initialSource);
 const [row,setRow]=useState(0);
 const [accessReport,setAccessReport]=useState<string[]>();
 const [permissions,setPermissions]=useState<string[]>([]);
 const [error,setError]=useState('');
 const [busy,setBusy]=useState(false);
 const [editing,setEditing]=useState(false);
 const [name,setName]=useState('');
 const [description,setDescription]=useState('');
 const [editError,setEditError]=useState('');
 const owner=org.owner_id===user.id;
 async function saveInfo(){
  if(busy||!name.trim())return;
  setBusy(true);setEditError('');
  try {
   await managementCall('update_organization',{organization_id:org.id,name:name.trim(),description:description.trim()});
   await reload();setEditing(false);
  }catch(e){setEditError((e as Error).message)}finally{setBusy(false)}
 }
 const manages=org.owner_id===user.id||user.system_admin;
 const refresh=()=>managementCall<Settings>('organization_settings',{organization_id:org.id}).then(setSettings);
 useEffect(()=>{if(manages)void refresh().catch(e=>setError(e.message));},[org.id,manages]);
 useEffect(()=>{if(initialSource)setDB(initialSource)},[initialSource]);
 const target=settings?.members.find(m=>m.id===member);
 const source=settings?.sources.find(s=>s.id===db);
 const grant=source?.grants?.find(g=>g.user_id===member);
 useEffect(()=>{setPermissions(member===org.owner_id ? settings?.permissions??[] : grant?.permissions??[]);setRow(grant?.business_user_id??0)},[grant,db,member,org.owner_id,settings]);
 async function run(action:string,args:Record<string,unknown>={}){
  setBusy(true);setError('');
  try {
   await managementCall(action,{organization_id:org.id,...args});
   await reload();
   if(manages && action!=='transfer_organization' && action!=='delete_organization')await refresh();
  }catch(e){setError((e as Error).message)}finally{setBusy(false)}
 }
 return <Card className="space-settings" title={t('空间设置')+' · '+org.name}>
 <Space orientation="vertical" size="middle" style={{width:'100%'}}>
 {org.description&&<div style={{whiteSpace:'pre-wrap',overflowWrap:'anywhere'}}>{org.description}</div>}
 {owner&&<Space wrap>
  <Button onClick={()=>{setName(org.name);setDescription(org.description??'');setEditError('');setEditing(true)}}>{t('编辑空间信息')}</Button>
  {!org.personal&&settings&&<Popconfirm title={t('确认删除空间「{0}」？',{'0':org.name})}
    description={t('涉及 {0} 名成员（含所有者）。删除后，空间凭据立即失效。',{'0':settings.members.length})}
    okText={t('删除空间')} okButtonProps={{danger:true}} onConfirm={()=>run('delete_organization')}>
    <Button danger disabled={busy||settings.sources.length>0} title={t('只能删除空团队空间')}>{t('删除空间')}</Button>
  </Popconfirm>}
 </Space>}
 <Modal title={t('编辑空间信息')} open={editing} onCancel={()=>{if(!busy)setEditing(false)}} onOk={saveInfo}
    confirmLoading={busy} okButtonProps={{disabled:!name.trim()}}>
  <label>{t('空间名称')}<Input value={name} maxLength={80} onChange={e=>setName(e.target.value)}/></label>
  <label style={{display:'block',marginTop:12}}>{t('空间说明（选填）')}<Input.TextArea value={description} rows={3} onChange={e=>setDescription(e.target.value)}/></label>
  {editError&&<Alert type="error" title={editError}/>}
 </Modal>
 <div className="space-settings-toolbar">
 {manages&&<Segmented value={section} onChange={next=>onSectionChange(next==='permissions')} options={[{value:'mcp',label:t('空间 MCP 连接器')},{value:'permissions',label:t('成员与授权')}]}/>}
 {(!manages||section==='mcp')&& <SpaceCredentials key={org.id} org={org.id}/>}
 </div>
 {manages&&settings&&<>
 {section==='mcp'?<SpaceBusinessAccounts key={org.id} org={org} auth={settings} accounts={settings.business_accounts} sources={settings.sources} endpoint={settings.mcp_endpoint} refresh={refresh}/>:<>
 {!org.personal&&<><Divider titlePlacement="start">{t('空间成员')}</Divider>
 <Space.Compact><Input placeholder={t('平台用户名')} value={account} onChange={e=>setAccount(e.target.value)}/><Button disabled={busy||!account.trim()} onClick={()=>void run('add_member',{username:account.trim()})}>{t('添加成员')}</Button></Space.Compact></>}
 <Select style={{width:'100%'}} placeholder={t('选择成员')} value={member} onChange={setMember} options={settings.members.map(m=>({value:m.id,label:m.name+' ('+m.username+')'}))}/>
 {!org.personal&&target&&target.id!==org.owner_id&&<Space>{(['remove_member','transfer_organization'] as const).map(action=><Popconfirm key={action} title={t(action==='remove_member'?'确认撤销该成员在空间内的全部授权？':'确认转让空间所有权？')} onConfirm={()=>run(action,{username:target.username})}><Button disabled={busy}>{t(action==='remove_member'?'移除成员':'转让所有权')}</Button></Popconfirm>)}</Space>}
 <Button onClick={async()=>{try{setActionGrants(await managementCall('list_space_execution_grants',{organization_id:org.id}))}catch(e){setError((e as Error).message)}}}>{t('核对已有动作授权')}</Button>
 <Modal open={!!actionGrants} title={t('核对已有动作授权')} footer={null} onCancel={()=>setActionGrants(undefined)}>
  <Table dataSource={actionGrants} rowKey={(_,i)=>String(i)} columns={[{title:t('数据库'),dataIndex:'database'},{title:t('用户名'),dataIndex:'username'},{title:t('账号来源'),dataIndex:'kind'},{title:t('状态'),render:(_,r)=>t(r.active?'正常':'已禁用')}]}/>
 </Modal>
 <Divider titlePlacement="start">{t('数据源授权')}</Divider>
 <Select style={{width:'100%'}} placeholder={t('选择数据源')} value={db} onChange={setDB} options={settings.sources.map(s=>({value:s.id,label:s.name}))}/>
 {source&&<span>{source.creator && t("登记人")+" "+source.creator+" · "}{(source.bytes/1048576).toFixed(2)} MiB</span>}
 {source&&target&&<><Select style={{width:'100%'}} mode="multiple" disabled={member===org.owner_id} aria-label={t('访问权限')} value={permissions} onChange={setPermissions} options={settings.permissions.map(p=>({value:p,label:t(permissionLabels[p]||p)}))}/><InputNumber min={0} precision={0} aria-label={t('业务身份')} value={row} onChange={v=>setRow(v??0)}/><Button onClick={async()=>{try{setAccessReport(await managementCall<string[]>('check_space_access',{organization_id:org.id,database_id:db,user_id:member,business_user_id:row}))}catch(e){setError((e as Error).message)}}}>{t('检查有效访问')}</Button><Button disabled={busy} onClick={()=>void run('grant_database_permissions',{database_id:db,user_id:member,permissions:member===org.owner_id ? grant?.permissions??[] : permissions,business_user_id:row})}>{t('保存权限')}</Button></>}
 <Modal open={!!accessReport} title={t('检查有效访问')} onCancel={()=>setAccessReport(undefined)} footer={null}>{accessReport?.map(line=><p key={line}>{line}</p>)}</Modal>
 {source&&<Popconfirm title={t('确认移除数据源？')} description={source.name+' · '+t('受影响的授权成员')+' '+(source.grants??[]).filter(g=>g.permissions?.length).length} onConfirm={()=>run('remove_database',{database_id:db})}><Button disabled={busy} danger>{t('移除数据源')}</Button></Popconfirm>}
 </>}</>}
 {!org.personal&&org.owner_id!==user.id&&(!user.system_admin||settings?.members.some(m=>m.id===user.id))&&<Popconfirm title={t('退出将撤销你在此空间的授权')} onConfirm={()=>run('remove_member',{username:user.username})}><Button disabled={busy}>{t('退出空间')}</Button></Popconfirm>}
 {error&&<Alert type="error" title={error}/>}</Space></Card>
}
