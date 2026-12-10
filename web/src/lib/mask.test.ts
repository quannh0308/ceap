import fc from 'fast-check';
import { MASK, maskPiiCells } from './mask';

test('masks only the PII columns', () => {
  const rows = [{ email: 'a@example.com', city: 'Lyon', n: 3 }];
  expect(maskPiiCells(rows, ['email'])).toEqual([{ email: MASK, city: 'Lyon', n: 3 }]);
});

test('no original value of a PII column survives', () => {
  const row = fc.dictionary(fc.string({ minLength: 1, maxLength: 5 }), fc.oneof(fc.string(), fc.integer(), fc.constant(null)));
  fc.assert(
    fc.property(fc.array(row), fc.array(fc.string({ minLength: 1, maxLength: 5 })), (rows, pii) => {
      const masked = maskPiiCells(rows, pii);
      masked.forEach((r) => pii.forEach((col) => expect(col in r ? r[col] : MASK).toBe(MASK)));
    }),
  );
});
