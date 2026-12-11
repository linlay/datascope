import { ListReturnProvider } from './ui/listReturn';
import { AuditAccess, WorkbookFreshness } from './components/QueryStatus';
import { useAutoHideScrollbars } from './autoHideScrollbars';
import { capabilityEnabled } from './components/CapabilitySwitch';
import { DatabaseDocumentation } from './components/DatabaseDocumentation';
import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, Drawer, Dropdown, Input, Layout, Menu, Modal, Result, Select, Space, Spin, type MenuProps } from 'antd';
import { MenuOutlined, UserOutlined, MoreOutlined, LogoutOutlined, PlusOutlined, SettingOutlined, HistoryOutlined, DatabaseOutlined, FilterOutlined, CodeOutlined, BookOutlined, ConsoleSqlOutlined, TableOutlined, AuditOutlined, ApiOutlined, FileSearchOutlined, PlayCircleOutlined, LayoutOutlined, DesktopOutlined } from '@ant-design/icons';
import { CuteJButton } from './components/CuteJButton';
import { XiaojunButton } from './components/XiaojunButton';
import { UserGuide } from './components/UserGuide';
import { SystemSettings } from './components/SystemSettings';
import { usePreferences } from './ui/preferences';
import { QueryConfiguration } from './pages/QueryConfiguration';
import { Actions } from './pages/Actions';
import { WorkbookDataPage } from './pages/WorkbookDataPage';
import { TableFileActions } from './components/TableFileActions';
import { DataBrowser } from './pages/DataBrowser';
import { McpManagement } from './pages/McpManagement';
import { DatabaseSettings } from './pages/DatabaseSettings';
import { SpaceSettings, type Organization } from "./components/Organizations";
import { managementCall, databases, selectDatabase, selectedDatabase, type Database } from './api';
import { SqlWorkbench } from './pages/SqlWorkbench';
import { AuditPage } from './pages/Audit';
import { useAuth } from './Auth';
import { PlatformConsole } from './pages/PlatformConsole';
import { DatabaseIcon } from './components/DatabaseIcon';
import { AddDatabase } from './components/AddDatabase';
import { NavigationContext, navigate, readRoute, setRouteParams, startNavigation, type WorkspacePage as Page, type Route } from './navigation';

const WorkspaceOverview = lazy(() => import('./pages/WorkspaceOverview'));
const PersonalFiles = lazy(() => import('./pages/PersonalFiles'));
const DataSources = lazy(() => import('./pages/DataSources'));
const DataRunHistory = lazy(() => import('./pages/DataRunHistory'));
const BI = lazy(() => import('./pages/BI'));
const ViewManagement = lazy(() => import('./pages/ViewManagement'));
const DDLManagement = lazy(() => import('./pages/DDLManagement'));
const ViewWorkbench = lazy(() => import('./pages/ViewWorkbench'));
const KnowledgeWorkbench = lazy(() => import('./pages/KnowledgeWorkbench'));
const ActionWorkbench = lazy(() => import('./pages/ActionWorkbench'));
const KnowledgePage = lazy(() => import('./pages/KnowledgeManagement').then(module => ({ default: module.KnowledgePage })));

