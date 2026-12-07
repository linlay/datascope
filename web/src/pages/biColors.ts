export function seriesColor(index: number) {
  return `var(--bi-series-${(index % 8) + 1})`;
}
