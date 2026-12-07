import assert from 'node:assert/strict';
import { test } from 'node:test';
import { timeAxis } from '../src/pages/biTimeAxis.ts';

const axis = values => timeAxis(values, v => v);

test('buckets and ISO timestamps sort by UTC time and preserve real intervals', () => {
  const months = axis(['2024-03', '2024-01', '2024-02']);
  assert.deepEqual(months.items, ['2024-01', '2024-02', '2024-03']);
  assert.deepEqual(months.fractions, [0, 31/60, 1]);
  assert.deepEqual(axis(['2023','2024','2025']).fractions, [0, 365/731, 1]);
  assert.deepEqual(axis(['2026-01-01T02:00:00+02:00', '2026-01-01 00:00:00']).fractions, [0.5, 0.5]);
  assert.deepEqual(axis(['2024-02-29']).fractions, [0.5]);
});
test('invalid date labels cannot be silently plotted as elapsed time', () => {
  for (const invalid of [null, 2026, '2025-02-29', '2026-13', '华东', '2026-01-01T24:00']) {
    assert.equal(axis(['2026-01-01', invalid]), undefined);
  }
});

test('descending time axes preserve elapsed distances from newest to oldest',()=>{
  const scale=timeAxis(['2026-01-02','2026-01-01','2026-01-10'],v=>v,true);
  assert.deepEqual(scale.items,['2026-01-10','2026-01-02','2026-01-01']);
  assert.deepEqual(scale.fractions,[0,8/9,1]);
});