const icons={overview:<LayoutOutlined/>,'bi-edit':<LayoutOutlined/>,'bi-read':<DesktopOutlined/>,'space-settings':<SettingOutlined/>,'data-runs':<HistoryOutlined/>,sources:<DatabaseOutlined/>,ddl:<ConsoleSqlOutlined/>,views:<LayoutOutlined/>,database:<DatabaseOutlined/>,tables:<FilterOutlined/>,actions:<CodeOutlined/>,knowledge:<BookOutlined/>,'knowledge-workbench':<FileSearchOutlined/>,'action-workbench':<PlayCircleOutlined/>,'view-workbench':<DesktopOutlined/>,'sql-workbench':<ConsoleSqlOutlined/>,table:<TableOutlined/>,audit:<AuditOutlined/>,mcp:<ApiOutlined/>};
const titles:Record<Page,string>={overview:'空间工作台','bi-edit':'BI 编辑页','bi-read':'BI 阅读页','space-settings':'空间设置','data-runs':'数据运行记录',sources:'数据来源',ddl:'DDL 管理',views:'视图配置',database:'数据库配置',tables:'查询配置',actions:'动作配置',knowledge:'知识配置','sql-workbench':'查询工作台','knowledge-workbench':'知识工作台','action-workbench':'动作工作台','view-workbench':'视图工作台',table:'表数据',audit:'操作日志',mcp:'MCP 配置'};
const navigationGroups: Page[][] = [
 ['overview','space-settings'],
 ['database', 'ddl', 'sources', 'tables', 'actions', 'knowledge', 'views', 'bi-edit', 'mcp'],
 ['data-runs', 'sql-workbench', 'knowledge-workbench', 'action-workbench', 'view-workbench', 'bi-read', 'table'],
 ['audit'],
];

export function App() {
 useAutoHideScrollbars();
 const {user}=useAuth();
 useLayoutEffect(()=>{
  const saved=sessionStorage.getItem('datascope-business-return');
  if(saved===null)return;
  sessionStorage.removeItem('datascope-business-return');
  // Restore only the local business page and its two resource coordinates.
  const params=new URLSearchParams(saved),dest=new URL('business.html',new URL(import.meta.env.BASE_URL,location.origin));
  for(const key of ['db','link']){const v=params.get(key);if(v)dest.searchParams.set(key,v)}
  location.replace(dest.href);
 },[]);
 const {t}=usePreferences();
 const landing=()=>user.system_admin&&['','#/'].includes(window.location.hash) ? {...readRoute(),page:'platform' as const} : readRoute();
 const [route,setRoute]=useState(landing);
 useLayoutEffect(()=>startNavigation(()=>setRoute(landing())),[user.id,user.system_admin]);
 const platformPage=useRef<string>();
 useLayoutEffect(()=>{if(route.page==='platform') platformPage.current=route.selection;},[route]);
 const platform=route.page==='platform'||route.page==='platform-audit';
 return <ListReturnProvider key={user.id}><NavigationContext.Provider value={route}>
  {route.page==='files'?<Suspense fallback={<Spin/>}><PersonalFiles key={user.id} id={route.selection}/></Suspense>:platform ? user.system_admin ? <PlatformConsole audit={route.page==='platform-audit'}/> :
   <Alert type="error" title={t('需要系统管理员权限')} action={<Button onClick={()=>navigate('overview')}>{t('返回工作区')}</Button>}/> :
   <Workspace key={user.id} platformPage={platformPage.current} route={route as Route & {page:Page}}/>}
 </NavigationContext.Provider></ListReturnProvider>;
}

