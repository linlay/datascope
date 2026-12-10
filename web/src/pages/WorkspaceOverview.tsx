import { useEffect, useRef, useState } from 'react';
import { Button, Empty, Input, Select, Space, Table, Tag } from 'antd';
import { BookOutlined, ReloadOutlined } from '@ant-design/icons';
import { managementCall, platformRequest, type KnowledgeSearch, type Database } from '../api';
import { DatabaseIcon } from '../components/DatabaseIcon';
import { navigate, type WorkspacePage } from '../navigation';
import { usePreferences } from '../ui/preferences';
import { useListReturn } from '../ui/listReturn';
import WorkspaceTour from './WorkspaceTour';
import './workspace-overview.css';

type Props={mobile:boolean; openChat?:()=>void; space:string; spaceID:string; assets:Database[]; userID:number; admin:boolean; refresh:()=>Promise<void>};
type Content={page:WorkspacePage;source:string;id:string;title:string;kind:string};
const contentKey=(item:Content)=>JSON.stringify([item.source,item.page,item.id]);
function status(db:Database){return !db.last_check?'尚未检查':db.last_check.failed?'检查失败':'检查成功';}

export default function WorkspaceOverview({mobile,openChat,space,spaceID,assets,userID,admin,refresh}:Props){
 const {t,language}=usePreferences();
 const list=useListReturn<{query:string; filter:string; browse:boolean; term:string; recentOnly:boolean; assetPage:number; contentPage:number}>('space:'+spaceID);
 const [query,setQuery]=useState(list.initial?.query || ''),[filter,setFilter]=useState(list.initial?.filter || ''),[busy,setBusy]=useState(false);
 const [assetPage,setAssetPage]=useState(list.initial?.assetPage || 1),[contentPage,setContentPage]=useState(list.initial?.contentPage || 1);
 const seenKey='datascope-workspace-tour-'+userID;
 const [seen,setSeen]=useState(()=>localStorage.getItem(seenKey)==='1'),[tour,setTour]=useState(false);
 const failed=assets.filter(d=>d.last_check?.failed);
 const visible=assets.filter(d=>d.name.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())&&(!filter||status(d)===filter))
  .sort((a,b)=>Number(!!b.last_check?.failed)-Number(!!a.last_check?.failed)||a.name.localeCompare(b.name,language));
 function remember(id:string) { list.remember(id,{query,filter,browse,term,recentOnly,assetPage,contentPage}); }
 const go=(page:WorkspacePage,d:Database)=>{remember(d.id);navigate(page,undefined,{organization:d.organization_id,database:d.id});};
 const can=(d:Database,p:string)=>admin||!!d.permissions?.includes(p);
 const [browse,setBrowse]=useState(list.initial?.browse || false),[content,setContent]=useState<Content[]>([]),[catalogError,setCatalogError]=useState(''),[loadingContent,setLoadingContent]=useState(false);
 const [term,setTerm]=useState(list.initial?.term || ''),[recentOnly,setRecentOnly]=useState(list.initial?.recentOnly || false);
 const historyKey='datascope-content-'+userID+'-'+(assets[0]?.organization_id || space);
 const [recent,setRecent]=useState<string[]>(()=>{
  try {const keys=JSON.parse(localStorage.getItem(historyKey)||'[]');return Array.isArray(keys)?keys:[];}catch{return [];}
 });
 useEffect(()=>{
  if(!browse)return;
  const ac=new AbortController();
  const load=async()=>{
   setContent([]);setCatalogError('');setLoadingContent(true);
   const found:Content[]=[],failed=new Set<string>();
   for(const d of assets){
    if(ac.signal.aborted)return;
    const append=(page:WorkspacePage,id:string,title:string,kind:string)=>found.push({page,id,title,kind,source:d.id});
    if(can(d,'config.read') && can(d,'view.write') && d.capabilities?.views)
     d.views?.filter(v=>v.published).forEach(v=>append('view-workbench',v.id,v.name,'视图'));
    if(admin && d.capabilities?.bi)try {
     const boards=await platformRequest<{id:string;title:string}[]>('/api/databases/'+encodeURIComponent(d.id)+'/bi/directory',{signal:ac.signal});
     boards.forEach(b=>append('bi-read',b.id,b.title,'BI 看板'));
    }catch{failed.add(d.name);}
    if(can(d,'knowledge.read') && d.capabilities?.knowledge)try{
     let cursor:string|undefined;const seen=new Set<string>();
     do {
      if(ac.signal.aborted)return;
      const batch:KnowledgeSearch=await managementCall('search_knowledge',{database_id:d.id,keyword:'',cursor});
      batch.items.forEach(k=>append('knowledge-workbench',k.id,k.name,'知识'));
      cursor=batch.next_cursor;
      if(cursor && seen.has(cursor))throw Error('重复游标');
      if(cursor)seen.add(cursor);
     }while(cursor);
    }catch{failed.add(d.name);}
   }
   if(!ac.signal.aborted){setContent(found);setLoadingContent(false);setCatalogError([...failed].join('、'));}
  };
  void load();return ()=>ac.abort();
 },[browse,assets,admin]);
 const contentRows=content.filter(item=>(!recentOnly||recent.includes(contentKey(item))) && [item.title,item.kind,item.source].join(' ').toLowerCase().includes(term.trim().toLowerCase()));
 if(recentOnly)contentRows.sort((a,b)=>recent.indexOf(contentKey(a))-recent.indexOf(contentKey(b)));
 function openContent(item:Content){
  remember(contentKey(item));
  const key=contentKey(item),next=[key,...recent.filter(k=>k!==key)].slice(0,30);
  setRecent(next);try{localStorage.setItem(historyKey,JSON.stringify(next));}catch{}
  navigate(item.page,item.id,{organization:assets.find(d=>d.id===item.source)?.organization_id,database:item.source,
   ...(item.page==='view-workbench'?{mode:'business',published:'1'}:{})});
 }
 function shortcut(d:Database){
  const choices:[boolean,WorkspacePage,string][]=[
   [!!d.workbook&&can(d,'raw_query'),'table','打开工作簿'],[can(d,'query'),'sql-workbench','查询数据'],
   [can(d,'raw_query'),'table','表数据'],[can(d,'config.read')||can(d,'grant'),'database','查看配置'],
   [can(d,'knowledge.read'),'knowledge-workbench','知识工作台'],[can(d,'action.write'),'action-workbench','动作工作台'],
   [can(d,'knowledge.write'),'knowledge','知识配置'],[can(d,'mcp.write'),'mcp','MCP 配置'],[can(d,'audit.read'),'audit','操作日志'],
  ];
  const match=choices.find(([allowed])=>allowed);
  return match?<Button type="link" onClick={()=>go(match[1],d)}>{t(match[2])} →</Button>:'—';
 }
 const assetsHeading=useRef<HTMLHeadingElement>(null);
 function showFailures(){
  setQuery('');setFilter('检查失败');setAssetPage(1);
  assetsHeading.current?.focus();
  assetsHeading.current?.scrollIntoView({block:'start'});
 }
 const openTour=()=>{localStorage.setItem(seenKey,'1');setSeen(true);setTour(true)};
 return <section ref={list.root} className="ws-overview">
  <header className="ws-banner"><div><small>{space}</small><h1>{t('空间工作台')}</h1>
   <Button href={import.meta.env.BASE_URL+'business.html'}>{t('业务工作台')}</Button>
   <Button aria-label={t(!seen||!assets.length?'了解 DataScope 工作流程':'系统导览')} icon={<BookOutlined/>} type={!assets.length?'primary':'default'} onClick={openTour}>{t(!seen||!assets.length?'了解 DataScope 工作流程':'系统导览')}</Button></div>
   <dl>{[['可见数据源',assets.length],['已启用 MCP',assets.filter(d=>d.mcp_enabled).length],['最近检查失败',failed.length]].map(([label,n])=><div key={label}><dt>{t(String(label))}</dt><dd>{label==='最近检查失败' && failed.length>0
    ? <button className="ws-failed-count" aria-label={t('筛选检查失败的数据源（{count}）',{count:failed.length})} onClick={showFailures}>{failed.length.toLocaleString(language)} ↗</button>
    : n.toLocaleString(language)}</dd></div>)}</dl></header>
  <section className="ws-assets"><header><h2 tabIndex={-1} ref={assetsHeading}>{t('空间资产')}{filter==='检查失败' && <small>{t('检查失败')} · {visible.length}</small>}</h2><Space wrap>
   <Input allowClear value={query} aria-label={t('搜索资产名称')} placeholder={t('搜索资产名称')} onChange={e=>{setQuery(e.target.value);setAssetPage(1);}}/>
   <Select value={filter} aria-label={t('最近检查')} onChange={value=>{setFilter(value);setAssetPage(1);}} options={['','检查失败','检查成功','尚未检查'].map(v=>({value:v,label:t(v||'全部检查结果')}))}/>
   <Button loading={busy} icon={<ReloadOutlined/>} onClick={async()=>{setBusy(true);try{await refresh()}finally{setBusy(false)}}}>{t('刷新')}</Button>
  </Space></header>
  <Table<Database> rowKey="id" size="small" dataSource={visible} scroll={mobile?undefined:{x:640}} tableLayout={mobile?'fixed':undefined} pagination={{current:assetPage,onChange:setAssetPage,pageSize:8,hideOnSinglePage:true}}
   onRow={d=>({'data-return-id':d.id} as React.HTMLAttributes<HTMLElement>)} locale={{emptyText:<Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t(assets.length?'没有匹配的资产':'当前工作区暂无可用数据源')}/>}} columns={[
    {title:t('数据源'),render:(_,d)=><><Space><DatabaseIcon driver={d.driver}/><strong>{d.name}</strong></Space>{mobile && <small className="ws-source-meta">{d.workbook?t('工作簿'):d.driver} · MCP {t(d.mcp_enabled?'已启用':'未启用')}</small>}</>},
    {title:t('类型'),hidden:mobile,render:(_,d)=>d.workbook?t('工作簿'):d.driver},
    {title:t('最近检查'),render:(_,d)=><div><Tag color={d.last_check?.failed?'red':d.last_check?'green':undefined}>{t(status(d))}</Tag>
     {d.last_check&&<time dateTime={d.last_check.at}>{new Date(d.last_check.at).toLocaleString(language)}</time>}
     {d.last_check?.failed&&can(d,'config.read')&&<Button size="small" type="link" onClick={()=>go('database',d)}>{t('排查连接')}</Button>}</div>},
    {title:'MCP',hidden:mobile,render:(_,d)=>t(d.mcp_enabled?'已启用':'未启用')},{title:t('操作'),render:(_,d)=>shortcut(d)}
   ]}/>
  </section>
  <section className="ws-assets"><header><h2>{t('已发布内容')}</h2><Button onClick={()=>setBrowse(v=>!v)}>{t(browse?'收起目录':'浏览目录')}</Button></header>
   {browse && <><Space><Input allowClear placeholder={t('搜索')} value={term} onChange={e=>{setTerm(e.target.value);setContentPage(1);}}/>
    <Button type={recentOnly?'primary':'default'} onClick={()=>{setRecentOnly(v=>!v);setContentPage(1);}}>{t('最近打开')}</Button></Space>
    {catalogError && <p role="alert">{t('部分目录加载失败')} · {catalogError}</p>}
    <Table<Content> loading={loadingContent} size="small" rowKey={contentKey} dataSource={contentRows} onRow={item=>({'data-return-id':contentKey(item)} as React.HTMLAttributes<HTMLElement>)} pagination={{current:contentPage,onChange:setContentPage,pageSize:8,hideOnSinglePage:true}} columns={[
     {title:t('名称'),render:(_,item)=><Button type="link" onClick={()=>openContent(item)}>{item.title}</Button>},
     {title:t('类型'),render:(_,item)=>t(item.kind)},{title:t('数据源'),render:(_,item)=>assets.find(d=>d.id===item.source)?.name},
    ]}/></>}
  </section>
  {tour&&<WorkspaceTour openChat={openChat} close={()=>setTour(false)}/>}
 </section>
}
