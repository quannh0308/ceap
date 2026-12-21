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

test('a shop with no reviews and no catalog shows the item name, a real price and only the columns its data has', async () => {
  const { fitShop, nameProduct, unitPrice } = await import('./Products');
  const retail = {
    id: 'online_retail_full', state: 'ready', total: 2, limit: 50, offset: 0,
    filters: [{ filter: 'all', count: 2 }, { filter: 'no_review', count: 0 }, { filter: 'low_score', count: 0 }, { filter: 'few_photos', count: 0 }, { filter: 'incomplete', count: 0 }],
    rows: [
      { product: '85123A', name: 'WHITE HANGING HEART T-LIGHT HOLDER', units: 96066, revenue: 253720.02, reviews: 0, completeness: 1, flags: [], buyers: 1494, orders: 5507, noReviewBuyers: 1494 },
      { product: '84077', units: 108545, revenue: 24898.22, reviews: 0, completeness: 1, flags: [], buyers: 482, orders: 1032, noReviewBuyers: 482 },
    ],
  } as never;
  const fit = fitShop(retail);
  expect(fit).toEqual({ reviews: false, catalog: false });
  expect(nameProduct((retail as { rows: ProductRow[] }).rows[0], fit)).toBe('White hanging heart t-light holder');
  expect(nameProduct((retail as { rows: ProductRow[] }).rows[1], fit)).toBe('Item 84077');
  expect(unitPrice(24898.22 / 108545)).toBe('$0.23');
  expect(unitPrice(55.4)).toBe('$55');
  expect(fitShop({ ...(retail as object), filters: [{ filter: 'no_review', count: 3 }], rows: [] } as never)).toEqual({ reviews: true, catalog: false });
  const { hasGaps } = await import('./Products');
  const rows = (retail as { rows: ProductRow[] }).rows;
  expect(hasGaps(rows)).toBe(false);
  expect(hasGaps([{ ...rows[0], flags: ['no_review'] }])).toBe(true);
});
