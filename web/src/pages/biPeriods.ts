import dayjs from 'dayjs';

export type DateRange = { start: string; end: string; monthToDate?: boolean };
const iso = 'YYYY-MM-DD';
export function defaultRange(preset?: string): DateRange {
  const today = dayjs();
  if (preset === 'monthToDate') return {start: today.startOf('month').format(iso), end: today.format(iso), monthToDate: true};
  return preset === 'last30'
    ? { start: today.subtract(29, 'day').format(iso), end: today.format(iso) }
    : { start: today.startOf('month').format(iso), end: today.endOf('month').format(iso) };
}
export function priorRange(range: DateRange, mode: string): DateRange {
  const start = dayjs(range.start),
    end = dayjs(range.end);
  const fullMonth = start.date() === 1 && end.isSame(start.endOf('month'), 'day');
  if (mode === 'year' && fullMonth && !range.monthToDate) {
    const month = start.subtract(1, 'year');
    return { start: month.format(iso), end: month.endOf('month').format(iso) };
  }
  if (mode === 'year')
    return { start: start.subtract(1, 'year').format(iso), end: end.subtract(1, 'year').format(iso) };
  if (range.monthToDate) return {start: start.subtract(1, 'month').format(iso), end: end.subtract(1, 'month').format(iso)};
  if (fullMonth) {
    const month = start.subtract(1, 'month');
    return { start: month.format(iso), end: month.endOf('month').format(iso) };
  }
  return {
    start: start.subtract(end.diff(start, 'day') + 1, 'day').format(iso),
    end: start.subtract(1, 'day').format(iso),
  };
}
