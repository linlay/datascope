import assert from 'node:assert/strict';
import { after, before, test } from 'node:test';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';

const { chromium } = createRequire(import.meta.url)(process.env.DATASCOPE_PLAYWRIGHT || 'playwright');
const dataset = {
  id: 'sales', name: 'Sales',
  dimensions: [{ id: 'region', name: 'Region' }, { id: 'channel', name: 'Channel' }],
  metrics: [{ id: 'count', aggregation: 'count', name: 'Count' }],
};
const chart = { kind: 'chart', binding: 'region', metric: 'count' };
let server, browser, base;
before(async () => {
  server = await createServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    server: { host: '127.0.0.1', strictPort: false, port: 0 }, logLevel: 'error',
  });
  await server.listen();
  base = 'http://127.0.0.1:' + server.httpServer.address().port + '/tests/bi-fixture.html';
  browser = await chromium.launch({ executablePath: process.env.DATASCOPE_CHROMIUM });
});
after(async () => { await browser?.close(); await server?.close(); });

async function open(t, { table, editor, widgets, query, write, configure = false, capabilities = {}, metrics = dataset.metrics, dimensions = dataset.dimensions }) {
  const page = await browser.newPage({ viewport: { width: 1600, height: 1000 } });
  const nativeDialogs = [];
  page.on('dialog', async dialog => {
    nativeDialogs.push(dialog.type());
    await dialog.dismiss();
  });
  t.after(async () => {
    await page.close();
    assert.deepEqual(nativeDialogs, [], 'BI must use system dialogs');
  });
  const doc = { title: 'Initial', table, widgets };
  const state = { draft: doc, published: doc, revision: 7, version: 3 };
  await page.route('**/bi/*', async route => {
    const op = route.request().url().split('/').pop();
    const input = route.request().postDataJSON();
    if (op === 'editor' || op === 'page') {
      await route.fulfill({ json: { ...dataset, metrics, dimensions, datasets: [{ ...dataset, metrics, dimensions }], state, hasSeries: true, ...capabilities } });
    } else if (op.startsWith('snapshot?version=')) {
      await route.fulfill({json:{...doc,title:'Earlier',widgets:[...widgets].reverse()}});
    } else if (op === 'save' || op === 'publish') {
      await write(op, input, state);
      await route.fulfill({ json: { saved: true, revision: ++state.revision,
        version: op === 'publish' ? ++state.version : state.version } });
    } else {
      const rows = await query(input, op);
      await route.fulfill({ json: Array.isArray(rows) ? { rows, columns: Object.keys(rows[0] ?? {}), truncated: false } : rows });
    }
  });
  await page.goto(base + (editor ? '?edit' + (configure ? '&configure' : '') : ''));
  return page;
}

async function inspectCard(page, index) {
  await page.locator('.bi-canvas .bi-pick').nth(index).click();
  return page.getByRole('complementary', { name: '配置面板' });
}

for (const [op, button] of [['save', '保存草稿'], ['publish', '发布页面']]) {
  test(op + ' acknowledges only the submitted edits', async t => {
    let acknowledge;
    const delayed = new Promise(resolve => { acknowledge = resolve; });
    const calls = [];
    const page = await open(t, { editor: true, table: 'sales', widgets: [chart],
      write: async (action, input) => {
        calls.push({ action, ...input });
        if (calls.length === 1) await delayed;
      },
    });
    const title = page.getByLabel('页面名称');
    await title.fill('Submitted');
    await page.getByRole('button', { name: button, exact: true }).click();
    await title.fill('Later edit');
    acknowledge();
    await page.getByText(/后续修改尚未保存/).waitFor();
    assert.equal(await title.inputValue(), 'Later edit');
    await page.getByRole('button', { name: '保存草稿', exact: true }).click();
    await page.getByText('草稿已保存', { exact: true }).waitFor();
    assert.deepEqual(calls.map(c => [c.action, c.revision, c.page.title]),
      [[op, 7, 'Submitted'], ['save', 8, 'Later edit']]);
  });
}

for (const table of ['sales', undefined]) {
  for (const editor of [true, false]) {
    test((table || 'model') + (editor ? ' preview' : ' reader') + ' renders real empty results', async t => {
      const widgets = ['filter', 'chart', 'line', 'pie', 'ranking', 'summary', 'table', 'pivot'].map(kind =>
        ({ ...chart, kind, ...(kind === 'pivot' ? { series: 'channel' } : {}) }));
      widgets.push(...Array.from({ length: 3 }, () => ({ kind: 'kpi', binding: 'count' })));
      const page = await open(t, { editor, table, widgets, query: ({ widget }) =>
        widget === 9 ? [{ value: null }] : widget === 10 ? [{ value: 0 }] : [] });
      if (editor) {
        await page.getByRole('button', { name: '预览草稿' }).click();
        assert.equal(await page.locator('.bi-canvas').isVisible(), false);
      }
      const view = page.locator(editor ? '.bi-preview-panel' : '.bi');
      await view.getByText('暂无匹配数据', { exact: true }).nth(8).waitFor();
      await view.getByText('—（无可计算值）', { exact: true }).waitFor();
      await view.locator('.bi-number', { hasText: /^0$/ }).waitFor();
      assert.equal(await view.locator('.bi-sample, table, .bi-bar').count(), 0);
    });
  }
  test((table || 'model') + ' grouped bars retain zero-value selection', async t => {
    const values = [-4, 0, 8];
    const page = await open(t, { table, widgets: [{ ...chart, series: 'channel' }],
      query: () => values.map((value, i) => ({ value, label: 'Group ' + i, series: 'Online',
        ...(table ? {} : { group_id: i, series_id: 1 }) })) });
    const bars = page.locator('svg g[role="button"]');
    await bars.nth(2).waitFor();
    const rects = await bars.evaluateAll(groups => groups.map(g => {
      const rect = g.querySelector('rect');
      return [Number(rect.getAttribute('y')), Number(rect.getAttribute('height'))];
    }));
    const axis = rects[1][0];
    assert.equal(rects[1][1], 0);
    assert.equal(rects[0][0], axis);
    assert.ok(Math.abs(rects[2][0] + rects[2][1] - axis) < 0.01);
    await bars.nth(1).click();
    await page.getByRole('button', { name: /Group 1 ×/ }).waitFor();
  });

  test((table || 'model') + ' bars share a baseline and retain signed geometry', async t => {
    const cases = [[-4, 0, 8], [-2, -4], [2, 4], [0, 0]];
    const page = await open(t, { table, widgets: cases.map(() => chart),
      query: ({ widget }) => cases[widget].map((value, index) => ({ value, label: 'Group ' + index, group_id: index })) });
    const charts = page.locator('.bi-bars');
    await charts.nth(cases.length - 1).waitFor();
    for (const [i, values] of cases.entries()) {
      const geometry = await charts.nth(i).locator('.bi-bar').evaluateAll(bars => bars.map(bar => {
        const track = bar.querySelector('i').getBoundingClientRect();
        const rect = bar.querySelector('b').getBoundingClientRect();
        return { axis: bar.querySelector('em').getBoundingClientRect().left,
          start: rect.left, end: rect.right, width: rect.width, track: track.width };
      }));
      const span = Math.max(0, ...values) - Math.min(0, ...values) || 1;
      for (const [j, g] of geometry.entries()) {
        assert.ok(Math.abs(g.axis - geometry[0].axis) < 1);
        assert.ok(Math.abs((values[j] < 0 ? g.end : g.start) - g.axis) < 1);
        assert.ok(Math.abs(g.width - g.track * Math.abs(values[j]) / span) < 1);
      }
    }
  });
}

