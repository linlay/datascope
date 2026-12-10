import { useState } from 'react';
import { Alert, Button, Card, InputNumber, Modal, Space } from 'antd';
import { platformRequest } from '../api';
import { useI18n } from '../ui/preferences';

type Link = {id:string;kind:string;key:string;title?:string};
type Review = {id:string;link:string;username:string;state:string;requested:string;reviewed?:string;reviewer?:number};
type Queue = {links?:Link[];requests?:Review[]};

export function ShareReviews({database}:{database:string}){
 const t=useI18n();
 const [opened,open]=useState(false),[queue,setQueue]=useState<Queue>({}),[error,setError]=useState(''),[busy,setBusy]=useState(false);
 const [identities,setIdentities]=useState<Record<string,number>>({});
 const endpoint='/api/databases/'+encodeURIComponent(database)+'/sharing/';
 const refresh=async()=>setQueue(await platformRequest<Queue>(endpoint+'reviews'));
 async function perform(work:()=>Promise<void>){
  setBusy(true);setError('');
  try{await work();await refresh()}catch(e){setError((e as Error).message)}finally{setBusy(false)}
 }
 const decide=(r:Review,op:string)=>perform(async()=>{
  await platformRequest(endpoint+op,{method:'POST',body:JSON.stringify({request:r.id,business:identities[r.id]||0})});
 });
 const states:Record<string,string>={pending:'待审批',approved:'已批准',rejected:'已拒绝',revoked:'已撤销',removed:'成员已移除'};
 return <><Button onClick={()=>{open(true);void perform(async()=>{})}}>{t('分享申请与授权')}</Button>
 <Modal open={opened} width={680} title={t('分享申请与授权')} onCancel={()=>open(false)} footer={<Button loading={busy} onClick={()=>void perform(async()=>{})}>{t('刷新')}</Button>}>
 {error&&<Alert type="error" title={error}/>}
 {!busy&&!queue.requests?.length&&<p>{t('暂无申请')}</p>}
 {[...(queue.requests||[])].reverse().map(r=>{
  const link=queue.links?.find(l=>l.id===r.link),book=link?.kind==='workbook';
  return <Card key={r.id} size="small" title={r.username+' · '+(link?.title||link?.key||r.link)} extra={t(states[r.state]||r.state)}>
   <p>{t(book?'仅编辑此工作簿，不增加整库权限。':'批准后可查询此数据源内已开放的表，行列策略继续生效。')}</p>
   <small>{r.requested}{r.reviewed&&' → '+r.reviewed+' (#'+r.reviewer+')'}</small>
   {r.state==='pending'&&<div><Space wrap>
    {!book&&<InputNumber min={1} precision={0} placeholder={t('未绑定时填写业务身份编号')} aria-label={t('业务身份编号')} onChange={v=>setIdentities(old=>({...old,[r.id]:Number(v)||0}))}/>}
    <Button type="primary" disabled={busy} onClick={()=>void decide(r,'approve')}>{t('批准')}</Button>
    <Button disabled={busy} onClick={()=>void decide(r,'reject')}>{t('拒绝')}</Button></Space></div>}
   {book&&r.state==='approved'&&<Button disabled={busy} onClick={()=>void decide(r,'revoke')}>{t('撤销此工作簿授权')}</Button>}
  </Card>
 })}
 </Modal></>;
}