function Workspace({route,platformPage}:{route:Route & {page:Page};platformPage?:string}) {
 const {user,logout}=useAuth();
  const {dark,t}=usePreferences();
 const chatButton=useRef<HTMLButtonElement>(null);
 const [sidebarCollapsed,setSidebarCollapsed]=useState(false);
 const [mobile,setMobile]=useState(()=>window.matchMedia('(max-width:760px)').matches);
 const [navOpen,setNavOpen]=useState(false);
 useEffect(()=>{
  const query=window.matchMedia('(max-width:760px)');
  const change=()=>{setMobile(query.matches);if(!query.matches)setNavOpen(false)};
  query.addEventListener('change',change);
  return ()=>query.removeEventListener('change',change);
 },[]);
 const [settingsOpen,setSettingsOpen]=useState(false);
 const [all,setItems]=useState<Database[]>([]);
 const [loaded,setLoaded]=useState(false);
 const [organizations,setOrganizations]=useState<Organization[]>([]);
 const [orgID,setOrgID]=useState('');
 const [creatingSpace,setCreatingSpace]=useState(false);
 const [spaceName,setSpaceName]=useState('');
 const [spaceDescription,setSpaceDescription]=useState('');
 const [savingSpace,setSavingSpace]=useState(false);
 const [createError,setCreateError]=useState('');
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
  if(initial && readRoute().page!=='space-settings' && !user.system_admin && !sources.length && mounted.current){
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
  if(next){
   localStorage.setItem(orgKey,next.id);
   const params={organization:next.id,database:sources.find(d=>d.organization_id===next.id)?.id||''};
   if(preferred) navigate('space-settings',undefined,params,true);
   else if(initial && (starter || desired!==next.id)) setRouteParams(params,true);
  }
 }
 const refresh=()=>loadOrganization().catch(e=>setError(e.message));
 useEffect(()=>{mounted.current=true;void loadOrganization(undefined,true).catch(e=>setError(e.message));return ()=>{mounted.current=false};},[user.id]);
 const switchDB=(id:string)=>navigate(route.page, undefined, {database:id});
 useEffect(()=>{if(items.length && !items.some(d=>d.id===dbID)) setRouteParams({database:items[0].id},true);},[items,dbID]);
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
 async function createSpace(){
  if(!spaceName.trim()||savingSpace)return;
  setSavingSpace(true);setCreateError('');
  try {
   const space=await managementCall<Organization>('create_organization',{name:spaceName.trim(),description:spaceDescription.trim()});
   setCreatingSpace(false);
   await loadOrganization(space.id).catch(e=>setError(e.message));
  } catch(e){setCreateError((e as Error).message)} finally {setSavingSpace(false)}
 }
 const can=(p:string)=>user.system_admin||!!current?.permissions?.includes(p);
 const canOpen=(p:Page)=>p==='bi-edit'||p==='bi-read'?user.system_admin && !!current?.capabilities?.bi:p==='sources'||p==='data-runs'?can('config.read')&&can('source.write'):p==='ddl'?current?.driver==='sqlite'&&!!current.ddl_enabled&&can('config.read'):p==='audit'?(user.system_admin||items.some(d=>d.permissions?.includes('audit.read'))):p==='database'?(user.system_admin||can('config.read')||can('grant')):p==='tables'?can('config.read'):p==='actions'?can('config.read')&&can('action.write'):p==='views'||p==='view-workbench'?can('config.read')&&can('view.write'):p==='knowledge'?can('knowledge.write'):p==='knowledge-workbench'?can('knowledge.read'):p==='action-workbench'?can('action.write'):p==='table'?can('raw_query'):p==='sql-workbench'?can('query'):(can('mcp.write')||can('action.write'));
 const navigationItems: NonNullable<MenuProps['items']> = [];
 navigationGroups.forEach((group, index) => {
  const pages = loaded ? group.filter(page => page==='bi-edit'||page==='bi-read' ? canOpen(page) : page !== 'ddl' || (current?.driver === 'sqlite' && current.ddl_enabled)) : [];
  if (!pages.length) return;
  if (navigationItems.length) navigationItems.push({ type: 'divider', key: `section-${index}` });
  navigationItems.push(...pages.map(key => ({ key, disabled: key==='overview' ? false : key==='space-settings' ? !org : !current && !(key === 'audit' && user.system_admin), icon: icons[key], label: current && canOpen(key) && ['actions', 'knowledge', 'views'].includes(key) ? <span className="sidebar-capability-label"><span>{t(titles[key])}</span>{capabilityEnabled(current,key as 'actions'|'knowledge'|'views') && <span className="sidebar-capability-status">{t('已打开')}</span>}</span> : t(titles[key]) })));
 });
 const unavailableDDL = current && route.page === 'ddl' && !(current.driver === 'sqlite' && current.ddl_enabled);
 const selectedPage = unavailableDDL ? 'database' : route.page;
 const activePage = selectedPage==='overview' ? 'overview' : selectedPage==='space-settings' && org ? 'space-settings' : current ? (canOpen(selectedPage) ? selectedPage : undefined)
   : loaded && selectedPage === 'audit' && user.system_admin ? 'audit' : undefined;
 useEffect(()=>{if(unavailableDDL)navigate('database',undefined,{database:dbID},true);},[unavailableDDL,dbID]);
 const openTable = (table: string, filter?: { col: string; val: string }) => {
    navigate('table', table, {display: current?.workbook ? 'database' : undefined, col: filter?.col, val: filter?.val});
  };

  const platformLink=user.system_admin&&<Button onClick={()=>navigate('platform',platformPage)}>{t('平台管理控制台')}</Button>;
  const databaseHelp=current&&activePage!=='overview'&&activePage!=='database'&&activePage!=='space-settings'&&<DatabaseDocumentation key={current.id} db={current}/>;
  const navigation=<>
         <div className="workspace-navigation">
         <div className="workspace-label">{current?.name||org&&t(org.name)}</div>
         <Menu mode="inline" theme={dark?'dark':'light'} selectedKeys={current || activePage ? [selectedPage] : []} onClick={({key})=>{setNavOpen(false);navigate(key as Page,undefined,{organization:orgID})}} items={navigationItems}/>
         </div>
         <div className="workspace-footer">
          {mobile && <>{databaseHelp}{platformLink}</>}
          <UserGuide compact={!mobile && sidebarCollapsed}/>
          <Dropdown trigger={['click']} placement="topLeft" menu={{items:[
           {key:'settings', icon:<SettingOutlined/>, label:t('系统设置'), onClick:()=>{setNavOpen(false);setSettingsOpen(true)}},
           {key:'logout', icon:<LogoutOutlined/>, label:t('退出'), onClick:logout},
          ]}}>
           <Button type="text" className="workspace-account" aria-label={user.name||user.username} title={user.name||user.username} icon={<UserOutlined/>}>
            {(mobile || !sidebarCollapsed) && <><span className="account-name">{user.name||user.username}</span><MoreOutlined/></>}
           </Button>
          </Dropdown>
         </div>
  </>;
  return (
    <>
      <Layout className="app-shell" style={{ minHeight: '100vh', background: 'transparent' }}>
        <Layout.Header className="app-header">
          {mobile && <Button className="workspace-nav-trigger" type="text" icon={<MenuOutlined/>} aria-label={t('工作区导航')}
            aria-haspopup="dialog" aria-expanded={navOpen} onClick={()=>setNavOpen(true)}>{t(titles[selectedPage])}</Button>}
          <Space className="workspace-selectors">{!mobile && <span className="app-title">DataScope</span>}{!mobile && platformLink}
            <Select showSearch={{filterOption:(input,option)=>!!option?.search?.includes(input.trim().toLowerCase())}}
              title={t('按空间名称、说明、个人姓名或账号搜索')} aria-label={t('切换空间')} value={orgID||undefined} style={{width:160}}
              options={[{value:'/new',search:'',label:<Space><PlusOutlined/>{t('新增空间')}</Space>}, ...organizations.map(o=>{
                const name=t(o.name);
                const owner=o.personal ? o.owner_name?.trim() || o.owner_username?.trim() : undefined;
                const label=owner ? name+'（'+owner+'）' : name;
                const search=[label,o.name,o.description,o.personal && o.owner_username || ''].join(' ').toLowerCase();
                return {value:o.id,label,search};
              })]}
              onChange={id=>{
                if(id==='/new'){setSpaceName('');setSpaceDescription('');setCreateError('');setCreatingSpace(true);return;}
                navigate(route.page==='space-settings'?'space-settings':'overview',undefined,{organization:id,database:all.find(d=>d.organization_id===id)?.id||''});
              }}/>
            {org&&<Select aria-label={t('切换数据库')} placeholder={t('选择数据库')} value={current?.id} style={{width:190}}
              options={[{value:'/new',label:<Space><PlusOutlined/>{t('新增数据库')}</Space>}, ...items.map(d=>({value:d.id,label:<Space size={6}><DatabaseIcon driver={d.driver}/>{d.name}</Space>}))]}
              onChange={id=>id==='/new'?openAddDatabase():switchDB(id)}/>}
            {!mobile && databaseHelp}
          </Space>
          {org && <Space className="workspace-chat-buttons" key={org.id}><XiaojunButton buttonRef={chatButton} org={org}/><CuteJButton organization={org.id}/></Space>}
        </Layout.Header>
        <Layout className="workspace-layout" style={{background:'transparent'}}>
        {mobile ? <Drawer title={t('工作区导航')} placement="left" size="min(320px, 90vw)" open={navOpen}
          onClose={()=>setNavOpen(false)} styles={{body:{display:'flex',flexDirection:'column',padding:0}}}>
          {navigation}
        </Drawer> : <Layout.Sider className="workspace-sidebar" theme={dark?'dark':'light'} width={184} breakpoint="lg" collapsedWidth={56} onCollapse={setSidebarCollapsed}>{navigation}</Layout.Sider>}
        <Layout.Content className={`app-content${['tables', 'actions', 'knowledge', 'views', 'sources'].includes(activePage || '') ? ' configuration-content' : ''}`} key={activePage==='overview'?'overview:'+orgID:activePage==='space-settings'?'space-settings':activePage==='audit'?'audit':dbID}>
 <AuditAccess.Provider value={!!current && can('audit.read')}>
 {current?.workbook && can('query') && ['bi-read','bi-edit','sql-workbench'].includes(activePage || '') && <WorkbookFreshness key={current.id} database={current.id} canInspect={can('raw_query')}/>}
 {activePage==='overview'&&loaded&&<Suspense fallback={<Spin/>}><WorkspaceOverview mobile={mobile} openChat={org ? ()=>chatButton.current?.click() : undefined} key={orgID} spaceID={orgID} space={org ? t(org.name) : ''} assets={items} userID={user.id} admin={user.system_admin} refresh={refresh}/></Suspense>}
 {activePage==='space-settings'&&org&&<SpaceSettings key={org.id} org={org} initialSource={route.selection==='permissions'?current?.id:undefined} permissionsTab={route.selection==='permissions'} onSectionChange={permissions=>navigate('space-settings',permissions?'permissions':undefined,{organization:org.id,database:dbID})} reload={loadOrganization}/>}
 {activePage==='database'&&<DatabaseSettings key={current?.id} db={current} onPermissions={org&&(org.owner_id===user.id||user.system_admin)?()=>navigate('space-settings','permissions',{organization:org.id,database:current?.id}):undefined} onSaved={()=>void refresh()} onRemoved={id=>{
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
 {(activePage==='bi-edit'||activePage==='bi-read')&&current&&<Suspense fallback={<Spin/>}><BI board={route.selection} key={current.id+activePage} db={current.id} editor={activePage==='bi-edit'} canConfigure={canOpen('tables')} canRead={canOpen('bi-read')}/></Suspense>}
 {activePage==='views'&&current&&<Suspense fallback={<Spin/>}><ViewManagement db={current} onSaved={()=>void refresh()}/></Suspense>}
 {activePage==='view-workbench'&&current&&<Suspense fallback={<Spin/>}><ViewWorkbench db={current} onSaved={()=>void refresh()}/></Suspense>}
 {activePage==='knowledge'&&current&&<Suspense fallback={<Spin/>}><KnowledgePage db={current} onSaved={()=>void refresh()}/></Suspense>}
 {activePage==='knowledge-workbench'&&current&&<Suspense fallback={<Spin/>}><KnowledgeWorkbench databaseID={dbID}/></Suspense>}
 {activePage==='action-workbench'&&current&&<Suspense fallback={<Spin/>}><ActionWorkbench db={current}/></Suspense>}
 {!loaded&&!error&&<Spin/>}
 {emptyWorkspace&&!activePage&&<Result icon={<DatabaseOutlined/>} title={t('当前工作区暂无可用数据源')}
  subTitle={org ? <>{t('添加数据库后，即可配置查询和动作。')}<br/>{t('要使用团队已有的数据源，请切换空间或联系空间所有者授权。')}</> : t('请联系管理员确认你的空间归属。')}/>}
 {current && !activePage && <Result status="403" title={t(titles[selectedPage])}
  subTitle={t(selectedPage === 'table' ? '查看表数据需要当前数据库的全量查询权限（raw_query）。' : '当前账号缺少此页面所需的数据库权限，请联系空间所有者或管理员。')}
  extra={selectedPage === 'table' && can('query') && <Button onClick={()=>navigate('sql-workbench')}>{t('查询工作台')}</Button>}/>}
 {error && <Alert type="error" title={error} closable={loaded} onClose={()=>setError(undefined)} action={!loaded&&<Button onClick={()=>{setError(undefined);void loadOrganization(undefined,true).catch(e=>setError(e.message));}}>{t('刷新')}</Button>}/>}
          {activePage === 'table' && (current?.workbook ? <WorkbookDataPage db={current} canEdit={can('config.write')}><DataBrowser key={dbID} driver={current?.driver} table={route.selection} onOpenTable={openTable}/></WorkbookDataPage> : <><div className="workbook-toolbar"><TableFileActions organization={orgID} onCreated={(db,table)=>{setItems(previous=>[...previous.filter(d=>d.id!==db.id),db]);navigate('table',table,{database:db.id,display:'database'});}}/></div><DataBrowser key={dbID} driver={current?.driver} table={route.selection} onOpenTable={openTable}/></>)}
          {activePage === 'sql-workbench' && <SqlWorkbench databaseID={dbID} driver={current?.driver||'sqlite'} examples={current?.sql_examples} permissions={current?.permissions||[]} businessUserID={current?.business_user_id||0} />}
          {activePage === 'actions' && current && <Actions db={current} onSaved={()=>void refresh()}/> }
          {activePage === 'tables' && <QueryConfiguration key={dbID} id={dbID} onSaved={()=>{void refresh();}} />}
          {activePage === 'mcp' && <McpManagement id={dbID} onSaved={()=>{void refresh();}} />}
        </AuditAccess.Provider></Layout.Content>
        </Layout>
      </Layout>
      <Modal title={t('新增空间')} open={creatingSpace} confirmLoading={savingSpace} okText={t('新增空间')}
        cancelButtonProps={{disabled:savingSpace}} closable={!savingSpace} maskClosable={!savingSpace}
        okButtonProps={{disabled:!spaceName.trim()}} onCancel={()=>{if(!savingSpace)setCreatingSpace(false)}} onOk={createSpace}>
        <Input autoFocus aria-label={t('空间名称')} placeholder={t('空间名称')} maxLength={80} value={spaceName} onChange={e=>setSpaceName(e.target.value)} onPressEnter={()=>void createSpace()}/>
        <label style={{display:'block',marginTop:12}}>{t('空间说明（选填）')}
          <Input.TextArea value={spaceDescription} onChange={e=>setSpaceDescription(e.target.value)} rows={3}/>
        </label>
        {createError&&<Alert type="error" title={createError}/>}
      </Modal>
      {adding && org && <AddDatabase organization={org} sources={items} onClose={()=>setAdding(false)} onAdded={db=>{setItems(previous=>previous.some(item=>item.id===db.id)?previous:[...previous,db]);navigate(db.workbook?'table':'tables',undefined,{database:db.id});setAdding(false);void refresh();}}/>}
      <SystemSettings open={settingsOpen} onClose={()=>setSettingsOpen(false)}/>
    </>
  );
}