const pieMetrics = ['avg', 'min', 'max', 'distinct', 'unknown', 'count', 'sum'].map(aggregation =>
  ({ id: aggregation, name: aggregation, aggregation }));
const reasons = [/平均值/, /极值/, /极值/, /重复计算/, /尚未确认/];
for (const table of ['sales', undefined]) {
  test((table || 'model') + ' pie options explain exclusions and preserve legacy bindings', async t => {
    const page = await open(t, { table, editor: true, metrics: pieMetrics,
      widgets: [{ ...chart, kind: 'pie', metric: 'avg' }], query: () => [] });
    const cards = page.locator('.bi-canvas > .bi-grid > article');
    const old = (await inspectCard(page, 0)).getByLabel('取值指标');
    assert.equal(await old.inputValue(), 'avg');
    await page.getByRole('button', { name: '饼图', exact: true }).click();
    const select = page.locator('.bi-inspector').getByLabel('取值指标');
    assert.equal(await select.inputValue(), 'count');
    for (const [i, { id }] of pieMetrics.entries()) {
      const option = select.locator('option[value="' + id + '"]');
      assert.equal(await option.evaluate(el => el.matches(':disabled')), i < reasons.length, id);
      if (i < reasons.length) assert.match(await option.textContent(), reasons[i]);
    }
    await inspectCard(page, 0);
    await old.selectOption('sum');
    await cards.first().locator('.bi-pie-disc').waitFor();
  });

  for (const editor of [true, false]) {
    test((table || 'model') + (editor ? ' preview' : ' reader') + ' suppresses only incompatible pies', async t => {
      const requests = [];
      const page = await open(t, { table, editor, metrics: pieMetrics,
        widgets: pieMetrics.map(m => ({ ...chart, kind: 'pie', metric: m.id })),
        query: ({ widget }) => {
          requests.push(widget);
          return [{ label: 'A', value: 1 }, { label: 'B', value: 3 }];
        } });
      if (editor) await page.getByRole('button', { name: '预览草稿' }).click();
      const cards = page.locator((editor ? '.bi-preview-panel' : '.bi') + ' .bi-grid > article');
      for (const [i, reason] of reasons.entries()) {
        await cards.nth(i).getByText(reason).waitFor();
        assert.equal(await cards.nth(i).locator('.bi-pie').count(), 0);
      }
      for (const i of [5, 6]) await cards.nth(i).getByText('25%', { exact: true }).waitFor();
      assert.deepEqual([...new Set(requests)].sort(), [5, 6]);
    });
  }
}

test('a model with only non-additive metrics keeps other chart types available', async t => {
  const page = await open(t, { editor: true, metrics: pieMetrics.slice(0, 5), widgets: [] });
  await page.getByText(/当前数据来源没有可相加/).waitFor();
  assert.ok(await page.getByRole('button', { name: '饼图', exact: true }).isDisabled());
  await page.getByRole('button', { name: '柱状图', exact: true }).click();
  assert.equal(await page.getByLabel('取值指标').inputValue(), 'avg');
});

const dates = [...dataset.dimensions, { id: 'when', name: 'Event date', dateEligible: true }];
test('date range and per-chart grains can be edited independently', async t => {
  const writes = [];
  const page = await open(t, { table: 'sales', editor: true, dimensions: dates,
    widgets: [{ kind: 'date', binding: 'when' }, { ...chart, binding: 'when', grain: 'day' },
      { ...chart, kind: 'line', binding: 'when', grain: 'month' }],
    write: async (_op, body) => writes.push(body.page.widgets) });
  const cards = page.locator('.bi-canvas > .bi-grid > article');
  await (await inspectCard(page, 2)).getByLabel('横轴日期粒度').selectOption('year');
  await (await inspectCard(page, 2)).getByLabel('横轴类型').selectOption('time');
  await (await inspectCard(page, 2)).getByLabel('缺失值处理').selectOption('connect');
  assert.equal(await (await inspectCard(page, 1)).getByLabel('类别日期粒度').inputValue(), 'day');
  assert.equal(await (await inspectCard(page, 0)).getByLabel('类别日期粒度').count(), 0);
  await page.locator('.bi-canvas > .bi-grid > article').nth(0).getByRole('button', { name: '移除' }).click();
  await page.getByRole('button', { name: '保存草稿' }).click();
  await page.getByText('草稿已保存', { exact: true }).waitFor();
  assert.deepEqual(writes[0].map(w => [w.grain,w.axis,w.missing]), [['day',undefined,undefined],['year','time','connect']]);
});

for (const editor of [true, false]) {
  test((editor ? 'preview' : 'reader') + ' plots actual elapsed time for single and multiple series', async t => {
    const line = { ...chart, kind: 'line', binding: 'when', grain: 'day' };
    const page = await open(t, { table: 'sales', editor, dimensions: dates,
      widgets: [line, { ...line, axis: 'time' }, { ...line, axis: 'time', series: 'channel' }, { ...line, axis: 'time' }],
      query: ({ widget }) => ['2026-01-01', '2026-01-02', widget === 3 ? '2026-02-30' : '2026-01-10']
        .map((label, i) => ({ label, value: i + 1, series: 'Web' })) });
    if (editor) await page.getByRole('button', { name: '预览草稿' }).click();
    const cards = page.locator((editor ? '.bi-preview-panel' : '.bi') + ' .bi-grid > article');
    for (const [index, expected] of [1, 8, 8].entries()) {
      const dots = cards.nth(index).locator('circle');
      await dots.nth(2).waitFor();
      const xs = await dots.evaluateAll(nodes => nodes.map(n => Number(n.getAttribute('cx'))));
      assert.ok(Math.abs((xs[2]-xs[1])/(xs[1]-xs[0]) - expected) < 1e-6);
    }
    await cards.nth(3).getByText(/连续时间轴需要有效/).waitFor();
    assert.equal(await cards.nth(3).locator('circle').count(), 0);
  });
}

