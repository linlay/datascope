import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Button, Empty, Dropdown, Input, Layout, Skeleton, Typography } from 'antd';
import { useAuth } from '../Auth';
import { managementCall } from '../api';
import type { Organization } from '../components/Organizations';
import { AuthenticationSettings } from '../components/AuthenticationSettings';
import { PlatformOIDCSettings } from '../components/PlatformOIDCSettings';
import { PlatformUsersDialog } from '../components/PlatformUsers';
import { UserGuide } from '../components/UserGuide';
import { SystemSettings } from '../components/SystemSettings';
import { PlatformDashboard } from './PlatformDashboard';
import { ApartmentOutlined, ArrowRightOutlined, DatabaseOutlined, UserOutlined, DashboardOutlined, AppstoreOutlined, HistoryOutlined, SettingOutlined, LogoutOutlined, SearchOutlined, ReloadOutlined } from '@ant-design/icons';
import './platform-console.css';
import { navigate, useRoute } from '../navigation';
import { useListReturn } from '../ui/listReturn';
import { usePreferences } from '../ui/preferences';
import { AuditPage } from './Audit';

interface Source { id:string; name:string; organization_id:string }
interface Directory { organizations:Organization[]; sources:Source[] }
const emptySources:Source[]=[];
type Tab = 'teams'|'personal'|'sources';

function ownerLabel(org?: Organization) {
 const name = org?.owner_name?.trim();
 const username = org?.owner_username;
 return name && username && name !== username ? `${name}（${username}）` : name || username;
}

