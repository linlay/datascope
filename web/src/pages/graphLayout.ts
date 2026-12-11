import type { TableSchema } from '../api';

export type Layout = Record<string, { x: number; y: number }>;

export const graphLayoutKey = (userID: number, databaseID: string) =>
  'datascope:relationship-layout:' + userID + ':' + databaseID;

export function readGraphLayout(key: string, tables: TableSchema[]): Layout | undefined {
  try {
    const data: unknown = JSON.parse(localStorage.getItem(key) || 'null');
    if (data && typeof data === 'object' && !Array.isArray(data))
      return Object.fromEntries(
        Object.entries(data).filter(
          ([name, p]) =>
            tables.some((t) => t.name === name) && p && Number.isFinite(p.x) && Number.isFinite(p.y),
        ),
      );
  } catch {
    /* A blocked or obsolete local layout does not affect configuration. */
  }
  return undefined;
}
