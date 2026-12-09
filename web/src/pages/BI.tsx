import { fieldLabels, calculationNames } from './biFieldLabels';
import { Modal } from 'antd';
import { useI18n } from '../ui/preferences';
import { RequestTrace } from '../components/QueryStatus';
import { platformRequest } from '../api';
import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { captureView, restoreView, type BoardView } from './biView';
import { navigate, readRoute, routeHash, useNavigationBlocker } from '../navigation';
import {
  CalendarOutlined,
  PartitionOutlined,
  BarChartOutlined,
  PieChartOutlined,
  LineChartOutlined,
  FilterOutlined,
  FundOutlined,
  OrderedListOutlined,
  TableOutlined,
  ProfileOutlined,
  HolderOutlined,
  EditOutlined,
  ArrowLeftOutlined,
  ArrowRightOutlined,
  DeleteOutlined,
  ColumnWidthOutlined,
  AppstoreAddOutlined,
} from '@ant-design/icons';
import { DateControls, SeriesDisplay } from './BIAnalytics';
import { defaultRange, priorRange, type DateRange } from './biPeriods';
import { BIChart } from './BIChart';
import { mockResult, sampleDataset } from './biMock';
import { SqlSettings, SqlOutput, starterQuery, type CardQuery } from './BISql';
import './bi.css';

export type Kind =
  'date' | 'pivot' | 'filter' | 'kpi' | 'chart' | 'ranking' | 'summary' | 'pie' | 'line' | 'table';
type WidgetWidth = 'full' | 'half' | 'quarter';
export interface Widget {
  query?: CardQuery;
  width?: WidgetWidth;
  id?: string;
  targets?: string[];
  table?: string;
  filterFields?: Record<string, string>;
  kind: Kind;
  binding: string;
  metric?: string;
  series?: string;
  compare?: string;
  preset?: string;
  grain?: string;
  seriesGrain?: string;
  axis?: string;
  missing?: string;
  sort?: string;
  topN?: number;
}
const themes = { default: '跟随控制台', ocean: '海蓝', amber: '暖砂', night: '深夜' };
type Theme = keyof typeof themes;
interface Page {
  theme?: Theme;
  table?: string;
  title: string;
  widgets: Widget[];
}
// Old pages have no widget IDs. Assign missing IDs once on load or insertion
// so an explicit scope follows its cards through subsequent layout changes.
function withWidgetIDs(page: Page): Page {
  const used = new Set(page.widgets.map(w => w.id));
  let next = 1;
  return { ...page, widgets: page.widgets.map(w => {
    if (w.id) return w;
    while (used.has('widget-' + next)) next++;
    const id = 'widget-' + next++;
    used.add(id);
    return { ...w, id };
  }) };
}
function linkedField(source: Widget, target: Widget, defaultTable?: string) {
  if (source.targets && !source.targets.includes(target.id ?? '')) return '';
  if (source.query) return '';
  if (target.query) return Object.entries(target.query.params ?? {}).find(([,id])=>id===source.id)?.[0] ?? '';
  const mapped = source.id && target.filterFields?.[source.id];
  if (source.id && mapped !== undefined) return mapped;
  return (source.table || defaultTable) === (target.table || defaultTable) ? source.binding : '';
}
interface Choice {
  dataType?: string;
  id: string;
  name: string;
  unit?: string;
  aggregation?: string;
  dateEligible?: boolean;
  role?: string;
  defaultAggregation?: string;
  format?: string;
  legacyOnly?: boolean;
}
const numberFormats: Record<string, Intl.NumberFormat> = {
  integer: new Intl.NumberFormat(undefined, {maximumFractionDigits: 0}),
  decimal2: new Intl.NumberFormat(undefined, {minimumFractionDigits: 2, maximumFractionDigits: 2}),
  percent: new Intl.NumberFormat(undefined, {style: 'percent', maximumFractionDigits: 2}),
  cny: new Intl.NumberFormat(undefined, {style: 'currency', currency: 'CNY'}),
};
function displayValue(value: unknown, format?: string) {
  if (value == null) return '—';
  if (format === 'isoDate' || format === 'yearMonth') {
    const raw = String(value);
    return /^\d{4}-\d{2}-\d{2}(?:$|[ T])/.test(raw) ? raw.slice(0, format === 'isoDate' ? 10 : 7) : raw;
  }
  const formatter = format && numberFormats[format];
  if (formatter && typeof value === 'string' && /^-?\d{16,}$/.test(value)) return formatter.format(BigInt(value));
  return formatter && value !== '' && Number.isFinite(Number(value)) ? formatter.format(Number(value)) : String(value);
}
function pieWarning(metric?: Choice): string {
  switch (metric?.aggregation) {
    case 'count':
    case 'sum':
      return '';
    case 'avg':
      return '分组平均值不能相加得到总体平均值。';
    case 'min':
    case 'max':
      return '分组极值不能相加得到总体极值。';
    case 'distinct':
      return '同一对象可能出现在多个分组，分组去重后再相加会重复计算。';
    default:
      return '尚未确认该指标可按分组相加。';
  }
}
export interface Dataset {
  id: string;
  name: string;
  dimensions: Choice[];
  metrics: Choice[];
}
function VersionDiff({previous,current,model}:{previous:Page;current:Page;model:Model}) {
  const before=withWidgetIDs(previous).widgets, after=current.widgets;
  const rows:string[]=[];
  const names: Record<string,string>={kind:'图表类型',binding:'绑定字段',metric:'指标',series:'系列',table:'数据表',width:'宽度',
    compare:'对比周期',preset:'日期范围',grain:'分组粒度',seriesGrain:'系列粒度',axis:'横轴',sort:'排序',missing:'缺失值',
    topN:'排名数量',targets:'筛选范围',filterFields:'跨表映射',query:'SQL 配置'};
  const describe=(page:Page,card:Widget,key:string,value:unknown):string => {
    const source=model.datasets.find(ds=>ds.id===(card.table || page.table)) ?? model;
    if (key==='kind') return labels[value as Kind];
    if (key==='targets' && Array.isArray(value)) {
      return value.map(id=>{
        const target=page.widgets.find(w=>w.id===id);
        return target ? target.query?.title || labels[target.kind]+' '+(page.widgets.indexOf(target)+1) : String(id);
      }).join('、') || '无';
    }
    if (value && typeof value==='object') return Object.entries(value).sort(([a],[b])=>a.localeCompare(b))
      .map(([k,v])=>k+' → '+String(v)).join('、');
    if (typeof value==='string') return [...source.dimensions,...source.metrics].find(c=>c.id===value)?.name ?? value;
    return value == null ? '默认' : String(value);
  };
  for (const [i,w] of after.entries()) {
    const oldIndex=before.findIndex(card=>card.id===w.id), old=before[oldIndex];
    const roles=fieldLabels(w.kind);
    const title=w.query?.title || labels[w.kind]+' '+(i+1);
    if (!old) {rows.push('新增 '+title);continue;}
    if (oldIndex!==i) rows.push(title+'：位置 '+(oldIndex+1)+' → '+(i+1));
    for(const k of Object.keys(names) as (keyof Widget)[]){
      if(k==='query' && old.query && w.query) {
        const fields={title:'业务标题',unit:'单位',description:'口径说明',format:'数值格式',text:'SQL 语句',
          value:roles.value+'结果列',label:roles.group+'结果列',series:roles.series+'结果列',params:'参数绑定',origin:'复用来源'};
        for(const field of Object.keys(fields) as (keyof CardQuery)[]) {
          const a=describe(previous,old,field,old.query[field]), b=describe(current,w,field,w.query[field]);
          if(a!==b) rows.push(title+' · '+fields[field]+'：'+a+' → '+b);
        }
        continue;
      }
      const a=k==='query' ? old.query ? '自定义 SQL' : '字段绑定' : describe(previous,old,k,old[k]);
      const b=k==='query' ? w.query ? '自定义 SQL' : '字段绑定' : describe(current,w,k,w[k]);
      if(a!==b) rows.push(title+' · '+(({binding:roles.group || names.binding,metric:roles.value,series:roles.series} as Record<string,string>)[k] || names[k])+'：'+a+' → '+b);
    }
  }
  before.filter(old=>!after.some(w=>w.id===old.id)).forEach(w=>rows.push('移除 '+(w.query?.title || labels[w.kind])));
  return <ul>{rows.length ? rows.map((r,i)=><li key={i}>{r}</li>) : <li>组件配置一致</li>}</ul>;
}
interface Model {
  previewIssue?: string;
  boards?: {id:string;title:string;version:number}[];
  versions?:number[];
  consumers?:string[];
  hasSeries?: boolean;
  hasOptions?: boolean;
  hasDetails?: boolean;
  hasLines?: boolean;
  hasDate?: boolean;
  dateName?: string;
  modelWarning?: string;
  datasets: Dataset[];
  name: string;
  filter: string;
  dimensions: Choice[];
  metrics: Choice[];
  state: { revision: number; version: number; draft?: Page; published?: Page };
}
type Row = Record<string, string | number | boolean | null>;
export interface Result {
  rows: Row[];
  columns: string[];
  truncated: boolean;
}
const labels: Record<Kind, string> = {
  date: '日期范围',
  pivot: '数据透视表',
  filter: '筛选器',
  kpi: '指标卡',
  chart: '柱状图',
  pie: '饼图',
  line: '折线图',
  ranking: '排行榜',
  summary: '分组汇总表',
  table: '明细表',
};
const icons = {
  date: CalendarOutlined,
  pivot: PartitionOutlined,
  filter: FilterOutlined,
  kpi: FundOutlined,
  chart: BarChartOutlined,
  pie: PieChartOutlined,
  line: LineChartOutlined,
  ranking: OrderedListOutlined,
  summary: ProfileOutlined,
  table: TableOutlined,
};
function grouped(kind: Kind) {
  return (
    kind === 'pivot' ||
    kind === 'chart' ||
    kind === 'pie' ||
    kind === 'line' ||
    kind === 'ranking' ||
    kind === 'summary'
  );
}
function widthClass(kind: Kind, width?: WidgetWidth) {
  if (width) return 'bi-' + width;
  return grouped(kind) || kind === 'table' ? 'bi-wide' : '';
}
const widthSteps: WidgetWidth[] = ['quarter', 'half', 'full'];
const widthNames = { quarter: '1/4 行', half: '1/2 行', full: '整行' };

function ResizeHandle({ onPreview, onCommit, disabled }: {
  onPreview: (width?: WidgetWidth) => void;
  onCommit: (width: WidgetWidth) => void;
  disabled: boolean;
}) {
  const gesture = useRef<{ pointer: number; x: number; start: number; sizes: number[]; widths: WidgetWidth[] }>();
  function measure(handle: HTMLElement) {
    const card = handle.closest('article')!;
    const grid = card.parentElement!;
    const style = getComputedStyle(grid);
    const columns = style.gridTemplateColumns.split(' ').length;
    const widths = columns >= 4 ? widthSteps : widthSteps.slice(1);
    const gap = parseFloat(style.columnGap) || 0;
    const sizes = widths.map(width => (grid.clientWidth + gap) *
      ({ quarter: .25, half: .5, full: 1 }[width]) - gap);
    return { widths, sizes, start: card.getBoundingClientRect().width };
  }
  function nearest(sizes: number[], value: number) {
    return sizes.reduce((best, size, i) => Math.abs(size - value) < Math.abs(sizes[best] - value) ? i : best, 0);
  }
  function cancel() {
    gesture.current = undefined;
    onPreview(undefined);
  }
  return <button type="button" className="bi-resize" disabled={disabled}
    aria-label="调整组件宽度" title="拖动调整宽度，或使用左右方向键"
    onClick={e => e.stopPropagation()}
    onKeyDown={e => {
      if (e.key === 'Escape') { cancel(); return; }
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
      e.preventDefault();
      const { sizes, widths, start } = measure(e.currentTarget);
      const next = nearest(sizes, start) + (e.key === 'ArrowRight' ? 1 : -1);
      if (widths[next]) onCommit(widths[next]);
    }}
    onPointerDown={e => {
      if (!e.isPrimary || e.button !== 0) return;
      e.currentTarget.focus({ preventScroll: true });
      e.currentTarget.setPointerCapture(e.pointerId);
      gesture.current = { pointer: e.pointerId, x: e.clientX, ...measure(e.currentTarget) };
    }}
    onPointerMove={e => {
      const g = gesture.current;
      if (!g || g.pointer !== e.pointerId) return;
      const next = nearest(g.sizes, g.start + e.clientX - g.x);
      onPreview(next === nearest(g.sizes, g.start) ? undefined : g.widths[next]);
    }}
    onPointerUp={e => {
      const g = gesture.current;
      if (!g || g.pointer !== e.pointerId) return;
      const next = nearest(g.sizes, g.start + e.clientX - g.x);
      if (next !== nearest(g.sizes, g.start)) onCommit(g.widths[next]);
      cancel();
    }}
    onLostPointerCapture={cancel} onPointerCancel={cancel}><ColumnWidthOutlined /></button>;
}
function WidgetIcon({ kind }: { kind: Kind }) {
  const Icon = icons[kind];
  return (
    <span className="bi-widget-icon" data-kind={kind} aria-hidden="true">
      <Icon />
    </span>
  );
}
const MockSource = createContext<((request: object) => Result) | undefined>(undefined);

