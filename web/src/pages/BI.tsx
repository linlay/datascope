import { platformRequest } from '../api';
import { createContext, useContext, useEffect, useRef, useState } from 'react';
import { navigate } from '../navigation';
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
  AppstoreAddOutlined,
} from '@ant-design/icons';
import { DateControls, SeriesDisplay } from './BIAnalytics';
import { defaultRange, priorRange, type DateRange } from './biPeriods';
import { BIChart } from './BIChart';
import { mockResult, sampleDataset } from './biMock';
import './bi.css';

export type Kind =
  'date' | 'pivot' | 'filter' | 'kpi' | 'chart' | 'ranking' | 'summary' | 'pie' | 'line' | 'table';
export interface Widget {
  kind: Kind;
  binding: string;
  metric?: string;
  series?: string;
  compare?: string;
  preset?: string;
  grain?: string;
}
const themes = { default: '跟随控制台', ocean: '海蓝', amber: '暖砂', night: '深夜' };
type Theme = keyof typeof themes;
interface Page {
  theme?: Theme;
  table?: string;
  title: string;
  widgets: Widget[];
}
interface Choice {
  id: string;
  name: string;
  unit?: string;
  dateEligible?: boolean;
}
export interface Dataset {
  id: string;
  name: string;
  dimensions: Choice[];
  metrics: Choice[];
}
interface Model {
  hasSeries?: boolean;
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
type Row = Record<string, string | number | null>;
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
  empty = false,
}: {
  kind: Kind;
  widget?: Widget;
  model?: Model;
  dataset?: Dataset;
  empty?: boolean;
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
      <figcaption>{empty ? '暂无匹配数据 · 以下为模拟示例' : '模拟数据'}</figcaption>
      <div className="bi-mock-body" ref={(el) => el?.setAttribute('inert', '')}>
        <MockSource.Provider value={result}>
          <Links.Provider value={{ choices: [], select: () => {} }}>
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
async function api<T>(db: string, path: string, body?: object, signal?: AbortSignal): Promise<T> {
  return platformRequest<T>('/api/databases/' + encodeURIComponent(db) + '/bi/' + path, {
    method: body ? 'POST' : 'GET',
    body: body ? JSON.stringify(body) : undefined,
    signal,
  });
}
export default function BI({ db, editor }: { db: string; editor: boolean }) {
  const [preview, setPreview] = useState<{ page: Page; revision: number }>();
  const [expanded, setExpanded] = useState(false);
  function refreshPreview() {
    setPreview((previous) => ({ page, revision: (previous?.revision ?? 0) + 1 }));
  }
  const [m, setModel] = useState<Model>(),
    [page, setPage] = useState<Page>(blank),
    [error, fail] = useState(''),
    [busy, setBusy] = useState(false),
    [notice, msg] = useState(''),
    [dirty, setDirty] = useState(false);
  const seq = useRef(0);
  async function load() {
    const n = ++seq.current;
    try {
      const data = await api<Model>(db, editor ? 'editor' : 'page');
      if (n !== seq.current) return;
      setModel(data);
      setPage(
        data.state.draft ||
          data.state.published || {
            ...blank(),
            title: data.name || '数据分析',
            table: data.dimensions.length ? undefined : data.datasets[0]?.id,
          },
      );
      setDirty(false);
      fail('');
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
  function change(p: Page) {
    setPage(p);
    setDirty(true);
    msg('有未保存的修改');
  }
  async function save(op: string) {
    if (!m) return;
    setBusy(true);
    try {
      await api(db, op, { revision: m.state.revision, page });
      await load();
      msg(
        op === 'publish'
          ? '已发布，新打开的阅读页使用此版本'
          : op === 'restore'
            ? '已恢复上一发布版'
            : '草稿已保存',
      );
    } catch (e) {
      fail((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  if (!m)
    return (
      <div className="bi">
        <p role="status">{error || '正在载入 BI 页面…'}</p>
      </div>
    );
  const ds = m.datasets.find((t) => t.id === page.table);
  const config = ds ?? m;
  const usable = !!config.dimensions.length && (!page.table || !!ds);
  const dateFields = ds?.dimensions.filter((c) => c.dateEligible) || [];
  const canDate = ds ? dateFields.length > 0 : !!m.hasDate;
  const hasSeries = config.dimensions.length > 1 && (!!ds || m.hasSeries);
  const hasDate = page.widgets.some((w) => w.kind === 'date');
  const filterFields = ds?.dimensions ?? [
    { id: 'option', name: m.filter },
    ...m.dimensions.filter((d) => d.id !== 'option'),
  ];
  const filterAvailable = (id: string, index = -1) =>
    !page.widgets.some((w, i) => i !== index && w.kind === 'filter' && w.binding === id);
  const nextFilter = filterFields.find((d) => filterAvailable(d.id));
  function switchTable(table: string) {
    if (page.widgets.length && !confirm('切换数据来源会清空当前画布的组件，继续吗？')) return;
    change({ ...page, table: table || undefined, widgets: [] });
  }
  function add(kind: Kind, index = page.widgets.length) {
    if (
      !Object.prototype.hasOwnProperty.call(labels, kind) ||
      !usable ||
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
    if (kind === 'pivot') w.series = config.dimensions[1].id;
    if (grouped(kind)) w.metric = config.metrics[0].id;
    const widgets = [...page.widgets];
    widgets.splice(index, 0, w);
    change({ ...page, widgets });
  }
  function move(from: number, to: number) {
    const ws = [...page.widgets];
    if (from < 0 || from >= ws.length || to < 0 || to > ws.length) return;
    const [w] = ws.splice(from, 1);
    ws.splice(to, 0, w);
    change({ ...page, widgets: ws });
  }
  function drop(e: React.DragEvent, index: number) {
    e.preventDefault();
    e.stopPropagation();
    const kind = e.dataTransfer.getData('bi-kind') as Kind;
    const source = e.dataTransfer.getData('bi-index');
    if (kind) add(kind, index);
    else if (source !== '') move(Number(source), index);
  }
  function bind(
    index: number,
    field: 'binding' | 'metric' | 'series' | 'compare' | 'preset' | 'grain',
    id: string,
  ) {
    const widgets = page.widgets.map((w, i) => {
      if (i !== index) return w;
      const updated = { ...w, [field]: id };
      if (field === 'binding' && w.series === id) updated.series = w.kind === 'pivot' ? w.binding : '';
      return updated;
    });
    change({ ...page, widgets });
  }
  const libraryButtons = (Object.keys(labels) as Kind[]).map((k) => (
    <button
      key={k}
      title={
        k === 'date' && !canDate
          ? '需要开放的日期字段或 ISO 日期文本字段'
          : k === 'pivot' && !hasSeries
            ? '需要两个可用维度和支持系列的模型'
            : undefined
      }
      disabled={
        !usable ||
        page.widgets.length >= 16 ||
        (k === 'filter' && !nextFilter) ||
        ((k === 'table' || k === 'date') && page.widgets.some((w) => w.kind === k)) ||
        (k === 'pivot' && !hasSeries) ||
        (k === 'date' && !canDate)
      }
      draggable
      onDragStart={(e) => e.dataTransfer.setData('bi-kind', k)}
      onClick={() => add(k)}
    >
      <WidgetIcon kind={k} /> {labels[k]}
    </button>
  ));
  return (
    <main
      data-bi-theme={(editor ? page.theme : m.state.published?.theme) || 'default'}
      className={`bi${preview ? ' bi-preview-open' : ''}${expanded ? ' bi-expanded' : ''}`}
    >
      <header>
        <div>
          <small>
            {m.name}　/　{editor ? '页面编辑' : '本人权限阅读'}
          </small>
          <h1>{editor ? 'BI 编辑页' : m.state.published?.title || 'BI 阅读页'}</h1>
        </div>
        <div className="bi-actions">
          {editor ? (
            <>
              <button
                disabled={busy || !page.widgets.length}
                onClick={() => {
                  if (confirm('清空当前画布？已发布页面会保留到下次发布。')) change({ ...page, widgets: [] });
                }}
              >
                清空画布
              </button>
              {!preview && (
                <button disabled={busy || !page.widgets.length} onClick={refreshPreview}>
                  预览草稿
                </button>
              )}
              <button disabled={busy} onClick={() => void save('save')}>
                保存草稿
              </button>
              <button
                className="primary"
                disabled={busy || !page.widgets.length}
                onClick={() => void save('publish')}
              >
                发布页面
              </button>
              <button
                disabled={busy || m.state.version < 2}
                onClick={() => {
                  if (confirm('恢复上一发布版并替换当前草稿？')) void save('restore');
                }}
              >
                恢复上一版
              </button>
              <button
                onClick={() => {
                  if (!dirty || confirm('离开并放弃未保存的修改？'))
                    navigate('bi-read', undefined, { database: db });
                }}
              >
                打开阅读页
              </button>
            </>
          ) : (
            <button onClick={() => void load()}>刷新发布版</button>
          )}
        </div>
      </header>
      {editor && m.modelWarning && <p role="alert">{m.modelWarning}，可选择已开放的数据表继续搭建。</p>}
      {error && (
        <p role="alert">
          {error} <button onClick={() => void load()}>重新载入</button>
        </p>
      )}
      {editor ? (
        <div className="bi-workspace">
          <fieldset disabled={busy} className="bi-layout">
            <aside>
              <h3>组件库</h3>
              <p>拖到画布或点击添加</p>
              {libraryButtons}
              <p>已发布版本　{m.state.version}</p>
            </aside>
            <section
              className="bi-canvas"
              onDragOver={(e) => e.preventDefault()}
              onDrop={(e) => drop(e, page.widgets.length)}
            >
              {preview && (
                <details className="bi-add-menu">
                  <summary>添加组件</summary>
                  {libraryButtons}
                </details>
              )}
              <label>
                数据来源{' '}
                <select value={page.table || ''} onChange={(e) => switchTable(e.target.value)}>
                  {m.dimensions.length > 0 && <option value="">{m.name}</option>}
                  {!usable && <option value={page.table || ''}>请选择开放数据表</option>}
                  {m.datasets.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name}
                    </option>
                  ))}
                </select>
              </label>
              {!usable && <p role="status">请在查询配置中登记数据表并开放字段，再选择数据来源。</p>}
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
              <div className="bi-grid">
                {page.widgets.map((w, i) => (
                  <article key={i} onDragOver={(e) => e.preventDefault()} onDrop={(e) => drop(e, i)}>
                    <div className="bi-row">
                      <h3>
                        <WidgetIcon kind={w.kind} /> {labels[w.kind]}
                      </h3>
                      <button
                        draggable
                        title="拖动排序"
                        aria-label="拖动排序"
                        onDragStart={(e) => e.dataTransfer.setData('bi-index', String(i))}
                      >
                        <HolderOutlined />
                      </button>
                    </div>
                    <WidgetSample kind={w.kind} widget={w} model={m} dataset={ds} />
                    {w.kind === 'filter' && (
                      <label>
                        筛选字段{' '}
                        <select value={w.binding} onChange={(e) => bind(i, 'binding', e.target.value)}>
                          {filterFields.map((c) => (
                            <option key={c.id} value={c.id} disabled={!filterAvailable(c.id, i)}>
                              {c.name}
                            </option>
                          ))}
                        </select>
                      </label>
                    )}
                    {w.kind === 'date' && (
                      <>
                        {ds ? (
                          <label>
                            日期字段{' '}
                            <select value={w.binding} onChange={(e) => bind(i, 'binding', e.target.value)}>
                              {dateFields.map((c) => (
                                <option key={c.id} value={c.id}>
                                  {c.name}
                                </option>
                              ))}
                            </select>
                          </label>
                        ) : (
                          <p>{m.dateName}</p>
                        )}
                        {ds && (
                          <label>
                            分组粒度{' '}
                            <select value={w.grain || ''} onChange={(e) => bind(i, 'grain', e.target.value)}>
                              <option value="">原始值</option>
                              <option value="day">日</option>
                              <option value="month">月</option>
                              <option value="year">年</option>
                            </select>
                          </label>
                        )}
                        <label>
                          默认范围{' '}
                          <select
                            value={w.preset || 'month'}
                            onChange={(e) => bind(i, 'preset', e.target.value)}
                          >
                            <option value="month">本月</option>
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
                    {(grouped(w.kind) || w.kind === 'kpi') && (
                      <label>
                        {w.kind === 'pivot' ? '行维度' : grouped(w.kind) ? '分组维度' : '统计指标'}{' '}
                        <select value={w.binding} onChange={(e) => bind(i, 'binding', e.target.value)}>
                          {(grouped(w.kind) ? config.dimensions : config.metrics).map((c) => (
                            <option key={c.id} value={c.id}>
                              {c.name}
                            </option>
                          ))}
                        </select>
                      </label>
                    )}
                    {hasSeries && ['pivot', 'chart', 'line'].includes(w.kind) && (
                      <label>
                        {w.kind === 'pivot' ? '列维度' : '系列维度'}{' '}
                        <select value={w.series || ''} onChange={(e) => bind(i, 'series', e.target.value)}>
                          {w.kind !== 'pivot' && <option value="">单系列</option>}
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
                    {grouped(w.kind) && (
                      <label>
                        统计指标{' '}
                        <select value={w.metric} onChange={(e) => bind(i, 'metric', e.target.value)}>
                          {config.metrics.map((c) => (
                            <option key={c.id} value={c.id}>
                              {c.name}
                            </option>
                          ))}
                        </select>
                      </label>
                    )}
                    <footer>
                      <button disabled={!i} onClick={() => move(i, i - 1)}>
                        前移
                      </button>
                      <button disabled={i === page.widgets.length - 1} onClick={() => move(i, i + 1)}>
                        后移
                      </button>
                      <button
                        onClick={() =>
                          change({
                            ...page,
                            widgets: page.widgets
                              .filter((_, j) => i !== j)
                              .map((other) =>
                                w.kind === 'date' && other.compare ? { ...other, compare: '' } : other,
                              ),
                          })
                        }
                      >
                        移除
                      </button>
                    </footer>
                  </article>
                ))}
              </div>
              <div className="bi-drop">
                {!page.widgets.length && <WidgetSample kind="chart" />}
                <AppstoreAddOutlined />{' '}
                {page.widgets.length ? '拖到这里追加组件' : '从组件库点击或拖入组件，开始搭建看板'}
              </div>
            </section>
          </fieldset>
          {preview && (
            <section className="bi-preview-panel" aria-label="草稿预览">
              <div className="bi-actions">
                <button disabled={busy} onClick={refreshPreview}>
                  刷新预览
                </button>
                <button className="bi-expand" aria-pressed={expanded} onClick={() => setExpanded(!expanded)}>
                  {expanded ? '返回分栏' : '全宽预览'}
                </button>
                <button
                  onClick={() => {
                    setPreview(undefined);
                    setExpanded(false);
                  }}
                >
                  关闭预览
                </button>
                <span role="status">
                  {JSON.stringify({ ...page, theme: undefined }) !==
                    JSON.stringify({ ...preview.page, theme: undefined }) && '草稿有更新'}
                </span>
              </div>
              {preview.page.widgets.length ? (
                <Reader key={preview.revision} db={db} model={m} page={preview.page} preview />
              ) : (
                <p>当前草稿没有组件。</p>
              )}
            </section>
          )}
        </div>
      ) : m.state.published ? (
        <Reader
          key={db + ':' + m.state.version + ':' + seq.current}
          db={db}
          model={m}
          page={m.state.published}
        />
      ) : (
        <p>此库尚无已发布页面。</p>
      )}
      <small role="status">{notice}</small>
    </main>
  );
}

type LinkedValue = string | number | null;
type LinkedChoice = { widget: number; value: LinkedValue; label: string };
const Links = createContext<{
  choices: LinkedChoice[];
  select: (widget: number, value: LinkedValue | undefined, label: string, toggle?: boolean) => void;
}>({ choices: [], select: () => {} });
function useResult(db: string, input: object | null, draft?: Page) {
  const { range } = useContext(DateContext);
  const { choices } = useContext(Links);
  const mock = useContext(MockSource);
  const selections = choices.map(({ widget, value }) => ({ widget, value }));
  const body = JSON.stringify(input && { ...range, ...input, selections });
  const [answer, set] = useState<{ key: string; data?: Result; error?: string }>();
  useEffect(() => {
    if (mock || body === 'null') return;
    const ac = new AbortController();
    api<Result>(db, draft ? 'preview' : 'run', { ...JSON.parse(body), draft }, ac.signal)
      .then((data) => {
        if (!ac.signal.aborted) set({ key: body, data });
      })
      .catch((e) => {
        if (!ac.signal.aborted) set({ key: body, error: e.message });
      });
    return () => ac.abort();
  }, [db, body, draft, mock]);
  if (mock && input) return { key: body, data: mock(input), error: undefined };
  return answer?.key === body ? answer : undefined;
}
const DateContext = createContext<{ range?: DateRange; change: (range: DateRange) => void }>({
  change: () => {},
});
function Reader(props: { db: string; model: Model; page: Page; preview?: boolean }) {
  const date = props.page.widgets.find((w) => w.kind === 'date');
  const [range, change] = useState(() => defaultRange(date?.preset));
  const [choices, setChoices] = useState<LinkedChoice[]>([]);
  function select(widget: number, value: LinkedValue | undefined, label: string, toggle = false) {
    setChoices((previous) => {
      const keep = previous.filter((c) => c.widget !== widget);
      if (value === undefined || (toggle && previous.some((c) => c.widget === widget && c.value === value)))
        return keep;
      return [...keep, { widget, value, label }].sort((a, b) => a.widget - b.widget);
    });
  }
  const dims =
    props.model.datasets.find((d) => d.id === props.page.table)?.dimensions ?? props.model.dimensions;
  const reader = props.page.table ? (
    <TableReader key={date && range.start + range.end} {...props} />
  ) : props.model.dimensions.length ? (
    <ModelReader key={date && range.start + range.end} {...props} />
  ) : (
    <p role="alert">此页面依赖专用数据模型。请恢复模型配置，或在编辑页选择数据表重新绑定。</p>
  );
  return (
    <DateContext.Provider value={{ range: date ? range : undefined, change }}>
      <Links.Provider value={{ choices, select }}>
        {choices.length > 0 && (
          <div className="bi-actions" aria-label="当前筛选条件">
            {choices.map((c) => {
              const w = props.page.widgets[c.widget];
              const field = dims.find((d) => d.id === w.binding)?.name ?? props.model.filter;
              return (
                <button key={c.widget} onClick={() => select(c.widget, undefined, '')} title="清除此条件">
                  {labels[w.kind]} {c.widget + 1} · {field}：{c.label} ×
                </button>
              );
            })}
          </div>
        )}
        {reader}
      </Links.Provider>
    </DateContext.Provider>
  );
}
function DateWidget({ field }: { field?: string }) {
  const { range, change } = useContext(DateContext);
  return (
    <article>
      <h3>
        <WidgetIcon kind="date" /> 日期范围
      </h3>
      {range && <DateControls field={field} range={range} change={change} />}
    </article>
  );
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
  return (
    <>
      <p className="bi-context">
        {preview ? '草稿预览' : '发布版 v' + model.state.version}　·　当前平台账号绑定的业务身份　
      </p>
      <div className="bi-grid">
        {page.widgets.map((w, i) =>
          w.kind === 'date' ? (
            <DateWidget key={i} field={model.dateName} />
          ) : (
            <WidgetView key={i} draft={preview ? page : undefined} {...{ db, model, w, i }} />
          ),
        )}
      </div>
    </>
  );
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
  const [search, setSearch] = useState(''),
    [term, setTerm] = useState(''),
    [cursor, setCursor] = useState<{ key: string; ids: number[] }>({ key: '', ids: [0] }),
    [expanded, expand] = useState<{ key: string; id: number }>();
  const { range } = useContext(DateContext);
  const { choices, select } = useContext(Links);
  const own = choices.find((c) => c.widget === i);
  const onGroup = (key: LinkedValue, label: string) => select(i, key, label, true);
  const key = JSON.stringify([choices, range]),
    ids = cursor.key === key ? cursor.ids : [0],
    after = ids[ids.length - 1],
    rowKey = key + '/' + after;
  useEffect(() => {
    const timer = setTimeout(() => setTerm(search), 280);
    return () => clearTimeout(timer);
  }, [search]);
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
  const ans = useResult(db, request, draft),
    lines = useResult(
      db,
      expanded?.key === rowKey ? { ...base, operation: 'lines', order: expanded.id } : null,
      draft,
    );
  const metric = model.metrics.find((c) => c.id === (grouped(w.kind) ? w.metric : w.binding)),
    dim = model.dimensions.find((c) => c.id === w.binding);
  const number = (v: unknown) =>
    metric?.unit === '分'
      ? '¥' +
        (Number(v) / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
      : Number(v).toLocaleString();
  const rows = ans?.data?.rows || [];
  const title = {
    pivot: '数据透视表 · ' + metric?.name,
    date: '日期范围',
    filter: (w.binding === 'option' ? model.filter : dim?.name) + '筛选',
    pie: (dim?.name || '') + ' · ' + metric?.name,
    line: (dim?.name || '') + ' · ' + metric?.name,
    ranking: (dim?.name || '') + ' · ' + metric?.name + '排名',
    summary: (dim?.name || '') + ' · ' + metric?.name + '汇总',
    chart: (dim?.name || '') + ' · ' + metric?.name,
    kpi: metric?.name,
    table: '订单明细',
  }[type];
  return (
    <article className={type === 'table' || grouped(type) ? 'bi-wide' : ''}>
      <h3>
        <WidgetIcon kind={w.kind} /> {title}
      </h3>
      {type === 'filter' && w.binding === 'option' && (
        <label>
          检索候选{' '}
          <input placeholder="名称或编码" value={search} onChange={(e) => setSearch(e.target.value)} />
        </label>
      )}
      {ans?.error ? (
        <p role="alert">{ans.error}</p>
      ) : !ans?.data ? (
        <p>查询中…</p>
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
          {w.series &&
            (ans.data.rows.length ? (
              <SeriesWidget
                selected={own?.value}
                db={db}
                request={request}
                draft={draft}
                w={w}
                data={ans.data}
                format={number}
                onPick={(r) => onGroup(r.group_id, String(r.label))}
              />
            ) : (
              <WidgetSample kind={w.kind} widget={w} model={model} empty />
            ))}
          {type === 'filter' && (
            <>
              <LinkedFilter
                title={title || '筛选'}
                index={i}
                rows={rows.map((r) => ({ key: w.binding === 'option' ? r.id : r.group_id, label: r.label }))}
              />
              {ans.data.truncated && <small>仅列出部分候选，输入名称可缩小范围。</small>}
            </>
          )}
          {type === 'kpi' &&
            (rows[0]?.value == null ? (
              <WidgetSample kind={type} widget={w} model={model} empty />
            ) : (
              <strong className="bi-number">{number(rows[0].value)}</strong>
            ))}
          {!w.series &&
            (type === 'pie' || type === 'line') &&
            (rows.length ? (
              <BIChart kind={type} rows={rows} truncated={ans.data.truncated} format={number} />
            ) : (
              <WidgetSample kind={type} widget={w} model={model} empty />
            ))}
          {(type === 'ranking' || type === 'summary') && (
            <GroupedResult
              emptySample={<WidgetSample kind={type} widget={w} model={model} empty />}
              kind={type}
              rows={rows}
              dimension={dim?.name}
              metric={metric?.name}
              format={number}
            />
          )}
          {(type === 'filter' || type === 'chart') && !w.series && !rows.length && (
            <WidgetSample kind={type} widget={w} model={model} empty />
          )}
          {type === 'chart' && !w.series && (
            <>
              {rows.map((r) => (
                <button
                  className="bi-bar"
                  key={JSON.stringify(r.group_id)}
                  aria-pressed={own?.value === r.group_id}
                  onClick={() => onGroup(r.group_id, String(r.label))}
                >
                  <span>{String(r.label)}</span>
                  <i>
                    <b
                      style={{
                        width:
                          (100 * Number(r.value)) / Math.max(1, ...rows.map((x) => Number(x.value))) + '%',
                      }}
                    />
                  </i>
                  <span>{r.value == null ? '—' : number(r.value)}</span>
                </button>
              ))}
            </>
          )}
          {grouped(type) && ans.data.truncated && <small>分组结果已截断</small>}
          {type === 'table' && (
            <>
              <Grid
                data={ans.data}
                emptySample={<WidgetSample kind="table" widget={w} model={model} empty />}
                open={(id) => expand({ key: rowKey, id })}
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
                    <p role="alert">{lines.error}</p>
                  ) : lines?.data ? (
                    <>
                      <Grid data={lines.data} />
                      {lines.data.truncated && <small>明细已达返回上限</small>}
                    </>
                  ) : (
                    <p>查询中…</p>
                  )}
                </section>
              )}
            </>
          )}
        </>
      )}
    </article>
  );
}
function GroupedResult({
  emptySample,
  kind,
  rows,
  dimension,
  metric,
  format = (v) => Number(v).toLocaleString(),
}: {
  emptySample: React.ReactNode;
  kind: 'ranking' | 'summary';
  rows: Row[];
  dimension?: string;
  metric?: string;
  format?: (value: unknown) => string;
}) {
  if (!rows.length) return emptySample;
  if (kind === 'ranking')
    return (
      <ol className="bi-ranking">
        {rows.slice(0, 10).map((r, i) => (
          <li key={i}>
            <span>{String(r.label ?? '空值')}</span>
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
              <td>{String(r.label ?? '空值')}</td>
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
  emptySample,
}: {
  data: Result;
  emptySample?: React.ReactNode;
  open?: (id: number) => void;
}) {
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
      {!data.rows.length && (emptySample ?? <p>暂无匹配数据</p>)}
    </div>
  );
}

function LinkedFilter({
  title,
  index,
  rows,
}: {
  title: string;
  index: number;
  rows: { key: LinkedValue; label: LinkedValue }[];
}) {
  const { choices, select } = useContext(Links);
  const own = choices.find((c) => c.widget === index);
  const options = rows.map((r) => ({
    key: JSON.stringify(r.key),
    label: String(r.label ?? '空值') || '（空字符串）',
  }));
  const value = own ? JSON.stringify(own.value) : '';
  if (own && !options.some((o) => o.key === value)) options.unshift({ key: value, label: own.label });
  return (
    <select
      aria-label={title}
      value={value}
      onChange={(e) =>
        select(
          index,
          e.target.value ? JSON.parse(e.target.value) : undefined,
          e.target.selectedOptions[0].text,
        )
      }
    >
      <option value="">全部</option>
      {options.map((o) => (
        <option key={o.key} value={o.key}>
          {o.label}
        </option>
      ))}
    </select>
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
  const dataset = model.datasets.find((ds) => ds.id === page.table);
  if (!dataset) return <p role="alert">数据表或开放字段已变更，请由页面作者重新核对绑定。</p>;
  return (
    <>
      <p className="bi-context">
        {dataset.name}　·　{preview ? '草稿预览' : '发布版 v' + model.state.version}　·　本人权限
      </p>
      <div className="bi-grid">
        {page.widgets.map((w, i) =>
          w.kind === 'date' ? (
            <DateWidget key={i} field={dataset.dimensions.find((c) => c.id === w.binding)?.name} />
          ) : (
            <TableWidget
              key={i}
              {...{ db, w, i, dataset }}
              version={model.state.version}
              draft={preview ? page : undefined}
            />
          ),
        )}
      </div>
    </>
  );
}
function TableWidget({
  db,
  w,
  i,
  dataset,
  version,
  draft,
}: {
  db: string;
  w: Widget;
  i: number;
  dataset: Dataset;
  version: number;
  draft?: Page;
}) {
  const op = w.kind === 'table' ? 'rows' : w.kind === 'filter' ? 'options' : 'value';
  const { choices, select } = useContext(Links);
  const own = choices.find((c) => c.widget === i);
  const onGroup = (value: LinkedValue) => select(i, value, String(value ?? '空值'), true);
  const request = { widget: i, version, operation: op };
  const result = useResult(db, request, draft);
  const dim = dataset.dimensions.find((c) => c.id === w.binding)?.name;
  const metric = dataset.metrics.find((c) => c.id === (grouped(w.kind) ? w.metric : w.binding))?.name;
  const title = grouped(w.kind)
    ? dim + ' · ' + metric + (w.kind === 'ranking' ? '排名' : w.kind === 'summary' ? '汇总' : '')
    : w.kind === 'filter'
      ? dim + '筛选'
      : w.kind === 'kpi'
        ? metric
        : '数据明细';
  const data = result?.data;
  const magnitude = Math.max(1, ...(data?.rows ?? []).map((r) => Math.abs(Number(r.value) || 0)));
  return (
    <article className={grouped(w.kind) || w.kind === 'table' ? 'bi-wide' : ''}>
      <h3>
        <WidgetIcon kind={w.kind} /> {title}
      </h3>
      {result?.error ? (
        <p role="alert">{result.error}</p>
      ) : !data ? (
        <p>查询中…</p>
      ) : (
        <>
          {w.compare && (
            <Comparison
              db={db}
              request={request}
              draft={draft}
              mode={w.compare}
              current={data.rows[0]?.value}
            />
          )}
          {w.series &&
            (data.rows.length ? (
              <SeriesWidget
                selected={own?.value}
                db={db}
                request={request}
                draft={draft}
                w={w}
                data={data}
                onPick={(r) => onGroup(r.label)}
              />
            ) : (
              <WidgetSample kind={w.kind} widget={w} dataset={dataset} empty />
            ))}
          {w.kind === 'filter' && (
            <LinkedFilter
              title={title || '筛选'}
              index={i}
              rows={data.rows.map((r) => ({ key: r.label, label: r.label }))}
            />
          )}
          {w.kind === 'kpi' &&
            (data.rows[0]?.value == null ? (
              <WidgetSample kind="kpi" widget={w} dataset={dataset} empty />
            ) : (
              <strong className="bi-number">{Number(data.rows[0].value).toLocaleString()}</strong>
            ))}
          {w.kind === 'chart' &&
            !w.series &&
            data.rows.map((r) => {
              const v = r.label;
              return (
                <button
                  key={JSON.stringify(v)}
                  className="bi-bar"
                  aria-pressed={own?.value === v}
                  onClick={() => onGroup(v)}
                >
                  <span>{v ?? '空值'}</span>
                  <i>
                    <b style={{ width: (Math.abs(Number(r.value) || 0) * 100) / magnitude + '%' }} />
                  </i>
                  <span>{r.value ?? '—'}</span>
                </button>
              );
            })}
          {(w.kind === 'filter' || w.kind === 'chart') && !w.series && !data.rows.length && (
            <WidgetSample kind={w.kind} widget={w} dataset={dataset} empty />
          )}
          {!w.series &&
            (w.kind === 'pie' || w.kind === 'line') &&
            (data.rows.length ? (
              <BIChart kind={w.kind} rows={data.rows} truncated={data.truncated} />
            ) : (
              <WidgetSample kind={w.kind} widget={w} dataset={dataset} empty />
            ))}
          {(w.kind === 'ranking' || w.kind === 'summary') && (
            <GroupedResult
              emptySample={<WidgetSample kind={w.kind} widget={w} dataset={dataset} empty />}
              kind={w.kind}
              rows={data.rows}
              dimension={dim}
              metric={metric}
            />
          )}
          {w.kind === 'table' && (
            <div className="bi-scroll">
              <table>
                <thead>
                  <tr>
                    {data.columns.map((c) => (
                      <th key={c}>{dataset.dimensions.find((d) => d.id === c)?.name || c}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {data.rows.map((r, n) => (
                    <tr key={n}>
                      {data.columns.map((c) => (
                        <td key={c}>{String(r[c] ?? '—')}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
              {!data.rows.length && <WidgetSample kind="table" widget={w} dataset={dataset} empty />}
            </div>
          )}
          {data.truncated && <small>已达到返回上限，仅展示部分结果。</small>}
        </>
      )}
    </article>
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
  request: object;
  draft?: Page;
  mode: string;
  current?: Row[string];
  format?: (value: number) => string;
}) {
  const { range } = useContext(DateContext);
  const prior = range && priorRange(range, mode);
  const result = useResult(db, prior ? { ...request, ...prior } : null, draft);
  if (!prior) return null;
  if (result?.error) return <p role="alert">{result.error}</p>;
  if (!result?.data) return <p>正在查询对比周期…</p>;
  const base = result.data.rows[0]?.value;
  const delta = base == null || current == null ? null : Number(current) - Number(base);
  return (
    <div>
      <small>
        {mode === 'year' ? '同比' : '环比'} · {prior.start} 至 {prior.end}
      </small>
      <p>
        上期 {base == null ? '—' : format(Number(base))}　增减 {delta == null ? '—' : format(delta)}　增幅{' '}
        {delta == null || !Number(base) ? '—' : ((100 * delta) / Math.abs(Number(base))).toFixed(1) + '%'}
      </p>
    </div>
  );
}
function SeriesWidget({
  selected,
  db,
  request,
  draft,
  w,
  data,
  format = (v) => v.toLocaleString(),
  onPick,
}: {
  selected?: LinkedValue;
  db: string;
  request: object;
  draft?: Page;
  w: Widget;
  data: Result;
  format?: (value: number) => string;
  onPick: (r: Row) => void;
}) {
  const pivot = w.kind === 'pivot' && !data.truncated;
  const row = useResult(db, pivot ? { ...request, operation: 'rowTotal' } : null, draft);
  const column = useResult(db, pivot ? { ...request, operation: 'columnTotal' } : null, draft);
  const grand = useResult(db, pivot ? { ...request, operation: 'grandTotal' } : null, draft);
  if (w.kind === 'pivot' && data.truncated) return <p>透视结果已截断，请缩小筛选范围后查看合计。</p>;
  const error = row?.error || column?.error || grand?.error;
  if (error) return <p role="alert">{error}</p>;
  if (pivot && (!row?.data || !column?.data || !grand?.data)) return <p>正在查询合计…</p>;
  return (
    <SeriesDisplay
      selected={selected}
      kind={w.kind}
      rows={data.rows}
      totals={pivot ? [row!.data!.rows, column!.data!.rows, grand!.data!.rows] : undefined}
      format={format}
      onPick={onPick}
    />
  );
}
