import { timeAxis, invalidTimeAxis } from './biTimeAxis';
import { seriesColor } from './biColors';
type ChartRow = Record<string, string | number | boolean | null>;
type Format = (value: number) => string;


export function BIChart({ kind, rows, truncated, axis, connectMissing, descending, label = v => String(v ?? '空值'), format = value => value.toLocaleString() }: {
  kind: 'pie' | 'line';
  rows: ChartRow[];
  truncated: boolean;
  axis?: string;
  connectMissing?: boolean;
  descending?: boolean;
  label?: (value: ChartRow[string]) => string;
  format?: Format;
}) {
  const scale = axis === 'time' ? timeAxis(rows, row => row.label, descending) : undefined;
  if (axis === 'time' && !scale) return <p>{invalidTimeAxis}</p>;
  const points = (scale?.items ?? rows).map(row => ({
    color: seriesColor(row.group_id ?? row.label),
    label: label(row.label),
    value: row.value == null || !Number.isFinite(Number(row.value)) ? null : Number(row.value),
  }));
  if (kind === 'pie') {
    if (truncated) return <p>分组结果已截断，请缩小筛选范围后查看完整占比。</p>;
    if (points.some(p => p.value !== null && p.value < 0)) return <p>当前指标含负值，请更换指标或使用折线图。</p>;
    const total = points.reduce((sum, p) => sum + (p.value ?? 0), 0);
    if (total === 0) return <p>没有正数可计算占比。</p>;
    let end = 0;
    const stops = points.map(p => {
      const start = end;
      end += (p.value ?? 0) / total * 100;
      return p.color + ' ' + start + '% ' + end + '%';
    });
    return <div className="bi-pie">
      <div className="bi-pie-disc" aria-hidden="true" style={{ background: 'conic-gradient(' + stops.join(',') + ')' }} />
      <ul>{points.map((p, i) => <li key={i}>
        <i aria-hidden="true" style={{ background: p.color }} />
        <span>{p.label}</span><strong>{p.value === null ? '—' : format(p.value)}</strong>
        <small>{p.value === null ? '—' : (100 * p.value / total).toLocaleString(undefined, { maximumFractionDigits: 1 }) + '%'}</small>
      </li>)}</ul>
    </div>;
  }
  const values = points.flatMap(p => p.value === null ? [] : [p.value]);
  if (!values.length) return <p>暂无可绘制的指标值。</p>;
  const min = Math.min(...values), max = Math.max(...values);
  const x = (i: number) => 8 + 464 * (scale?.fractions[i] ?? (points.length === 1 ? 0.5 : i / (points.length - 1)));
  const y = (value: number) => min === max ? 75 : 140 - 130 * (value - min) / (max - min);
  let gap = true;
  const path = points.map((p, i) => {
    if (p.value === null) {
      if (!connectMissing) gap = true;
      return '';
    }
    const command = gap ? 'M' : 'L';
    gap = false;
    return command + x(i) + ',' + y(p.value);
  }).join(' ');
  return <div className="bi-line">
    <div className="bi-line-axis"><span>{format(max)}</span>{max !== min && <span>{format(min)}</span>}</div>
    <svg viewBox="0 0 480 150" preserveAspectRatio="none" role="img" aria-label={scale ? '连续时间轴折线图' : '分类轴折线图'}>
      <path d="M8 10H472 M8 75H472 M8 140H472" stroke="currentColor" opacity=".14" />
      <path d={path} fill="none" stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />
      {points.map((p, i) => p.value !== null && <circle key={i} cx={x(i)} cy={y(p.value)} r="3" fill="currentColor"><title>{p.label} · {format(p.value)}</title></circle>)}
    </svg>
    <div className="bi-line-labels"><span>{points[0].label}</span>{points.length > 1 && <span>{points[points.length - 1].label}</span>}</div>
    <details><summary>查看各点数值</summary><ul>{points.map((p, i) => <li key={i}>{p.label} · {p.value === null ? '—' : format(p.value)}</li>)}</ul></details>
  </div>;
}