function WidgetSample({
  kind,
  widget,
  model,
  dataset,
}: {
  kind: Kind;
  widget?: Widget;
  model?: Model;
  dataset?: Dataset;
}) {
  const source = dataset ?? sampleDataset;
  const w = widget ?? {
    kind,
    binding: kind === 'kpi' ? 'count' : 'region',
    metric: 'count',
    series: kind === 'pivot' ? 'channel' : undefined,
  };
  const range = defaultRange(w.preset);
  const result = (request: object) =>
    mockResult(
      w,
      dataset ??
        (model ? { ...sampleDataset, dimensions: model.dimensions, metrics: model.metrics } : source),
      request,
      !!model && !dataset,
    );
  return (
    <figure className="bi-sample" data-kind={kind}>
      <figcaption>模拟数据</figcaption>
      <div className="bi-mock-body" ref={(el) => el?.setAttribute('inert', '')}>
        <MockSource.Provider value={result}>
          <Links.Provider value={{ choices: [], widgets: [], select: () => {} }}>
            <DateContext.Provider value={{ range, change: () => {} }}>
              {kind === 'date' ? (
                <DateWidget
                  key={w.preset}
                  field={dataset?.dimensions.find((d) => d.id === w.binding)?.name ?? model?.dateName}
                />
              ) : model && !dataset ? (
                <WidgetView db="" model={model} w={w} i={0} />
              ) : (
                <TableWidget db="" dataset={source} w={w} i={0} version={0} />
              )}
            </DateContext.Provider>
          </Links.Provider>
        </MockSource.Provider>
      </div>
    </figure>
  );
}
const blank = (): Page => ({ title: '销售分析', widgets: [] });
const BoardContext = createContext("default");
async function api<T>(db: string, path: string, body?: object, signal?: AbortSignal, board='default'): Promise<T> {
  return platformRequest<T>('/api/databases/' + encodeURIComponent(db) + '/bi/' + (board==='default'?'':encodeURIComponent(board)+'/') + path, {
    method: body ? 'POST' : 'GET',
    body: body ? JSON.stringify(body) : undefined,
    signal,
  });
}
type BIProps={db:string;editor:boolean;canConfigure?:boolean;canRead?:boolean;board?:string};
export default function BI(props:BIProps) {
 const board=props.board || 'default';
 return <BoardContext.Provider value={board}><BoardEditor key={props.db+':'+board+':'+props.editor+':'+(!props.editor && readRoute().params.get('view') || '')} {...props} board={board}/></BoardContext.Provider>;
}
function BoardEditor({db,editor,canConfigure=false,canRead=true,board='default'}:BIProps) {
  const [modal, dialogHolder] = Modal.useModal();
  const t = useI18n();
  function confirmChange(title: string, content: React.ReactNode, okText: string, danger = false) {
    return modal.confirm({
      title, content, okText, cancelText: '取消', centered: true,
      okButtonProps: { danger }, focusable: { autoFocusButton: 'cancel' },
    });
  }
  const readerView = useRef<BoardView>();
  const [titleDraft, setTitleDraft] = useState<string>();
  const [justPublished, setJustPublished] = useState(false);
  const [preview, setPreview] = useState(false);
  const [selection, selectWidget] = useState<string>();
  const [libraryTable, setLibraryTable] = useState('');
  const [libraryOpen, setLibraryOpen] = useState(false);
  const [panelOpen, setPanelOpen] = useState(false);
  const [drag, setDrag] = useState<{ kind: Kind; from?: number }>();
  const [resize, setResize] = useState<{ id: string; width: WidgetWidth }>();
  const [dropSlot, setDropSlot] = useState<number>();
  const canvas = useRef<HTMLElement>(null);
  const scrollPositions = useRef<{ element: Element; top: number }[]>([]);
  function inspect(id?: string) {
    selectWidget(id);
    setPanelOpen(true);
    setLibraryOpen(false);
  }
  function togglePreview() {
    if (!preview) {
      scrollPositions.current = [];
      for (let el: Element | null = canvas.current; el; el = el.parentElement) {
        if (el.scrollTop) scrollPositions.current.push({ element: el, top: el.scrollTop });
      }
    }
    setPreview(!preview);
  }
  useLayoutEffect(() => {
    if (!preview) {
      for (const { element, top } of scrollPositions.current) element.scrollTop = top;
      scrollPositions.current = [];
    }
  }, [preview]);
  const [m, setModel] = useState<Model>(),
    [page, setPage] = useState<Page>(blank),
    [error, fail] = useState(''),
    [pending, setPending] = useState<'save' | 'publish' | 'withdraw' | 'restore' | 'reload'>(),
    [notice, msg] = useState(''),
    [dirty, setDirty] = useState(false);
  const busy = !!pending;
  useNavigationBlocker(editor && dirty, '离开并放弃看板中未保存的修改？', editor && busy);
  const history = useRef<{ before: Page[]; after: Page[] }>({ before: [], after: [] });
  const [reuse,setReuse] = useState<{source:string;version:number;page:Page}>();
  const [comparison,setComparison]=useState<{page:Page;version:number}>();
  const compareRequest=useRef(0);
  async function compareVersion(version:number) {
    const request=++compareRequest.current;
    setComparison(undefined);
    if (!version) return;
    try {
      const snapshot=await api<Page>(db,'snapshot?version='+version,undefined,undefined,board);
      if(request===compareRequest.current) setComparison({page:snapshot,version});
    } catch(e){if(request===compareRequest.current) fail((e as Error).message);}
  }
  const importInput=useRef<HTMLInputElement>(null);
  const reuseRequest=useRef(0);
  async function loadQueries(source:string, version:number) {
    const request=++reuseRequest.current;
    setReuse(undefined);
    if (!source) return;
    try {
      const snapshot=await api<Page>(db,'snapshot?version='+version,undefined,undefined,source);
      if(request===reuseRequest.current) setReuse({source,version,page:snapshot});
    } catch(e){if(request===reuseRequest.current) fail((e as Error).message);}
  }
  function exportPage(){
    const url=URL.createObjectURL(new Blob([JSON.stringify({format:'datascope-bi',schema:1,page},(key,value)=>key==='origin'?undefined:value,2)],{type:'application/json'}));
    const anchor=document.createElement('a');anchor.href=url;anchor.download=board+'.json';anchor.click();
    setTimeout(()=>URL.revokeObjectURL(url),1000);
  }
  async function importPage(file:File){
    const original=currentPage.current;
    try {
      if(file.size>1024*1024) throw new Error('配置文件超过 1 MiB');
      const data=JSON.parse(await file.text());
      if(data.format!=='datascope-bi'||data.schema!==1 || !Array.isArray(data.page?.widgets)) throw new Error('不支持的看板配置格式');
      const next=await api<Page>(db,'validate',{revision:m?.state.revision,page:data.page},undefined,board);
      if(currentPage.current!==original) throw new Error('草稿已变化，请重新导入');
      if(await confirmChange('导入看板配置？','「'+next.title+'」的 '+next.widgets.length+' 个组件将替换当前草稿。','替换草稿',true)) {change(next);selectWidget(undefined);fail('');}
    } catch(e){fail((e as Error).message);}
  }
  const savedPage = useRef<Page>();
  const locked = pending === 'reload' || pending === 'restore';
  const currentPage = useRef(page);
  currentPage.current = page;
  const seq = useRef(0);
  const [loadedSeq,setLoadedSeq]=useState(0);
  async function load() {
    const n = ++seq.current;
    try {
      const data = await api<Model>(db, editor ? 'editor' : 'page',undefined,undefined,board);
      if (n !== seq.current) return;
      setModel(data);
      setLoadedSeq(n);
      setLibraryTable('');
      setJustPublished(false);
      const loaded = withWidgetIDs(
        data.state.draft ||
          data.state.published || {
            ...blank(),
            title: data.name || '数据分析',
            table: data.dimensions.length ? undefined : data.datasets[0]?.id,
          },
      );
      savedPage.current = loaded;
      history.current = { before: [], after: [] };
      setPage(loaded);
      msg('');
      selectWidget(undefined);
      setPreview(false);
      setPanelOpen(false);
      setDirty(false);
      fail('');
      return true;
    } catch (e) {
      if (n === seq.current) fail((e as Error).message);
    }
  }
  useEffect(() => {
    void load();
    return () => {
      seq.current++;
    };
  }, [db, editor]);
  async function reload() {
    if (busy || (dirty && !(await confirmChange('重新载入看板？','当前未保存的修改将被放弃。','重新载入',true)))) return;
    setPending('reload');
    try { await load(); } finally { setPending(undefined); }
  }
  function undoRedo(redo: boolean) {
    const { before, after } = history.current;
    if (locked) return;
    const target = (redo ? after : before).pop();
    if (!target) return;
    (redo ? before : after).push(page);
    setPage(target);
    setDirty(target !== savedPage.current);
    msg(target === savedPage.current ? '已回到保存状态' : '有未保存的修改');
  }
  function change(p: Page) {
    history.current.before.push(page);
    if (history.current.before.length > 100) history.current.before.shift();
    history.current.after = [];
    setPage(withWidgetIDs(p));
    setDirty(true);
    msg('有未保存的修改');
  }
  async function save(op: 'save' | 'publish' | 'withdraw' | 'restore', restoreVersion?:number) {
    if (!m || pending) return;
    const scope = seq.current;
    setPending(op);
    try {
      const { revision, version } = await api<{ revision: number; version: number }>(db, op, {
        revision: m.state.revision, page, restoreVersion,
      },undefined,board);
      if (scope !== seq.current) return;
      if (op === 'withdraw') {
        setModel({...m,state:{...m.state,revision,version,published:undefined},
          boards:m.boards?.map(b=>b.id===board ? {...b,version:0} : b)});
        setJustPublished(false);
        msg('发布已撤回，草稿和历史版本已保留');
        return;
      }
      if (op === 'restore') {
        setComparison(undefined);
        if (await load()) msg(restoreVersion ? '已恢复版本 v'+restoreVersion : '已恢复上一发布版');
        return;
      }
      setModel({
        ...m,
        versions:op==="publish"?[version,...(m.versions??[])]:m.versions,
        boards:[...(m.boards??[]).filter(b=>b.id!==board),{id:board,title:page.title,version:op==="publish" || m.state.published ? version : 0}],
        state: { ...m.state, revision, version, draft: page, published: op === 'publish' ? page : m.state.published },
      });
      if (op === 'publish') setJustPublished(true);
      savedPage.current = page;
      const changed = currentPage.current !== page;
      setDirty(changed);
      fail('');
      const saved = op === 'publish' ? '已发布，新打开的阅读页使用此版本' : '草稿已保存';
      msg(changed ? saved + '；后续修改尚未保存' : saved);
    } catch (e) {
      if (scope === seq.current) fail((e as Error).message);
    } finally {
      setPending(undefined);
    }
  }
  if (!m)
    return (
      <div className="bi">
        <p role="status">{error || '正在载入 BI 页面…'}</p>
        {error && <button disabled={busy} onClick={() => void reload()}>重新载入</button>}
      </div>
    );
  const defaultDataset = m.datasets.find(t => t.id === page.table);
  const ds = page.table && libraryTable ? m.datasets.find(t => t.id === libraryTable) ?? defaultDataset : defaultDataset;
  const config = ds ?? (page.table ? {dimensions: [], metrics: []} : m);
  const defaultPieMetric = config.metrics.find((c) => !c.legacyOnly && !pieWarning(c));
  const datasetFor = (w: Widget) => m.datasets.find(t => t.id === (w.table || page.table));
  const selectedMetric = (w: Widget) => w.kind === 'kpi' ? w.binding : w.metric;
  const metricField = (w: Widget) => {
    const id = selectedMetric(w) ?? '';
    return id.includes(':') ? id.slice(id.indexOf(':') + 1) : '';
  };
  const metricChoices = (w: Widget) => {
    const field = metricField(w);
    const config = datasetFor(w) ?? m;
    const modeled = datasetFor(w)?.dimensions.some(c => c.defaultAggregation);
    return config.metrics.filter(c => {
      if (c.id === selectedMetric(w)) return true;
      if (c.legacyOnly) return false;
      if (!modeled) return true;
      return field ? c.id === c.aggregation + ':' + field : c.id === 'count';
    });
  };
  const usable = !!config.dimensions.length && (!page.table || !!ds);
  const dateFields = ds?.dimensions.filter((c) => c.dateEligible) || [];
  const canDate = ds ? dateFields.length > 0 : !!m.hasDate;
  const hasSeries = config.dimensions.length > 1 && (!!ds || m.hasSeries);
  const canDetail = !!ds || m.hasDetails !== false;
  const filterFields = ds?.dimensions ?? [
    ...(m.hasOptions === false ? [] : [{ id: 'option', name: m.filter || '候选项' }]),
    ...m.dimensions.filter((d) => d.id !== 'option'),
  ];
  const filterAvailable = (id: string, index = -1, table = page.table) =>
    !page.widgets.some((w, i) => i !== index && w.kind === 'filter' && (w.table || page.table) === table && w.binding === id);
  const nextFilter = filterFields.find((d) => filterAvailable(d.id, -1, ds?.id));
  async function switchTable(table: string) {
    const inherited=page.widgets.flatMap((w,i)=>!w.query && !w.table ? [String(i+1)+' · '+labels[w.kind]] : []);
    if (inherited.length && !(await confirmChange('切换默认数据来源？','请核对这些组件的字段绑定：'+inherited.join('、'),'切换来源'))) return;
    setLibraryTable('');
    change({ ...page, table: table || undefined,widgets:page.widgets.map(card=>{
      if(table || card.table || card.query) return card;
      return {...card,filterFields:undefined,binding:card.kind==='date'?'date':card.binding};
    }) });

  }
  function add(kind: Kind, index = page.widgets.length) {
    if (
      !Object.prototype.hasOwnProperty.call(labels, kind) ||
      !usable ||
      (kind === 'pie' && !defaultPieMetric) ||
      (kind === 'table' && !canDetail) ||
      (kind === 'pivot' && !hasSeries) ||
      (kind === 'date' && !canDate)
    )
      return;
    if (page.widgets.length >= 16) {
      msg('画布最多添加 16 个组件');
      return;
    }
    if (kind === 'filter' && !nextFilter) {
      msg('每个字段只能添加一个筛选器');
      return;
    }
    if ((kind === 'date' || kind === 'table') && page.widgets.some((w) => w.kind === kind)) {
      msg('此组件已在画布中');
      return;
    }
    const w: Widget = {
      id: Array.from(crypto.getRandomValues(new Uint8Array(12)),n=>n.toString(16).padStart(2,'0')).join(''),
      table: ds && ds.id !== page.table ? ds.id : undefined,
      kind,
      binding: {
        filter: nextFilter?.id ?? '',
        date: ds
          ? ((dateFields.find((c) => /date|time|日期|时间/i.test(c.id)) ?? dateFields[0])?.id ?? '')
          : 'date',
        pivot: config.dimensions[0].id,
        chart: config.dimensions[0].id,
        pie: config.dimensions[0].id,
        line: config.dimensions[0].id,
        summary: config.dimensions[0].id,
        ranking: config.dimensions[0].id,
        kpi: config.metrics[0].id,
        table: 'rows',
      }[kind],
    };
    if (kind === 'date') w.preset = 'monthToDate';
    if (kind === 'pivot') w.series = config.dimensions[1].id;
    if (grouped(kind)) w.metric = kind === 'pie' ? defaultPieMetric?.id : config.metrics[0].id;
    const widgets = [...page.widgets];
    widgets.splice(index, 0, w);
    const next = withWidgetIDs({ ...page, widgets });
    change(next);
    inspect(next.widgets[index].id);
  }
  function setTargets(index: number, targets?: string[]) {
    change({ ...page, widgets: page.widgets.map((w, i) => i === index ? { ...w, targets } : w) });
  }
  function move(from: number, to: number) {
    const ws = [...page.widgets];
    if (from < 0 || from >= ws.length || to < 0 || to > ws.length) return;
    const [w] = ws.splice(from, 1);
    ws.splice(to, 0, w);
    change({ ...page, widgets: ws });
  }
  function removeWidget(w: Widget) {
    change({ ...page, widgets: page.widgets.filter(card => card.id !== w.id).map(other => {
      const filterFields = { ...other.filterFields };
      delete filterFields[w.id!];
      const query = other.query && { ...other.query, params: Object.fromEntries(
        Object.entries(other.query.params ?? {}).filter(([,source]) => source !== w.id)) };
      return { ...other, query, filterFields, targets: other.targets?.filter(id => id !== w.id),
        compare: w.kind === 'date' ? undefined : other.compare };
    }) });
  }
  function setWidth(index: number, width?: WidgetWidth) {
    if (page.widgets[index].width !== width)
      change({ ...page, widgets: page.widgets.map((card, i) => i === index ? { ...card, width } : card) });
  }
  function startDrag(e: React.DragEvent, kind: Kind, from?: number) {
    e.dataTransfer.effectAllowed = from === undefined ? 'copy' : 'move';
    if (from === undefined) e.dataTransfer.setData('bi-kind', kind);
    else e.dataTransfer.setData('bi-index', String(from));
    setDrag({ kind, from });
    setDropSlot(undefined);
  }
  function finishDrag() {
    setDropSlot(undefined);
    setDrag(undefined);
  }
  function locateSlot(e: React.DragEvent<HTMLElement>) {
    const grid = e.currentTarget.querySelector<HTMLElement>(':scope > .bi-grid')!;
    const pointer = e.target as Element;
    if (pointer.closest('.bi-placeholder') && dropSlot !== undefined) return dropSlot;
    const cards = Array.from(grid.querySelectorAll<HTMLElement>(':scope > article'));
    let slot = page.widgets.length;
    let nearest = Infinity;
    for (const [i, card] of cards.entries()) {
      if (card.dataset.dragSource === 'true') continue;
      const rect = card.getBoundingClientRect();
      const dx = Math.max(rect.left - e.clientX, 0, e.clientX - rect.right);
      const dy = Math.max(rect.top - e.clientY, 0, e.clientY - rect.bottom);
      const distance = dx * dx + dy * dy;
      if (distance >= nearest) continue;
      nearest = distance;
      // Half-width cards share a row. Full-width cards stack vertically.
      const horizontal = rect.width < grid.clientWidth * 0.75;
      const after = dy > 0 ? e.clientY >= rect.bottom
        : horizontal ? e.clientX >= rect.left + rect.width / 2 : e.clientY >= rect.top + rect.height / 2;
      slot = i + Number(after);
    }
    if (e.clientY > grid.getBoundingClientRect().bottom) return page.widgets.length;
    return slot;
  }
  function previewDrop(e: React.DragEvent<HTMLElement>) {
    if (!drag || locked) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = drag.from === undefined ? 'copy' : 'move';
    setDropSlot(locateSlot(e));
  }
  function drop(e: React.DragEvent<HTMLElement>) {
    if (!drag || locked) return;
    e.preventDefault();
    const slot = dropSlot ?? locateSlot(e);
    if (drag.from === undefined) add(drag.kind, slot);
    else {
      const destination = slot > drag.from ? slot - 1 : slot;
      if (destination !== drag.from) move(drag.from, destination);
    }
    finishDrag();
  }
  function bind(
    index: number,
    field: 'binding' | 'metric' | 'series' | 'compare' | 'preset' | 'grain' | 'seriesGrain' | 'axis' | 'missing' | 'sort' | 'topN',
    id: string,
  ) {
    const widgets = page.widgets.map((w, i) => {
      if (i !== index) return w;
      if (field === 'topN') return { ...w, topN: id ? Number(id) : undefined };
      const updated = { ...w, [field]: id };
      if (field === 'axis' && id === 'time' && w.sort?.startsWith('metric')) updated.sort = 'groupAsc';
      if (field === 'binding') {
        updated.grain = undefined;
        if (w.kind === 'line' && !(datasetFor(w) ?? config).dimensions.find(c => c.id === id)?.dateEligible) updated.axis = undefined;
        if (w.series === id) {
          updated.series = w.kind === 'pivot' ? w.binding : '';
          updated.grain = w.seriesGrain;
          updated.seriesGrain = w.kind === 'pivot' ? w.grain : undefined;
        }
      }
      if (field === 'series') updated.seriesGrain = undefined;
      return updated;
    });
    change({ ...page, widgets });
  }
  const libraryButton = (k: Kind) => (
    <button
      key={k}
      title={
        k === 'pie' && !defaultPieMetric
          ? '没有可相加的指标，请使用柱状图比较各组数值'
          : k === 'date' && !canDate
          ? '需要开放的日期字段或 ISO 日期文本字段'
          : k === 'table' && !canDetail ? '专用模型未配置明细查询'
          : k === 'pivot' && !hasSeries
            ? '需要两个可用维度和支持系列的模型'
            : undefined
      }
      disabled={
        !usable ||
        page.widgets.length >= 16 ||
        (k === 'pie' && !defaultPieMetric) ||
        (k === 'filter' && !nextFilter) ||
        ((k === 'table' || k === 'date') && page.widgets.some((w) => w.kind === k)) ||
        (k === 'table' && !canDetail) ||
        (k === 'pivot' && !hasSeries) ||
        (k === 'date' && !canDate)
      }
      draggable
      onDragStart={e => startDrag(e, k)} onDragEnd={finishDrag}
      onClick={() => add(k)}
    >
      <WidgetIcon kind={k} /> {labels[k]}
    </button>
  );
  function bindingProblem(w: Widget) {
    if (w.query) return w.query.text?.trim() ? '' : '请填写组件 SQL';
    const ds = datasetFor(w);
    const config = ds ?? m!;
    if ((w.table || page.table) ? !ds : !usable) return '数据来源不可用，请在页面设置中重新选择。';
    if (!ds && w.kind === 'filter' && w.binding === 'option' && m?.hasOptions === false) return '专用模型未配置候选查询，请选择其他筛选字段。';
    if (w.kind === 'table' && !ds && m?.hasDetails === false) return '专用模型未配置明细查询。';
    const missingField = (field: string) => !config.dimensions.some(c => c.id === field);
    if (((w.kind === 'filter' && (ds || w.binding !== 'option')) || grouped(w.kind) || (w.kind === 'date' && ds))
        && missingField(w.binding)) return '字段已不可用：' + w.binding;
    if (w.series && missingField(w.series)) return '系列字段已不可用：' + w.series;
    if ((grouped(w.kind) || w.kind === 'kpi') && !config.metrics.some(c => c.id === selectedMetric(w)))
      return '指标已不可用：' + selectedMetric(w);
    return '';
  }
  const invalidRank = page.widgets.findIndex(w => w.topN !== undefined &&
    (!Number.isInteger(w.topN) || w.topN < 1 || w.topN > 200));
  const inputError = !page.title.trim() ? '请在页面设置中填写页面名称。'
    : invalidRank >= 0 ? '第 ' + (invalidRank + 1) + ' 个组件的显示名次须为 1 至 200 的整数。' : '';
  const selectedIndex = page.widgets.findIndex(widget => widget.id === selection);
  const selected = page.widgets[selectedIndex];
  function switchWidgetTable(index: number, table: string) {
    const w = page.widgets[index];
    const ds = m!.datasets.find(t => t.id === (table || page.table));
    if (!ds) {
      if (!table && !page.table) change({...page,widgets:page.widgets.map((card,j)=>j===index?{...card,table:undefined,filterFields:undefined}:card)});
      return;
    }
    const same = ds.id === (w.table || page.table);
    if (same) {
      change({ ...page, widgets: page.widgets.map((card,j) => j === index ? {...card, table: table || undefined} : card) });
      return;
    }
    const dims = ds.dimensions;
    const binding = w.kind === 'table' ? 'rows' : w.kind === 'kpi' ? 'count'
      : w.kind === 'date' ? dims.find(c => c.dateEligible)?.id
      : w.kind === 'filter' ? dims.find(c => filterAvailable(c.id,index,ds.id))?.id : dims[0]?.id;
    if (!binding || (w.kind === 'pivot' && dims.length < 2)) {
      msg('该表缺少此组件所需的可用字段'); return;
    }
    const widgets = page.widgets.map((card,j) => {
      if (j === index) return { id:w.id, kind:w.kind, width:w.width, table:table || undefined, binding,
        targets:w.targets, preset:w.preset, metric:grouped(w.kind) ? 'count' : undefined,
        series:w.kind === 'pivot' ? dims[1].id : undefined };
      if (!card.filterFields || !(w.id! in card.filterFields)) return card;
      const fields = {...card.filterFields};
      delete fields[w.id!];
      return {...card, filterFields:fields};
    });
    const date = widgets.find(c => c.kind === 'date');
    change({...page, widgets: widgets.map(c => date && !linkedField(date,c,page.table) ? {...c,compare:undefined} : c)});
  }
  const settings = (w: Widget, i: number) => {
    const ds = datasetFor(w);
    const config = ds ?? m;
    const modeled = ds?.dimensions.some(c => c.defaultAggregation);
    const hasSeries = config.dimensions.length > 1 && (!!ds || m.hasSeries);
    const availableFilters = ds?.dimensions ?? (page.table ? [] : filterFields);
    const hasDate = page.widgets.some(source => source.kind === 'date' && linkedField(source,w,page.table));
    const field = ds?.dimensions.find(c => c.id === metricField(w));
    const targets = page.widgets.filter(target => target !== w && target.kind !== 'date');
    const affected = targets.filter(target => linkedField(w, target, page.table)).length;
    const allTargets = !w.targets && affected === targets.length;
    const updateQuery = (query?:CardQuery) => change({...page, widgets:page.widgets.map((card,j)=>j===i?{...card,query}:card)});
    const sqlSource = ds ?? m.datasets[0];
    const roles=fieldLabels(w.kind);
    function defaultFieldMetric(id:string) {
      const field=config.dimensions.find(c=>c.id===id);
      const choices=config.metrics.filter(c=>!c.legacyOnly && c.id===c.aggregation+':'+id &&
        (w.kind!=='pie' || (field?.role==='measure' && !pieWarning(c))));
      return (choices.find(c=>c.aggregation===field?.defaultAggregation) ?? choices[0])?.id;
    }
    function dateGrain(slot:'grain'|'seriesGrain') {
        const field = slot === 'grain' ? w.binding : w.series;
        if (!config.dimensions.find(c => c.id === field)?.dateEligible && !w[slot]) return null;
        return (
          <label key={slot}>
            {(slot === 'grain' ? roles.group : roles.series)+'日期粒度'}{' '}
            <select value={w[slot] || ''} onChange={e => bind(i, slot, e.target.value)}>
              <option value="">原始值</option>
              <option value="day">日</option>
              <option value="month">月</option>
              <option value="year">年</option>
            </select>
          </label>
        );
    }
    return (<>
      {w.kind === 'filter' && (
        <label>
          筛选字段{' '}
          <select value={w.binding} onChange={(e) => bind(i, 'binding', e.target.value)}>
            {!availableFilters.some(c => c.id === w.binding) && <option value={w.binding}>不可用 · {w.binding}</option>}
            {availableFilters.map((c) => (
              <option key={c.id} value={c.id} disabled={!filterAvailable(c.id, i, ds?.id)}>
                {c.name}
              </option>
            ))}
          </select>
        </label>
      )}
      <label>组件宽度
        <select value={w.width ?? ''} onChange={e => {
          setWidth(i, (e.target.value || undefined) as WidgetWidth | undefined);
        }}>
          <option value="">自动</option>
          <option value="full">整行</option>
          <option value="half">1/2 行</option>
          <option value="quarter">1/4 行</option>
        </select>
      </label>
      {w.kind!=='filter' && w.kind!=='date' && (sqlSource || w.query) && <label>查询方式
        <select value={w.query?'sql':'fields'} onChange={async e=>{
          if (e.target.value !== 'sql') {
            if (await confirmChange('切回字段绑定？','当前 SQL 配置会被移除，可通过撤销恢复。','切回字段绑定')) updateQuery(undefined);
            return;
          }
          if (!sqlSource) return;
          const filters = page.widgets.filter(c=>c.id && (c.kind==='filter'||c.kind==='date') && linkedField(c,w,page.table))
            .map(c=>({id:c.id!,field:linkedField(c,w,page.table)}));
          const q = starterQuery(w,sqlSource,filters);
          const differences = [!ds && '专用模型表达式', (w.grain || w.seriesGrain) && '日期分组粒度',
            w.compare && '同比或环比',w.kind==='pivot' && '全局合计',w.kind==='table' && '交互排序和翻页',
            w.kind==='chart' && '柱条点击联动',w.kind==='line' && (w.axis || w.missing) && '时间轴或缺失值设置',
            w.series && w.sort?.startsWith('metric') && '跨系列分组排序',
            page.widgets.some(c=>c.kind==='chart' && c!==w && linkedField(c,w,page.table)) && '其他柱图的联动条件',
            !q.text && '指标表达式'].filter(Boolean);
          if (differences.length && !(await confirmChange('切换到自定义 SQL？',<><p>切换后，请重新核对以下设置。</p><ul>{differences.map(item=><li key={String(item)}>{item}</li>)}</ul></>,'切换到 SQL'))) return;
          updateQuery(ds ? q : {text:'',value:w.kind==='table'?undefined:'value'});
        }}>
          <option value="fields">字段绑定</option><option value="sql">自定义 SQL</option>
        </select></label>}
      {w.query?.origin && <small>来源：{m.boards?.find(b=>b.id===w.query?.origin?.board)?.title || w.query.origin.board} · v{w.query.origin.version} · 组件 {w.query.origin.widget+1}</small>}
      {w.query ? <SqlSettings query={w.query} kind={w.kind} controls={page.widgets.filter(c=>c.kind==='filter'||c.kind==='date')} update={updateQuery}>
      {!!m.boards?.some(b=>b.version>0) && <details className="bi-sql-reuse"><summary>复用已发布的组件 SQL</summary>
        <label>来源看板<select value={reuse?.source || ''} onChange={e=>{
          const source=m.boards?.find(b=>b.id===e.target.value);
          void loadQueries(source?.id || '',source?.version || 0);
        }}><option value="">选择看板</option>{m.boards.filter(b=>b.version>0).map(b=><option key={b.id} value={b.id}>{b.title} · v{b.version}</option>)}</select></label>
        {reuse && <label>来源组件<select value="" onChange={async e=>{
          const widget=Number(e.target.value);
          const q=reuse.page.widgets[widget].query;
          if(q && await confirmChange('复用此版本的 SQL？','将采用此版本的 SQL 和结果列。请在当前看板重新绑定筛选参数。','采用 SQL')) updateQuery({...q,params:{},origin:{board:reuse.source,version:reuse.version,widget}});
        }}><option value="">选择同类型 SQL 组件</option>{reuse.page.widgets.map((card,index)=>card.query && card.kind===w.kind && <option key={index} value={index}>{index+1} · {labels[card.kind]}</option>)}</select></label>}
      </details>}
      </SqlSettings> : <>
      {m.datasets.length>0 && <label>组件数据表 <select value={w.table || ''} onChange={e => switchWidgetTable(i,e.target.value)}>
        <option value="">继承页面默认表</option>
        {w.table && !ds && <option value={w.table}>不可用 · {w.table}</option>}
        {m.datasets.map(t => <option key={t.id} value={t.id}>{t.name}</option>)}
      </select></label>}
      {w.kind === 'date' && (
        <>
          {ds ? (
            <label>
              日期字段{' '}
              <select value={w.binding} onChange={(e) => bind(i, 'binding', e.target.value)}>
                {!ds.dimensions.some(c => c.id === w.binding) && <option value={w.binding}>不可用 · {w.binding}</option>}
                {ds.dimensions.filter(c => c.dateEligible || c.id === w.binding).map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <p>{m.dateName}</p>
          )}
          <label>
            默认范围{' '}
            <select
              value={w.preset || 'month'}
              onChange={(e) => bind(i, 'preset', e.target.value)}
            >
              <option value="monthToDate">本月至今</option><option value="month">本月（完整自然月）</option>
              <option value="last30">近 30 天</option>
            </select>
          </label>
        </>
      )}
      {w.kind === 'kpi' && (
        <label>
          周期比较{' '}
          <select
            disabled={!hasDate}
            value={w.compare || ''}
            onChange={(e) => bind(i, 'compare', e.target.value)}
          >
            <option value="">关闭</option>
            <option value="year">同比</option>
            <option value="previous">环比</option>
          </select>
          {!hasDate && <small>添加日期范围后可启用</small>}
        </label>
      )}
      {w.kind === 'table' && <p>显示匹配记录。点击图表后，按该图的分组字段联动。</p>}
      {grouped(w.kind) && <label>{roles.group}
        <select aria-label={roles.group} value={w.binding} onChange={e=>bind(i,'binding',e.target.value)}>
          {!config.dimensions.some(c=>c.id===w.binding) && <option value={w.binding}>不可用 · {w.binding}</option>}
          {config.dimensions.map(c=><option key={c.id} value={c.id}>{c.name}</option>)}
        </select>
      </label>}
      {grouped(w.kind) && dateGrain('grain')}
      {(grouped(w.kind) || w.kind==='kpi') && <fieldset className="bi-value-settings">
        <legend>{roles.value}</legend>
        <div className="bi-value-controls">
          {modeled && <label>字段
            <select aria-label="字段" value={metricField(w)} onChange={e=>{
              const id=e.target.value;
              const choice=id ? defaultFieldMetric(id) : 'count';
              if(choice) bind(i,w.kind==='kpi' ? 'binding' : 'metric',choice);
            }}>
              {metricField(w) && !ds!.dimensions.some(c=>c.id===metricField(w)) &&
                <option value={metricField(w)}>不可用 · {metricField(w)}</option>}
              <option value="" disabled={!config.metrics.some(c=>c.id==='count')}>记录数</option>
              {ds!.dimensions.map(c=><option key={c.id} value={c.id} disabled={!defaultFieldMetric(c.id)}>
                {c.name}{w.kind==='pie' && c.role!=='measure' && ' · 分组去重后相加可能重复计数'}
                {w.kind==='pie' && c.role==='measure' && c.defaultAggregation!=='sum' && ' · 使用合计'}
              </option>)}
            </select>
          </label>}
          <label>{modeled ? '计算方式' : '取值指标'}
            <select aria-label={modeled ? '计算方式' : '取值指标'} value={selectedMetric(w)}
              onChange={e=>bind(i,w.kind==='kpi' ? 'binding' : 'metric',e.target.value)}>
              {!config.metrics.some(c=>c.id===selectedMetric(w)) && <option value={selectedMetric(w)}>不可用 · {selectedMetric(w)}</option>}
              {metricChoices(w).map(c=>{
                const reason=w.kind==='pie' ? pieWarning(c) : '';
                return <option key={c.id} value={c.id} disabled={!!reason}>
                  {(modeled && calculationNames[c.aggregation ?? '']) || c.name}{reason && ' · '+reason}
                </option>;
              })}
            </select>
          </label>
        </div>
      {field && ds && <details className="bi-field-info"><summary>字段详情</summary>
        <small>{field.name} · {field.dataType || '类型未提供'} · {{
          dimension: '维度', measure: '度量', identifier: '标识符', date: '日期',
        }[field.role ?? ''] ?? '角色未指定'}</small>
        <small>可用计算方式：{metricChoices(w).filter(c => w.kind !== 'pie' || !pieWarning(c))
          .map(c => calculationNames[c.aggregation ?? ''] ?? c.name).join('、') || '无'}</small>
        {field.role && field.role !== 'measure' && <small>合计需要数值类型的度量字段。</small>}
        {canConfigure && <a target="_blank" rel="noopener noreferrer" href={routeHash({ page: 'tables', selection: ds.id,
          params: new URLSearchParams({ database: db, field: field.id }) })}>查看字段配置 ↗</a>}
      </details>}
      </fieldset>}
      {(hasSeries || !!w.series) && ['pivot', 'chart', 'line'].includes(w.kind) && (
        <label>
          {roles.series}{w.kind !== 'pivot' && '（可选）'}{' '}
          <select value={w.series || ''} onChange={(e) => bind(i, 'series', e.target.value)}>
            {w.kind !== 'pivot' && <option value="">{w.kind==='line' ? '不拆分（单条折线）' : '不拆分'}</option>}
            {w.series && !config.dimensions.some(c => c.id === w.series) && <option value={w.series}>不可用 · {w.series}</option>}
            {config.dimensions
              .filter((c) => c.id !== w.binding)
              .map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
          </select>
        </label>
      )}
      {grouped(w.kind) && dateGrain('seriesGrain')}
      {w.kind === 'line' && (
        <label>
          缺失值处理{' '}
          <select value={w.missing || ''} onChange={e => bind(i, 'missing', e.target.value)}>
            <option value="">保留断点</option>
            <option value="connect">连接有效点</option>
          </select>
        </label>
      )}
      {w.kind === 'line' && (w.axis === 'time' || config.dimensions.find(c => c.id === w.binding)?.dateEligible) && (
        <label>
          横轴类型{' '}
          <select value={w.axis || ''} onChange={e => bind(i, 'axis', e.target.value)}>
            <option value="">分类轴（等距）</option>
            <option value="time">连续时间轴</option>
          </select>
        </label>
      )}
      {grouped(w.kind) && <label>排序方式{' '}
        <select value={w.sort || ''} onChange={e => bind(i, 'sort', e.target.value)}>
          <option value="">默认（{w.series || w.kind === 'line' ? roles.group+'升序' : roles.value+'降序'}）</option>
          <option value="groupAsc">{roles.group}升序</option>
          <option value="groupDesc">{roles.group}降序</option>
          <option value="metricAsc" disabled={w.axis === 'time'}>{roles.value}升序</option>
          <option value="metricDesc" disabled={w.axis === 'time'}>{roles.value}降序</option>
        </select>
      </label>}
      {(w.kind === 'filter' || (page.table && w.kind === 'date')) && (
        <details className="bi-link-settings" key={w.id}>
          <summary>联动设置 · {allTargets ? '影响全部组件' : '影响 ' + affected + ' 个组件'}</summary>
      {w.kind === 'filter' && (
        <fieldset className="bi-scope">
          <legend>作用范围</legend>
          <select aria-label="作用范围" value={w.targets ? 'custom' : 'all'}
            onChange={e => setTargets(i, e.target.value === 'all' ? undefined :
              page.widgets.filter(t => t !== w && t.kind !== 'date').map(t => t.id!))}>
            <option value="all">全部组件（含以后新增）</option>
            <option value="custom">指定组件</option>
          </select>
          {w.targets && page.widgets.map((target, j) => {
            if (j === i || target.kind === 'date') return null;
            const targetConfig = datasetFor(target) ?? config;
            const field = targetConfig.dimensions.find(d => d.id === target.binding)?.name;
            const metric = targetConfig.metrics.find(m => m.id === (target.metric ?? target.binding))?.name;
            return <label key={target.id}>
              <input type="checkbox" checked={w.targets!.includes(target.id!)}
                onChange={e => setTargets(i, e.target.checked
                  ? [...w.targets!, target.id!] : w.targets!.filter(id => id !== target.id))} />
              {j + 1} · {[labels[target.kind], field, metric].filter(Boolean).join(' · ')}
            </label>;
          })}
        </fieldset>
      )}
      {(page.table || page.widgets.some(card=>card.table)) && (w.kind === 'filter' || w.kind === 'date') && <fieldset className="bi-scope">
        <legend>目标字段映射</legend>
        {page.widgets.map((target,j) => {
          if (j === i || target.query || target.kind === 'date' || (w.targets && !w.targets.includes(target.id!))) return null;
          const targetDs = datasetFor(target);
          if (!targetDs) return null;
          const fields = targetDs.dimensions.filter(c => w.kind !== 'date' || c.dateEligible) ?? [];
          const mapping = target.filterFields?.[w.id!];
          return <label key={target.id}>{j + 1} · {labels[target.kind]} · {targetDs?.name}
            <select value={mapping === undefined ? 'inherit' : 'field:'+mapping} onChange={e => {
              const overrides = {...target.filterFields};
              if (e.target.value === 'inherit') delete overrides[w.id!];
              else overrides[w.id!] = e.target.value.slice(6);
              const updated = {...target, filterFields:overrides};
              if (w.kind === 'date' && !linkedField(w,updated,page.table)) updated.compare = undefined;
              change({...page, widgets:page.widgets.map((c,k) => k === j ? updated : c)});
            }}>
              <option value="inherit">{targetDs?.id === ds?.id ? '沿用筛选字段 · '+w.binding : '未映射'}</option>
              <option value="field:">不联动</option>
              {mapping && !fields.some(c => c.id === mapping) && <option value={'field:'+mapping}>不可用 · {mapping}</option>}
              {fields.map(c => <option key={c.id} value={'field:'+c.id}>{c.name}</option>)}
            </select></label>;
        })}
      </fieldset>}
        </details>
      )}
      {w.kind === 'ranking' && <label>显示前几名{' '}
        <input type="number" min="1" max="200" step="1" placeholder="10" value={w.topN ?? ''}
          aria-invalid={invalidRank === i} onChange={e => bind(i, 'topN', e.target.value)} />
      </label>}

      </>}
    </>);
  };
  return (
    <main
      data-bi-theme={(editor ? page.theme : m.state.published?.theme) || 'default'}
      className="bi"
    >
      {dialogHolder}
      <div className="bi-actions">
        <label>看板 <select value={board} onChange={e=>navigate(editor?'bi-edit':'bi-read',e.target.value,{database:db})}>
         {!m.boards?.some(b=>b.id===board) && <option value={board}>{page.title}</option>}
         {m.boards?.map(b=><option key={b.id} value={b.id}>{b.title}</option>)}
        </select></label>
        {editor && <details className="bi-board-menu"><summary>看板管理</summary><div>
        <button disabled={busy} onClick={()=>navigate('bi-edit',Array.from(crypto.getRandomValues(new Uint8Array(16)),n=>n.toString(16).padStart(2,'0')).join(''),{database:db})}>新建看板</button>
        {editor && <><button disabled={busy} onClick={exportPage}>导出配置</button>
          <button disabled={busy} onClick={()=>importInput.current?.click()}>导入配置</button>
          <input hidden type="file" accept=".json" ref={importInput} onChange={e=>{const file=e.target.files?.[0];e.target.value='';if(file) void importPage(file);}}/></>}
        {editor && !!m.consumers?.length && <small>已发布的引用看板：{m.consumers.join('、')}</small>}
        {editor && !!m.versions?.length && <label>发布历史 <select value={comparison?.version || ''} disabled={busy} onChange={e=>void compareVersion(Number(e.target.value))}>
          <option value="">选择对比版本</option>{m.versions.map(v=><option key={v} value={v}>v{v}</option>)}</select></label>}
        {editor && comparison && <details open><summary>当前草稿与 v{comparison.version} 的差异</summary>
          {(['title','table','theme'] as const).filter(k=>page[k]!==comparison.page[k]).map(k=><div key={k}>{({title:'标题',table:'默认表',theme:'主题'})[k]}：{comparison.page[k] || '—'} → {page[k] || '—'}</div>)}
          <VersionDiff previous={comparison.page} current={page} model={m}/>
          <button disabled={busy} onClick={()=>{change(comparison.page);selectWidget(undefined);setComparison(undefined);msg('历史版本已复制到草稿，可撤销。保存后可继续编辑。');}}>复制到草稿</button>
          <button disabled={busy} onClick={async ()=>{if(await confirmChange('将线上看板回滚到 v'+comparison.version+'？','当前草稿也将被替换，读者刷新后即可看到该版本。','立即回滚',true))void save('restore',comparison.version);}}>立即回滚线上版本至 v{comparison.version}</button>
        </details>}
        {m.state.published && <button disabled={busy} onClick={async ()=>{
          const references=m.consumers?.length ? '已发布引用：'+m.consumers.join('、')+'。' : '';
          if(await confirmChange('撤回看板发布？',references+'旧阅读链接将显示已下架，草稿和发布历史会保留。','撤回发布',true)) void save('withdraw');
        }}>撤回发布</button>}
        </div></details>}
      </div>
      <header>
        <div>
          <small>
            {m.name}　/　{editor ? '页面编辑' : '本人权限阅读'}
          </small>
          <h1>{editor && !preview ? titleDraft === undefined ?
            <button className="bi-title-edit" disabled={locked} title="修改看板标题" onClick={() => setTitleDraft(page.title)}>
              {page.title || 'BI 编辑页'} <EditOutlined aria-hidden="true" /></button> :
            <input autoFocus aria-label="修改看板标题" maxLength={80} value={titleDraft}
              onFocus={e => e.target.select()} onChange={e => setTitleDraft(e.target.value)}
              onBlur={() => {
                const title = titleDraft.trim();
                if (title && title !== page.title) change({ ...page, title });
                setTitleDraft(undefined);
              }}
              onKeyDown={e => {
                if (e.nativeEvent.isComposing) return;
                if (e.key === 'Enter') e.currentTarget.blur();
                if (e.key === 'Escape') setTitleDraft(undefined);
              }} /> : editor ? page.title : m.state.published?.title || 'BI 阅读页'}</h1>
          {editor && <small role="status">{notice || (m.state.published ? "已发布版本 v"+m.state.version : m.state.version ? "已撤回发布" : "尚未发布")}</small>}
        </div>
        <div className="bi-actions">
          {editor ? (
            <>
              <button disabled={busy || !page.widgets.length || !!inputError || (!preview && (!canRead || !!m.previewIssue))} onClick={togglePreview}>
                {preview ? '返回编辑' : '预览草稿'}
              </button>
              {(!canRead || m.previewIssue) && <small>{m.previewIssue || '真实数据预览需要本库查询权限'}</small>}
              <button disabled={busy || !!inputError} onClick={() => void save('save')}>
                保存草稿
              </button>
              <button
                className="primary"
                disabled={busy || !page.widgets.length || !!inputError}
                onClick={() => void save('publish')}
              >
                发布页面
              </button>
              {justPublished && canRead && <button onClick={() => navigate('bi-read', board==='default'?undefined:board, { database: db })}>查看发布版</button>}
              {!preview && <>
              <button disabled={locked || !history.current.before.length} onClick={() => undoRedo(false)}>撤销</button>
              <button disabled={locked || !history.current.after.length} onClick={() => undoRedo(true)}>重做</button>
              <details className="bi-more">
                <summary>更多</summary>
                <div>
              {canRead && <button disabled={busy} onClick={() => navigate('bi-read', board==='default'?undefined:board, { database: db })}>
                打开阅读页
              </button>}
              <button
                disabled={busy || !page.widgets.length}
                onClick={async () => {
                  if (await confirmChange('清空当前画布？','已发布页面会保留到下次发布。','清空画布',true)) change({ ...page, widgets: [] });
                }}
              >
                清空画布
              </button>
                </div>
              </details>
              </>}
            </>
          ) : (
            <button disabled={busy} onClick={() => void reload()}>刷新发布版</button>
          )}
        </div>
      </header>
      {editor && inputError && <p role="alert">{inputError} <button
        onClick={() => inspect(page.title.trim() ? page.widgets[invalidRank]?.id : undefined)}>打开设置</button></p>}
      {editor && m.modelWarning && <p role="alert">{m.modelWarning}，可选择已开放的数据表继续搭建。</p>}
      {error && (
        <p role="alert">
          {error} <button disabled={busy} onClick={() => void reload()}>重新载入</button>
        </p>
      )}
      {editor ? (
        <div className="bi-workspace">
          <fieldset disabled={locked} className="bi-layout" hidden={preview}>
            <aside className="bi-library" data-open={libraryOpen}>
              <h3>组件库</h3>
              <button className="bi-library-toggle" aria-expanded={libraryOpen}
                onClick={() => setLibraryOpen(!libraryOpen)}>添加组件</button>
              <div className="bi-library-groups">
                {page.table && m.datasets.length > 1 && <label>新组件数据表
                  <select value={libraryTable} onChange={e => setLibraryTable(e.target.value)}>
                    <option value="">继承页面默认表</option>
                    {m.datasets.filter(t => t.id !== page.table).map(t => <option key={t.id} value={t.id}>{t.name}</option>)}
                  </select>
                </label>}
                {([
                  ['图表与指标', ['kpi', 'chart', 'line', 'pie', 'ranking']],
                  ['表格', ['table', 'summary', 'pivot']],
                  ['筛选控件', ['filter', 'date']],
                ] as [string, Kind[]][]).map(([name, kinds]) => (
                  <section key={name}><h4>{name}</h4>{kinds.map(libraryButton)}</section>
                ))}
                {usable && !defaultPieMetric && <small>当前数据来源没有可相加的饼图指标，可用柱状图比较各组数值。</small>}
              </div>
            </aside>
            <section className="bi-canvas" ref={canvas}
              onDragOver={previewDrop} onDrop={drop}
              onDragLeave={e => {
                if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) setDropSlot(undefined);
              }}
              onClick={e => { if (e.target === e.currentTarget) inspect(); }}>
              <div className="bi-row"><h3>看板画布</h3>
                <button onClick={() => inspect()}>页面设置</button>
              </div>
              <div className="bi-grid">
                {page.widgets.map((w, i) => (
                  <article key={w.id} className={widthClass(w.kind, resize && resize.id === w.id ? resize.width : w.width)}
                    style={{ order: i * 2 + 1 }}
                    data-drag-source={drag?.from === i && dropSlot !== undefined}
                    data-selected={selected === w}
                    data-target={(selected?.kind === 'filter' || selected?.kind === 'date') && w !== selected && w.kind !== 'date' && !!linkedField(selected,w,page.table)}
                    onClick={() => inspect(w.id)}>
                    <div className="bi-row">
                      <button className="bi-pick" aria-pressed={selected === w}
                        aria-label={'配置' + labels[w.kind] + ' ' + (i + 1)}>
                        <WidgetIcon kind={w.kind} /> {labels[w.kind]}
                      </button>
                      <div className="bi-card-tools" role="group" aria-label="组件操作" onClick={e => e.stopPropagation()}>
                        <button type="button" title="前移" aria-label="前移" disabled={!i} onClick={() => move(i, i - 1)}><ArrowLeftOutlined /></button>
                        <button type="button" title="后移" aria-label="后移" disabled={i === page.widgets.length - 1} onClick={() => move(i, i + 1)}><ArrowRightOutlined /></button>
                        <button type="button" title="移除" aria-label="移除" onClick={() => removeWidget(w)}><DeleteOutlined /></button>
                        <button draggable title="拖动排序" aria-label="拖动排序"
                        onDragStart={e => startDrag(e, w.kind, i)} onDragEnd={finishDrag}><HolderOutlined /></button>
                      </div>
                    </div>
                    <ResizeHandle disabled={locked} onPreview={width => setResize(width ? { id: w.id!, width } : undefined)}
                      onCommit={width => setWidth(i, width)} />
                    {resize && resize.id === w.id && <span className="bi-width-preview">{widthNames[resize.width]}</span>}
                    {bindingProblem(w) ? <p role="alert">{bindingProblem(w)}</p>
                      : w.query ? <div><strong>{w.query.title || labels[w.kind]}</strong>{w.query.description && <p>{w.query.description}</p>}<small>自定义 SQL · 预览草稿查看查询结果</small></div> : <WidgetSample kind={w.kind} widget={w} model={m} dataset={datasetFor(w)} />}
                  </article>
                ))}
                {drag && dropSlot !== undefined && (
                  <div className={'bi-placeholder ' + widthClass(drag.kind, drag.from === undefined ? undefined : page.widgets[drag.from]?.width)}
                    style={{ order: dropSlot * 2 }}>
                    <WidgetIcon kind={drag.kind} /> 松开放置{labels[drag.kind]}
                    <small>{t('第 {position} 位',{position:dropSlot + 1 - Number(drag.from !== undefined && drag.from < dropSlot)})}</small>
                  </div>
                )}
              </div>
              {!page.widgets.length && dropSlot === undefined && <div className="bi-drop"><AppstoreAddOutlined /> 从组件库点击或拖入组件，开始搭建看板</div>}
            </section>
            <aside className="bi-inspector" data-open={panelOpen} aria-label="配置面板">
              <div className="bi-row"><h3>{selected ? labels[selected.kind] + '设置' : '页面设置'}</h3>
                <button className="bi-panel-close" onClick={() => setPanelOpen(false)}>收起设置</button>
              </div>
              {selected && ['line', 'chart', 'pie'].includes(selected.kind) && <label>图表类型
                <select value={selected.kind} onChange={e => {
                  const kind = e.target.value as Kind;
                  change({ ...page, widgets: page.widgets.map(w => w !== selected ? w : {
                    ...w, kind, query:w.query && {...w.query,origin:undefined}, axis: undefined, missing: undefined,
                  }) });
                }}>
                  {(['chart', 'line', 'pie'] as const).map(kind => {
                    const config = datasetFor(selected) ?? m;
                    const reason = kind === 'pie' ? (selected.series ? '需要单系列' :
                      pieWarning(config.metrics.find(c => c.id === selected.metric))) : '';
                    return <option key={kind} value={kind} disabled={!!reason}>{labels[kind]}{reason && ' · ' + reason}</option>;
                  })}
                </select>
              </label>}
              {selected ? settings(selected, selectedIndex) : <>
              <label>
                数据来源{' '}
                <select aria-label="数据来源" value={page.table || ''} onChange={(e) => switchTable(e.target.value)}>
                  {m.dimensions.length > 0 && <option value="">{m.name}</option>}
                  {!(page.table ? defaultDataset : m.dimensions.length) && <option value={page.table || ''}>请选择开放数据表</option>}
                  {m.datasets.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name}
                    </option>
                  ))}
                </select>
              </label>
              {!(page.table ? defaultDataset : m.dimensions.length) && <p role="status">请在查询配置中登记数据表并开放字段，再选择数据来源。</p>}
              <label>
                页面名称{' '}
                <input
                  maxLength={80}
                  value={page.title}
                  onChange={(e) => change({ ...page, title: e.target.value })}
                />
              </label>
              <label>
                看板主题{' '}
                <select
                  value={page.theme || 'default'}
                  onChange={(e) => change({ ...page, theme: e.target.value as Theme })}
                >
                  {Object.entries(themes).map(([id, name]) => (
                    <option key={id} value={id}>
                      {name}
                    </option>
                  ))}
                </select>
              </label>
              </>}
            </aside>
          </fieldset>
          {preview && <section className="bi-preview-panel" aria-label="草稿预览">
            <Reader db={db} model={m} page={page} preview />
          </section>}
        </div>
      ) : m.state.published ? (
        <Reader
          key={db + ':' + m.state.version + ':' + loadedSeq}
          memory={readerView}
          db={db}
          model={m}
          page={m.state.published}
        />
      ) : (
        <p>{m.state.version ? '此看板已撤回发布。' : '此看板尚未发布。'}</p>
      )}

    </main>
  );
}

