import { useAutoHideScrollbars } from './autoHideScrollbars';
import { capabilityEnabled } from './components/CapabilitySwitch';
import { DatabaseDocumentation } from './components/DatabaseDocumentation';
import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, Layout, Menu, Result, Select, Space, Spin, Tag, type MenuProps } from 'antd';
import { SettingOutlined, HistoryOutlined, DatabaseOutlined, FilterOutlined, CodeOutlined, BookOutlined, ConsoleSqlOutlined, TableOutlined, AuditOutlined, ApiOutlined, FileSearchOutlined, PlayCircleOutlined, LayoutOutlined, DesktopOutlined } from '@ant-design/icons';
import { UserGuide } from './components/UserGuide';
import { SystemSettings } from './components/SystemSettings';
import { usePreferences } from './ui/preferences';
import { QueryConfiguration } from './pages/QueryConfiguration';
import { Actions } from './pages/Actions';
import { WorkbookDataPage } from './pages/WorkbookDataPage';
import { DataBrowser } from './pages/DataBrowser';
import { McpManagement } from './pages/McpManagement';
import { DatabaseSettings } from './pages/DatabaseSettings';
import { Organizations, type Organization } from "./components/Organizations";
import { managementCall, databases, selectDatabase, selectedDatabase, type Database } from './api';
import { SqlWorkbench } from './pages/SqlWorkbench';
import { AuditPage } from './pages/Audit';
import { useAuth } from './Auth';
import { PlatformConsole } from './pages/PlatformConsole';
import { DatabaseIcon } from './components/DatabaseIcon';
import { AddDatabase } from './components/AddDatabase';
import { NavigationContext, navigate, readRoute, setRouteParams, startNavigation, type WorkspacePage as Page, type Route } from './navigation';

const PersonalFiles = lazy(() => import('./pages/PersonalFiles'));
const DataSources = lazy(() => import('./pages/DataSources'));
const DataRunHistory = lazy(() => import('./pages/DataRunHistory'));
const ViewManagement = lazy(() => import('./pages/ViewManagement'));
const DDLManagement = lazy(() => import('./pages/DDLManagement'));
const ViewWorkbench = lazy(() => import('./pages/ViewWorkbench'));
const KnowledgeWorkbench = lazy(() => import('./pages/KnowledgeWorkbench'));
const ActionWorkbench = lazy(() => import('./pages/ActionWorkbench'));
const KnowledgePage = lazy(() => import('./pages/KnowledgeManagement').then(module => ({ default: module.KnowledgePage })));

const icons={'data-runs':<HistoryOutlined/>,sources:<DatabaseOutlined/>,ddl:<ConsoleSqlOutlined/>,views:<LayoutOutlined/>,database:<DatabaseOutlined/>,tables:<FilterOutlined/>,actions:<CodeOutlined/>,knowledge:<BookOutlined/>,'knowledge-workbench':<FileSearchOutlined/>,'action-workbench':<PlayCircleOutlined/>,'view-workbench':<DesktopOutlined/>,'sql-workbench':<ConsoleSqlOutlined/>,table:<TableOutlined/>,audit:<AuditOutlined/>,mcp:<ApiOutlined/>};
const titles:Record<Page,string>={'data-runs':'数据运行记录',sources:'数据来源',ddl:'DDL 管理',views:'视图配置',database:'数据库配置',tables:'查询配置',actions:'动作配置',knowledge:'知识配置','sql-workbench':'查询工作台','knowledge-workbench':'知识工作台','action-workbench':'动作工作台','view-workbench':'视图工作台',table:'表数据',audit:'操作日志',mcp:'MCP 配置'};
const navigationGroups: Page[][] = [
 ['database', 'ddl', 'sources', 'tables', 'actions', 'knowledge', 'views', 'mcp'],
 ['data-runs', 'sql-workbench', 'knowledge-workbench', 'action-workbench', 'view-workbench', 'table'],
 ['audit'],
];

export function App() {
 useAutoHideScrollbars();
 const {user}=useAuth();
 const {t}=usePreferences();
 const landing=()=>user.system_admin&&['','#/'].includes(window.location.hash) ? {...readRoute(),page:'platform' as const} : readRoute();
 const [route,setRoute]=useState(landing);
 useLayoutEffect(()=>startNavigation(()=>setRoute(landing())),[user.id,user.system_admin]);
 const platform=route.page==='platform'||route.page==='platform-audit';
 return <NavigationContext.Provider value={route}>
  {route.page==='files'?<Suspense fallback={<Spin/>}><PersonalFiles key={user.id} id={route.selection}/></Suspense>:platform ? user.system_admin ? <PlatformConsole audit={route.page==='platform-audit'}/> :
   <Alert type="error" title={t('需要系统管理员权限')} action={<Button onClick={()=>navigate('database')}>{t('返回工作区')}</Button>}/> :
   <Workspace key={user.id} route={route as Route & {page:Page}}/>}
 </NavigationContext.Provider>;
}

