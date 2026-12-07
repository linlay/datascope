import { createContext, useContext, useEffect, useState } from 'react';
import { platformRequest } from '../api';
import { navigate } from '../navigation';

export const AuditAccess=createContext(false);
export function RequestTrace({id,database}:{id?:string;database:string}){
 const allowed=useContext(AuditAccess);
 if(!id) return null;
 return <small> 请求 ID <code>{id}</code> {allowed && <button onClick={()=>navigate('audit',undefined,{database,scope:database,requestId:id})}>查看调用日志</button>}</small>;
}

type Sync={title:string;at:string;stale:boolean};
export function WorkbookFreshness({database,canInspect}:{database:string;canInspect:boolean}){
 const [rows,setRows]=useState<Sync[]>([]),[error,setError]=useState(''),[reload,refresh]=useState(0);
 useEffect(()=>{
  const ac=new AbortController();
  platformRequest<Sync[]>('/api/databases/'+encodeURIComponent(database)+'/freshness',{signal:ac.signal})
    .then(items=>{if(!ac.signal.aborted){setRows(items);setError('');}})
    .catch(e=>{if(!ac.signal.aborted)setError(e.message);});
  return ()=>ac.abort();
 },[database,reload]);
 return <aside aria-label="工作簿同步状态">{rows.map((r,i)=><p key={i} role={r.stale?'alert':undefined}>
  {r.title} · 最近成功同步 {r.at?new Date(r.at).toLocaleString():'暂无时间记录'}{r.stale && ' · 最近同步失败，查询使用上次成功的数据'}
 </p>)}{error && <p role="alert">{error}</p>}<button onClick={()=>refresh(n=>n+1)}>刷新同步状态</button>
 {canInspect && <button onClick={()=>navigate('table',undefined,{database,display:'database'})}>查看工作簿</button>}</aside>;
}
