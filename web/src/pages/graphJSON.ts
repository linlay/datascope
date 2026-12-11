import { cardinalityLabels, type Relationship, type TableSchema } from '../api';
import type { Layout } from './graphLayout';
import type { Translate } from '../ui/preferences';

export const graphJSONExample = {
  relationships: [{
    id: 'orders_customer', name: 'Order customer', from: 'orders', to: 'customers',
    pairs: [{ from: 'customer_id', to: 'id' }], cardinality: 'many_to_one', enabled: true,
  }],
  layout: { orders: { x: 32, y: 56 }, customers: { x: 392, y: 56 } },
};

function record(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

export function parseGraphJSON(text: string, tables: TableSchema[], t: Translate) {
  const fence = text.trim().match(/^```(?:json)?\s*\n([\s\S]*?)\n```$/i);
  const input: unknown = JSON.parse(fence ? fence[1] : text);
  function invalid(path: string): never {
    throw new Error(t('请检查 JSON 字段 {path}', { path }));
  }
  function checkKeys(item: Record<string, unknown>, keys: string[], path: string) {
    for (const key of Object.keys(item)) if (!keys.includes(key)) invalid(path + '.' + key);
  }
  if (!record(input)) invalid('$');
  checkKeys(input, ['relationships', 'layout'], '$');
  if (!Array.isArray(input.relationships) || !input.relationships.length) invalid('relationships');
  const columns = new Map(tables.map(table => [table.name, new Set(table.columns.map(c => c.name))]));
  const ids = new Set<string>();
  const relationships = input.relationships.map((r: unknown, index: number): Relationship => {
    const path = 'relationships[' + index + ']';
    if (!record(r)) invalid(path);
    checkKeys(r, ['id','name','reverse_name','from','to','pairs','cardinality','enabled','foreign_key'], path);
    if (typeof r.id !== 'string' || !/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(r.id) || ids.has(r.id)) invalid(path + '.id');
    ids.add(r.id);
    if (typeof r.name !== 'string' || !r.name.trim()) invalid(path + '.name');
    if (typeof r.from !== 'string' || !columns.has(r.from)) invalid(path + '.from');
    if (typeof r.to !== 'string' || !columns.has(r.to)) invalid(path + '.to');
    const left = columns.get(r.from)!, right = columns.get(r.to)!;
    if (!Array.isArray(r.pairs) || !r.pairs.length) invalid(path + '.pairs');
    const usedLeft = new Set<string>(), usedRight = new Set<string>();
    const pairs = r.pairs.map((pair: unknown, i: number) => {
      const key = path + '.pairs[' + i + ']';
      if (!record(pair)) invalid(key);
      checkKeys(pair, ['from','to'], key);
      if (typeof pair.from !== 'string' || !left.has(pair.from) || usedLeft.has(pair.from)) invalid(key + '.from');
      if (typeof pair.to !== 'string' || !right.has(pair.to) || usedRight.has(pair.to)) invalid(key + '.to');
      usedLeft.add(pair.from);
      usedRight.add(pair.to);
      return { from: pair.from, to: pair.to };
    });
    const cardinality = r.cardinality === undefined ? 'unknown' : r.cardinality;
    if (typeof cardinality !== 'string' || !Object.prototype.hasOwnProperty.call(cardinalityLabels, cardinality)) invalid(path + '.cardinality');
    if (r.enabled !== undefined && typeof r.enabled !== 'boolean') invalid(path + '.enabled');
    if (r.reverse_name !== undefined && typeof r.reverse_name !== 'string') invalid(path + '.reverse_name');
    if (r.foreign_key !== undefined && typeof r.foreign_key !== 'string') invalid(path + '.foreign_key');
    return { id: r.id, name: r.name, from: r.from, to: r.to, pairs, cardinality: cardinality as Relationship['cardinality'],
      enabled: r.enabled ?? true, reverse_name: r.reverse_name, foreign_key: r.foreign_key };
  });
  let layout: Layout | undefined;
  if (input.layout !== undefined) {
    if (!record(input.layout)) invalid('layout');
    layout = Object.fromEntries(Object.entries(input.layout).map(([table, p]) => {
      const path = 'layout.' + table;
      if (!columns.has(table) || !record(p)) invalid(path);
      checkKeys(p, ['x','y'], path);
      if (typeof p.x !== 'number' || !Number.isFinite(p.x) || p.x < 0) invalid(path + '.x');
      if (typeof p.y !== 'number' || !Number.isFinite(p.y) || p.y < 0) invalid(path + '.y');
      return [table, {x:p.x, y:p.y}];
    }));
  }
  return { relationships, layout };
}
