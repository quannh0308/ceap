import { describe, expect, it } from 'vitest';
import { TEST_WORK_CASES, isTestWork } from './testWork';

describe('isTestWork', () => {
  it('reads every shared case the way the server does', () => {
    for (const c of TEST_WORK_CASES) expect(isTestWork(c.id, c.title), `${c.id} ${c.title}`).toBe(c.test);
  });
});