test('custom filter targets survive reorder and deletion without selecting new cards', async t => {
  const writes = [];
  const page = await open(t, { editor: true, table: 'sales', widgets: [
    { kind: 'filter', binding: 'region' }, { kind: 'kpi', binding: 'count' }, { kind: 'kpi', binding: 'count' }],
    write: async (_op, body) => writes.push(body.page.widgets) });
  const cards = page.locator('.bi-canvas > .bi-grid > article');
  await (await inspectCard(page, 0)).locator('.bi-link-settings summary').click();
  await (await inspectCard(page, 0)).locator('select[aria-label="作用范围"]').selectOption('custom');
  const targets = (await inspectCard(page, 0)).locator('.bi-scope input');
  await targets.nth(1).uncheck();
  await page.locator('.bi-canvas > .bi-grid > article').nth(2).getByRole('button', { name: '前移' }).click();
  await inspectCard(page, 0);
  assert.equal(await targets.nth(0).isChecked(), false);
  assert.equal(await targets.nth(1).isChecked(), true);
  await page.getByRole('button', { name: '指标卡', exact: true }).click();
  await inspectCard(page, 0);
  assert.equal(await targets.nth(2).isChecked(), false);
  await page.getByRole('button', { name: '保存草稿', exact: true }).click();
  await page.getByText('草稿已保存', { exact: true }).waitFor();
  assert.deepEqual(writes[0][0].targets, [writes[0][2].id]);
  await page.locator('.bi-canvas > .bi-grid > article').nth(2).getByRole('button', { name: '移除' }).click();
  await page.getByRole('button', { name: '保存草稿', exact: true }).click();
  await page.getByText('草稿已保存', { exact: true }).waitFor();
  assert.deepEqual(writes[1][0].targets, []);
});

for (const editor of [true, false]) {
  test((editor ? 'preview' : 'reader') + ' multi-select updates only the chosen cards', async t => {
    let baselineQueries = 0;
    const page = await open(t, { editor, table: 'sales', widgets: [
      { id: 'filter', kind: 'filter', binding: 'region', targets: ['local'] },
      { id: 'local', kind: 'kpi', binding: 'count' }, { id: 'national', kind: 'kpi', binding: 'count' }],
      query: ({ widget, selections }) => {
        if (widget === 0) return [{ label: '华东' }, { label: '华南' }];
        if (widget === 2) baselineQueries++;
        const picked = selections[0];
        return [{ value: picked ? 10 * (picked.values?.length ?? 1) : 100 }];
      } });
    if (editor) await page.getByRole('button', { name: '预览草稿' }).click();
    const view = page.locator(editor ? '.bi-preview-panel' : '.bi');
    const cards = view.locator('.bi-grid > article');
    const local = cards.nth(1);
    await cards.nth(2).getByText('100', { exact: true }).waitFor();
    const initial = baselineQueries;
    await cards.first().locator('.bi-multiselect summary').click();
    await cards.first().getByLabel('华东', { exact: true }).check();
    await local.getByText('10', { exact: true }).waitFor();
    await cards.first().getByLabel('华南', { exact: true }).check();
    await local.getByText('20', { exact: true }).waitFor();
    await view.getByRole('button', { name: /华东 ×/ }).click();
    await local.getByText('10', { exact: true }).waitFor();
    await cards.first().locator('.bi-multiselect summary').click();
    assert.equal(await cards.first().getByLabel('华东', { exact: true }).isChecked(), false);
    assert.equal(await cards.first().getByLabel('华南', { exact: true }).isChecked(), true);
    await cards.first().getByRole('button', { name: '清空选择' }).click();
    await local.getByText('100', { exact: true }).waitFor();
    assert.equal(baselineQueries, initial);
  });
}

for (const editor of [true, false]) {
  test((editor ? 'preview' : 'reader') + ' searches for additional candidates while retaining selected stores', async t => {
    const terms = [];
    const page = await open(t, { editor, table: 'sales', widgets: [
      { kind: 'filter', binding: 'region' }, { kind: 'kpi', binding: 'count' }],
      query: ({ widget, search, selections }) => {
        if (widget === 1) return [{ value: selections[0]?.values?.length ?? (selections.length ? 1 : 0) }];
        terms.push(search ?? '');
        if (!search) return [{ label: '上海门店' }];
        return search === '杭州' ? [{ label: '杭州门店' }] : [];
      } });
    if (editor) await page.getByRole('button', { name: '预览草稿' }).click();
    const view = page.locator(editor ? '.bi-preview-panel' : '.bi');
    const filter = view.locator('.bi-grid > article').first();
    await filter.locator('.bi-multiselect summary').click();
    await filter.getByLabel('上海门店', { exact: true }).check();
    const input = filter.getByRole('searchbox', { name: '检索候选' });
    await input.fill('杭州');
    await filter.getByLabel('杭州门店', { exact: true }).check();
    await view.locator('.bi-number', { hasText: /^2$/ }).waitFor();
    assert.ok(await filter.getByLabel('上海门店', { exact: true }).isChecked());
    await input.fill('无匹配');
    await filter.getByText('没有匹配的候选值').waitFor();
    assert.ok(await filter.getByLabel('杭州门店', { exact: true }).isChecked());
    await filter.getByLabel('上海门店', { exact: true }).click();
    await filter.getByLabel('上海门店', { exact: true }).waitFor({ state: 'detached' });
    await input.fill('');
    await filter.getByLabel('上海门店', { exact: true }).waitFor();
    assert.ok(await filter.getByLabel('杭州门店', { exact: true }).isChecked());
    assert.deepEqual(terms, ['', '杭州', '无匹配', '']);
  });
}

test('field defaults apply on selection and preserve existing metrics and date bindings', async t => {
  const dimensions = [
    {id:'name',name:'Customer',role:'dimension',defaultAggregation:'distinct'},
    {id:'store_id',name:'Store',role:'identifier',defaultAggregation:'distinct'},
    {id:'ratio',name:'Margin',role:'measure',defaultAggregation:'avg',format:'percent'},
    {id:'day',name:'Day',role:'date',dateEligible:true,defaultAggregation:'distinct'},
  ];
  const metrics = [...dataset.metrics, ...['sum:store_id','distinct:store_id','avg:ratio','sum:ratio'].map(id =>
    ({id,name:id,aggregation:id.split(':')[0],legacyOnly:id==='sum:store_id',format:id.endsWith(':ratio')?'percent':undefined}))];
  const page = await open(t, {table:'sales',editor:true,dimensions,metrics,
    widgets:[{kind:'kpi',binding:'sum:store_id'},{kind:'date',binding:'name'},{kind:'table',binding:'rows'}],
    query:({widget})=>widget===0?[{value:0.125}]:[{store_id:'0001',ratio:0.125}]});
  const cards=page.locator('.bi-canvas > .bi-grid > article');
  const field=(await inspectCard(page, 0)).getByLabel('字段',{exact:true});
  const metric=(await inspectCard(page, 0)).getByLabel('计算方式');
  assert.equal(await metric.inputValue(),'sum:store_id');
  assert.equal(await (await inspectCard(page, 1)).getByLabel('日期字段').inputValue(),'name');
  await (await inspectCard(page, 1)).getByLabel('日期字段').selectOption('day');
  assert.equal(await (await inspectCard(page, 1)).getByLabel('日期字段').locator('option[value=name]').count(),0);
  await inspectCard(page, 0);
  await field.selectOption('ratio');
  assert.equal(await metric.inputValue(),'avg:ratio');
  await metric.selectOption('sum:ratio');
  await field.selectOption('store_id');
  assert.equal(await metric.inputValue(),'distinct:store_id');
  assert.equal(await metric.locator('option[value="sum:store_id"]').count(),0);
  await field.selectOption('ratio');
  await page.getByRole('button',{name:'预览草稿'}).click();
  const preview=page.locator('.bi-preview-panel');
  await preview.locator('.bi-number',{hasText:'12.5%'}).waitFor();
  await preview.getByRole('cell',{name:'0001',exact:true}).waitFor();
  await preview.getByRole('cell',{name:'12.5%',exact:true}).waitFor();
});

