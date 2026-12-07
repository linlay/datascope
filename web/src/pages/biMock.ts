import type { Dataset, Result, Widget } from './BI';

export const sampleDataset: Dataset = {
  id: 'sample',
  name: '示例',
  dimensions: [
    { id: 'region', name: '区域' },
    { id: 'channel', name: '渠道' },
  ],
  metrics: [{ id: 'count', aggregation: 'count', name: '数量' }],
};
const regions = ['华东', '华南', '华北', '西南'];
const channels = ['线上', '门店'];
const matrix = [
  [48, 36],
  [32, 24],
  [41, 12],
  [20, 18],
];
const sum = (values: number[]) => values.reduce((a, b) => a + b, 0);
function fieldValues(id: string, dataset: Dataset, series: boolean, line: boolean, grain?: string, time = false) {
  const dimension = dataset.dimensions.find(d => d.id === id);
  const field = id + (dimension?.name ?? '');
  if (time || grain || (dimension?.role ? dimension.role === 'date' : /日期|月份|时间|date|month|time/i.test(field))) {
    if (grain === 'year') return ['2021', '2022', '2024', '2025'];
    if (grain === 'month') return ['2026-01', '2026-02', '2026-05', '2026-06'];
    return ['2026-01-01', '2026-01-03', '2026-01-10', '2026-01-24'];
  }
  if (dimension?.role === 'identifier') return ['001', '002', '003', '004'];
  if (dimension?.role === 'measure') return dimension.format === 'percent' ? [0.125, 0.18, 0.24, 0.32] : [168, 236, 192, 217];
  if (/区域|地区|region|area/i.test(field)) return regions;
  if (/渠道|channel/i.test(field)) return channels;
  if (/产品|商品|product|option/i.test(field)) return ['产品 A', '产品 B', '产品 C', '产品 D'];
  if (line) return ['一期', '二期', '三期', '四期'];
  return series ? ['系列 A', '系列 B'] : ['分组 A', '分组 B', '分组 C', '分组 D'];
}
export function mockResult(w: Widget, dataset: Dataset, input: object, model: boolean): Result {
  const req = input as { operation?: string; start?: string };
  const result = (rows: Result['rows'], columns = Object.keys(rows[0] ?? {})): Result => ({
    rows,
    columns,
    truncated: false,
  });
  const groups: (string | number)[] = fieldValues(w.binding, dataset, false, w.kind === 'line', w.grain, w.axis === 'time');
  const names = fieldValues(w.series ?? '', dataset, true, false, w.seriesGrain).slice(0, 2);
  const metric = dataset.metrics.find(c => c.id === (w.metric || w.binding));
  const factor = metric?.format === 'percent' ? 0.01 : 1;
  const amounts = matrix.slice(0, groups.length).map(row => row.map(value => value * factor));
  if (req.operation === 'rows') {
    if (model)
      return result(
        regions.slice(0, 3).map((region, i) => ({
          row_id: i + 1,
          单号: 'DEMO-00' + (i + 1),
          区域: region,
          渠道: channels[i % 2],
          金额分: [16800, 23600, 19200][i],
        })),
      );
    const fields = dataset.dimensions.slice(0, 5);
    return result(
      [0, 1, 2].map((i) =>
        Object.fromEntries(
          fields.map((f) => {
            const values = fieldValues(f.id, dataset, false, false);
            return [
              f.id,
              !f.role && /金额|数量|count|amount/i.test(f.id + f.name) ? [168, 236, 192][i] : values[i % values.length],
            ];
          }),
        ),
      ),
      fields.map((f) => f.id),
    );
  }
  if (req.operation === 'options')
    return result(groups.map((label, i) => ({ id: i + 1, group_id: i + 1, label })));
  const aggregate = (values: number[]) => {
    switch (metric?.aggregation) {
      case 'avg': return sum(values) / values.length;
      case 'min': return Math.min(...values);
      case 'max': return Math.max(...values);
      case 'distinct': return new Set(values).size;
      default: return sum(values);
    }
  };
  const byGroup = groups.map((label, i) => ({
    group_id: model ? i + 1 : label,
    label,
    value: aggregate(amounts[i]),
  }));
  const sort = w.sort || (w.series || w.kind === 'line' ? '' : 'metricDesc');
  if (sort) {
    const compare = (a: string | number, b: string | number) =>
      typeof a === 'number' && typeof b === 'number' ? a - b : String(a).localeCompare(String(b));
    byGroup.sort((a, b) => {
      const order = sort.startsWith('metric') ? a.value - b.value : compare(a.label, b.label);
      return (sort.endsWith('Desc') ? -order : order) || compare(a.label,b.label);
    });
  }
  if (req.operation === 'rowTotal') return result(byGroup);
  if (req.operation === 'columnTotal')
    return result(
      names.map((label, j) => ({
        group_id: model ? j + 1 : label,
        label,
        value: aggregate(amounts.map((row) => row[j])),
      })),
    );
  if (req.operation === 'grandTotal') return result([{ value: aggregate(amounts.flat()) }]);
  if (w.kind === 'kpi') return result([{ value: aggregate(req.start ? amounts.slice(1).flat() : amounts.flat()) }]);
  if (w.series)
    return result(
      byGroup.flatMap((r) =>
        names.map((series, j) => ({ ...r, series, series_id: model ? j + 1 : series, value: aggregate([amounts[groups.indexOf(r.label)][j]]) })),
      ),
    );
  return result(w.kind === 'ranking' ? byGroup.slice(0, w.topN ?? 10) : byGroup);
}
