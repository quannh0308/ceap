import { describeProduct } from './Products';
import type { ProductRow } from './homeQueries';

const row: ProductRow = {
  product: '422879e10f46682990de24d770e7f83d', category: 'ferramentas_jardim', units: 484, revenue: 26577.22, reviews: 353, score: 4.12,
  completeness: 1, flags: [], photos: 2, buyers: 349, orders: 352, noReviewBuyers: 1,
} as ProductRow;

test('a product row tells products of one category apart by price, photos and a short id', () => {
  expect(describeProduct(row)).toBe('$55 each \u00b7 2 photos \u00b7 \u2026e7f83d');
  expect(describeProduct({ ...row, photos: 1, revenue: undefined })).toBe('1 photo \u00b7 \u2026e7f83d');
  expect(describeProduct({ ...row, photos: undefined, units: 0 })).toBe('\u2026e7f83d');
});
