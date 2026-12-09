import { useEffect, useState } from 'react';
import { Alert, Button, Card, Empty, Modal, Select, Skeleton, Space, Table, Tag, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { managementCall } from '../api';
import type { Organization } from '../components/Organizations';
import { navigate } from '../navigation';
import { usePreferences } from '../ui/preferences';

interface Issue {
 kind:'source'|'oidc'|'owner'|'quota'; organization?:Organization;
 source?:{id:string;name:string;organization_id:string}; last?:string; count?:number; bytes?:number;
}
interface Summary {
 teams:number;personal:number;sources:number;checked:number;failed:number;as_of:string;start:string;
 source_limit:number;byte_limit:number;issues:Issue[];
 activity:null|{users:number;success:number;failed:number;trend:number[]};
}
const issueCopy={
 source:['数据源连续检查失败','排查连接'],oidc:['OIDC 登录失败集中出现','查看认证日志'],
 owner:['团队所有者已停用','交接所有权'],quota:['空间登记配额已满','核对配额']
};
function LoginChart({data,hours}:{data:Summary & {activity:NonNullable<Summary["activity"]>};hours:number}){
 const {t,language}=usePreferences();
 const values=data.activity.trend;
 const peak=Math.max(...values,1);
 const step=peak<=4?1:Math.ceil(peak/4);
 const max=step*4;
 const x=(i:number)=>42+i*524/Math.max(1,values.length-1);
 const y=(n:number)=>152-122*n/max;
 const points=values.map((n,i)=>x(i)+','+y(n)).join(' ');
 const label=(i:number)=>{
  const date=new Date(Date.parse(data.start)+i*(hours===24?1:24)*3600000);
  return hours===24?date.toLocaleTimeString(language,{hour:'2-digit',minute:'2-digit',hour12:false}):date.toLocaleDateString(language,{month:'numeric',day:'numeric'});
 };
 return <svg viewBox="0 0 600 188" className="platform-trend" role="img" aria-label={t('平台登录趋势')+' · '+(data.activity.success+data.activity.failed)}>
  <defs><linearGradient id="trend-fill" x1="0%" y1="0%" x2="0%" y2="100%"><stop stopColor="var(--chart)" stopOpacity=".32"/><stop offset="1" stopColor="var(--chart)" stopOpacity=".02"/></linearGradient></defs>
  {[0,1,2,3,4].map(i=><g key={i}><line x1="42" x2="566" y1={y(i*step)} y2={y(i*step)} stroke="currentColor" strokeDasharray="3 5" opacity=".24"/><text x="34" y={y(i*step)+4} textAnchor="end">{i*step}</text></g>)}
  <polygon points={'42,152 '+points+' 566,152'} fill="url(#trend-fill)"/><polyline points={points} fill="none" stroke="var(--chart)" strokeWidth="3" strokeLinejoin="round"/>
  {values.map((v,i)=><circle key={i} cx={x(i)} cy={y(v)} r="5" fill="transparent"><title>{label(i)+' · '+v}</title></circle>)}
  {(hours===24?[0,6,12,18,23]:[0,2,4,6]).map(i=><text key={i} x={x(i)} y="176" textAnchor="middle">{label(i)}</text>)}
 </svg>;
}

export function PlatformDashboard({enter}:{enter:(org:string,db?:string)=>Promise<void>}){
 const {t,language}=usePreferences();
 const [hours,setHours]=useState(24),[revision,setRevision]=useState(0);
 const [snapshot,setSnapshot]=useState<{data:Summary;hours:number}>(),[error,setError]=useState('');
 const [loading,setLoading]=useState(true);
 const data=snapshot?.data;
 const [quota,setQuota]=useState<Issue>();
 const refresh=()=>setRevision(v=>v+1);
 useEffect(()=>{
  let current=true;setLoading(true);setError('');
  managementCall<Summary>('platform_dashboard',{window_hours:hours})
   .then(data=>{if(current)setSnapshot({data,hours})})
   .catch(e=>{if(current)setError(e.message)})
   .finally(()=>{if(current)setLoading(false)});
  return ()=>{current=false};
 },[hours,revision]);
 const format=(n:number)=>n.toLocaleString(language);
 const recent=(v:string)=>new Date(v).toLocaleString(language,{month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit'});
 const checkCounts=data?[data.checked,data.failed,data.sources-data.checked-data.failed]:[];
 const attempts=data?.activity?data.activity.success+data.activity.failed:0;
 const open=(item:Issue)=>{
  if(item.kind==='source'&&item.source)void enter(item.source.organization_id,item.source.id);
  if(item.kind==='owner' && item.organization)navigate('space-settings','permissions',{organization:item.organization.id,database:''});
  if(item.kind==='quota')setQuota(item);
  if(item.kind==='oidc'&&data)navigate('platform-audit',undefined,{kind:'auth.login',tool:'oidc',status:'failed',scope:'__platform__',from:new Date(Date.parse(data.as_of)-15*60000).toISOString(),to:data.as_of});
 };
 const issueList = data && (<Card className={data.issues.length ? 'platform-issues platform-priority' : 'platform-issues'} title={t('待处理事项')} extra={<span className="platform-issue-count">{format(data.issues.length)}</span>}><Table<Issue> dataSource={data.issues} rowKey={v=>[v.kind,v.organization?.id,v.source?.id].join('/')} scroll={{x:680}} pagination={{pageSize:8,hideOnSinglePage:true}} locale={{emptyText:<Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t(data.activity?'当前没有待处理事项':'暂无已知事项，登录统计暂不可用')}/>}} columns={[
    {title:t('级别'),render:(_,v)=>['source','oidc'].includes(v.kind)?<Tag color="red">{t('高')}</Tag>:<Tag color="orange">{t('中')}</Tag>},
    {title:t('事项'),render:(_,v)=>t(issueCopy[v.kind][0])},
    {title:t('影响范围'),render:(_,v)=>v.source?.name??(v.organization?.personal?t('个人空间')+' · '+v.organization.owner_username:v.organization?.name)??t('平台 OIDC 登录')},
    {title:t('最近发现'),render:(_,v)=>v.last?recent(v.last):t('当前状态')},
    {title:t('操作'),render:(_,v)=><Button type="link" onClick={()=>open(v)}>{t(issueCopy[v.kind][1])} →</Button>}
   ]}/></Card>);
 return <>
  <div className="platform-heading"><Typography.Title level={2}>{t('平台运行总览')}</Typography.Title>
   <Space wrap>{data&&<Typography.Text type="secondary">{snapshot?.hours!==hours && t(snapshot?.hours===24?'近 24 小时':'近 7 天')+' · '}{t('更新于')} {recent(data.as_of)}</Typography.Text>}
   <Select aria-label={t('统计周期')} value={hours} onChange={setHours} options={[{value:24,label:t('近 24 小时')},{value:168,label:t('近 7 天')}]}/>
   <Button aria-label={t('刷新')} title={t('刷新')} icon={<ReloadOutlined/>} loading={loading} onClick={refresh}/></Space></div>
  {error && <Alert type="error" title={error} action={<Button onClick={refresh}>{t('刷新')}</Button>}/>}
  {!data ? !error && <Skeleton active/> : <div className="platform-summary-grid" data-issues={!!data.issues.length}>
   {!!data.issues.length && issueList}
   <div className="platform-kpis">{[
    [t('团队空间'),format(data.teams)],[t('个人空间'),format(data.personal)],[t('已登记数据源'),format(data.sources)],
    [t('活跃用户'),data.activity?format(data.activity.users):'—'],[t('登录成功率'),attempts&&data.activity?(data.activity.success/attempts).toLocaleString(language,{style:'percent',maximumFractionDigits:1}):'—']
   ].map(([label,value])=><div key={label} title={label===t('活跃用户')?t('周期内成功登录的去重平台用户'):undefined}><span>{label}</span><strong>{value}</strong></div>)}</div>
   <Card className="platform-activity" title={t('平台登录趋势')} extra={<Typography.Text type="secondary">{t('登录次数')}</Typography.Text>}>{data.activity?<LoginChart data={{...data,activity:data.activity}} hours={snapshot!.hours}/>:<Alert type="warning" title={t('登录统计暂不可用')}/>}</Card>
    <Card className="platform-health" title={t('数据源最近检查结果')}><div className="platform-checks"><div className="platform-ring" style={{background:data.sources?`conic-gradient(var(--checked) 0 ${100*data.checked/data.sources}%,var(--failed) 0 ${100*(data.checked+data.failed)/data.sources}%,var(--unobserved) 0)`:'var(--unobserved)'}}><strong>{format(data.sources)}</strong></div>
    <dl>{['检查成功','检查失败','暂无结果'].map((label,i)=><div key={label}><dt><i style={{background:['var(--checked)','var(--failed)','var(--unobserved)'][i]}}/>{t(label)}</dt><dd>{format(checkCounts[i])}</dd></div>)}</dl></div></Card>
   {!data.issues.length && issueList}
  </div>}
  {quota&&data&&<Modal open title={t('核对配额')} onCancel={()=>setQuota(undefined)} footer={<Button onClick={()=>{if(quota.organization)void enter(quota.organization.id)}}>{t('进入工作区')}</Button>}>
   <h3>{quota.organization?.name}</h3><p>{t('已登记数据源')}　{quota.count??0} / {data.source_limit}</p>
   <p>{t('累计登记容量')}　{format(quota.bytes??0)} / {format(data.byte_limit)} B</p></Modal>}
 </>;
}