test('reader formats dates and ratios while retaining original filter values', {timeout:15000}, async t => {
  const dimensions=[{id:'period',name:'Period',role:'date',format:'yearMonth'},
    {id:'ratio',name:'Margin',role:'measure',format:'percent'}];
  let received;
  const filtered=new Promise(resolve=>{received=resolve;});
  const page=await open(t,{table:'sales',dimensions,widgets:[{kind:'filter',binding:'period'},{kind:'table',binding:'rows'}],
    query:input=>{
      if(input.widget===1 && JSON.stringify(input).includes('2026-01-17')) received();
      return input.operation==='options'?[{label:'2026-01-17'}]:[{period:'2026-01-17',ratio:0},{period:null,ratio:null}];
    }});
  await page.locator('.bi-multiselect summary').click();
  await page.getByRole('checkbox',{name:'2026-01',exact:true}).check();
  await page.getByRole('cell',{name:'0%',exact:true}).waitFor();
  assert.equal(await page.getByRole('cell',{name:'—',exact:true}).count(),2);
  await filtered;
});

test('author saves ranking order and N independently of other charts', async t => {
  let saved;
  const page = await open(t, {table:'sales',editor:true,
    widgets:[{...chart,kind:'ranking'},chart],write:async (_op,body)=>{saved=body.page.widgets;}});
  const cards=page.locator('.bi-canvas > .bi-grid > article');
  const rank=cards.first();
  await (await inspectCard(page, 0)).getByLabel('排序方式').selectOption('metricAsc');
  await (await inspectCard(page, 0)).getByLabel('显示前几名').fill('2');
  await rank.locator('.bi-ranking li:nth-child(2)').waitFor();
  assert.equal(await rank.locator('.bi-ranking li').count(),2);
  assert.ok(Number(await rank.locator('.bi-ranking strong').first().textContent()) <
    Number(await rank.locator('.bi-ranking strong').last().textContent()));
  await (await inspectCard(page, 1)).getByLabel('排序方式').selectOption('groupDesc');
  await page.getByRole('button',{name:'保存草稿'}).click();
  await page.getByText('草稿已保存',{exact:true}).waitFor();
  assert.deepEqual(saved.map(w=>[w.sort,w.topN]),[['metricAsc',2],['groupDesc',undefined]]);
});

for (const table of ['sales',undefined]) {
  test((table || 'model')+' reader renders all requested ranking rows in server order',async t=>{
    const rows=Array.from({length:14},(_,i)=>({label:'Store '+i,value:100-i}));
    const page=await open(t,{table,widgets:[{...chart,kind:'ranking',sort:'groupAsc',topN:14}],query:()=>rows});
    await page.locator('.bi-ranking li:nth-child(14)').waitFor();
    assert.deepEqual(await page.locator('.bi-ranking li span').allTextContents(),rows.map(r=>r.label));
  });
}

test('selection and unsaved bindings survive an in-place preview on a narrow screen', async t => {
  const page = await open(t, { editor: true, table: 'sales', widgets: [chart], query: () => [] });
  await page.setViewportSize({ width: 650, height: 800 });
  await page.getByRole('button', { name: '添加组件' }).click();
  await page.getByRole('button', { name: '折线图', exact: true }).click();
  const panel = page.getByRole('complementary', { name: '配置面板' });
  await panel.getByLabel('横轴',{exact:true}).selectOption('channel');
  await panel.getByRole('button', { name: '收起设置' }).click();
  await page.getByRole('button', { name: '预览草稿' }).click();
  await page.getByRole('region', { name: '草稿预览' }).waitFor();
  assert.equal(await page.locator('.bi-layout').isVisible(), false);
  await page.getByRole('button', { name: '返回编辑' }).click();
  assert.equal((await page.locator('.bi-pick[aria-pressed=true]').textContent()).trim(), '折线图');
  await inspectCard(page, 1);
  assert.equal(await panel.getByLabel('横轴',{exact:true}).inputValue(), 'channel');
});

for (const editor of [false,true]) {
  test((editor?'preview':'reader')+' sorts and pages details, resetting only for applicable conditions',async t=>{
    const calls=[];
    const all=['A','B','C','D','E'];
    const widgets=[{kind:'table',binding:'rows',id:'details'},
      {kind:'filter',binding:'region',id:'region'}, {...chart,id:'chart'},
      {kind:'filter',binding:'channel',id:'channel',targets:[]},
      {kind:'date',binding:'day',id:'date'}];
    const page=await open(t,{table:'sales',editor,widgets,query:input=>{
      if(input.operation==='options') return [{label:'East'}];
      if(input.operation==='value') return [{label:'East',value:1}];
      calls.push(input);
      const {offset, direction}=input.detailPage;
      const values=direction==='desc'?[...all].reverse():all;
      return {columns:['region'],rows:values.slice(offset,offset+2).map(region=>({region})),truncated:offset+2<values.length};
    }});
    if(editor) await page.getByRole('button',{name:'预览草稿'}).click();
    const cards=page.locator((editor?'.bi-preview-panel':'.bi')+' .bi-grid > article');
    const details=cards.first();
    const next=details.getByRole('button',{name:'下一页'});
    const prev=details.getByRole('button',{name:'上一页'});
    const cell=value=>details.getByRole('cell',{name:value,exact:true}).waitFor();
    const sort=details.getByRole('button',{name:'Region'});
    await cell('A');
    await next.click(); await cell('C');
    await sort.click(); await cell('A');
    assert.deepEqual(calls.at(-1).detailPage,{offset:0,field:'region',direction:'asc'});
    await sort.click(); await cell('E');
    await next.click(); await cell('C');
    await next.click(); await cell('A');
    assert.equal(await next.isDisabled(),true);
    await prev.click(); await cell('C');
    await cards.nth(3).locator('.bi-multiselect summary').click();
    await cards.nth(3).getByLabel('East').check();
    assert.equal(await details.getByText('第 2 页').isVisible(),true);
    await cards.nth(1).locator('.bi-multiselect summary').click();
    await cards.nth(1).getByLabel('East').check();
    await cell('E'); assert.equal(await prev.isDisabled(),true);
    await next.click(); await cell('C');
    await cards.nth(2).getByRole('button',{name:/East/}).click();
    await cell('E'); assert.equal(calls.at(-1).detailPage.offset,0);
    await next.click(); await cell('C');
    await cards.nth(4).getByRole('button',{name:'近 30 天'}).click();
    await cell('E'); assert.equal(await prev.isDisabled(),true);
    assert.equal(calls.at(-1).detailPage.direction,'desc');
  });
}