function Workspace({route}:{route:Route & {page:Page}}) {
 const {user,logout}=useAuth();
  const {dark,t}=usePreferences();
 const [settingsOpen,setSettingsOpen]=useState(false);
 const [all,setItems]=useState<Database[]>([]);
 const [loaded,setLoaded]=useState(false);
 const [organizations,setOrganizations]=useState<Organization[]>([]);
 const [orgID,setOrgID]=useState('');
 const [settingsSource,setSettingsSource]=useState<string>();
 const [managing,setManaging]=useState(false);
 const available=useRef(all);available.current=all;
 const org=organizations.find(o=>o.id===orgID);
 const items=useMemo(()=>all.filter(d=>d.organization_id===orgID),[all,orgID]);
 const orgKey='datascope-organization-'+user.id;
 const [dbID,setDbID]=useState(() => {
  const id = readRoute().params.get('database') ?? selectedDatabase;
  if(id!==selectedDatabase)selectDatabase(id); return id;
 });
 const [adding,setAdding]=useState(false);
 const [error,setError]=useState<string>();
 const mounted=useRef(false);
 async function loadOrganization(preferred?:string,initial=false){
  const groups=await managementCall<Organization[]>('list_organizations');
  let sources=await databases.list();
  let starter:Database|null=null;
  let provisioningError:string|undefined;
  if(initial && !user.system_admin && !sources.length && mounted.current){
   try {
    starter=await managementCall<Database|null>('ensure_personal_database');
    sources=starter?[starter]:await databases.list();
   } catch(e){provisioningError=(e as Error).message;}
  }
  if(!mounted.current)return;
  const direct=initial&&readRoute().params.get('database');
  const desired=starter?.organization_id||preferred||(direct&&sources.find(d=>d.id===direct)?.organization_id)||(initial&&readRoute().params.get('organization'))||localStorage.getItem(orgKey);
  const next=groups.find(o=>o.id===desired)||((desired&&groups.find(o=>o.personal&&o.owner_id===user.id))||groups[0]);
  setLoaded(true);setError(provisioningError);
  setOrganizations(groups);setItems(sources);setOrgID(next?.id||'');
  if(next){localStorage.setItem(orgKey,next.id);if(starter){navigate('table','data',{organization:next.id,database:starter.id},true);}else if(preferred||desired!==next.id){navigate('database',undefined,{organization:next.id,database:sources.find(d=>d.organization_id===next.id)?.id||''},true);}}
 }
 const refresh=()=>loadOrganization().catch(e=>setError(e.message));
 useEffect(()=>{mounted.current=true;void loadOrganization(undefined,true).catch(e=>setError(e.message));return ()=>{mounted.current=false};},[user.id]);
 const switchDB=(id:string)=>navigate(route.page, undefined, {database:id});
 useEffect(()=>{if(items.length && !items.some(d=>d.id===dbID)) navigate(route.page,undefined,{database:items[0].id},true);},[items,dbID]);
  useLayoutEffect(() => {
   const next = route;
   const id = next.params.get('database') ?? selectedDatabase;
   const nextOrg=available.current.find(d=>d.id===id)?.organization_id||next.params.get('organization');
   if(nextOrg){setOrgID(nextOrg);localStorage.setItem(orgKey,nextOrg);}
   if(id!==selectedDatabase)selectDatabase(id); setDbID(id);
   setRouteParams({database:id}, true);
  }, [route]);


  const current=items.find(d=>d.id===dbID);
 const emptyWorkspace=loaded && items.length===0;
 const openAddDatabase=()=>{setError(undefined);setAdding(true);};
 const can=(p:string)=>user.system_admin||!!current?.permissions?.includes(p);
 const canOpen=(p:Page)=>p==='sources'||p==='data-runs'?can('config.read')&&can('source.write'):p==='ddl'?current?.driver==='sqlite'&&!!current.ddl_enabled&&can('config.read'):p==='audit'?(user.system_admin||items.some(d=>d.permissions?.includes('audit.read'))):p==='database'?(user.system_admin||can('config.read')||can('grant')):p==='tables'?can('config.read'):p==='actions'?can('config.read')&&can('action.write'):p==='views'||p==='view-workbench'?can('config.read')&&can('view.write'):p==='knowledge'?can('knowledge.write'):p==='knowledge-workbench'?can('knowledge.read'):p==='action-workbench'?can('action.write'):p==='table'?can('raw_query'):p==='sql-workbench'?can('query'):(can('mcp.write')||can('action.write'));
 const navigationItems: NonNullable<MenuProps['items']> = [];
 navigationGroups.forEach((group, index) => {
  const pages = loaded ? group.filter(page => page !== 'ddl' || (current?.driver === 'sqlite' && current.ddl_enabled)) : [];
  if (!pages.length) return;
  if (navigationItems.length) navigationItems.push({ type: 'divider', key: `section-${index}` });
  navigationItems.push(...pages.map(key => ({ key, disabled: !current && !(key === 'audit' && user.system_admin), icon: icons[key], label: current && canOpen(key) && ['actions', 'knowledge', 'views'].includes(key) ? <span className="sidebar-capability-label"><span>{t(titles[key])}</span>{capabilityEnabled(current,key as 'actions'|'knowledge'|'views') && <span className="sidebar-capability-status">{t('已打开')}</span>}</span> : t(titles[key]) })));
 });
 const unavailableDDL = current && route.page === 'ddl' && !(current.driver === 'sqlite' && current.ddl_enabled);
 const selectedPage = unavailableDDL ? 'database' : route.page;
 const activePage = current ? (canOpen(selectedPage) ? selectedPage : undefined)
   : loaded && selectedPage === 'audit' && user.system_admin ? 'audit' : undefined;
 useEffect(()=>{if(unavailableDDL)navigate('database',undefined,{database:dbID},true);},[unavailableDDL,dbID]);
 const openTable = (table: string, filter?: { col: string; val: string }) => {
    navigate('table', table, {display: current?.workbook ? 'database' : undefined, col: filter?.col, val: filter?.val});
  };

  return (
    <>
      <Layout className="app-shell" style={{ minHeight: '100vh', background: 'transparent' }}>
        <Layout.Header className="app-header">
          <Space><span className="app-title">DataScope</span>{user.system_admin&&<Button onClick={()=>navigate('platform')}>{t('平台管理控制台')}</Button>}<Select aria-label={t('切换组织')} value={orgID||undefined} style={{width:150}} options={organizations.map(o=>({value:o.id,label:o.personal&&user.system_admin?t(o.name)+' · '+o.owner_username:t(o.name)}))} onChange={id=>navigate('database',undefined,{organization:id,database:all.find(d=>d.organization_id===id)?.id||''})}/>{org&&<Button onClick={()=>{setSettingsSource(undefined);setManaging(true)}}>{t('组织设置')}</Button>}{items.length>0&&<Select aria-label={t("切换数据库")} value={current?.id} onChange={switchDB} style={{width:190}} options={items.map(d=>({value:d.id,label:<Space size={6}><DatabaseIcon driver={d.driver}/>{d.name}</Space>}))}/>} {current&&activePage!=='database'&&<DatabaseDocumentation key={current.id} db={current}/>}{org&&(!emptyWorkspace||activePage==='audit')&&<Button onClick={openAddDatabase}>{t("增加数据库")}</Button>}</Space>
          <Space><UserGuide/><Tag color="blue">{user.name||user.username}</Tag><Button onClick={logout}>{t('退出')}</Button><Button aria-label={t('系统设置')} title={t('系统设置')} icon={<SettingOutlined/>} onClick={()=>setSettingsOpen(true)}/></Space>
        </Layout.Header>
        <Layout className="workspace-layout" style={{background:'transparent'}}>
        {navigationItems.length>0&&<Layout.Sider className="workspace-sidebar" theme={dark?'dark':'light'} width={184} breakpoint="lg" collapsedWidth={56}>
         <div className="workspace-label">{current?.name||org&&t(org.name)}</div>
         <Menu mode="inline" theme={dark?'dark':'light'} selectedKeys={current || activePage ? [selectedPage] : []} onClick={({key})=>navigate(key as Page)} items={navigationItems}/>
        </Layout.Sider>}
        <Layout.Content className={`app-content${['tables', 'actions', 'knowledge', 'views', 'sources'].includes(activePage || '') ? ' configuration-content' : ''}`} key={activePage==='audit'?'audit':dbID}>
 {activePage==='database'&&<DatabaseSettings key={current?.id} db={current} onPermissions={org&&(org.owner_id===user.id||user.system_admin)?()=>{setSettingsSource(current?.id);setManaging(true)}:undefined} onSaved={()=>void refresh()} onRemoved={id=>{
  setItems(previous=>previous.filter(item=>item.id!==id));
  if(selectedDatabase===id){
   const next=items.find(item=>item.id!==id)?.id ?? '';
   selectDatabase(next);
   navigate('database',undefined,{database:next},true);
  }
 }}/>}
 {activePage==='sources'&&current&&<Suspense fallback={<Spin/>}><DataSources key={current.id} db={current}/></Suspense>}
 {activePage==='data-runs'&&current&&<Suspense fallback={<Spin/>}><DataRunHistory key={current.id} db={current}/></Suspense>}
 {activePage==='ddl'&&current&&<Suspense fallback={<Spin/>}><DDLManagement db={current} onSaved={()=>void refresh()}/></Suspense>}
 {activePage==='audit'&&<AuditPage databases={items}/>}
 {activePage==='views'&&current&&<Suspense fallback={<Spin/>}><ViewManagement db={current} onSaved={()=>void refresh()}/></Suspense>}
 {activePage==='view-workbench'&&current&&<Suspense fallback={<Spin/>}><ViewWorkbench db={current} onSaved={()=>void refresh()}/></Suspense>}
 {activePage==='knowledge'&&current&&<Suspense fallback={<Spin/>}><KnowledgePage db={current} onSaved={()=>void refresh()}/></Suspense>}
 {activePage==='knowledge-workbench'&&current&&<Suspense fallback={<Spin/>}><KnowledgeWorkbench databaseID={dbID}/></Suspense>}
 {activePage==='action-workbench'&&current&&<Suspense fallback={<Spin/>}><ActionWorkbench db={current}/></Suspense>}
 {!loaded&&!error&&<Spin/>}
 {emptyWorkspace&&!activePage&&<Result icon={<DatabaseOutlined/>} title={t('当前工作区暂无可用数据源')}
  subTitle={org ? <>{t('添加数据库后，即可配置查询和动作。')}<br/>{t('要使用团队已有的数据源，请切换组织或联系组织所有者授权。')}</> : t('请联系管理员确认你的组织归属。')}
  extra={org&&<Button type="primary" onClick={openAddDatabase}>{t('增加数据库')}</Button>}/>}
 {current && !activePage && <Result status="403" title={t(titles[selectedPage])}
  subTitle={t(selectedPage === 'table' ? '查看表数据需要当前数据库的全量查询权限（raw_query）。' : '当前账号缺少此页面所需的数据库权限，请联系组织所有者或管理员。')}
  extra={selectedPage === 'table' && can('query') && <Button onClick={()=>navigate('sql-workbench')}>{t('查询工作台')}</Button>}/>}
 {error && <Alert type="error" title={error} closable={loaded} onClose={()=>setError(undefined)} action={!loaded&&<Button onClick={()=>{setError(undefined);void loadOrganization(undefined,true).catch(e=>setError(e.message));}}>{t('刷新')}</Button>}/>}
          {activePage === 'table' && (current?.workbook ? <WorkbookDataPage db={current} canEdit={can('config.write')}><DataBrowser table={route.selection} onOpenTable={openTable}/></WorkbookDataPage> : <DataBrowser table={route.selection} onOpenTable={openTable} />)}
          {activePage === 'sql-workbench' && <SqlWorkbench examples={current?.sql_examples} permissions={current?.permissions||[]} businessUserID={current?.business_user_id||0} />}
          {activePage === 'actions' && current && <Actions db={current} onSaved={()=>void refresh()}/> }
          {activePage === 'tables' && <QueryConfiguration id={dbID} onSaved={()=>{void refresh();}} />}
          {activePage === 'mcp' && <McpManagement id={dbID} onSaved={()=>{void refresh();}} />}
        </Layout.Content>
        </Layout>
      </Layout>
      {managing&&org&&<Organizations key={org.id} org={org} initialSource={settingsSource} close={()=>setManaging(false)} reload={loadOrganization}/>}
      {adding && org && <AddDatabase organization={org} sources={items} onClose={()=>setAdding(false)} onAdded={db=>{setItems(previous=>previous.some(item=>item.id===db.id)?previous:[...previous,db]);navigate(db.workbook?'table':'tables',undefined,{database:db.id});setAdding(false);void refresh();}}/>}
      <SystemSettings open={settingsOpen} onClose={()=>setSettingsOpen(false)}/>
    </>
  );
}
