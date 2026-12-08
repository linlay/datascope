export function seriesColor(key: unknown) {
  let index = 0;
  for (const ch of JSON.stringify(key) ?? "") index = (Math.imul(index, 31) + ch.charCodeAt(0)) >>> 0;
  return `var(--bi-series-${(index % 8) + 1})`;
}