test('undo and redo restore chart bindings, removed cards and saved draft state',async t=>{
  const writes=[];
  const page=await open(t,{table:'sales',editor:true,widgets:[chart],write:async(_op,input)=>writes.push(input.page)});
  const settings=await inspectCard(page,0);
  await settings.getByLabel('类别',{exact:true}).selectOption('channel');
  await page.getByRole('button',{name:'保存草稿',exact:true}).click();
  await page.getByText('草稿已保存',{exact:true}).waitFor();
  await page.locator('.bi-canvas > .bi-grid > article').first().getByRole('button',{name:'移除'}).click();
  assert.equal(await page.locator('.bi-canvas .bi-pick').count(),0);
  await page.getByRole('button',{name:'撤销',exact:true}).click();
  await page.getByText('已回到保存状态').waitFor();
  assert.equal(await (await inspectCard(page,0)).getByLabel('类别',{exact:true}).inputValue(),'channel');
  await page.getByRole('button',{name:'重做',exact:true}).click();
  assert.equal(await page.locator('.bi-canvas .bi-pick').count(),0);
  const prevented=await page.evaluate(()=>!window.dispatchEvent(new Event('beforeunload',{cancelable:true})));
  await page.getByText('有未保存的修改',{exact:true}).waitFor();
  assert.equal(prevented,false,'unsaved edits must not trigger a native unload dialog');
  await page.getByRole('button',{name:'撤销',exact:true}).click();
  assert.equal(await page.evaluate(()=>!window.dispatchEvent(new Event('beforeunload',{cancelable:true}))),false);
  assert.equal(writes.length,1);
});

test('a missing binding is identifiable and repairable using the first available field',async t=>{
  const page=await open(t,{table:'sales',editor:true,widgets:[{...chart,binding:'retired'}]});
  await page.getByText('字段已不可用：retired').waitFor();
  const settings=await inspectCard(page,0);
  const field=settings.getByLabel('类别',{exact:true});
  assert.equal(await field.inputValue(),'retired');
  await field.selectOption('region');
  assert.equal(await page.getByText('字段已不可用：retired').count(),0);
});

test('model filter keeps selected options removable after an empty search',async t=>{
  const page=await open(t,{widgets:[{kind:'filter',binding:'option'}],
    query:input=>input.search?[]:[{id:42,label:'Product A'}]});
  const card=page.locator('.bi-grid > article').first();
  await card.locator('.bi-multiselect summary').click();
  await card.getByLabel('Product A', { exact: true }).check();
  await card.getByPlaceholder('名称或编码').fill('no matches');
  await card.getByText('没有匹配的候选值').waitFor();
  await card.getByLabel('Product A', { exact: true }).click();
  assert.equal(await card.getByLabel('Product A', { exact: true }).count(),0);
});

test('reload after a save conflict lets the author keep their unsaved draft',async t=>{
  const page=await open(t,{editor:true,table:'sales',widgets:[chart]});
  await page.route('**/bi/save',route=>route.fulfill({status:409,json:{error:'页面已更新，请重新载入'}}));
  const title=page.getByLabel('页面名称');
  await title.fill('Unsaved');
  await page.getByRole('button',{name:'保存草稿'}).click();
  const reload=page.locator('.bi').getByRole('button',{name:'重新载入'});
  await reload.click();
  await page.getByRole('dialog').getByRole('button',{name:/取\s*消/}).click();
  await page.getByRole('dialog').waitFor({state:'hidden'});
  assert.equal(await title.inputValue(),'Unsaved');
  await reload.click();
  await page.getByRole('dialog').getByRole('button',{name:'重新载入',exact:true}).click();
  await page.getByRole('heading',{name:'Initial',exact:true}).waitFor();
  assert.equal(await page.getByRole('button',{name:'撤销'}).isDisabled(),true);
});

test('mock KPI respects percentage format and selected aggregation',async t=>{
  const field={id:'ratio',name:'Margin',role:'measure',defaultAggregation:'avg',format:'percent'};
  const metrics=['avg','max'].map(aggregation=>({id:aggregation+':ratio',name:aggregation,aggregation,format:'percent'}));
  const page=await open(t,{editor:true,table:'sales',widgets:[{kind:'kpi',binding:'avg:ratio'}],dimensions:[field],metrics});
  const kpi=page.locator('.bi-canvas .bi-number');
  await kpi.waitFor();
  const average=parseFloat(await kpi.textContent());
  await (await inspectCard(page,0)).getByLabel('计算方式').selectOption('max:ratio');
  assert.equal(await kpi.textContent(),'48%');
  assert.ok(average>0 && average<48);
});

test('multi-series detail table is rendered on expansion',async t=>{
  const page=await open(t,{table:'sales',widgets:[{...chart,series:'channel'}],query:()=>[
    {label:'East',series:'Web',value:2},{label:'West',series:'Store',value:4}]});
  const toggle=page.getByText('查看各组数值');
  await toggle.waitFor();
  assert.equal(await page.locator('.bi-grid table').count(),0);
  await toggle.click();
  await page.getByRole('cell',{name:'4',exact:true}).waitFor();
});

test('invalid ranking limits stay editable and block publication until corrected',async t=>{
  const page=await open(t,{editor:true,table:'sales',widgets:[{...chart,kind:'ranking'}]});
  const settings=await inspectCard(page,0);
  const n=settings.getByLabel('显示前几名');
  await n.fill('201');
  await page.getByText(/显示名次须为/).waitFor();
  assert.equal(await n.inputValue(),'201');
  assert.equal(await page.getByRole('button',{name:'发布页面'}).isDisabled(),true);
  await n.fill('20');
  assert.equal(await page.getByRole('button',{name:'发布页面'}).isEnabled(),true);
});

test('two filter values sharing a formatted label can be distinguished', async t=>{
  const calls=[];
  const page=await open(t,{table:'sales',dimensions:[{id:'period',name:'Period',format:'yearMonth'}],
    widgets:[{kind:'filter',binding:'period'},{kind:'kpi',binding:'count'}],
    query:input=>{
      calls.push(input);
      return input.operation==='options'?[{label:'2026-01-01'},{label:'2026-01-29'}]:[{value:input.selections.length}];
    }});
  await page.locator('.bi-multiselect summary').click();
  await page.getByRole('checkbox',{name:'2026-01（2026-01-29）'}).check();
  await page.locator('.bi-number',{hasText:'1'}).waitFor();
  assert.equal(calls.at(-1).selections[0].value,'2026-01-29');
});

