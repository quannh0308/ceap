import type { ApiClient } from '../api/client';
import { cancelUpload, uploadParts, type MultipartUpload } from './multipart';

const up: MultipartUpload = { uploadId: 'up', key: 'uploads/big/2/big.csv', size: 250, partSize: 100, partCount: 3 };
const file = new Blob(['a'.repeat(100), 'b'.repeat(100), 'c'.repeat(50)]);

function fakeApi(expiresAt = '2026-12-17T07:00:00Z') {
  const signed: number[][] = [];
  const completed: { part: number; etag: string }[][] = [];
  const deleted: unknown[] = [];
  let calls = 0;
  const api = {
    POST: async (path: string, init: { body: { partNumbers?: number[]; parts?: { part: number; etag: string }[] } }) => {
      if (path.endsWith('/parts')) {
        calls++;
        signed.push(init.body.partNumbers ?? []);
        const urls = (init.body.partNumbers ?? []).map((part) => ({ part, url: `https://s3/part?n=${part}&sig=${calls}` }));
        return { data: { urls, expiresAt }, response: new Response(null, { status: 200 }) };
      }
      completed.push(init.body.parts ?? []);
      return { data: { id: 'big', version: 2, status: 'PENDING_UPLOAD' }, response: new Response(null, { status: 202 }) };
    },
    DELETE: async (_path: string, init: unknown) => { deleted.push(init); return { response: new Response(null, { status: 204 }) }; },
  } as unknown as ApiClient;
  return { api, signed, completed, deleted };
}

function fakeS3(fail: Record<number, number[]> = {}) {
  const bodies = new Map<number, string>();
  const tries = new Map<number, string[]>();
  let inFlight = 0;
  let peak = 0;
  const put = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const n = Number(new URL(String(input)).searchParams.get('n'));
    tries.set(n, [...(tries.get(n) ?? []), String(input)]);
    inFlight++;
    peak = Math.max(peak, inFlight);
    const text = await (init?.body as Blob).text();
    await new Promise((r) => setTimeout(r, 1));
    inFlight--;
    const status = fail[n]?.shift();
    if (status) return new Response('no', { status });
    bodies.set(n, text);
    return new Response(null, { status: 200, headers: { ETag: `"e${n}"` } });
  }) as typeof fetch;
  return { put, bodies, tries, peak: () => peak };
}

const now = () => Date.parse('2026-12-17T06:00:00Z');
const sleep = async () => {};

test('puts each part from File.slice, at most 4 at a time, and completes with parts 1 to n', async () => {
  const { api, signed, completed } = fakeApi();
  const s3 = fakeS3();
  const progress: number[] = [];
  await uploadParts(api, 'big', 2, up, file, { put: s3.put, sleep, now, onProgress: (done) => progress.push(done) });
  expect([1, 2, 3].map((n) => s3.bodies.get(n)?.length)).toEqual([100, 100, 50]);
  expect(s3.bodies.get(3)).toBe('c'.repeat(50));
  expect(s3.peak()).toBeLessThanOrEqual(4);
  expect(signed).toEqual([[1, 2, 3]]);
  expect(completed[0]).toEqual([{ part: 1, etag: '"e1"' }, { part: 2, etag: '"e2"' }, { part: 3, etag: '"e3"' }]);
  expect(progress).toEqual([1, 2, 3]);
});

test('retries a failed part, renews a refused URL, and gives up after 5 tries', async () => {
  const { api, signed, completed } = fakeApi();
  const s3 = fakeS3({ 2: [500], 3: [403] });
  await uploadParts(api, 'big', 2, up, file, { put: s3.put, sleep, now });
  expect(s3.tries.get(2)).toHaveLength(2);
  expect(s3.tries.get(3)?.[0]).not.toBe(s3.tries.get(3)?.[1]);
  expect(signed).toEqual([[1, 2, 3], [3]]);
  expect(completed).toHaveLength(1);
  const failing = fakeApi();
  await expect(uploadParts(failing.api, 'big', 2, up, file, { put: fakeS3({ 1: [500, 500, 500, 500, 500] }).put, sleep, now })).rejects.toThrow('part 1 did not upload after 5 tries: status 500');
  expect(failing.completed).toHaveLength(0);
});

test('signs again when the URLs are about to expire', async () => {
  const { api, signed } = fakeApi('2026-12-17T06:00:30Z');
  await uploadParts(api, 'big', 2, up, file, { put: fakeS3().put, sleep, now });
  expect(signed.length).toBeGreaterThan(1);
});

test('stops at once when cancelled, and cancel deletes the upload', async () => {
  const { api, completed, deleted } = fakeApi();
  const stop = new AbortController();
  stop.abort();
  await expect(uploadParts(api, 'big', 2, up, file, { put: fakeS3().put, sleep, now, signal: stop.signal })).rejects.toThrow();
  expect(completed).toHaveLength(0);
  await cancelUpload(api, 'big', 2);
  expect(deleted).toEqual([{ params: { path: { id: 'big' }, query: { version: 2 } } }]);
});
