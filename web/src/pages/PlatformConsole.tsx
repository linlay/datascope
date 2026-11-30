import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Button, Card, Input, Layout, Segmented, Space, Statistic, Table, Tag, Typography } from 'antd';
import { useAuth } from '../Auth';
import { managementCall } from '../api';
import type { Organization } from '../components/Organizations';
import { AuthenticationSettings } from '../components/AuthenticationSettings';
import { PlatformOIDCSettings } from '../components/PlatformOIDCSettings';
import { PlatformUsersDialog } from '../components/PlatformUsers';
import { UserGuide } from '../components/UserGuide';
import { SystemSettings } from '../components/SystemSettings';
import { navigate } from '../navigation';
import { useI18n } from '../ui/preferences';
import { AuditPage } from './Audit';

interface Source { id:string; name:string; organization_id:string }
interface Directory { organizations:Organization[]; sources:Source[] }
type Tab = 'teams'|'personal'|'sources';

export function PlatformConsole({audit}:{audit:boolean}) {
 const t=useI18n();
 const {user,logout}=useAuth();
 const [directory,setDirectory]=useState<Directory>();
 const [error,setError]=useState('');
 const [tab,setTab]=useState<Tab>('teams');
 const [query,setQuery]=useState('');
 const [dialog,setDialog]=useState<'users'|'auth'|'oidc'|'settings'>();
 const [loading,setLoading]=useState(false);
 const reload=useCallback(async()=>{
  setLoading(true);setError('');
  try {setDirectory(await managementCall<Directory>('platform_directory'));}
  catch(e){setError((e as Error).message);}
  finally{setLoading(false);}
 },[]);
 useEffect(()=>{void reload();},[reload]);
 const orgByID=useMemo(()=>new Map(directory?.organizations.map(o=>[o.id,o])),[directory]);
 const counts=useMemo(()=>{
  const result=new Map<string,number>();
  for(const src of directory?.sources??[])result.set(src.organization_id,(result.get(src.organization_id)??0)+1);
  return result;
 },[directory]);
 const matches=(...values:(string|undefined)[])=>values.some(v=>v?.toLowerCase().includes(query.trim().toLowerCase()));
 const teams=directory?.organizations.filter(o=>!o.personal)??[];
 const personal=directory?.organizations.filter(o=>o.personal)??[];
 const enter=async(org:string,db='')=>{
  try {
   await managementCall('enter_platform_workspace',{organization_id:org,database_id:db});
   navigate('database',undefined,{organization:org,database:db});
  } catch(e){setError((e as Error).message);}
 };
 return <Layout className="app-shell" style={{minHeight:'100vh'}}>
  <Layout.Header className="app-header"><Space><span className="app-title">DataScope</span><strong>{t('平台管理控制台')}</strong></Space>
   <Space wrap><UserGuide/><Button onClick={()=>setDialog('settings')}>{t('系统设置')}</Button><Tag>{user.name||user.username}</Tag><Button onClick={logout}>{t('退出')}</Button></Space>
  </Layout.Header>
  <Layout.Content style={{width:'100%',maxWidth:1440,margin:'0 auto',padding:'24px clamp(12px,3vw,48px)'}}>
   <Space wrap><Button type={audit?'default':'primary'} onClick={()=>navigate('platform')}>{t('资源目录')}</Button>
    <Button type={audit?'primary':'default'} onClick={()=>navigate('platform-audit')}>{t('操作日志')}</Button>
    <Button onClick={()=>setDialog('users')}>{t('用户管理')}</Button><Button onClick={()=>setDialog('auth')}>{t('认证配置')}</Button>
    <Button onClick={()=>setDialog('oidc')}>{t('平台 OIDC 登录')}</Button></Space>
   {error&&<Alert type="error" title={error} action={<Button onClick={reload}>{t('刷新')}</Button>}/>}
   {audit ? directory&&<AuditPage databases={directory.sources}/> : <>
    <Typography.Title level={2}>{t('资源目录')}</Typography.Title>
    <Space wrap>{([[t('组织工作区'),teams.length],[t('个人空间'),personal.length],[t('数据源'),directory?.sources.length]] as const).map(([label,value])=><Card size="small" key={label}><Statistic title={label} value={directory?value:'—'}/></Card>)}</Space>
    <Card style={{marginTop:16}}>
     <Space wrap style={{marginBottom:16}}><Segmented<Tab> value={tab} onChange={setTab} options={[{value:'teams',label:t('组织工作区')},{value:'personal',label:t('个人空间')},{value:'sources',label:t('数据源')}]}/>
      <Input.Search allowClear aria-label={t('搜索名称、所有者或 ID')} placeholder={t('搜索名称、所有者或 ID')} value={query} onChange={e=>setQuery(e.target.value)}/>
      <Button loading={loading} onClick={reload}>{t('刷新')}</Button></Space>
     {tab==='sources'?<Table<Source> rowKey="id" loading={loading} scroll={{x:640}} dataSource={directory?.sources.filter(s=>{
      const org=orgByID.get(s.organization_id);
      return matches(s.id,s.name,org?.id,org&&t(org.name),org?.owner_username);
     })} columns={[
      {title:t('数据源'),render:(_,s)=><>{s.name}<br/><Typography.Text type="secondary">{s.id}</Typography.Text></>},
      {title:t('组织工作区'),render:(_,s)=>t(orgByID.get(s.organization_id)?.name??s.organization_id)},
      {title:t('所有者'),render:(_,s)=>orgByID.get(s.organization_id)?.owner_username},
      {title:t('操作'),render:(_,s)=><Button onClick={()=>void enter(s.organization_id,s.id)}>{t('进入数据源')}</Button>}
     ]}/>:<Table<Organization> rowKey="id" loading={loading} scroll={{x:640}} dataSource={(tab==='teams'?teams:personal).filter(o=>matches(o.id,t(o.name),o.owner_username))} columns={[
      {title:t('组织工作区'),render:(_,o)=><>{t(o.name)}<br/><Typography.Text type="secondary">{o.id}</Typography.Text></>},
      {title:t('所有者'),dataIndex:'owner_username'},{title:t('数据源'),render:(_,o)=>counts.get(o.id)??0},
      {title:t('操作'),render:(_,o)=><Button onClick={()=>void enter(o.id)}>{t('进入工作区')}</Button>}
     ]}/>}
    </Card></>}
  </Layout.Content>
  {dialog==='users'&&<PlatformUsersDialog open onClose={()=>setDialog(undefined)}/>}
  {dialog==='auth'&&<AuthenticationSettings open onClose={()=>setDialog(undefined)}/>}
  {dialog==='oidc'&&<PlatformOIDCSettings onClose={()=>setDialog(undefined)}/>}
  {dialog==='settings'&&<SystemSettings open onClose={()=>setDialog(undefined)}/>}
 </Layout>;
}
