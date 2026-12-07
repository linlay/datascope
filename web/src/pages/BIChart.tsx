type ChartRow = Record<string, string | number | null>;
type Format = (value: number) => string;
const colors = ['#347d77', '#bc7943', '#6373a5', '#9b526d', '#748746', '#558cb1', '#987b43', '#80719e'];

export function BIChart({ kind, rows, truncated, format = value => value.toLocaleString() }: {
  kind: 'pie' | 'line';
  rows: ChartRow[];
  truncated: boolean;
  format?: Format;
}) {
  const points = rows.map(row => ({
    label: String(row.label ?? '空值'),
    value: row.value == null || !Number.isFinite(Number(row.value)) ? null : Number(row.value),
  }));
  if (kind === 'pie') {
    if (truncated) return <p>分组结果已截断，请缩小筛选范围后查看完整占比。</p>;
    if (points.some(p => p.value !== null && p.value < 0)) return <p>当前指标含负值，请更换指标或使用折线图。</p>;
    const total = points.reduce((sum, p) => sum + (p.value ?? 0), 0);
    if (total === 0) return <p>没有正数可计算占比。</p>;
    let end = 0;
    const stops = points.map((p, i) => {
      const start = end;
      end += (p.value ?? 0) / total * 100;
      return colors[i % colors.length] + ' ' + start + '% ' + end + '%';
    });
    return <div className="bi-pie">
      <div className="bi-pie-disc" aria-hidden="true" style={{ background: 'conic-gradient(' + stops.join(',') + ')' }} />
      <ul>{points.map((p, i) => <li key={i}>
        <i aria-hidden="true" style={{ background: colors[i % colors.length] }} />
        <span>{p.label}</span><strong>{p.value === null ? '—' : format(p.value)}</strong>
        <small>{p.value === null ? '—' : (100 * p.value / total).toLocaleString(undefined, { maximumFractionDigits: 1 }) + '%'}</small>
      </li>)}</ul>
    </div>;
  }
  const values = points.flatMap(p => p.value === null ? [] : [p.value]);
  if (!values.length) return <p>暂无可绘制的指标值。</p>;
  const min = Math.min(...values), max = Math.max(...values);
  const x = (i: number) => points.length === 1 ? 240 : 8 + 464 * i / (points.length - 1);
  const y = (value: number) => min === max ? 75 : 140 - 130 * (value - min) / (max - min);
  const path = points.map((p, i) => p.value === null ? '' :
    (i === 0 || points[i - 1].value === null ? 'M' : 'L') + x(i) + ',' + y(p.value)).join(' ');
  return <div className="bi-line">
    <div className="bi-line-axis"><span>{format(max)}</span>{max !== min && <span>{format(min)}</span>}</div>
    <svg viewBox="0 0 480 150" preserveAspectRatio="none" role="img" aria-label="按分组升序排列的折线图">
      <path d="M8 10H472 M8 75H472 M8 140H472" stroke="currentColor" opacity=".14" />
      <path d={path} fill="none" stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />
      {points.map((p, i) => p.value !== null && <circle key={i} cx={x(i)} cy={y(p.value)} r="3" fill="currentColor"><title>{p.label} · {format(p.value)}</title></circle>)}
    </svg>
    <div className="bi-line-labels"><span>{points[0].label}</span>{points.length > 1 && <span>{points[points.length - 1].label}</span>}</div>
    <details><summary>查看各点数值</summary><ul>{points.map((p, i) => <li key={i}>{p.label} · {p.value === null ? '—' : format(p.value)}</li>)}</ul></details>
  </div>;
}
