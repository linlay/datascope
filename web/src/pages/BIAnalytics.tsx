import { timeAxis, invalidTimeAxis } from './biTimeAxis';
import { seriesColor } from './biColors';
import { defaultRange, type DateRange } from './biPeriods';
import { useState } from 'react';

export function DateControls({
  field,
  range,
  change,
}: {
  field?: string;
  range: DateRange;
  change: (r: DateRange) => void;
}) {
  const [draft, setDraft] = useState(range);
  const reversed = !!draft.start && !!draft.end && draft.start > draft.end;
  function apply(r: DateRange) {
    setDraft(r);
    change(r);
  }
  return (
    <div className="bi-date-range">
      <small>{field}</small>
      <label>
        开始日期{' '}
        <input
          type="date"
          value={draft.start}
          onChange={(e) => setDraft({ ...draft, monthToDate: false, start: e.target.value })}
        />
      </label>
      <label>
        结束日期{' '}
        <input type="date" value={draft.end} onChange={(e) => setDraft({ ...draft, monthToDate: false, end: e.target.value })} />
      </label>
      {reversed && <p role="alert">结束日期不能早于开始日期。</p>}
      <div className="bi-actions">
        <button disabled={!draft.start || !draft.end || reversed} onClick={() => apply(draft)}>
          应用范围
        </button>
        <button onClick={() => apply(defaultRange('monthToDate'))}>本月至今</button>
        <button onClick={() => apply(defaultRange())}>本月</button>
        <button onClick={() => apply(defaultRange('last30'))}>近 30 天</button>
      </div>
    </div>
  );
}

type Row = Record<string, string | number | boolean | null>;
type Value = Row[string];

