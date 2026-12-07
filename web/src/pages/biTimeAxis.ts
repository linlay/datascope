// Interpret calendar buckets and timestamps without an offset in UTC so the
// geometry does not depend on the viewer's timezone or daylight-saving rules.
function isoTime(value: unknown): number {
  if (typeof value !== 'string') return NaN;
  const match = /^(\d{4})(?:-(\d{2})(?:-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?(Z|[+-]\d{2}:\d{2})?)?)?)?$/.exec(value);
  if (!match) return NaN;
  const [, year, month = '01', day = '01', hour = '00', minute = '00', second = '00', fraction = '', zone = 'Z'] = match;
  const date = year + '-' + month + '-' + day;
  const midnight = Date.parse(date + 'T00:00:00Z');
  if (!Number.isFinite(midnight) || new Date(midnight).toISOString().slice(0, 10) !== date || +hour > 23) return NaN;
  return Date.parse(date + 'T' + hour + ':' + minute + ':' + second + '.' + fraction.padEnd(3, '0').slice(0, 3) + zone);
}

export function timeAxis<T>(items: T[], label: (item: T) => unknown, descending = false) {
  const ticks = items.map(item => ({ item, time: isoTime(label(item)) }));
  if (!ticks.length || ticks.some(tick => !Number.isFinite(tick.time))) return undefined;
  ticks.sort((a, b) => descending ? b.time - a.time : a.time - b.time);
  const start = ticks[0].time;
  const span = ticks[ticks.length - 1].time - start;
  return {
    items: ticks.map(tick => tick.item),
    fractions: ticks.map(tick => span ? Math.abs((tick.time - start) / span) : 0.5),
  };
}

export const invalidTimeAxis = '连续时间轴需要有效的 ISO 日期。请检查空值和日期格式，或选择分类轴。';
