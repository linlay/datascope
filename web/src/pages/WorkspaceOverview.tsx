import { useState } from 'react';
import { Button, Empty, Input, Select, Space, Table, Tag } from 'antd';
import { BookOutlined, ReloadOutlined } from '@ant-design/icons';
import type { Database } from '../api';
import { DatabaseIcon } from '../components/DatabaseIcon';
import { navigate, type WorkspacePage } from '../navigation';
import { usePreferences } from '../ui/preferences';
import WorkspaceTour from './WorkspaceTour';
import './workspace-overview.css';

type Props={openChat?:()=>void; space:string; assets:Database[]; userID:number; admin:boolean; refresh:()=>Promise<void>};
function status(db:Database){return !db.last_check?'尚未检查':db.last_check.failed?'检查失败':'检查成功';}

export default function WorkspaceOverview({openChat,space,assets,userID,admin,refresh}:Props){
 const {t,language}=usePreferences();
 const [query,setQuery]=useState(''),[filter,setFilter]=useState(''),[busy,setBusy]=useState(false);
 const seenKey='datascope-workspace-tour-'+userID;
 const [seen,setSeen]=useState(()=>localStorage.getItem(seenKey)==='1'),[tour,setTour]=useState(false);
 const failed=assets.filter(d=>d.last_check?.failed);
 const visible=assets.filter(d=>d.name.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())&&(!filter||status(d)===filter))
  .sort((a,b)=>Number(!!b.last_check?.failed)-Number(!!a.last_check?.failed)||a.name.localeCompare(b.name,language));
 const go=(page:WorkspacePage,d:Database)=>navigate(page,undefined,{organization:d.organization_id,database:d.id});
 const can=(d:Database,p:string)=>admin||!!d.permissions?.includes(p);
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
 const openTour=()=>{localStorage.setItem(seenKey,'1');setSeen(true);setTour(true)};
 return <section className="ws-overview">
  <header className="ws-banner"><div><small>{space}</small><h1>{t('空间工作台')}</h1>
   <Button icon={<BookOutlined/>} type={!seen||!assets.length?'primary':'default'} onClick={openTour}>{t(!seen||!assets.length?'了解 DataScope 工作流程':'系统导览')}</Button></div>
   <dl>{[['可见数据源',assets.length],['已启用 MCP',assets.filter(d=>d.mcp_enabled).length],['最近检查失败',failed.length]].map(([label,n])=><div key={label}><dt>{t(String(label))}</dt><dd>{n.toLocaleString(language)}</dd></div>)}</dl></header>
  <section className="ws-assets"><header><h2>{t('空间资产')}</h2><Space wrap>
   <Input allowClear value={query} aria-label={t('搜索资产名称')} placeholder={t('搜索资产名称')} onChange={e=>setQuery(e.target.value)}/>
   <Select value={filter} aria-label={t('最近检查')} onChange={setFilter} options={['','检查失败','检查成功','尚未检查'].map(v=>({value:v,label:t(v||'全部检查结果')}))}/>
   <Button loading={busy} icon={<ReloadOutlined/>} onClick={async()=>{setBusy(true);try{await refresh()}finally{setBusy(false)}}}>{t('刷新')}</Button>
  </Space></header>
  <Table<Database> rowKey="id" size="small" dataSource={visible} scroll={{x:640}} pagination={{pageSize:8,hideOnSinglePage:true}}
   locale={{emptyText:<Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t(assets.length?'没有匹配的资产':'当前工作区暂无可用数据源')}/>}} columns={[
    {title:t('数据源'),render:(_,d)=><Space><DatabaseIcon driver={d.driver}/><strong>{d.name}</strong></Space>},
    {title:t('类型'),render:(_,d)=>d.workbook?t('工作簿'):d.driver},
    {title:t('最近检查'),render:(_,d)=><div><Tag color={d.last_check?.failed?'red':d.last_check?'green':undefined}>{t(status(d))}</Tag>
     {d.last_check&&<time dateTime={d.last_check.at}>{new Date(d.last_check.at).toLocaleString(language)}</time>}
     {d.last_check?.failed&&can(d,'config.read')&&<Button size="small" type="link" onClick={()=>go('database',d)}>{t('排查连接')}</Button>}</div>},
    {title:'MCP',render:(_,d)=>t(d.mcp_enabled?'已启用':'未启用')},{title:t('操作'),render:(_,d)=>shortcut(d)}
   ]}/>
  </section>
  {tour&&<WorkspaceTour openChat={openChat} close={()=>setTour(false)}/>}
 </section>
}
