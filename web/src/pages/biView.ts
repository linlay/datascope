import type { Widget } from './BI';
import type { DateRange } from './biPeriods';

type Value = string | number | boolean | null;
export interface ViewChoice {widget:number; value:Value; label:string}
interface SavedChoice {source:string; value:Value; label:string}
export interface BoardView {choices:SavedChoice[]; date?:{source:string;range:DateRange}}

function sourceKey(w:Widget, index:number) {
  return JSON.stringify([w.id ?? index,w.kind,w.table,w.binding,w.grain]);
}

export function captureView(widgets:Widget[], choices:ViewChoice[], range:DateRange):BoardView {
  const date=widgets.findIndex(w=>w.kind==='date');
  return {choices:choices.map(c=>({source:sourceKey(widgets[c.widget],c.widget),value:c.value,label:c.label})),
    date:date<0 ? undefined : {source:sourceKey(widgets[date],date),range}};
}

export function restoreView(input:unknown, widgets:Widget[], shared=false) {
  const choices:ViewChoice[]=[];
  let range:DateRange|undefined;
  let skipped=0;
  if (!input || typeof input!=='object') return {choices,range,skipped};
  const saved=input as BoardView;
  const indices=new Map(widgets.map((w,i)=>[sourceKey(w,i),i]));
  for(const item of Array.isArray(saved.choices) ? saved.choices.slice(0,1600) : []) {
    const widget=indices.get(item?.source);
    const value=item?.value;
    if (widget===undefined || !['filter','chart'].includes(widgets[widget].kind) ||
        (value!==null && !['string','number','boolean'].includes(typeof value)) || (!shared && typeof item.label!=='string') ||
        choices.filter(c=>c.widget===widget).length >= (widgets[widget].kind==='chart' ? 1 : 100)) {skipped++;continue;}
    choices.push({widget,value,label:shared ? value===null ? '空值' : String(value) || '（空字符串）' : item.label});
  }
  if(saved.date) {
    const i=indices.get(saved.date.source), r=saved.date.range;
    const valid=(v:unknown)=>typeof v==='string' && /^\d{4}-\d{2}-\d{2}$/.test(v) &&
      Number.isFinite(Date.parse(v)) && new Date(v).toISOString().startsWith(v);
    if(i!==undefined && widgets[i].kind==='date' && r && valid(r.start) && valid(r.end) && r.start<=r.end)
      range={start:r.start,end:r.end,monthToDate:r.monthToDate===true && r.start.endsWith('-01') && r.start.slice(0,7)===r.end.slice(0,7)};
    else skipped++;
  }
  return {choices,range,skipped};
}