export function PlatformConsole({audit}:{audit:boolean}) {
 const {t}=usePreferences();
 const route=useRoute();
 const list=!audit&&route.selection==='directory';
 const {user,logout}=useAuth();
 const [directory,setDirectory]=useState<Directory>();
 const [error,setError]=useState('');
 const position=useListReturn<{tab:Tab;query:string}>('platform-directory');
 const [tab,setTab]=useState<Tab>(position.initial?.tab || 'teams');
 const [query,setQuery]=useState(position.initial?.query || '');
 const [dialog,setDialog]=useState<'users'|'auth'|'oidc'|'settings'>();
 const [loading,setLoading]=useState(false);
 const reload=useCallback(async()=>{
  setLoading(true);setError('');
  try {setDirectory(await managementCall<Directory>('platform_directory'));}
  catch(e){setError((e as Error).message);}
  finally{setLoading(false);}
 },[]);
 useEffect(()=>{if(list||audit)void reload();},[list,audit,reload]);
 const orgByID=useMemo(()=>new Map(directory?.organizations.map(o=>[o.id,o])),[directory]);
 const counts=useMemo(()=>{
  const result=new Map<string,number>();
  for(const src of directory?.sources??[])result.set(src.organization_id,(result.get(src.organization_id)??0)+1);
  return result;
 },[directory]);
 const matches=(...values:(string|undefined)[])=>values.some(v=>v?.toLowerCase().includes(query.trim().toLowerCase()));
 const teams=directory?.organizations.filter(o=>!o.personal)??[];
 const personal=directory?.organizations.filter(o=>o.personal)??[];
 const categories: {key:Tab;label:string;count:number}[]=[{key:"teams",label:"团队空间",count:teams.length},{key:"personal",label:"个人空间",count:personal.length},{key:"sources",label:"数据源",count:directory?.sources.length??0}];
 const resources = tab==="sources" ? (directory?.sources??[]).map(source=>{
  const org=orgByID.get(source.organization_id);
  return {id:source.id,name:source.name,org:source.organization_id,db:source.id,owner:ownerLabel(org),detail:org?t(org.name):source.organization_id};
 }) : (tab==="teams"?teams:personal).map(org=>({id:org.id,name:t(org.name),org:org.id,db:"",owner:ownerLabel(org),detail:String(counts.get(org.id)??0)}));
 const visibleResources=resources.filter(r=>matches(r.id,r.name,r.owner,r.org,tab==="sources"?r.detail:orgByID.get(r.org)?.description));
 const enter=async(org:string,db='')=>{
  try {
   await managementCall('enter_platform_workspace',{organization_id:org,database_id:db});
   navigate(db?'database':'overview',undefined,{organization:org,database:db});
  } catch(e){setError((e as Error).message);}
 };
 return <Layout className="platform-shell">
  <header className="platform-bar">
   <div className="platform-brand"><span className="scope-mark" aria-hidden="true"/><div><strong>DataScope</strong><small>{t('平台控制台')}</small></div></div>
   <nav aria-label={t('平台控制台')}>
    <button aria-current={!audit&&!list?'page':undefined} onClick={()=>navigate('platform')}><DashboardOutlined/>{t('运行总览')}</button>
    <button aria-current={list?'page':undefined} onClick={()=>navigate('platform','directory')}><AppstoreOutlined/>{t('资源目录')}</button>
    <button aria-current={audit?'page':undefined} onClick={()=>navigate('platform-audit')}><HistoryOutlined/>{t('操作日志')}</button>
    <Dropdown trigger={['click']} menu={{items:[{key:'users',label:t('用户管理')},{key:'auth',label:t('认证配置')},{key:'oidc',label:t('平台 OIDC 登录')},{key:'settings',label:t('系统设置')}],onClick:({key})=>setDialog(key as typeof dialog)}}><button><SettingOutlined/>{t('系统管理')} ▾</button></Dropdown>
   </nav>
   <div className="platform-account"><UserGuide/><div className="platform-identity"><span className="identity-avatar"><UserOutlined/></span><strong>{user.name||user.username}</strong><Button type="text" aria-label={t('退出')} title={t('退出')} icon={<LogoutOutlined/>} onClick={logout}/></div></div>
  </header>
  <Layout.Content ref={element=>{position.root.current=element;}} className="platform-main">
   {error&&<Alert type="error" title={error} closable onClose={()=>setError('')}/>}
   {audit ? <AuditPage databases={directory?.sources??emptySources}/> : !list ? <PlatformDashboard enter={enter}/> : <>
    <div className="platform-heading"><Typography.Title level={2}>{t('资源目录')}</Typography.Title>
     <Button icon={<ReloadOutlined/>} loading={loading} onClick={reload}>{t('刷新')}</Button></div>
    <div className="directory-categories" role="group" aria-label={t('资源目录')}>
     {categories.map(category => <button key={category.key} className={'directory-category '+category.key}
      aria-pressed={tab===category.key} onClick={()=>setTab(category.key)}>
      <span className="category-symbol" aria-hidden="true">{category.key==='teams'?<ApartmentOutlined/>:category.key==='personal'?<UserOutlined/>:<DatabaseOutlined/>}</span>
      <span>{t(category.label)}</span><strong>{directory?category.count:'—'}</strong>
     </button>)}
    </div>
    <div className="directory-toolbar">
     <h2>{t(categories.find(category=>category.key===tab)!.label)}</h2>
     <Input prefix={<SearchOutlined/>} allowClear aria-label={t('搜索名称、所有者或 ID')} placeholder={t('搜索名称、所有者或 ID')} value={query} onChange={e=>setQuery(e.target.value)}/>
    </div>
    {!directory && !error ? <Skeleton active/> : visibleResources.length ? <ul className="directory-grid">
     {visibleResources.map(resource=><li key={resource.id}>
      <button className={'directory-card '+tab} data-return-id={resource.id} onClick={()=>{position.remember(resource.id,{tab,query});void enter(resource.org,resource.db);}}>
       <span className="directory-icon">{tab==='sources'?<DatabaseOutlined/>:tab==='personal'?<UserOutlined/>:<ApartmentOutlined/>}</span>
       <strong>{resource.name}</strong><code>{resource.id}</code>
       <span className="resource-meta"><span>{t('所有者')}</span><b>{resource.owner||'—'}</b></span>
       <span className="resource-meta"><span>{t(tab==='sources'?'团队空间':'数据源')}</span><b>{resource.detail}</b></span>
       <span className="directory-action">{t(tab==='sources'?'进入数据源':'进入工作区')} <ArrowRightOutlined/></span>
      </button></li>)}
    </ul> : directory && <Empty/>}
   </>}
  </Layout.Content>
  {dialog==='users'&&<PlatformUsersDialog open onClose={()=>setDialog(undefined)}/>}
  {dialog==='auth'&&<AuthenticationSettings open onClose={()=>setDialog(undefined)}/>}
  {dialog==='oidc'&&<PlatformOIDCSettings onClose={()=>setDialog(undefined)}/>}
  {dialog==='settings'&&<SystemSettings open onClose={()=>setDialog(undefined)}/>}
 </Layout>;
}
