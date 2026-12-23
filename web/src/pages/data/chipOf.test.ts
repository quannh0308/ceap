import { describe, expect, it } from 'vitest';
import rows from '../../../../services/internal/models/modelrecipe/testdata/chips.json';
import { chipOf } from './recipeWords';

describe('chipOf', () => {
  it('reads the same verdict table as CEAP\'s own page check, and an unknown verdict reads Ran', () => {
    for (const r of rows) expect(chipOf(r.state, r.verdict || undefined).label).toBe(r.chip);
  });
});
