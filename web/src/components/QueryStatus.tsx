import { createContext, useContext, useEffect, useState } from 'react';
import { Button } from 'antd';
import { DownOutlined, FileExcelOutlined, ReloadOutlined } from '@ant-design/icons';
import './workbook-freshness.css';
import { platformRequest } from '../api';
import { navigate } from '../navigation';

export const AuditAccess=createContext(false);
export function RequestTrace({id,database}:{id?:string;database:string}){
 const allowed=useContext(AuditAccess);
 if(!id) return null;
 return <small> 请求 ID <code>{id}</code> {allowed && <button onClick={()=>navigate('audit',undefined,{database,scope:database,requestId:id})}>查看调用日志</button>}</small>;
}

type Sync = { title: string; at: string; stale: boolean };

export function WorkbookFreshness({ database, canInspect }: { database: string; canInspect: boolean }) {
 const [rows, setRows] = useState<Sync[]>([]);
 const [error, setError] = useState('');
 const [loading, setLoading] = useState(true);
 const [reload, refresh] = useState(0);

 useEffect(() => {
  const ac = new AbortController();
  setLoading(true);
  platformRequest<Sync[]>('/api/databases/' + encodeURIComponent(database) + '/freshness', { signal: ac.signal })
   .then(items => {
    if (!ac.signal.aborted) {
     setRows(items);
     setError('');
    }
   })
   .catch(e => { if (!ac.signal.aborted) setError(e.message); })
   .finally(() => { if (!ac.signal.aborted) setLoading(false); });
  return () => ac.abort();
 }, [database, reload]);

 const failed = rows.filter(row => row.stale).length;
 return <aside className="workbook-freshness" aria-label="工作簿同步状态">
  <details>
   <summary>
    <FileExcelOutlined className="freshness-file-icon" />
    <strong>工作簿同步</strong>
    {(rows.length > 0 || (!loading && !error)) && <span>{rows.length} 个工作簿</span>}
    <DownOutlined className="freshness-chevron" />
   </summary>
   <div className="freshness-list">
    {rows.length > 0 && <small>最近成功同步</small>}
    {rows.map((row, i) => <div className="freshness-row" key={i}>
     <span>{row.title}</span>
     <span>{row.at ? new Date(row.at).toLocaleString() : '暂无时间记录'}</span>
     {row.stale && <small>最近同步失败，查询使用上次成功的数据</small>}
    </div>)}
    {!rows.length && <span>{loading ? '正在读取同步状态…' : error ? '同步状态暂不可用' : '暂无工作簿'}</span>}
   </div>
  </details>
  <div className="freshness-actions">
   <Button type="text" size="small" icon={<ReloadOutlined />} loading={loading} onClick={() => refresh(n => n + 1)}>刷新同步状态</Button>
   {canInspect && <Button size="small" onClick={() => navigate('table', undefined, { database, display: 'database' })}>查看工作簿</Button>}
  </div>
  {!!failed && <div className="freshness-warning" role="alert">{failed} 个工作簿最近同步失败，查询使用上次成功的数据</div>}
  {error && <div className="freshness-warning" role="alert">{error}</div>}
 </aside>;
}