type LinkedValue = string | number | boolean | null;
type LinkedChoice = { widget: number; value: LinkedValue; label: string };
const Links = createContext<{
  choices: LinkedChoice[];
  widgets: Widget[];
  select: (widget: number, value: LinkedValue | undefined, label: string, toggle?: boolean) => void;
}>({ choices: [], widgets: [], select: () => {} });
function selectionsFor(choices: LinkedChoice[], widgets: Widget[], target: number) {
  const selections: {widget: number; value?: LinkedValue; values?: LinkedValue[]}[] = [];
  for (const [index, w] of widgets.entries()) {
    if (index === target || !linkedField(w, widgets[target])) continue;
    const values = choices.filter(c => c.widget === index).map(c => c.value);
    if (values.length === 1) selections.push({ widget: index, value: values[0] });
    if (values.length > 1) selections.push({ widget: index, values });
  }
  return selections;
}
type WidgetRequest = { widget: number; [key: string]: unknown };
// Preserve card geometry during a query without showing stale results.
function ResultCard({ loading, className, children }: { loading: boolean; className: string; children: React.ReactNode }) {
  const ref = useRef<HTMLElement>(null);
  const height = useRef(0);
  useLayoutEffect(() => {
    const card = ref.current!;
    if (loading) {
      if (height.current) card.style.minHeight = height.current + 'px';
      return;
    }
    card.style.removeProperty('min-height');
    const measure = () => { height.current = card.offsetHeight; };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(card);
    return () => observer.disconnect();
  }, [loading]);
  return <article ref={ref} className={className} aria-busy={loading}>{children}</article>;
}
function QueryPending() {
  const t = useI18n();
  return <p className="bi-query-pending" role="status">{t('查询中…')}</p>;
}
function useResult(db: string, input: WidgetRequest | null, draft?: Page) {
  const { range } = useContext(DateContext);
  const board=useContext(BoardContext);
  const { choices, widgets } = useContext(Links);
  const mock = useContext(MockSource);
  const selections = input && selectionsFor(choices, widgets, input.widget);
  const body = JSON.stringify(input && { ...(range && {start:range.start,end:range.end}), ...input, selections, draft });
  const [answer, set] = useState<{ key: string; data?: Result; requestID?:string; error?: string }>();
  useEffect(() => {
    if (mock || body === 'null') return;
    const ac = new AbortController();
    api<Result>(db, draft ? 'preview' : 'run', JSON.parse(body), ac.signal,board)
      .then((data) => {
        if (!ac.signal.aborted) set({ key: body, data });
      })
      .catch((e) => {
        if (!ac.signal.aborted) set({ key: body, requestID:e.requestID, error: e.message });
      });
    return () => ac.abort();
  }, [db, body, mock,board]);
  if (mock && input) return { key: body, data: mock(input), requestID:undefined, error: undefined };
  return answer?.key === body ? answer : undefined;
}
const DateContext = createContext<{ range?: DateRange; change: (range: DateRange) => void }>({
  change: () => {},
});
const ScopeContext = createContext<{widgets:Widget[];model:Model;range?:DateRange}|undefined>(undefined);
function CardScope({index}:{index:number}) {
  const context=useContext(ScopeContext);
  const {choices}=useContext(Links);
  if(!context) return null;
  const {widgets,model,range}=context;
  const target=widgets[index], source=model.datasets.find(d=>d.id===target.table);
  const included:string[]=[], excluded:string[]=[];
  for(const [i,w] of widgets.entries()) {
    if(i===index) continue;
    const selected=choices.filter(c=>c.widget===i);
    if(!selected.length && !(w.kind==='date' && range)) continue;
    const dims=model.datasets.find(d=>d.id===w.table)?.dimensions ?? model.dimensions;
    const name=dims.find(d=>d.id===w.binding)?.name || (w.kind==='date' ? '日期' : w.binding);
    if(!linkedField(w,target)) excluded.push(name);
    else included.push(name+'：'+(w.kind==='date' ? range?.start+' 至 '+range?.end : selected.map(c=>c.label).join('、')));
  }
  return <details className="bi-scope-info" data-excluded={excluded.length > 0}><summary>{excluded.length ? '未应用：'+excluded.join('、') : '查看统计范围'}</summary>
    <div>来源：{target.query ? '自定义 SQL' : source?.name || model.name || '专用模型'}</div>
    <div>{included.join('；') || '未应用看板筛选'}</div></details>;
}
function Reader(props: { db: string; model: Model; page: Page; preview?: boolean; memory?:React.MutableRefObject<BoardView|undefined> }) {
  const board=useContext(BoardContext);
  const widgets=withWidgetIDs(props.page).widgets.map(w=>({...w,table:w.table || props.page.table}));
  const date = widgets.find(w => w.kind === 'date');
  const [initial]=useState(()=>{
    let input:unknown=props.memory?.current;
    if (!input && !props.preview) {
      const raw=readRoute().params.get('view');
      if(raw) try { input=JSON.parse(raw); } catch { return {choices:[],range:undefined,skipped:1}; }
    }
    return restoreView(input,widgets,!props.memory?.current && !props.preview);
  });
  const [range, change] = useState(() => initial.range ?? defaultRange(date?.preset));
  const [choices, setChoices] = useState<LinkedChoice[]>(initial.choices);
  const [share,setShare]=useState('');
  useEffect(()=>setShare(''),[choices,range]);
  useLayoutEffect(()=>{
    if(props.memory) props.memory.current=captureView(widgets,choices,range);
  },[widgets,choices,range,props.memory]);
  async function copyView(){
    const params=readRoute().params;
    params.set('database',props.db);
    const view=captureView(widgets,choices,range);
    params.set('view',JSON.stringify({date:view.date,choices:view.choices.map(({source,value})=>({source,value}))}));
    const url=new URL(location.href);
    url.hash=routeHash({page:'bi-read',selection:board==='default'?undefined:board,params});
    try {await navigator.clipboard.writeText(url.href);setShare('已复制当前视图链接');}
    catch {setShare(url.href);}
  }
  function select(widget: number, value: LinkedValue | undefined, label: string, toggle = false) {
    setChoices((previous) => {
      const multiple = props.page.widgets[widget].kind === 'filter' && value !== undefined;
      const keep = previous.filter(c => c.widget !== widget || (multiple && c.value !== value));
      if (value === undefined || (toggle && previous.some((c) => c.widget === widget && c.value === value)))
        return keep;
      return [...keep, { widget, value, label }].sort((a, b) => a.widget - b.widget);
    });
  }

  const reader = props.page.table || props.page.widgets.some(w => w.table || w.query) ? (
    <TableReader key={props.page.table} {...props} />
  ) : props.model.dimensions.length ? (
    <ModelReader {...props} />
  ) : (
    <p role="alert">此页面依赖专用数据模型。请恢复模型配置，或在编辑页选择数据表重新绑定。</p>
  );
  return (
    <DateContext.Provider value={{ range: date ? range : undefined, change }}>
      <ScopeContext.Provider value={{widgets,model:props.model,range:date ? range : undefined}}>
      <Links.Provider value={{ choices, widgets, select }}>
        {!props.preview && <div className="bi-actions"><button onClick={()=>void copyView()}>复制当前视图链接</button>
          {share.startsWith('http') ? <input aria-label="当前视图链接" readOnly value={share} onFocus={e=>e.target.select()}/> : <small role="status">{share}</small>}
          {!!initial.skipped && <small role="status">{initial.skipped} 个筛选条件已变化，未恢复。</small>}</div>}
        {choices.length > 0 && (
          <div className="bi-actions" aria-label="当前筛选条件">
            {choices.map((c) => {
              const w = props.page.widgets[c.widget];
              const dims = props.model.datasets.find(d => d.id === (w.table || props.page.table))?.dimensions ?? props.model.dimensions;
              const field = dims.find((d) => d.id === w.binding)?.name ?? props.model.filter;
              return (
                <button key={JSON.stringify([c.widget,c.value])} onClick={() => select(c.widget, c.value, c.label, true)} title="清除此条件">
                  {labels[w.kind]} {c.widget + 1} · {field}：{c.label} ×
                </button>
              );
            })}
          </div>
        )}
        {reader}
      </Links.Provider></ScopeContext.Provider>
    </DateContext.Provider>
  );
}
function DateWidget({ field, width }: { field?: string; width?: WidgetWidth }) {
  const { range, change } = useContext(DateContext);
  return (
    <article className={widthClass('date', width)}>
      <h3>
        <WidgetIcon kind="date" /> 日期范围
      </h3>
      {range && <DateControls field={field} range={range} change={change} />}
    </article>
  );
}
function SqlWidget({db,w,i,version,draft}:{db:string;w:Widget;i:number;version:number;draft?:Page}) {
  const result=useResult(db,{widget:i,version,operation:'sql'},draft);
  return <ResultCard loading={!result} className={widthClass(w.kind,w.width)}><h3><WidgetIcon kind={w.kind}/> {w.query?.title || labels[w.kind]+' · '+(w.query?.value || 'SQL')}</h3>
    <CardScope index={i}/>
    {w.query?.description && <p>{w.query.description}</p>}
    {result?.error ? <p role="alert">{result.error}<RequestTrace database={db} id={result.requestID}/></p> : result?.data ? <>
      <SqlOutput kind={w.kind} query={w.query!} data={result.data} format={v=>displayValue(v,w.query?.format)+(w.query?.unit ? " "+w.query.unit : "")}/>
      {result.data.truncated && <small>已达到返回上限，仅显示部分结果。</small>}
    </> : <QueryPending/>}
  </ResultCard>;
}
function ModelReader({
  db,
  model,
  page,
  preview,
}: {
  db: string;
  model: Model;
  page: Page;
  preview?: boolean;
}) {
  const { range, change } = useContext(DateContext);
  const date = page.widgets.find(w => w.kind === 'date');
  return (
    <>
      <p className="bi-context">
        {preview ? '草稿预览' : '发布版 v' + model.state.version}　·　当前平台账号绑定的业务身份　
      </p>
      <div className="bi-grid">
        {page.widgets.map((w, i) =>
          !w.query && w.kind === 'date' ? (
            <DateWidget key={i} width={w.width} field={model.dateName} />
          ) : (
            <DateContext.Provider key={w.id || i} value={{range:date && linkedField(date,w,page.table) ? range : undefined, change}}>
              {w.query ? <SqlWidget {...{db,w,i}} version={model.state.version} draft={preview?page:undefined}/> :
                <WidgetView draft={preview ? page : undefined} {...{ db, model, w, i }} />}
            </DateContext.Provider>
          ),
        )}
      </div>
    </>
  );
}
function useCandidateSearch() {
  const [search, setSearch] = useState('');
  const [term, setTerm] = useState('');
  useEffect(() => {
    if (term === search) return;
    const timer = setTimeout(() => setTerm(search), 280);
    return () => clearTimeout(timer);
  }, [search, term]);
  return { search, setSearch, term };
}
function WidgetView({
  draft,
  db,
  model,
  w,
  i,
}: {
  draft?: Page;
  db: string;
  model: Model;
  w: Widget;
  i: number;
}) {
  const { search, setSearch, term } = useCandidateSearch();
  const [cursor, setCursor] = useState<{ key: string; ids: number[] }>({ key: '', ids: [0] }),
    [expanded, expand] = useState<{ key: string; id: number }>();
  const { range } = useContext(DateContext);
  const { choices, widgets, select } = useContext(Links);
  const own = choices.find((c) => c.widget === i);
  const onGroup = (key: LinkedValue, label: string) => select(i, key, label, true);
  const key = JSON.stringify([selectionsFor(choices, widgets, i), range]),
    ids = cursor.key === key ? cursor.ids : [0],
    after = ids[ids.length - 1],
    rowKey = key + '/' + after;
  useEffect(() => {
    setCursor({ key, ids: [0] });
    expand(undefined);
  }, [key]);
  const base = { version: model.state.version, widget: i },
    type = w.kind;
  const request =
    type === 'filter'
      ? { ...base, operation: 'options', search: term }
      : {
          ...base,
          operation: type === 'table' ? 'rows' : 'value',
          after: type === 'table' ? after : 0,
        };
  const metric = model.metrics.find((c) => c.id === (grouped(w.kind) ? w.metric : w.binding));
  const warning = type === 'pie' && pieWarning(metric);
  const unavailable = type === 'table' && model.hasDetails === false ? '专用模型未配置明细查询。'
    : type === 'filter' && w.binding === 'option' && model.hasOptions === false ? '专用模型未配置候选查询。' : '';
  const ans = useResult(db, warning || unavailable ? null : request, draft),
    lines = useResult(
      db,
      expanded?.key === rowKey ? { ...base, operation: 'lines', order: expanded.id } : null,
      draft,
    );
  const dim = model.dimensions.find((c) => c.id === w.binding);
  const series = model.dimensions.find(c => c.id === w.series);
  const label = (v: LinkedValue) => dim?.format && v != null ? displayValue(v, dim.format) : groupLabel(v);
  const seriesLabel = (v: LinkedValue) => series?.format && v != null ? displayValue(v, series.format) : groupLabel(v);
  const number = (v: unknown) => {
    const cents = metric?.unit === '分';
    const value = cents ? Number(v) / 100 : v;
    if (metric?.format) return displayValue(value, metric.format);
    return cents ? '¥' + Number(value).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
      : Number(value).toLocaleString();
  };
  const rows = ans?.data?.rows || [];
  const metricName = metric?.name ?? (grouped(w.kind) ? w.metric : w.binding);
  const title = {
    pivot: '数据透视表 · ' + metricName,
    date: '日期范围',
    filter: (w.binding === 'option' ? model.filter || '候选项' : dim?.name ?? w.binding) + '筛选',
    pie: (dim?.name ?? w.binding) + ' · ' + metricName,
    line: (dim?.name ?? w.binding) + ' · ' + metricName,
    ranking: (dim?.name ?? w.binding) + ' · ' + metricName + '排名',
    summary: (dim?.name ?? w.binding) + ' · ' + metricName + '汇总',
    chart: (dim?.name ?? w.binding) + ' · ' + metricName,
    kpi: metricName,
    table: '订单明细',
  }[type];
  return (
    <ResultCard loading={!unavailable && !warning && !ans} className={widthClass(w.kind, w.width)}>
      <h3>
        <WidgetIcon kind={w.kind} /> {title}
      </h3>
      <CardScope index={i}/>
      {unavailable ? <p>{unavailable}</p> : type === 'filter' ? (
        <LinkedFilter title={title || '筛选'} index={i}
          rows={term === search ? rows.map(r => ({ key: w.binding === 'option' ? r.id : r.group_id, label: w.binding === 'option' ? r.label : label(r.label) })) : []}
          status={term !== search || (!ans?.data && !ans?.error) ? <small role="status">查询中…</small>
            : ans?.error ? <small role="alert">{ans.error}<RequestTrace database={db} id={ans.requestID}/></small>
            : !rows.length ? <small>{term ? '没有匹配的候选值' : '暂无匹配数据'}</small>
            : ans?.data?.truncated && <small>{w.binding === 'option' ? '仅列出部分候选，输入名称可缩小范围。' : '仅显示部分候选值。'}</small>}>
          {w.binding === 'option' && <input type="search" aria-label="检索候选" placeholder="搜索名称或编码" value={search} onChange={e => setSearch(e.target.value)} />}
        </LinkedFilter>
      ) : warning ? (
        <p>{warning} 请为饼图选择记录数或合计指标。</p>
      ) : ans?.error ? (
        <p role="alert">{ans.error}<RequestTrace database={db} id={ans.requestID}/></p>
      ) : !ans?.data ? (
        <QueryPending/>
      ) : !rows.length ? (
        <p>暂无匹配数据</p>
      ) : type === 'kpi' && rows[0].value == null ? (
        <p>—（无可计算值）</p>
      ) : (
        <>
          {w.compare && (
            <Comparison
              db={db}
              request={request}
              draft={draft}
              mode={w.compare}
              current={ans.data.rows[0]?.value}
              format={number}
            />
          )}
          {w.series && (
            <SeriesWidget
              selected={own?.value}
              db={db}
              request={request}
              draft={draft}
              w={w}
              data={ans.data}
              format={number} label={label} seriesLabel={seriesLabel}
              onPick={(r) => onGroup(r.group_id, label(r.label))}
            />
          )}
          {type === 'kpi' && (
            <strong className="bi-number">{number(rows[0].value)}</strong>
          )}
          {!w.series &&
            (type === 'pie' || type === 'line') && (
            <BIChart connectMissing={w.missing === 'connect'} descending={w.sort === 'groupDesc'} axis={w.axis} kind={type} rows={rows} truncated={ans.data.truncated} format={number} label={label} />
          )}
          {(type === 'ranking' || type === 'summary') && (
            <GroupedResult
              kind={type}
              rows={rows}
              dimension={dim?.name} label={label}
              metric={metric?.name}
              format={number}
            />
          )}
          {type === 'chart' && !w.series && (
            <LinkedBars rows={rows} selected={own?.value} keyField="group_id" format={number} label={label}
              onPick={(r) => onGroup(r.group_id, label(r.label))} />
          )}
          {grouped(type) && ans.data.truncated && <small>分组结果已截断</small>}
          {type === 'table' && (
            <>
              <Grid
                data={ans.data}
                open={model.hasLines === false ? undefined : (id) => expand({ key: rowKey, id })}
              />
              <footer>
                <button disabled={ids.length === 1} onClick={() => setCursor({ key, ids: ids.slice(0, -1) })}>
                  上一页
                </button>
                <span>第 {ids.length} 页</span>
                <button
                  disabled={!ans.data.truncated || !rows.length}
                  onClick={() => setCursor({ key, ids: [...ids, Number(rows[rows.length - 1].row_id)] })}
                >
                  下一页
                </button>
              </footer>
              {expanded?.key === rowKey && (
                <section className="bi-lines">
                  <div className="bi-row">
                    <h3>
                      订单商品明细 · {String(rows.find((r) => r.row_id === expanded.id)?.单号 || expanded.id)}
                    </h3>
                    <button onClick={() => expand(undefined)}>收起</button>
                  </div>
                  {lines?.error ? (
                    <p role="alert">{lines.error}<RequestTrace database={db} id={lines.requestID}/></p>
                  ) : lines?.data ? (
                    <>
                      <Grid data={lines.data} />
                      {lines.data.truncated && <small>明细已达返回上限</small>}
                    </>
                  ) : (
                    <QueryPending/>
                  )}
                </section>
              )}
            </>
          )}
        </>
      )}
    </ResultCard>
  );
}
const groupLabel = (v: LinkedValue) => String(v ?? '空值');
function LinkedBars({ rows, selected, keyField, format, label = groupLabel, onPick }: {
  rows: Row[];
  selected?: LinkedValue;
  keyField: 'group_id' | 'label';
  label?: typeof groupLabel;
  format: (value: number | string | boolean) => string;
  onPick: (row: Row) => void;
}) {
  const values = rows.map((r) => Number(r.value));
  const low = Math.min(0, ...values);
  const span = Math.max(0, ...values) - low || 1;
  const zero = -low / span * 100;
  return (
    <div className="bi-bars">
      {rows.map((r, i) => {
        const end = (values[i] - low) / span * 100;
        return (
          <button className="bi-bar" key={JSON.stringify(r[keyField])}
            aria-pressed={selected === r[keyField]} onClick={() => onPick(r)}>
            <span>{label(r.label)}</span>
            <i aria-hidden="true">
              <b style={{ left: Math.min(zero, end) + '%', width: Math.abs(end - zero) + '%' }} />
              <em style={{ left: zero + '%' }} />
            </i>
            <span>{r.value == null ? '—' : format(r.value)}</span>
          </button>
        );
      })}
    </div>
  );
}
function GroupedResult({
  kind,
  rows,
  dimension,
  label = groupLabel,
  metric,
  format = (v) => Number(v).toLocaleString(),
}: {
  kind: 'ranking' | 'summary';
  rows: Row[];
  dimension?: string;
  label?: typeof groupLabel;
  metric?: string;
  format?: (value: unknown) => string;
}) {
  if (kind === 'ranking')
    return (
      <ol className="bi-ranking">
        {rows.map((r, i) => (
          <li key={i}>
            <span>{label(r.label)}</span>
            <strong>{r.value == null ? '—' : format(r.value)}</strong>
          </li>
        ))}
      </ol>
    );
  return (
    <div className="bi-scroll">
      <table>
        <thead>
          <tr>
            <th>{dimension}</th>
            <th>{metric}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>
              <td>{label(r.label)}</td>
              <td>{r.value == null ? '—' : format(r.value)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
function Grid({
  data,
  open,
}: {
  data: Result;
  open?: (id: number) => void;
}) {
  if (!data.rows?.length) return <p>暂无匹配数据</p>;
  const cols = data.columns.filter((c) => c !== 'row_id');
  return (
    <div className="bi-scroll">
      <table>
        <thead>
          <tr>
            {cols.map((c) => (
              <th key={c}>{c.endsWith('金额分') ? c.slice(0, -1) + '（元）' : c}</th>
            ))}
            {open && <th>明细</th>}
          </tr>
        </thead>
        <tbody>
          {data.rows.map((r, i) => (
            <tr key={i}>
              {cols.map((c) => (
                <td key={c}>
                  {c.endsWith('金额分') && r[c] != null
                    ? (Number(r[c]) / 100).toFixed(2)
                    : String(r[c] ?? '—')}
                </td>
              ))}
              {open && (
                <td>
                  <button onClick={() => open(Number(r.row_id))}>查看商品</button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function LinkedFilter({
  title,
  index,
  rows,
  children,
  status,
}: {
  title: string;
  index: number;
  status?: React.ReactNode;
  children?: React.ReactNode;
  rows: { key: LinkedValue; label: LinkedValue }[];
}) {
  const { choices, select } = useContext(Links);
  const own = choices.filter(c => c.widget === index);
  const details = useRef<HTMLDetailsElement>(null);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open) return;
    const closeOutside = (event: PointerEvent) => {
      if (details.current && !details.current.contains(event.target as Node)) details.current.open = false;
    };
    document.addEventListener('pointerdown', closeOutside);
    return () => document.removeEventListener('pointerdown', closeOutside);
  }, [open]);
  const selection = own.length ? own[0].label + (own.length > 1 ? ' +' + (own.length - 1) : '') : '全部';
  const options = new Map(rows.map(r => [r.key, String(r.label ?? '空值') || '（空字符串）']));
  for (const c of own) if (!options.has(c.value)) options.set(c.value, c.label);
  const labelCounts = new Map<string, number>();
  for (const label of options.values()) labelCounts.set(label, (labelCounts.get(label) ?? 0) + 1);
  return (
    <details className="bi-multiselect" ref={details} onToggle={e => setOpen(e.currentTarget.open)}
      onBlur={e => { if (e.relatedTarget && !e.currentTarget.contains(e.relatedTarget)) e.currentTarget.open = false; }}
      onKeyDown={e => {
        if (e.key === 'Escape' && e.currentTarget.open) {
          e.stopPropagation();
          e.currentTarget.open = false;
          e.currentTarget.querySelector('summary')?.focus();
        }
      }}>
      <summary aria-label={title + ' · ' + selection}><span>{selection}</span></summary>
      <div className="bi-filter-panel">
        {children}
        {own.length > 0 && <div className="bi-filter-actions"><span>已选 {own.length} 项</span>
          <button type="button" onClick={() => select(index, undefined, '')}>清空选择</button></div>}
        {own.length >= 100 && <small role="status">每个筛选器最多选择 100 项，请先取消部分选择。</small>}
        <div className="bi-filter-options" role="group" aria-label={title}>
        {[...options].map(([value, label]) => {
          const checked = own.some(c => c.value === value);
          const caption = (labelCounts.get(label) ?? 0) > 1
            ? label + '（' + (value === null ? 'NULL' : String(value)) + '）' : label;
          return <label key={JSON.stringify(value)}>
            <input type="checkbox" disabled={own.length >= 100 && !checked} checked={checked}
              onChange={() => select(index, value, caption, true)} /> {caption}
          </label>;
        })}
        </div>
        {status}
      </div>
    </details>
  );
}

function TableReader({
  db,
  model,
  page,
  preview,
}: {
  db: string;
  model: Model;
  page: Page;
  preview?: boolean;
}) {
  const {range,change} = useContext(DateContext);
  const date = page.widgets.find(w => w.kind === 'date');
  const defaultDataset = model.datasets.find(d => d.id === page.table);
  return (
    <>
      <p className="bi-context">
        {defaultDataset?.name ?? page.table}　·　{preview ? '草稿预览' : '发布版 v' + model.state.version}　·　本人权限
      </p>
      <div className="bi-grid">
        {page.widgets.map((w, i) => {
          const dataset = model.datasets.find(d => d.id === (w.table || page.table));
          if (w.query) return <DateContext.Provider key={i} value={{range:date && linkedField(date,w,page.table) ? range : undefined,change}}>
            <SqlWidget {...{db,w,i}} version={model.state.version} draft={preview?page:undefined}/>
          </DateContext.Provider>;
          if (!w.table && !page.table && model.dimensions.length) {
            return w.kind === 'date' ? <DateWidget key={i} width={w.width} field={model.dateName}/> :
              <DateContext.Provider key={i} value={{range:date && linkedField(date,w,page.table) ? range : undefined,change}}>
                <WidgetView draft={preview ? page : undefined} {...{db,model,w,i}}/>
              </DateContext.Provider>;
          }
          if (!dataset) return <article key={i} className={widthClass(w.kind, w.width)} role="alert">数据表或开放字段已变更，请由页面作者重新核对绑定。</article>;
          if (w.kind === 'date') return <DateWidget key={i} width={w.width} field={dataset.dimensions.find(c => c.id === w.binding)?.name} />;
          return <DateContext.Provider key={i} value={{range:date && linkedField(date,w,page.table) ? range : undefined,change}}>
            <TableWidget {...{db,w,i,dataset}} version={model.state.version} draft={preview ? page : undefined} />
          </DateContext.Provider>;
        })}
      </div>
    </>
  );
}
type TableWidgetProps = {
  db: string;
  w: Widget;
  i: number;
  dataset: Dataset;
  version: number;
  draft?: Page;
};
function TableWidget(props: TableWidgetProps) {
  return props.w.kind === 'table' ? <TableDetails {...props} /> : <TableChartWidget {...props} />;
}

type DetailSort = { field: string; direction: 'asc' | 'desc' };

function TableDetails(props: TableWidgetProps) {
  const { dataset, i, db, version } = props;
  const { range } = useContext(DateContext);
  const { choices, widgets } = useContext(Links);
  const [sort, setSort] = useState<DetailSort>();
  const selections = selectionsFor(choices, widgets, i).map(s => [widgets[s.widget].binding, widgets[s.widget].grain, s]);
  // A new query starts at offset zero immediately, even when returning to an earlier selection.
  const scope = JSON.stringify([db, dataset.id, version, i, sort, range, widgets.find(w => w.kind === 'date')?.binding, selections]);
  function orderBy(field: string) {
    setSort({ field, direction: sort?.field === field && sort.direction === 'asc' ? 'desc' : 'asc' });
  }
  return <DetailRows {...props} scope={scope} sort={sort} orderBy={orderBy} />;
}

function DetailRows({ db, dataset, w, i, version, draft, scope, sort, orderBy }: TableWidgetProps & {
  scope: string;
  sort?: DetailSort;
  orderBy: (field: string) => void;
}) {
  const [pagination, setPagination] = useState({scope, offsets:[0]});
  useEffect(() => setPagination({ scope, offsets: [0] }), [scope]);
  const offsets = pagination.scope === scope ? pagination.offsets : [0];
  const setOffsets = (next:number[]) => setPagination({scope, offsets:next});
  const offset = offsets[offsets.length - 1];
  const result = useResult(db, { widget: i, version, operation: 'rows', detailPage: { offset, ...sort } }, draft);
  const data = result?.data;
  const columns = (data?.columns ?? []).map(id => ({ id, field: dataset.dimensions.find(d => d.id === id) }));
  return (
    <ResultCard loading={!result} className={widthClass(w.kind, w.width)}>
      <h3><WidgetIcon kind="table" /> 数据明细</h3><CardScope index={i}/>
      {result?.error ? <p role="alert">{result.error}<RequestTrace database={db} id={result.requestID}/></p> : !data ? <QueryPending/>
        : !data.rows.length ? <p>暂无匹配数据</p> : (
          <div className="bi-scroll">
            <table>
              <thead>
                <tr>{columns.map(({ id, field }) => (
                  <th key={id} aria-sort={sort?.field === id ? (sort.direction === 'asc' ? 'ascending' : 'descending') : 'none'}>
                    <button onClick={() => orderBy(id)} title="点击列标题切换排序">
                      {field?.name || id}
                      <span aria-hidden="true">{sort?.field === id ? (sort.direction === 'asc' ? ' ↑' : ' ↓') : ' ↕'}</span>
                    </button>
                  </th>
                ))}</tr>
              </thead>
              <tbody>
                {data.rows.map((row, n) => (
                  <tr key={n}>{columns.map(({ id, field }) => (
                    <td key={id}>{displayValue(row[id], field?.format)}</td>
                  ))}</tr>
                ))}
              </tbody>
            </table>
          </div>
      )}
      {(offset > 0 || !!data?.rows.length) && (
        <footer>
          <button disabled={!offset} onClick={() => setOffsets(offsets.slice(0, -1))}>上一页</button>
          <span>第 {offsets.length} 页</span>
          <button disabled={!data?.truncated || !data.rows.length}
            onClick={() => data && setOffsets([...offsets, offset + data.rows.length])}>下一页</button>
        </footer>
      )}
    </ResultCard>
  );
}

function TableChartWidget({db,w,i,dataset,version,draft}: TableWidgetProps) {
  const { search, setSearch, term } = useCandidateSearch();
  const op = w.kind === 'filter' ? 'options' : 'value';
  const { choices, select } = useContext(Links);
  const own = choices.find((c) => c.widget === i);
  const dimension = dataset.dimensions.find(c => c.id === w.binding);
  const series = dataset.dimensions.find(c => c.id === w.series);
  const label = (value: LinkedValue) => value == null ? groupLabel(value) : displayValue(value, dimension?.format);
  const seriesLabel = (value: LinkedValue) => value == null ? groupLabel(value) : displayValue(value, series?.format);
  const onGroup = (value: LinkedValue) => select(i, value, label(value), true);
  const request = { widget: i, version, operation: op, ...(op === 'options' && term && { search: term }) };
  const choice = dataset.metrics.find((c) => c.id === (grouped(w.kind) ? w.metric : w.binding));
  const format = choice?.format ? (value: unknown) => displayValue(value, choice.format) : undefined;
  const warning = w.kind === 'pie' && pieWarning(choice);
  const result = useResult(db, warning ? null : request, draft);
  const dim = dimension?.name ?? w.binding;
  const metric = choice?.name ?? (grouped(w.kind) ? w.metric : w.binding);
  const title = grouped(w.kind)
    ? dim + ' · ' + metric + (w.kind === 'ranking' ? '排名' : w.kind === 'summary' ? '汇总' : '')
    : w.kind === 'filter'
      ? dim + '筛选'
      : w.kind === 'kpi'
        ? metric
        : '数据明细';
  const data = result?.data;
  return (
    <ResultCard loading={!warning && !result} className={widthClass(w.kind, w.width)}>
      <h3>
        <WidgetIcon kind={w.kind} /> {title}
      </h3>
      <CardScope index={i}/>
      {w.kind === 'filter' ? (
        <LinkedFilter title={title || '筛选'} index={i}
          rows={search === term ? (data?.rows ?? []).map(r => ({ key: r.label, label: label(r.label) })) : []}
          status={search !== term ? <small role="status">查询中…</small>
            : result?.error ? <small role="alert">{result.error}<RequestTrace database={db} id={result.requestID}/></small>
            : !data ? <small role="status">查询中…</small>
            : !data.rows?.length ? <small>{term ? '没有匹配的候选值' : '暂无匹配数据'}</small>
            : data.truncated && <small>仅显示部分候选值，可输入关键词缩小范围。</small>}>
          <input type="search" aria-label="检索候选" value={search} placeholder="搜索候选值"
            onChange={e => setSearch(e.target.value)} />
        </LinkedFilter>
      ) : warning ? (
        <p>{warning} 请为饼图选择记录数或合计指标。</p>
      ) : result?.error ? (
        <p role="alert">{result.error}<RequestTrace database={db} id={result.requestID}/></p>
      ) : !data ? (
        <QueryPending/>
      ) : !data.rows?.length ? (
        <p>暂无匹配数据</p>
      ) : w.kind === 'kpi' && data.rows[0].value == null ? (
        <p>—（无可计算值）</p>
      ) : (
        <>
          {w.compare && (
            <Comparison
              db={db}
              request={request}
              draft={draft}
              mode={w.compare}
              format={format} current={data.rows[0]?.value}
            />
          )}
          {w.series && (
            <SeriesWidget
              selected={own?.value} format={format} label={label} seriesLabel={seriesLabel}
              db={db}
              request={request}
              draft={draft}
              w={w}
              data={data}
              onPick={(r) => onGroup(r.label)}
            />
          )}
          {w.kind === 'kpi' && (
            <strong className="bi-number">{format ? format(data.rows[0].value) : Number(data.rows[0].value).toLocaleString()}</strong>
          )}
          {w.kind === 'chart' && !w.series && (
            <LinkedBars rows={data.rows} selected={own?.value} keyField="label" label={label} format={format ?? String}
              onPick={(r) => onGroup(r.label)} />
          )}
          {!w.series &&
            (w.kind === 'pie' || w.kind === 'line') && (
            <BIChart connectMissing={w.missing === 'connect'} descending={w.sort === 'groupDesc'} label={label} format={format} axis={w.axis} kind={w.kind} rows={data.rows} truncated={data.truncated} />
          )}
          {(w.kind === 'ranking' || w.kind === 'summary') && (
            <GroupedResult
              kind={w.kind}
              rows={data.rows}
              label={label} dimension={dim}
              metric={metric} format={format}
            />
          )}
          {data.truncated && <small>已达到返回上限，仅展示部分结果。</small>}
        </>
      )}
    </ResultCard>
  );
}
function Comparison({
  db,
  request,
  draft,
  mode,
  current,
  format = (v) => v.toLocaleString(),
}: {
  db: string;
  request: WidgetRequest;
  draft?: Page;
  mode: string;
  current?: Row[string];
  format?: (value: number) => string;
}) {
  const { range } = useContext(DateContext);
  const prior = range && priorRange(range, mode);
  const result = useResult(db, prior ? { ...request, ...prior } : null, draft);
  if (!prior) return null;
  if (result?.error) return <p role="alert">{result.error}<RequestTrace database={db} id={result.requestID}/></p>;
  if (!result?.data) return <p>正在查询对比周期…</p>;
  const base = result.data.rows[0]?.value;
  const delta = base == null || current == null ? null : Number(current) - Number(base);
  return (
    <div>
      <small>
        本期 {range?.start} 至 {range?.end} · {mode === 'year' ? '同比' : '环比'}基期 {prior.start} 至 {prior.end}
      </small>
      <p>
        上期 {base == null ? '—' : format(Number(base))}　增减 {delta == null ? '—' : format(delta)}　增幅{' '}
        {delta == null || !Number(base) ? '—' : ((100 * delta) / Math.abs(Number(base))).toFixed(1) + '%'}
      </p>
    </div>
  );
}
function SeriesWidget({
  label, seriesLabel,
  selected,
  db,
  request,
  draft,
  w,
  data,
  format = (v) => v.toLocaleString(),
  onPick,
}: {
  label?: typeof groupLabel;
  seriesLabel?: typeof groupLabel;
  selected?: LinkedValue;
  db: string;
  request: WidgetRequest;
  draft?: Page;
  w: Widget;
  data: Result;
  format?: (value: number) => string;
  onPick: (r: Row) => void;
}) {
  const {widgets} = useContext(Links);
  const control = widgets.findIndex(source=>(source.kind==='filter'||source.kind==='date') && !!linkedField(source,widgets[request.widget] ?? w));
  const pivot = w.kind === 'pivot' && !data.truncated;
  const row = useResult(db, pivot ? { ...request, operation: 'rowTotal' } : null, draft);
  const column = useResult(db, pivot ? { ...request, operation: 'columnTotal' } : null, draft);
  const grand = useResult(db, pivot ? { ...request, operation: 'grandTotal' } : null, draft);
  if (w.kind === 'pivot' && data.truncated) return <>
    <p role="status">仅显示已返回的分组，未返回的单元格用 — 表示。缩小日期或筛选范围后可查看合计。</p>
    {control>=0 && <button onClick={e=>{
      const card=e.currentTarget.closest('.bi-grid')?.children[control];
      card?.querySelector<HTMLElement>('.bi-multiselect summary, input[type=date]')?.focus();
    }}>调整关联筛选</button>}
    <SeriesDisplay kind="pivot" rows={data.rows} format={format} labelGroup={label} labelSeries={seriesLabel}/>
  </>;
  const error = row?.error || column?.error || grand?.error;
  if (error) return <p role="alert">{error}</p>;
  if (pivot && (!row?.data || !column?.data || !grand?.data)) return <p>正在查询合计…</p>;
  return (
    <SeriesDisplay connectMissing={w.missing === 'connect'} descending={w.sort === 'groupDesc'} labelGroup={label} labelSeries={seriesLabel}
      axis={w.axis}
      selected={selected}
      kind={w.kind}
      rows={data.rows}
      totals={pivot ? [row!.data!.rows, column!.data!.rows, grand!.data!.rows] : undefined}
      format={format}
      onPick={onPick}
    />
  );
}