const label = (v: Value) => String(v ?? '空值');
export function SeriesDisplay({
  descending,
  connectMissing,
  labelGroup = label, labelSeries = label,
  selected,
  axis,
  kind,
  rows,
  totals,
  format,
  onPick,
}: {
  labelGroup?: typeof label;
  labelSeries?: typeof label;
  selected?: Value;
  axis?: string;
  descending?: boolean;
  connectMissing?: boolean;
  kind: string;
  rows: Row[];
  totals?: Row[][];
  format: (value: number) => string;
  onPick?: (row: Row) => void;
}) {
  const [zoom, setZoom] = useState(false);
  const overview = kind === 'line' && !zoom;
  const [showValues, setShowValues] = useState(false);
  const groups = new Map<Value, Value>(),
    series = new Map<Value, Value>(),
    cells = new Map<Value, Map<Value, Row>>();
  for (const row of rows) {
    const g = row.group_id ?? row.label,
      s = row.series_id ?? row.series;
    groups.set(g, row.label);
    series.set(s, row.series);
    if (!cells.has(g)) cells.set(g, new Map());
    cells.get(g)!.set(s, row);
  }
  const groupKeys = [...groups.keys()];
  const scale = axis === 'time' ? timeAxis(groupKeys, key => groups.get(key), descending) : undefined;
  if (axis === 'time' && !scale) return <p>{invalidTimeAxis}</p>;
  const keys = scale?.items ?? groupKeys,
    columns = [...series.keys()];
  function display(v?: Value) {
    return v == null ? '—' : format(Number(v));
  }
  const rowTotals = new Map(totals?.[0].map((r) => [r.group_id ?? r.label, r.value]));
  const colTotals = new Map(totals?.[1].map((r) => [r.group_id ?? r.label, r.value]));
  const table = () => (
    <div className="bi-scroll">
      <table>
        <thead>
          <tr>
            <th>{kind==='pivot' ? '行' : kind==='line' ? '横轴' : '类别'}</th>
            {columns.map((s) => (
              <th key={JSON.stringify(s)}>{labelSeries(series.get(s)!)}</th>
            ))}
            {totals && <th>合计</th>}
          </tr>
        </thead>
        <tbody>
          {keys.map((g) => (
            <tr key={JSON.stringify(g)}>
              <th>{labelGroup(groups.get(g)!)}</th>
              {columns.map((s) => (
                <td key={JSON.stringify(s)}>{display(cells.get(g)?.get(s)?.value)}</td>
              ))}
              {totals && <td>{display(rowTotals.get(g))}</td>}
            </tr>
          ))}
        </tbody>
        {totals && (
          <tfoot>
            <tr>
              <th>合计</th>
              {columns.map((s) => (
                <td key={JSON.stringify(s)}>{display(colTotals.get(s))}</td>
              ))}
              <td>{display(totals[2][0]?.value)}</td>
            </tr>
          </tfoot>
        )}
      </table>
    </div>
  );
  if (kind === 'pivot') return table();
  const values = rows.flatMap((r) => (r.value == null ? [] : [Number(r.value)]));
  if (!values.length) return <p>暂无可绘制的指标值。</p>;
  const low = Math.min(...values, 0),
    high = Math.max(...values, 0);
  const step = kind === 'chart' ? Math.max(60, columns.length * 14) : 60;
  const left = Math.max(format(low).length, format(high).length) * 8 + 12;
  const plotWidth = overview ? 480 : Math.max(400, keys.length * step);
  const width = left + plotWidth,
    band = plotWidth / keys.length;
  const x = (i: number) => scale ? left + band / 2 + scale.fractions[i] * (plotWidth - band) : left + (i + 0.5) * band;
  const y = (v: number) => 146 - (130 * (v - low)) / (high - low || 1);
  return (
    <div>
      <div className="bi-series-legend">
        {columns.map(s => (
          <span key={JSON.stringify(s)}>
            <i style={{ background: seriesColor(s) }} />
            {labelSeries(series.get(s)!)}
          </span>
        ))}
      </div>
      {kind === 'line' && <button aria-pressed={zoom} onClick={() => setZoom(!zoom)}>{zoom ? '查看全程' : '放大趋势'}</button>}
      <div className="bi-scroll">
        <svg
          width={overview ? "100%" : width}
          viewBox={overview ? "0 0 "+width+" 184" : undefined}
          height="184"
          role="img"
          aria-label={kind === 'line' ? '多系列折线图' : '分组柱状图'}
        >
          {[...new Set([low, high])].map((v) => (
            <g key={v}>
              <text x={left - 6} y={y(v) + 4} textAnchor="end" fontSize="11" fill="currentColor">
                {format(v)}
              </text>
              <line x1={left} x2={width} y1={y(v)} y2={y(v)} stroke="currentColor" opacity=".14" />
            </g>
          ))}
          <line x1={left} x2={width} y1={y(0)} y2={y(0)} stroke="currentColor" opacity=".3" />
          {columns.map((s, j) => {
            const color = seriesColor(s),
              bw = (0.78 * band) / columns.length;
            let path = '',
              gap = true;
            const marks = keys.map((g, i) => {
              const r = cells.get(g)?.get(s);
              if (!r || r.value == null) {
                if (!connectMissing) gap = true;
                return null;
              }
              const top = y(Number(r.value)),
                title = (
                  <title>
                    {labelGroup(r.label)} · {labelSeries(r.series)} · {display(r.value)}
                  </title>
                );
              if (kind === 'chart')
                return (
                  <g key={i}
                    role={onPick ? "button" : undefined}
                    aria-pressed={onPick ? selected === g : undefined}
                    tabIndex={onPick ? 0 : undefined}
                    aria-label={labelGroup(r.label) + ' ' + labelSeries(r.series) + ' ' + display(r.value)}
                    onClick={onPick && (() => onPick(r))}
                    onKeyDown={(e) => {
                      if (onPick && (e.key === 'Enter' || e.key === ' ')) {
                        e.preventDefault();
                        onPick(r);
                      }
                    }}
                  >
                    {title}
                    <rect
                      x={left + i * band + 0.11 * band + j * bw}
                      y={Math.min(top, y(0))}
                      width={Math.max(1, bw - 1)}
                      height={Math.abs(top - y(0))}
                      fill={color}
                      stroke={selected === g ? 'currentColor' : undefined}
                      strokeWidth={selected === g ? 2 : undefined}
                    />
                    {top === y(0) && (
                      <rect x={left + i * band + 0.11 * band + j * bw} y={top - 4}
                        width={Math.max(1, bw - 1)} height="8" fill="transparent" />
                    )}
                  </g>
                );
              path += (gap ? 'M' : 'L') + x(i) + ' ' + top + ' ';
              gap = false;
              return (
                <circle key={i} cx={x(i)} cy={top} r="3" fill={color}>
                  {title}
                </circle>
              );
            });
            return (
              <g key={j}>
                {kind === 'line' && <path d={path} fill="none" stroke={color} strokeWidth="2" />}
                {marks}
              </g>
            );
          })}
          {keys.map((g, i) => ((!overview && !scale) || (overview && !scale && i % Math.max(1,Math.ceil(keys.length/5)) === 0) || i === 0 || i === keys.length - 1) && (
            <text key={i} x={x(i)} y="170" textAnchor="middle" fill="currentColor" fontSize="11">
              {scale ? labelGroup(groups.get(g)!) : labelGroup(groups.get(g)!).slice(0, 9)}
            </text>
          ))}
        </svg>
      </div>
      <details onToggle={e => setShowValues(e.currentTarget.open)}>
        <summary>查看各组数值</summary>
        {showValues && table()}
      </details>
    </div>
  );
}
