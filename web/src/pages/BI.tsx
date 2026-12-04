import { platformRequest } from '../api';
import { useEffect, useRef, useState } from 'react';
import { navigate } from '../navigation';
import './bi.css';

type Kind = 'filter' | 'kpi' | 'chart' | 'table';
interface Widget {
  kind: Kind;
  binding: string;
  metric?: string;
}
interface Page {
  table?: string;
  title: string;
  widgets: Widget[];
}
interface Choice {
  id: string;
  name: string;
  unit?: string;
}
interface Dataset {
  id: string;
  name: string;
  dimensions: Choice[];
  metrics: Choice[];
}
interface Model {
  modelWarning?: string;
  datasets: Dataset[];
  name: string;
  filter: string;
  dimensions: Choice[];
  metrics: Choice[];
  state: { revision: number; version: number; draft?: Page; published?: Page };
}
type Row = Record<string, string | number | null>;
interface Result {
  rows: Row[];
  columns: string[];
  truncated: boolean;
}
const labels: Record<Kind, string> = { filter: '筛选器', kpi: '指标卡', chart: '柱状图', table: '明细表' };
const blank = (): Page => ({ title: '销售分析', widgets: [] });
async function api<T>(db: string, path: string, body?: object, signal?: AbortSignal): Promise<T> {
  return platformRequest<T>('/api/databases/' + encodeURIComponent(db) + '/bi/' + path, {
    method: body ? 'POST' : 'GET',
    body: body ? JSON.stringify(body) : undefined,
    signal,
  });
}
export default function BI({ db, editor }: { db: string; editor: boolean }) {
  const [previewing, setPreviewing] = useState(false);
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
  function switchTable(table: string) {
    if (page.widgets.length && !confirm('切换数据来源会清空当前画布的组件，继续吗？')) return;
    change({ ...page, table: table || undefined, widgets: [] });
  }
  function add(kind: Kind, index = page.widgets.length) {
    if (!(kind in labels) || !usable) return;
    if (kind !== 'kpi' && page.widgets.some((w) => w.kind === kind)) {
      msg('此组件已在画布中');
      return;
    }
    const w: Widget = {
      kind,
      binding: {
        filter: ds ? ds.dimensions[0].id : 'option',
        chart: config.dimensions[0].id,
        kpi: config.metrics[0].id,
        table: 'rows',
      }[kind],
    };
    if (kind === 'chart') w.metric = config.metrics[0].id;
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
  function bind(index: number, field: 'binding' | 'metric', id: string) {
    change({ ...page, widgets: page.widgets.map((w, i) => (i === index ? { ...w, [field]: id } : w)) });
  }
  return (
    <main className="bi">
      <header>
        <div>
          <small>
            {m.name}　/　{editor ? '页面编辑' : '本人权限阅读'}
          </small>
          <h1>{editor ? 'BI 编辑页' : m.state.published?.title || 'BI 阅读页'}</h1>
        </div>
        <div className="bi-actions">
          {previewing ? (
            <button onClick={() => setPreviewing(false)}>返回编辑</button>
          ) : editor ? (
            <>
              <button
                disabled={busy || !page.widgets.length}
                onClick={() => {
                  if (confirm('清空当前画布？已发布页面会保留到下次发布。')) change({ ...page, widgets: [] });
                }}
              >
                清空画布
              </button>
              <button disabled={busy || !page.widgets.length} onClick={() => setPreviewing(true)}>
                预览草稿
              </button>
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
      {previewing ? (
        <Reader db={db} model={m} page={page} preview />
      ) : editor ? (
        <fieldset disabled={busy} className="bi-layout">
          <aside>
            <h3>组件库</h3>
            <p>拖到画布或点击添加</p>
            {(Object.keys(labels) as Kind[]).map((k) => (
              <button
                key={k}
                disabled={!usable}
                draggable
                onDragStart={(e) => e.dataTransfer.setData('bi-kind', k)}
                onClick={() => add(k)}
              >
                ＋　{labels[k]}
              </button>
            ))}
            <p>已发布版本　{m.state.version}</p>
          </aside>
          <section
            className="bi-canvas"
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => drop(e, page.widgets.length)}
          >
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
            <div className="bi-grid">
              {page.widgets.map((w, i) => (
                <article key={i} onDragOver={(e) => e.preventDefault()} onDrop={(e) => drop(e, i)}>
                  <div className="bi-row">
                    <h3>{labels[w.kind]}</h3>
                    <button
                      draggable
                      title="拖动排序"
                      aria-label="拖动排序"
                      onDragStart={(e) => e.dataTransfer.setData('bi-index', String(i))}
                    >
                      ⠿
                    </button>
                  </div>
                  {w.kind === 'filter' &&
                    (ds ? (
                      <label>
                        筛选字段{' '}
                        <select value={w.binding} onChange={(e) => bind(i, 'binding', e.target.value)}>
                          {ds.dimensions.map((c) => (
                            <option key={c.id} value={c.id}>
                              {c.name}
                            </option>
                          ))}
                        </select>
                      </label>
                    ) : (
                      <p>绑定「{m.filter}」，影响图、卡和明细。</p>
                    ))}
                  {w.kind === 'table' && <p>显示匹配记录。点击图表后，按该图的分组字段联动。</p>}
                  {(w.kind === 'chart' || w.kind === 'kpi') && (
                    <label>
                      {w.kind === 'chart' ? '分组维度' : '统计指标'}{' '}
                      <select value={w.binding} onChange={(e) => bind(i, 'binding', e.target.value)}>
                        {(w.kind === 'chart' ? config.dimensions : config.metrics).map((c) => (
                          <option key={c.id} value={c.id}>
                            {c.name}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}
                  {w.kind === 'chart' && (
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
                      onClick={() => change({ ...page, widgets: page.widgets.filter((_, j) => i !== j) })}
                    >
                      移除
                    </button>
                  </footer>
                </article>
              ))}
            </div>
            <p className="bi-drop">拖到这里追加组件</p>
          </section>
        </fieldset>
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

function useResult(db: string, input: object | null, draft?: Page) {
  const body = JSON.stringify(input);
  const [answer, set] = useState<{ key: string; data?: Result; error?: string }>();
  useEffect(() => {
    if (body === 'null') return;
    const ac = new AbortController();
    api<Result>(db, draft ? 'preview' : 'run', { ...JSON.parse(body), draft }, ac.signal)
      .then((data) => {
        if (!ac.signal.aborted) set({ key: body, data });
      })
      .catch((e) => {
        if (!ac.signal.aborted) set({ key: body, error: e.message });
      });
    return () => ac.abort();
  }, [db, body, draft]);
  return answer?.key === body ? answer : undefined;
}
function Reader(props: { db: string; model: Model; page: Page; preview?: boolean }) {
  if (props.page.table) return <TableReader {...props} />;
  if (!props.model.dimensions.length)
    return <p role="alert">此页面依赖专用数据模型。请恢复模型配置，或在编辑页选择数据表重新绑定。</p>;
  return <ModelReader {...props} />;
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
  const [option, select] = useState(0),
    [group, groupBy] = useState({ id: 0, label: '' });
  return (
    <>
      <p className="bi-context">
        {preview ? '草稿预览' : '发布版 v' + model.state.version}　·　当前平台账号绑定的业务身份　
        {group.id > 0 && <button onClick={() => groupBy({ id: 0, label: '' })}>{group.label} ×</button>}
      </p>
      <div className="bi-grid">
        {page.widgets.map((w, i) => (
          <WidgetView
            key={i}
            draft={preview ? page : undefined}
            {...{ db, model, w, i, option, group: group.id }}
            onOption={(v) => {
              select(v);
              groupBy({ id: 0, label: '' });
            }}
            onGroup={(id, label) => groupBy(group.id === id ? { id: 0, label: '' } : { id, label })}
          />
        ))}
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
  option,
  group,
  onOption,
  onGroup,
}: {
  draft?: Page;
  db: string;
  model: Model;
  w: Widget;
  i: number;
  option: number;
  group: number;
  onOption: (v: number) => void;
  onGroup: (v: number, label: string) => void;
}) {
  const [search, setSearch] = useState(''),
    [term, setTerm] = useState(''),
    [pick, setPick] = useState(''),
    [cursor, setCursor] = useState<{ key: string; ids: number[] }>({ key: '', ids: [0] }),
    [expanded, expand] = useState<{ key: string; id: number }>();
  const key = option + '/' + group,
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
          option,
          group: type === 'chart' ? 0 : group,
          after: type === 'table' ? after : 0,
        };
  const ans = useResult(db, request, draft),
    lines = useResult(
      db,
      expanded?.key === rowKey ? { ...base, operation: 'lines', option, group, order: expanded.id } : null,
      draft,
    );
  const metric = model.metrics.find((c) => c.id === (w.kind === 'chart' ? w.metric : w.binding)),
    dim = model.dimensions.find((c) => c.id === w.binding);
  const number = (v: unknown) =>
    metric?.unit === '分'
      ? '¥' + (Number(v) / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2 })
      : Number(v).toLocaleString();
  const rows = ans?.data?.rows || [];
  const title = {
    filter: model.filter + '筛选',
    chart: (dim?.name || '') + ' · ' + metric?.name,
    kpi: metric?.name,
    table: '订单明细',
  }[type];
  return (
    <article className={type === 'table' || type === 'chart' ? 'bi-wide' : ''}>
      <h3>{title}</h3>
      {type === 'filter' && (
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
          {type === 'filter' && (
            <>
              <select
                aria-label={model.filter}
                value={option}
                onChange={(e) => {
                  setPick(e.target.selectedOptions[0].text);
                  onOption(Number(e.target.value));
                }}
              >
                <option value={0}>全部{model.filter}</option>
                {option > 0 && !rows.some((r) => Number(r.id) === option) && (
                  <option value={option}>{pick}</option>
                )}
                {rows.map((r) => (
                  <option key={Number(r.id)} value={Number(r.id)}>
                    {String(r.label)}
                  </option>
                ))}
              </select>
              {ans.data.truncated && <small>仅列出部分候选，输入名称可缩小范围。</small>}
            </>
          )}
          {type === 'kpi' && <strong className="bi-number">{number(rows[0]?.value ?? 0)}</strong>}
          {type === 'chart' && (
            <>
              {rows.map((r) => (
                <button
                  className="bi-bar"
                  key={Number(r.group_id)}
                  aria-pressed={group === r.group_id}
                  onClick={() => onGroup(Number(r.group_id), String(r.label))}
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
                  <span>{number(r.value)}</span>
                </button>
              ))}
              {!rows.length && <p>无匹配数据</p>}
              {ans.data.truncated && <small>分组结果已截断</small>}
            </>
          )}
          {type === 'table' && (
            <>
              <Grid data={ans.data} open={(id) => expand({ key: rowKey, id })} />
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
function Grid({ data, open }: { data: Result; open?: (id: number) => void }) {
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
      {!data.rows.length && <p>无匹配记录</p>}
    </div>
  );
}

type TableSelection = { value: string | null } | undefined;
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
  const [filter, selectFilter] = useState<string>(),
    [group, selectGroup] = useState<TableSelection>();
  const dataset = model.datasets.find((ds) => ds.id === page.table);
  if (!dataset) return <p role="alert">数据表或开放字段已变更，请由页面作者重新核对绑定。</p>;
  return (
    <>
      <p className="bi-context">
        {dataset.name}　·　{preview ? '草稿预览' : '发布版 v' + model.state.version}　·　本人权限
        {group && <button onClick={() => selectGroup(undefined)}>清除分组：{group.value ?? '空值'} ×</button>}
      </p>
      <div className="bi-grid">
        {page.widgets.map((w, i) => (
          <TableWidget
            key={i}
            {...{ db, w, i, dataset, filter, group }}
            version={model.state.version}
            draft={preview ? page : undefined}
            onFilter={(v) => {
              selectFilter(v);
              selectGroup(undefined);
            }}
            onGroup={(v) => selectGroup(group?.value === v ? undefined : { value: v })}
          />
        ))}
      </div>
    </>
  );
}
function TableWidget({
  db,
  w,
  i,
  dataset,
  filter,
  group,
  version,
  draft,
  onFilter,
  onGroup,
}: {
  db: string;
  w: Widget;
  i: number;
  dataset: Dataset;
  filter?: string;
  group: TableSelection;
  version: number;
  draft?: Page;
  onFilter: (v: string | undefined) => void;
  onGroup: (v: string | null) => void;
}) {
  const op = w.kind === 'table' ? 'rows' : w.kind === 'filter' ? 'options' : 'value';
  const linked = w.kind === 'table' || w.kind === 'kpi';
  const result = useResult(
    db,
    {
      widget: i,
      version,
      operation: op,
      filterValue: w.kind === 'filter' ? undefined : filter,
      groupValue: linked ? group?.value : undefined,
      nullGroup: linked && group?.value === null,
    },
    draft,
  );
  const dim = dataset.dimensions.find((c) => c.id === w.binding)?.name;
  const metric = dataset.metrics.find((c) => c.id === (w.kind === 'chart' ? w.metric : w.binding))?.name;
  const title =
    w.kind === 'chart'
      ? dim + ' · ' + metric
      : w.kind === 'filter'
        ? dim + '筛选'
        : w.kind === 'kpi'
          ? metric
          : '数据明细';
  const data = result?.data;
  const magnitude = Math.max(1, ...(data?.rows ?? []).map((r) => Math.abs(Number(r.value) || 0)));
  return (
    <article className={w.kind === 'chart' || w.kind === 'table' ? 'bi-wide' : ''}>
      <h3>{title}</h3>
      {result?.error ? (
        <p role="alert">{result.error}</p>
      ) : !data ? (
        <p>查询中…</p>
      ) : (
        <>
          {w.kind === 'filter' && (
            <select
              aria-label={title}
              value={filter === undefined ? '' : JSON.stringify(filter)}
              onChange={(e) => onFilter(e.target.value === '' ? undefined : JSON.parse(e.target.value))}
            >
              <option value="">全部</option>
              {data.rows.map((r) => (
                <option key={String(r.label)} value={JSON.stringify(String(r.label))}>
                  {String(r.label) || '（空字符串）'}
                </option>
              ))}
            </select>
          )}
          {w.kind === 'kpi' && (
            <strong className="bi-number">
              {data.rows[0]?.value == null ? '—' : Number(data.rows[0].value).toLocaleString()}
            </strong>
          )}
          {w.kind === 'chart' &&
            data.rows.map((r) => {
              const v = r.label == null ? null : String(r.label);
              return (
                <button
                  key={JSON.stringify(v)}
                  className="bi-bar"
                  aria-pressed={group?.value === v}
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
          {w.kind === 'chart' && !data.rows.length && <p>无匹配记录</p>}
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
              {!data.rows.length && <p>无匹配记录</p>}
            </div>
          )}
          {data.truncated && <small>已达到返回上限，仅展示部分结果。</small>}
        </>
      )}
    </article>
  );
}
