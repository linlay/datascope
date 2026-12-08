import { test } from 'node:test';
import assert from 'node:assert/strict';
import { priorRange } from '../src/pages/biPeriods.ts';

test('whole calendar months compare to the entire reference month, including leap days', () => {
  const feb = { start: '2025-02-01', end: '2025-02-28' };
  assert.deepEqual(priorRange(feb, 'year'), { start: '2024-02-01', end: '2024-02-29' });
  assert.deepEqual(priorRange({ start: '2024-03-01', end: '2024-03-31' }, 'previous'), { start: '2024-02-01', end: '2024-02-29' });
});
test('custom periods compare to the immediately preceding inclusive range', () => {
  assert.deepEqual(priorRange({ start: '2026-01-01', end: '2026-01-03' }, 'previous'), { start: '2025-12-29', end: '2025-12-31' });
});

test('month to date compares to the same days in the prior month', () => {
  assert.deepEqual(priorRange({start:'2026-12-01',end:'2026-12-08',monthToDate:true},'previous'),
    {start:'2026-11-01',end:'2026-11-08'});
  assert.deepEqual(priorRange({start:'2024-03-01',end:'2024-03-30',monthToDate:true},'previous'),
    {start:'2024-02-01',end:'2024-02-29'});
  assert.deepEqual(priorRange({start:'2025-02-01',end:'2025-02-28',monthToDate:true},'previous'),
    {start:'2025-01-01',end:'2025-01-28'});
});