for (const editor of [true, false]) {
  test((editor ? 'preview' : 'reader') + ' preserves missing points and optionally connects each series', async t => {
    const line = { ...chart, kind: 'line' };
    const page = await open(t, { table: 'sales', editor, widgets: [
      line, { ...line, missing: 'connect' }, { ...line, series: 'channel' }, { ...line, series: 'channel', missing: 'connect' }],
      query: ({widget}) => ['A','B','C','D','E'].flatMap((label, i) => {
        const point = { label, series: 'Retail', value: [null, 0, null, 8, null][i] };
        if (widget < 2) return [point];
        return [...(i === 2 ? [] : [point]), {label, series: 'Online', value: i}];
      }) });
    if (editor) await page.getByRole('button', { name: '预览草稿' }).click();
    const cards = page.locator((editor ? '.bi-preview-panel' : '.bi') + ' .bi-grid > article');
    for (const i of [0, 1, 2, 3]) {
      const card = cards.nth(i);
      const path = card.locator('path[stroke-width="2"]').first();
      await path.waitFor({state:'attached'});
      const commands = (await path.getAttribute('d')).match(/[ML]/g);
      assert.deepEqual(commands, i % 2 ? ['M','L'] : ['M','M']);
      assert.equal(await card.locator('circle').count(), i < 2 ? 2 : 7);
    }
  });
}

test('model without optional queries keeps usable fields and identifies old cards', async t => {
  const page = await open(t, { editor: true, widgets: [
    {kind:'filter',binding:'option'}, {kind:'table',binding:'rows'}, {kind:'kpi',binding:'count'} ],
    capabilities: { hasDetails:false, hasOptions:false, hasLines:false },
    query: () => [{value:3}] });
  const inspector = await inspectCard(page,0);
  const fields = inspector.getByLabel('筛选字段');
  assert.match(await fields.locator('option:checked').textContent(), /不可用/);
  await page.getByRole('button', {name:'预览草稿'}).click();
  const preview = page.locator('.bi-preview-panel');
  await preview.getByText('专用模型未配置明细查询。',{exact:true}).waitFor();
  await preview.getByText('专用模型未配置候选查询。',{exact:true}).waitFor();
  assert.equal(await preview.locator('.bi-number').textContent(),'3');
});

test('model detail rows without a drill-down query remain readable', async t => {
  const page = await open(t, { widgets: [{kind:'table',binding:'rows'}], capabilities: {hasDetails:true,hasLines:false},
    query: () => [{row_id:1, name:'Acme'}] });
  await page.getByRole('cell',{name:'Acme'}).waitFor();
  assert.equal(await page.getByRole('button',{name:'查看商品'}).count(),0);
});

test('custom model formats measures and dimensions while linking by the original ID', async t => {
  const seen = [];
  const page = await open(t, { dimensions: [{id:'region',name:'Day',format:'yearMonth'}],
    metrics:[{id:'count',name:'Ratio',format:'percent'}], widgets:[chart,{kind:'kpi',binding:'count'}],
    query: input => {
      if (input.widget === 0) return [{group_id:42,label:'2026-01-02',value:0.125}];
      seen.push(input);
      return [{value:input.selections?.length ? 0.5 : 0.125}];
    } });
  await page.getByText('12.5%',{exact:true}).first().waitFor();
  await page.getByRole('button',{name:/2026-01.*12.5%/}).click();
  await page.locator('.bi-number').getByText('50%',{exact:true}).waitFor();
  assert.equal(seen.at(-1).selections[0].value,42);
});

test('author binds a second table and maps a dashboard filter to its column', async t => {
  const payments = { ...dataset, id: 'payments', name: 'Payments',
    dimensions: [{id:'payment_region',name:'Payment region'}] };
  let saved;
  const page = await open(t, {editor:true, table:'sales',
    widgets:[{kind:'filter',binding:'region',id:'area'},{kind:'kpi',binding:'count',id:'total'}],
    capabilities:{datasets:[dataset,payments]}, write:async (_,input) => { saved=input.page; }});
  await (await inspectCard(page,1)).getByLabel('组件数据表').selectOption('payments');
  await (await inspectCard(page,0)).locator('.bi-link-settings summary').click();
  const mapping = (await inspectCard(page,0)).getByRole('group',{name:'目标字段映射'}).getByRole('combobox');
  assert.equal(await mapping.inputValue(),'inherit');
  await mapping.selectOption('field:payment_region');
  await page.getByRole('button',{name:'保存草稿',exact:true}).click();
  await page.getByText('草稿已保存',{exact:true}).waitFor();
  assert.equal(saved.table,'sales');
  assert.equal(saved.widgets[1].table,'payments');
  assert.deepEqual(saved.widgets[1].filterFields,{area:'payment_region'});
});

test('widget width can vary between charts and persists in preview and publication', async t => {
  const widgets = [chart, chart, chart];
  let published;
  const page = await open(t, { editor: true, table: 'sales', widgets, query: () => [],
    write: (_op, body) => { published = body.page.widgets; } });
  const widths = ['full', 'half', 'quarter'];
  for (const [i, width] of widths.entries()) {
    await (await inspectCard(page, i)).getByLabel('组件宽度').selectOption(width);
  }
  await Promise.all([page.waitForResponse(response => response.url().endsWith('/publish')),
    page.getByRole('button', { name: '发布页面', exact: true }).click()]);
  assert.deepEqual(published.map(w => w.width), widths);
  await page.getByRole('button', { name: '预览草稿' }).click();
  const reader = await open(t, { editor: false, table: 'sales', widgets: published, query: () => [] });
  for (const view of [page.locator('.bi-preview-panel'), reader.locator('.bi')]) {
    const cards = view.locator('.bi-grid > article');
    await cards.nth(2).waitFor();
    const [full, half, quarter] = await cards.evaluateAll(nodes => nodes.map(n => n.getBoundingClientRect().width));
    assert.ok(full > half && half > quarter);
    assert.ok(Math.abs(full - (2 * half + 12)) < 1 && Math.abs(half - (2 * quarter + 12)) < 1);
  }
});

test('card edge previews and commits one undoable resize; card toolbar acts on its own widget', async t => {
  const page = await open(t, { editor: true, table: 'sales',
    widgets: [{ ...chart, width: 'quarter' }, { ...chart, kind: 'line', width: 'half' }], query: () => [] });
  const cards = page.locator('.bi-canvas > .bi-grid > article');
  const handle = cards.first().getByRole('button', { name: '调整组件宽度' });
  const box = await handle.boundingBox();
  const original = await cards.first().boundingBox();
  const x = box.x + box.width / 2, y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + original.width + 12, y, { steps: 8 });
  await cards.first().locator('.bi-width-preview').getByText('1/2 行').waitFor();
  await page.mouse.up();
  assert.equal(await cards.first().locator('.bi-width-preview').count(), 0);
  assert.equal(await (await inspectCard(page, 0)).getByLabel('组件宽度').inputValue(), 'half');
  await page.getByRole('button', { name: '撤销', exact: true }).click();
  assert.equal(await (await inspectCard(page, 0)).getByLabel('组件宽度').inputValue(), 'quarter');
  await handle.press('ArrowRight');
  assert.equal(await (await inspectCard(page, 0)).getByLabel('组件宽度').inputValue(), 'half');
  await cards.first().getByRole('button', { name: '后移' }).click();
  await cards.first().getByRole('button', { name: '配置折线图 1' }).waitFor();
  await cards.first().getByRole('button', { name: '移除' }).click();
  assert.equal(await cards.count(), 1);
  await cards.first().getByRole('button', { name: '配置柱状图 1' }).waitFor();
});

