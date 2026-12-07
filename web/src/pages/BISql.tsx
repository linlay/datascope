import { useRef, useState } from 'react';
import type { Dataset, Kind, Result, Widget } from './BI';
import { SeriesDisplay } from './BIAnalytics';
import { BIChart } from './BIChart';

export interface CardQuery {
  origin?: {board:string;version:number;widget:number};
  text?: string;
  value?: string;
  label?: string;
  series?: string;
  params?: Record<string,string>;
}

const quoted = (name: string) => '"' + name.replace(/"/g,'""') + '"';

export function starterQuery(w: Widget, ds: Dataset): CardQuery {
  const from = ds.id.split('.').map(quoted).join('.');
  if (w.kind === 'table') return { text:'SELECT * FROM '+from };
  if (w.kind === 'kpi') return { text:'SELECT COUNT(*) AS value FROM '+from, value:'value' };
  const field = quoted(ds.dimensions.find(d => d.id === w.binding)?.id ?? ds.dimensions[0].id);
  const series = w.kind === 'pivot' ? quoted(ds.dimensions.find(d => d.id === w.series)?.id ?? ds.dimensions[0].id) : '';
  return {text:'SELECT '+field+' AS label, '+(series ? series+' AS series, ' : '')+
    'COUNT(*) AS value\nFROM '+from+'\nGROUP BY '+field+(series ? ', '+series : ''),
    label:'label', value:'value', series:series ? 'series' : undefined};
}

function parameterNames(text: string) {
  // Skip quoted identifiers, string literals and comments when offering bindings.
  const tokens = text.match(/--[^\n]*|\/\*[\s\S]*?(?:\*\/|$)|'(?:''|[^'])*(?:'|$)|"(?:""|[^"])*(?:"|$)|`(?:``|[^`])*(?:`|$)|\[[^\]]*\]|:arg_[A-Za-z][A-Za-z0-9_]*/g) ?? [];
  return [...new Set(tokens.filter(t => t.startsWith(':arg_')).map(t => t.slice(1)))];
}

export function SqlSettings({query,kind,controls,update}:{query:CardQuery;kind:Kind;controls:Widget[];update:(q:CardQuery)=>void}) {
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
    <label>只读 SQL<textarea ref={editor} rows={8} spellCheck={false} value={sql}
      onChange={e=>edit(e.target.value)} maxLength={32768}/></label>
    {control && <div><label>筛选条件来源<select value={control.id} onChange={e=>setControl(e.target.value)}>
      {controls.map(c=><option key={c.id} value={c.id}>{c.binding} · {c.kind==='date'?'日期范围':'筛选器'}</option>)}
    </select></label><button type="button" onClick={insert}>在光标处插入筛选条件</button>
    <small>插入 WHERE 或 AND 后，核对条件中的目标字段。</small></div>}
    {names.map(name=><label key={name}>{':'+name}<select aria-label={':'+name} value={query.params?.[name] ?? ''} onChange={e=>{
      const params={...query.params}; if(e.target.value) params[name]=e.target.value; else delete params[name]; update({...query,params});
    }}><option value="">选择筛选器</option>{controls.map(c=><option key={c.id} value={c.id}>{c.binding} · {c.kind==='date'?'日期范围':'筛选器'}</option>)}</select></label>)}
    {kind!=='table' && <label>指标结果列<input value={query.value ?? ''} onChange={e=>update({...query,value:e.target.value})}/></label>}
    {kind!=='table' && kind!=='kpi' && <label>分组结果列<input value={query.label ?? ''} onChange={e=>update({...query,label:e.target.value})}/></label>}
    {['pivot','line','chart'].includes(kind) && <label>系列结果列<input value={query.series ?? ''} onChange={e=>update({...query,series:e.target.value})}/></label>}
  </>;
}

export function SqlOutput({kind,query,data}:{kind:Kind;query:CardQuery;data:Result}) {
  if (!data.rows.length) return <p>暂无匹配数据</p>;
  const column = (name?:string)=>data.columns.find(c=>c.toLowerCase()===name?.toLowerCase()) ?? '';
  const value=column(query.value), label=column(query.label), series=column(query.series);
  const rows=data.rows.map(r=>({value:r[value],label:r[label],series:series?r[series]:query.value ?? ''}));
  const format=(v:number)=>v.toLocaleString();
  if (kind==='kpi') return <strong className="bi-number">{rows[0].value==null?'—':String(rows[0].value)}</strong>;
  if (kind==='pie' || kind==='line' && !series) return <BIChart kind={kind} rows={rows} truncated={data.truncated}/>;
  if (kind==='pivot' || kind==='chart' || kind==='line') return <SeriesDisplay kind={kind} rows={rows} format={format}/>;
  const cols=kind==='table'?data.columns:[label,value];
  return <div className="bi-scroll"><table><thead><tr>{cols.map((c,i)=><th key={i}>{c}</th>)}</tr></thead>
    <tbody>{data.rows.map((r,i)=><tr key={i}>{cols.map((c,j)=><td key={j}>{String(r[c] ?? '—')}</td>)}</tr>)}</tbody></table></div>;
}
