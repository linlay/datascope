import { fieldLabels } from './biFieldLabels';
import { useRef, useState, type ReactNode } from 'react';
import { CodeOutlined } from '@ant-design/icons';
import type { Dataset, Kind, Result, Widget } from './BI';
import { SeriesDisplay } from './BIAnalytics';
import { BIChart } from './BIChart';

export interface CardQuery {
  title?: string;
  description?: string;
  unit?: string;
  format?: string;
  origin?: {board:string;version:number;widget:number};
  text?: string;
  value?: string;
  label?: string;
  series?: string;
  params?: Record<string,string>;
}

const quoted = (name: string) => '"' + name.replace(/"/g,'""') + '"';

export function starterQuery(w: Widget, ds: Dataset, filters: {id:string; field:string}[] = []): CardQuery {
  const from = ds.id.split('.').map(quoted).join('.');
  const params: Record<string,string> = {};
  const conditions = filters.map(({id,field}, i) => {
    const name = 'arg_control' + (i + 1);
    params[name] = id;
    return 'BI_FILTER(:'+name+', '+quoted(field)+')';
  });
  const source = ' FROM '+from+(conditions.length ? '\nWHERE '+conditions.join(' AND ') : '');
  if (w.kind === 'table') return {text:'SELECT *'+source,params};
  const metric = ds.metrics.find(m => m.id === (w.kind === 'kpi' ? w.binding : w.metric));
  const aggregate = metric?.aggregation;
  const field = metric?.id.slice(metric.id.indexOf(':')+1) ?? '';
  const expr = aggregate === 'count' ? 'COUNT(*)'
    : aggregate === 'distinct' ? 'COUNT(DISTINCT '+quoted(field)+')'
    : aggregate && ['sum','avg','min','max'].includes(aggregate) ? aggregate.toUpperCase()+'('+quoted(field)+')' : '';
  const query: CardQuery = {title:metric?.name,format:metric?.format,params,value:'value',text:''};
  if (!expr) return query;
  if (w.kind === 'kpi') return {...query,text:'SELECT '+expr+' AS value'+source};
  const groups = [w.binding,...(w.series ? [w.series] : [])].map(quoted);
  const order = w.sort || (w.series || w.kind === 'line' ? 'groupAsc' : 'metricDesc');
  const sort = order.startsWith('metric') ? expr : groups[0];
  return {...query,label:'label',series:w.series ? 'series' : undefined,
    text:'SELECT '+groups[0]+' AS label, '+(w.series ? groups[1]+' AS series, ' : '')+
      expr+' AS value'+source+'\nGROUP BY '+groups.join(', ')+
      (w.kind === 'ranking' ? '\nHAVING '+expr+' IS NOT NULL' : '')+
      '\nORDER BY '+sort+(order.endsWith('Desc') ? ' DESC' : ' ASC')+', '+groups.join(', ')+
      (w.kind === 'ranking' ? '\nLIMIT '+(w.topN || 10) : '')};
}

function parameterNames(text: string) {
  // Skip quoted identifiers, string literals and comments when offering bindings.
  const tokens = text.match(/--[^\n]*|\/\*[\s\S]*?(?:\*\/|$)|'(?:''|[^'])*(?:'|$)|"(?:""|[^"])*(?:"|$)|`(?:``|[^`])*(?:`|$)|\[[^\]]*\]|:arg_[A-Za-z][A-Za-z0-9_]*/g) ?? [];
  return [...new Set(tokens.filter(t => t.startsWith(':arg_')).map(t => t.slice(1)))];
}

export function SqlSettings({query,kind,controls,update,children}:{children?:ReactNode;query:CardQuery;kind:Kind;controls:Widget[];update:(q:CardQuery)=>void}) {
  const roles=fieldLabels(kind);
  const editor = useRef<HTMLTextAreaElement>(null);
  const [controlId,setControl] = useState('');
  const control = controls.find(w => w.id === controlId) ?? controls[0];
  const sql = query.text ?? '';
  const names = parameterNames(sql);
  function edit(text:string,params=query.params ?? {}) {
    const tokens = new Set(parameterNames(text));
    update({...query,text,origin:text===query.text?query.origin:undefined,params:Object.fromEntries(Object.entries(params).filter(([name])=>tokens.has(name)))});
  }
  function insert() {
    if (!control?.id || !editor.current) return;
    const input = editor.current;
    const name = 'arg_filter_'+control.id.replace(/[^A-Za-z0-9_]/g,'_').slice(0,36);
    const snippet = 'BI_FILTER(:'+name+', '+quoted(control.binding)+')';
    const start=input.selectionStart;
    edit(sql.slice(0,start)+snippet+sql.slice(input.selectionEnd),{...query.params,[name]:control.id});
    requestAnimationFrame(()=>{input.focus();input.setSelectionRange(start,start+snippet.length);});
  }
  return <>
    <label>业务标题<input maxLength={80} value={query.title ?? ''} onChange={e=>update({...query,title:e.target.value})}/></label>
    <label>口径说明<input maxLength={512} value={query.description ?? ''} onChange={e=>update({...query,description:e.target.value})}/></label>
    {kind !== 'table' && <>
      <label>数值格式<select value={query.format ?? ''} onChange={e=>update({...query,format:e.target.value})}>
        <option value="">原始数值</option><option value="integer">整数</option><option value="decimal2">两位小数</option>
        <option value="percent">百分比</option><option value="cny">人民币</option></select></label>
      <label>单位<input maxLength={24} value={query.unit ?? ''} onChange={e=>update({...query,unit:e.target.value})}/></label>
    </>}
    <div className="bi-sql-panel">
      <label className="bi-sql-editor">
        <span className="bi-sql-caption"><CodeOutlined aria-hidden="true"/>只读 SQL</span>
        <textarea ref={editor} rows={6} spellCheck={false} value={sql}
          onChange={e=>edit(e.target.value)} maxLength={32768}/>
      </label>
      {children}
    </div>
    {control && <div><label>筛选条件来源<select value={control.id} onChange={e=>setControl(e.target.value)}>
      {controls.map(c=><option key={c.id} value={c.id}>{c.binding} · {c.kind==='date'?'日期范围':'筛选器'}</option>)}
    </select></label><button type="button" onClick={insert}>在光标处插入筛选条件</button>
    <small>插入 WHERE 或 AND 后，核对条件中的目标字段。</small></div>}
    {names.map(name=><label key={name}>{':'+name}<select aria-label={':'+name} value={query.params?.[name] ?? ''} onChange={e=>{
      const params={...query.params}; if(e.target.value) params[name]=e.target.value; else delete params[name]; update({...query,params});
    }}><option value="">选择筛选器</option>{controls.map(c=><option key={c.id} value={c.id}>{c.binding} · {c.kind==='date'?'日期范围':'筛选器'}</option>)}</select></label>)}
    {kind!=='table' && kind!=='kpi' && <label>{roles.group}结果列<input value={query.label ?? ''} onChange={e=>update({...query,label:e.target.value})}/></label>}
    {kind!=='table' && <label>{roles.value}结果列<input value={query.value ?? ''} onChange={e=>update({...query,value:e.target.value})}/></label>}
    {['pivot','line','chart'].includes(kind) && <label>{roles.series}结果列<input value={query.series ?? ''} onChange={e=>update({...query,series:e.target.value})}/></label>}
  </>;
}

export function SqlOutput({kind,query,data,format}:{format:(v:string|number|boolean|null)=>string;kind:Kind;query:CardQuery;data:Result}) {
  if (!data.rows.length) return <p>暂无匹配数据</p>;
  const column = (name?:string)=>data.columns.find(c=>c.toLowerCase()===name?.toLowerCase()) ?? '';
  const value=column(query.value), label=column(query.label), series=column(query.series);
  const rows=data.rows.map(r=>({value:r[value],label:r[label],series:series?r[series]:query.value ?? ''}));
  if (kind==='kpi') return <strong className="bi-number">{rows[0].value==null?'—':format(rows[0].value)}</strong>;
  if (kind==='pie' || kind==='line' && !series) return <BIChart kind={kind} rows={rows} truncated={data.truncated} format={format}/>;
  if (kind==='pivot' || kind==='chart' || kind==='line') return <SeriesDisplay kind={kind} rows={rows} format={format}/>;
  const cols=kind==='table'?data.columns:[label,value];
  return <div className="bi-scroll"><table><thead><tr>{cols.map((c,i)=><th key={i}>{c}</th>)}</tr></thead>
    <tbody>{data.rows.map((r,i)=><tr key={i}>{cols.map((c,j)=><td key={j}>{kind !== 'table' && c === value && r[c] != null ? format(r[c]) : String(r[c] ?? '—')}</td>)}</tr>)}</tbody></table></div>;
}