test('editor shortcuts preserve the draft from inline rename through preview and publication', async t => {
  const writes = [];
  const page = await open(t, { editor: true, configure: true, table: 'sales',
    dimensions: [{ id: 'region', name: 'Region', dataType: 'TEXT', role: 'dimension', defaultAggregation: 'distinct' }],
    widgets: [{ ...chart, kind: 'line', id: 'trend', width: 'half', metric: 'distinct:region', missing: 'connect' }],
    metrics: [{ id: 'distinct:region', name: 'Region去重数', aggregation: 'distinct' }],
    query: () => [], write: (op, input) => writes.push([op, input.page]) });
  const title = page.locator('h1 button');
  await title.click();
  await page.getByRole('textbox', { name: '修改看板标题' }).fill('Discard me');
  await page.keyboard.press('Escape');
  assert.equal((await title.textContent()).trim(), 'Initial');
  await title.click();
  await page.getByRole('textbox', { name: '修改看板标题' }).fill('Region dashboard');
  await page.keyboard.press('Enter');
  const settings = await inspectCard(page, 0);
  await settings.getByText('字段详情',{exact:true}).click();
  await settings.getByText('Region · TEXT · 维度').waitFor();
  await settings.getByText('可用计算方式：去重计数').waitFor();
  assert.equal(await settings.getByRole('link', { name: /查看字段配置/ }).getAttribute('href'),
    '#/query-configuration/sales?database=fixture&field=region');
  const kind = settings.getByLabel('图表类型');
  const pieOption = kind.locator('option[value=pie]');
  assert.equal(await pieOption.evaluate(el=>el.disabled), true, await pieOption.evaluate(el=>el.outerHTML));
  await kind.selectOption('chart');
  await page.getByRole('button', { name: '预览草稿' }).click();
  await page.getByRole('button', { name: '保存草稿' }).click();
  await page.getByText('草稿已保存', { exact: true }).waitFor();
  await page.getByRole('button', { name: '发布页面' }).click();
  await page.getByRole('button', { name: '查看发布版' }).waitFor();
  assert.deepEqual(writes.map(([op]) => op), ['save', 'publish']);
  for (const [, draft] of writes) {
    assert.equal(draft.title, 'Region dashboard');
    assert.deepEqual(draft.widgets[0], { id: 'trend', kind: 'chart', binding: 'region', metric: 'distinct:region', width: 'half' });
  }
});

test('enter SQL on a component, map a filter and preview the returned value', async t=>{
  let published;
  const page=await open(t,{table:'sales',editor:true,widgets:[
    {id:'region',kind:'filter',binding:'region'},{id:'sales-kpi',kind:'kpi',binding:'count'}],
    write:async (_op,input)=>{published=input.page;},
    query:input=>input.operation==='sql'?[{total:123}]:[{label:'East'}]});
  const panel=await inspectCard(page,1);
  await panel.getByLabel('查询方式').selectOption('sql');
  const editor=panel.getByLabel('只读 SQL');
  const layout=await editor.evaluate(input=>{
    const rect=input.getBoundingClientRect();
    const label=input.closest('label');
    return {width:rect.width,labelWidth:label.clientWidth,top:rect.top,captionBottom:label.firstElementChild.getBoundingClientRect().bottom};
  });
  assert.ok(layout.width >= layout.labelWidth-2 && layout.top >= layout.captionBottom-1);
  await editor.fill('SELECT COUNT(*) AS total FROM sales WHERE ');
  await editor.press('End');
  await panel.getByRole('button',{name:'在光标处插入筛选条件'}).click();
  assert.match(await editor.inputValue(),/WHERE BI_FILTER\(:arg_filter_region, "region"\)$/);
  await panel.getByLabel('只读 SQL').fill('SELECT COUNT(*) AS total FROM sales WHERE region=:arg_region');
  await panel.getByLabel(':arg_region',{exact:true}).selectOption('region');
  await panel.getByLabel('显示数值结果列').fill('total');
  await page.getByRole('button',{name:'预览草稿'}).click();
  await page.locator('.bi-preview-panel').getByText('123',{exact:true}).waitFor();
  await page.getByRole('button',{name:'返回编辑'}).click();
  await Promise.all([page.waitForResponse(r=>r.url().endsWith('/bi/publish')),page.getByRole('button',{name:'发布页面',exact:true}).click()]);
  assert.equal(published.widgets[1].query.value,'total');
  assert.deepEqual(published.widgets[1].query.params,{arg_region:'region'});
});

test('changing the default table preserves explicit bindings and SQL', async t => {
  let saved;
  const widgets=[chart,{kind:'kpi',table:'sales',binding:'count'},{kind:'kpi',binding:'count',query:{text:'SELECT COUNT(*) AS value FROM sales',value:'value'}}];
  const page=await open(t,{table:'sales',editor:true,widgets,write:async(_op,body)=>{saved=body.page;}});
  await page.getByRole('button',{name:'页面设置'}).click();
  await page.getByLabel('数据来源',{exact:true}).selectOption('');
  await page.getByRole('dialog').getByRole('button',{name:'切换来源'}).click();
  await page.getByRole('button',{name:'保存草稿'}).click();
  await page.getByText('草稿已保存',{exact:true}).waitFor();
  assert.equal(saved.table,undefined);
  assert.equal(saved.widgets.length,3);
  assert.equal(saved.widgets[1].table,'sales');
  assert.deepEqual(saved.widgets[2].query,widgets[2].query);
});

test('a pending scoped query retains card height without stale data or unrelated requests', async t=>{
  let release;
  const delayed = new Promise(resolve=>{ release=resolve; });
  const calls=[];
  const page=await open(t,{editor:false,table:'sales',widgets:[
    {kind:'filter',id:'region',binding:'region',targets:['local']},
    {kind:'ranking',id:'local',binding:'region',metric:'count'},
    {kind:'kpi',id:'global',binding:'count'}],
    query:async ({widget,selections})=>{
      calls.push(widget);
      if(widget===0) return [{label:'East'}];
      if(widget===2) return [{value:100}];
      if(selections.length){await delayed;return [{label:'East',value:25}];}
      return Array.from({length:8},(_,i)=>({label:'Region '+i,value:80-i}));
    }});
  const cards=page.locator('.bi-grid > article');
  await cards.nth(1).getByText('Region 7').waitFor();
  await cards.nth(2).getByText('100',{exact:true}).waitFor();
  const height=(await cards.nth(1).boundingBox()).height;
  const requests=calls.length;
  await cards.first().locator('summary').last().click();
  await cards.first().getByLabel('East',{exact:true}).check();
  try {
    await cards.nth(1).locator('.bi-query-pending').waitFor();
    assert.equal(await cards.nth(1).getAttribute('aria-busy'),'true');
    assert.equal(await cards.nth(1).getByText('Region 7').count(),0);
    assert((await cards.nth(1).boundingBox()).height >= height-1);
    assert.equal(await cards.nth(2).getAttribute('aria-busy'),'false');
    assert.deepEqual(calls.slice(requests),[1]);
  } finally {release();}
  await cards.nth(1).getByText('25',{exact:true}).waitFor();
});

