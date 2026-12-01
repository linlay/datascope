import { useEffect, useState } from 'react';
import { Alert, Button, Divider, Input, InputNumber, Modal, Popconfirm, Select, Space, Table } from 'antd';
import { managementCall } from '../api';
import { useI18n } from '../ui/preferences';
import { permissionLabels } from './PlatformDatabasePermissions';
import { SpaceBusinessAccounts, type SpaceAccount, type SpaceAuthSettings } from '../pages/BusinessAccounts';
import { SpaceCredentials } from './SpaceCredentials';
import { useAuth } from '../Auth';

export interface Organization { id: string; name: string; owner_id: number; personal: boolean; owner_username?:string }
interface Member {id:number; username:string; name:string}
interface Source {creator?:string;bytes:number;id:string; name:string; grants:{user_id:number; permissions:string[]; business_user_id:number}[]}
interface Settings extends SpaceAuthSettings {business_accounts:SpaceAccount[];mcp_endpoint:string;members:Member[]; sources:Source[]; permissions:string[]}

export function Organizations({org,initialSource,close,reload}:{org:Organization;initialSource?:string;close:()=>void;reload:(id?:string)=>Promise<void>}) {
 const t=useI18n();
 const {user}=useAuth();
 const [actionGrants,setActionGrants]=useState<{database:string;username:string;kind:string;active:boolean}[]>();
 const [settings,setSettings]=useState<Settings>();
 const [name,setName]=useState('');
 const [account,setAccount]=useState('');
 const [member,setMember]=useState<number>();
 const [db,setDB]=useState<string|undefined>(initialSource);
 const [row,setRow]=useState(0);
 const [accessReport,setAccessReport]=useState<string[]>();
 const [permissions,setPermissions]=useState<string[]>([]);
 const [error,setError]=useState('');
 const [busy,setBusy]=useState(false);
 const manages=org.owner_id===user.id||user.system_admin;
 const refresh=()=>managementCall<Settings>('organization_settings',{organization_id:org.id}).then(setSettings);
 useEffect(()=>{if(manages)void refresh().catch(e=>setError(e.message));},[org.id,manages]);
 const target=settings?.members.find(m=>m.id===member);
 const source=settings?.sources.find(s=>s.id===db);
 const grant=source?.grants?.find(g=>g.user_id===member);
 useEffect(()=>{setPermissions(member===org.owner_id ? settings?.permissions??[] : grant?.permissions??[]);setRow(grant?.business_user_id??0)},[grant,db,member,org.owner_id,settings]);
 async function run(action:string,args:Record<string,unknown>={}){
  setBusy(true);setError('');
  try {
   const result=await managementCall<Organization|null>(action,{organization_id:org.id,...args});
   await reload(action==='create_organization'?result?.id:undefined);
   if(['create_organization','transfer_organization'].includes(action)||!manages)close();
   else await refresh();
  }catch(e){setError((e as Error).message)}finally{setBusy(false)}
 }
 return <Modal open title={org.name} onCancel={close} footer={null}>
 <Space orientation="vertical" style={{width:'100%'}}><Space.Compact><Input placeholder={t('新组织名称')} value={name} maxLength={80} onChange={e=>setName(e.target.value)}/><Button loading={busy} disabled={!name.trim()} onClick={()=>void run('create_organization',{name})}>{t('创建组织')}</Button></Space.Compact>
 <SpaceCredentials org={org.id}/>
 {manages&&settings&&<>
 <SpaceBusinessAccounts key={org.id} org={org} auth={settings} accounts={settings.business_accounts} sources={settings.sources} endpoint={settings.mcp_endpoint} refresh={refresh}/>
 {!org.personal&&<><Divider>{t('组织成员')}</Divider>
 <Space.Compact><Input placeholder={t('平台用户名')} value={account} onChange={e=>setAccount(e.target.value)}/><Button disabled={busy||!account.trim()} onClick={()=>void run('add_member',{username:account.trim()})}>{t('添加成员')}</Button></Space.Compact></>}
 <Select style={{width:'100%'}} placeholder={t('选择成员')} value={member} onChange={setMember} options={settings.members.map(m=>({value:m.id,label:m.name+' ('+m.username+')'}))}/>
 {!org.personal&&target&&target.id!==org.owner_id&&<Space>{(['remove_member','transfer_organization'] as const).map(action=><Popconfirm key={action} title={t(action==='remove_member'?'确认撤销该成员在组织内的全部授权？':'确认转让组织所有权？')} onConfirm={()=>run(action,{username:target.username})}><Button disabled={busy}>{t(action==='remove_member'?'移除成员':'转让所有权')}</Button></Popconfirm>)}</Space>}
 <Button onClick={async()=>{try{setActionGrants(await managementCall('list_space_execution_grants',{organization_id:org.id}))}catch(e){setError((e as Error).message)}}}>{t('核对已有动作授权')}</Button>
 <Modal open={!!actionGrants} title={t('核对已有动作授权')} footer={null} onCancel={()=>setActionGrants(undefined)}>
  <Table dataSource={actionGrants} rowKey={(_,i)=>String(i)} columns={[{title:t('数据库'),dataIndex:'database'},{title:t('用户名'),dataIndex:'username'},{title:t('账号来源'),dataIndex:'kind'},{title:t('状态'),render:(_,r)=>t(r.active?'正常':'已禁用')}]}/>
 </Modal>
 <Divider>{t('数据源授权')}</Divider>
 <Select style={{width:'100%'}} placeholder={t('选择数据源')} value={db} onChange={setDB} options={settings.sources.map(s=>({value:s.id,label:s.name}))}/>
 {source&&<span>{source.creator && t("登记人")+" "+source.creator+" · "}{(source.bytes/1048576).toFixed(2)} MiB</span>}
 {source&&target&&<><Select style={{width:'100%'}} mode="multiple" disabled={member===org.owner_id} aria-label={t('访问权限')} value={permissions} onChange={setPermissions} options={settings.permissions.map(p=>({value:p,label:t(permissionLabels[p]||p)}))}/><InputNumber min={0} precision={0} aria-label={t('业务身份')} value={row} onChange={v=>setRow(v??0)}/><Button onClick={async()=>{try{setAccessReport(await managementCall<string[]>('check_space_access',{organization_id:org.id,database_id:db,user_id:member,business_user_id:row}))}catch(e){setError((e as Error).message)}}}>{t('检查有效访问')}</Button><Button disabled={busy} onClick={()=>void run('grant_database_permissions',{database_id:db,user_id:member,permissions:member===org.owner_id ? grant?.permissions??[] : permissions,business_user_id:row})}>{t('保存权限')}</Button></>}
 <Modal open={!!accessReport} title={t('检查有效访问')} onCancel={()=>setAccessReport(undefined)} footer={null}>{accessReport?.map(line=><p key={line}>{line}</p>)}</Modal>
 {source&&<Popconfirm title={t('确认移除数据源？')} description={source.name+' · '+t('受影响的授权成员')+' '+(source.grants??[]).filter(g=>g.permissions?.length).length} onConfirm={()=>run('remove_database',{database_id:db})}><Button disabled={busy} danger>{t('移除数据源')}</Button></Popconfirm>}
 </>}
 {!org.personal&&org.owner_id!==user.id&&(!user.system_admin||settings?.members.some(m=>m.id===user.id))&&<Popconfirm title={t('退出将撤销你在此组织的授权')} onConfirm={()=>run('remove_member',{username:user.username})}><Button disabled={busy}>{t('退出组织')}</Button></Popconfirm>}
 {error&&<Alert type="error" title={error}/>}</Space></Modal>
}