test('a scoped reader selection survives refresh and a copied view link', async t=>{
  const page=await open(t,{editor:false,table:'sales',widgets:[
    {kind:'filter',id:'region',binding:'region',targets:['local']},
    {kind:'kpi',id:'local',binding:'count'},{kind:'kpi',id:'global',binding:'count'}],
    query:({widget,selections})=>widget===0?[{label:'East'}]:[{value:selections.length?25:100}]});
  const cards=page.locator('.bi-grid > article');
  await cards.first().locator('.bi-multiselect summary').click();
  await cards.first().getByLabel('East',{exact:true}).check();
  await cards.nth(2).getByText('未应用：Region',{exact:true}).waitFor();
  await page.getByRole('button',{name:'刷新发布版'}).click();
  await cards.nth(1).getByText('25',{exact:true}).waitFor();
  await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:async url=>{window.copiedView=url}}}));
  await page.getByRole('button',{name:'复制当前视图链接'}).click();
  const url=await page.evaluate(()=>window.copiedView);
  await page.goto(url);
  await page.reload();
  await cards.nth(1).getByText('25',{exact:true}).waitFor();
  await cards.nth(2).getByText('100',{exact:true}).waitFor();
});

test('conversion to SQL keeps sums and the card displays the authored metric definition',async t=>{
  const page=await open(t,{editor:true,table:'sales',widgets:[{id:'m',kind:'kpi',binding:'sum:amount'}],
    dimensions:[{id:'amount',name:'Amount'}],metrics:[{id:'sum:amount',name:'Revenue',aggregation:'sum'}],query:()=>[{value:0.125}]});
  const panel=await inspectCard(page,0);
  await panel.getByLabel('查询方式').selectOption('sql');
  assert.match(await panel.getByLabel('只读 SQL').inputValue(),/SUM\("amount"\)/);
  await panel.getByLabel('业务标题').fill('交付率');
  await panel.getByLabel('口径说明').fill('当期按时完成比例');
  await panel.getByLabel('数值格式').selectOption('percent');
  await page.getByRole('button',{name:'预览草稿'}).click();
  await page.locator('.bi-preview-panel').getByText('12.5%',{exact:true}).waitFor();
  await page.locator('.bi-preview-panel').getByRole('heading',{name:'交付率'}).waitFor();
});

test('copying a historical release changes only the draft and describes moves by ID',async t=>{
  const writes=[];
  const page=await open(t,{editor:true,table:'sales',widgets:[{...chart,id:'trend'},{kind:'kpi',id:'count',binding:'count'}],
    capabilities:{versions:[3,2]},query:()=>[],write:(op,input)=>writes.push([op,input])});
  await page.setViewportSize({width:390,height:844});
  const menu=page.locator('.bi-board-menu');
  assert.equal(await menu.getByRole('button',{name:'导出配置'}).isVisible(),false);
  await menu.locator('summary').first().click();
  await menu.getByLabel('发布历史').selectOption('2');
  await menu.getByText(/位置 2 → 1/).waitFor();
  await menu.getByRole('button',{name:'复制到草稿'}).click();
  await page.locator('h1').getByText('Earlier').waitFor();
  assert.deepEqual(writes,[]);
  await menu.locator('summary').first().click();
  await page.getByRole('button',{name:'撤销',exact:true}).click();
  await page.locator('h1').getByText('Initial').waitFor();
});

test('a truncated pivot retains cells and leads to its linked control',async t=>{
  const page=await open(t,{editor:false,table:'sales',widgets:[
    {kind:'filter',binding:'region',id:'f'},{kind:'pivot',binding:'region',series:'channel',metric:'count',id:'pivot'}],
    query:q=>q.widget===0?[{label:'East'}]:{rows:[{label:'East',series:'Web',value:4}],columns:['label','series','value'],truncated:true}});
  const pivot=page.locator('.bi-grid > article').nth(1);
  await pivot.getByRole('cell',{name:'4',exact:true}).waitFor();
  assert.equal(await pivot.getByRole('columnheader',{name:'合计'}).count(),0);
  await pivot.getByRole('button',{name:'调整关联筛选'}).click();
  assert.equal(await page.locator('.bi-multiselect summary').evaluate(el=>document.activeElement===el),true);
});

test('the preview entry explains a missing business identity',async t=>{
  const page=await open(t,{editor:true,table:'sales',widgets:[chart],
    capabilities:{previewIssue:'真实数据预览需要为当前账号绑定本库业务身份'}});
  await page.getByText('真实数据预览需要为当前账号绑定本库业务身份',{exact:true}).waitFor();
  assert.equal(await page.getByRole('button',{name:'预览草稿'}).isDisabled(),true);
  assert.equal(await page.locator('.bi-canvas').isVisible(),true);
});

test('switching a linked chart to SQL uses the system dialog',async t=>{
  const page=await open(t,{editor:true,table:'sales',widgets:[chart]});
  const panel=await inspectCard(page,0);
  const mode=panel.getByLabel('查询方式');
  const dialog=page.getByRole('dialog');
  await mode.selectOption('sql');
  await dialog.getByText('柱条点击联动',{exact:true}).waitFor();
  await page.keyboard.press('Escape');
  await dialog.waitFor({state:'hidden'});
  assert.equal(await mode.inputValue(),'fields');
  await mode.selectOption('sql');
  await dialog.getByRole('button',{name:'切换到 SQL'}).click();
  await panel.getByLabel('只读 SQL').waitFor();
});

test('daily spending maps the line axes and split to the saved field bindings', async t=>{
  let saved;
  const dimensions=[
    {id:'booked_on',name:'booked_on',dateEligible:true,defaultAggregation:'distinct'},
    {id:'user_id',name:'user_id',defaultAggregation:'distinct'},
    {id:'amount',name:'amount',role:'measure',defaultAggregation:'sum'}];
  const metrics=[...dataset.metrics,{id:'sum:amount',name:'amount合计',aggregation:'sum'}];
  const page=await open(t,{editor:true,table:'sales',dimensions,metrics,
    widgets:[{id:'trend',kind:'line',binding:'user_id',series:'booked_on',metric:'count'}],
    write:async(_,input)=>{saved=input.page.widgets[0]}});
  const panel=await inspectCard(page,0);
  await panel.getByLabel('横轴',{exact:true}).selectOption('booked_on');
  await panel.getByLabel('横轴日期粒度').selectOption('day');
  const y=panel.getByRole('group',{name:'纵轴',exact:true});
  await y.getByLabel('字段',{exact:true}).selectOption('amount');
  assert.equal(await y.getByLabel('计算方式').locator('option:checked').innerText(),'合计');
  await panel.getByLabel('拆分折线').selectOption('user_id');
  await page.getByRole('button',{name:'保存草稿',exact:true}).click();
  await page.getByText('草稿已保存',{exact:true}).waitFor();
  assert.deepEqual([saved.binding,saved.grain,saved.metric,saved.series],['booked_on','day','sum:amount','user_id']);
});
