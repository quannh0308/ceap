import type { ApiClient } from '../api/client';
import { readData } from '../api/result';
import type { components } from '../api/schema';

export type MultipartUpload = components['schemas']['MultipartUpload'];

export const PART_WORKERS = 4;
export const PART_TRIES = 5;
const PARTS_PER_CALL = 100;
const URL_MARGIN_MS = 60_000;

export interface PartOptions {
  signal?: AbortSignal;
  onProgress?: (done: number, total: number) => void;
  put?: typeof fetch;
  sleep?: (ms: number) => Promise<void>;
  now?: () => number;
}

interface Run {
  api: ApiClient;
  id: string;
  version: number;
  up: MultipartUpload;
  file: Blob;
  opts: Required<Pick<PartOptions, 'put' | 'sleep' | 'now'>> & PartOptions;
  urls: Map<number, { url: string; expires: number }>;
  etags: Map<number, string>;
  signing: Promise<void> | null;
}

const wait = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

function isValid(run: Run, n: number, refused?: string): boolean {
  const u = run.urls.get(n);
  return u !== undefined && u.url !== refused && run.opts.now() + URL_MARGIN_MS < u.expires;
}

/** sign takes URLs for part n and the next missing parts that hold no valid URL, at most 100. */
async function sign(run: Run, n: number): Promise<void> {
  const batch = [n];
  for (let m = 1; m <= run.up.partCount && batch.length < PARTS_PER_CALL; m++) if (m !== n && !run.etags.has(m) && !isValid(run, m)) batch.push(m);
  batch.sort((a, b) => a - b);
  const signed = readData(await run.api.POST('/datasets/{id}/upload/parts', { params: { path: { id: run.id } }, body: { version: run.version, partNumbers: batch } }));
  const expires = Date.parse(signed.expiresAt);
  for (const u of signed.urls) run.urls.set(u.part, { url: u.url, expires });
}

/** readUrl shares one signing call between parallel parts and signs again when the URL is refused or about to expire. */
async function readUrl(run: Run, n: number, refused?: string): Promise<string> {
  while (run.signing && !isValid(run, n, refused)) await run.signing;
  if (!isValid(run, n, refused)) {
    run.signing = sign(run, n).finally(() => { run.signing = null; });
    await run.signing;
  }
  const got = run.urls.get(n);
  if (!got) throw new Error(`the API returned no URL for part ${n}`);
  return got.url;
}

/** tryPart puts one part once; it answers the ETag, or why the part failed and whether its URL was refused. */
async function tryPart(run: Run, n: number, url: string): Promise<{ etag?: string; why: string; refused: boolean }> {
  const start = (n - 1) * run.up.partSize;
  const body = run.file.slice(start, Math.min(start + run.up.partSize, run.up.size));
  try {
    const response = await run.opts.put(url, { method: 'PUT', body, signal: run.opts.signal });
    const etag = response.headers.get('ETag') ?? undefined;
    if (response.ok && etag) return { etag, why: '', refused: false };
    return { why: response.ok ? 'S3 sent no ETag' : `status ${response.status}`, refused: response.status === 403 };
  } catch (error) {
    if (run.opts.signal?.aborted) throw error;
    return { why: String(error), refused: false };
  }
}

async function putPart(run: Run, n: number): Promise<void> {
  let refused: string | undefined;
  let why = '';
  for (let attempt = 0; attempt < PART_TRIES; attempt++) {
    if (attempt > 0) await run.opts.sleep(500 * 2 ** (attempt - 1) * (1 + Math.random()));
    run.opts.signal?.throwIfAborted();
    const url = await readUrl(run, n, refused);
    const result = await tryPart(run, n, url);
    if (result.etag) {
      run.etags.set(n, result.etag);
      run.opts.onProgress?.(run.etags.size, run.up.partCount);
      return;
    }
    refused = result.refused ? url : undefined;
    why = result.why;
  }
  throw new Error(`part ${n} did not upload after ${PART_TRIES} tries: ${why}`);
}

/** uploadParts puts a file's parts 4 at a time from File.slice, retries each part 5 times, renews URLs that expire or are refused, then completes. */
export async function uploadParts(api: ApiClient, id: string, version: number, up: MultipartUpload, file: Blob, opts: PartOptions = {}): Promise<void> {
  const run: Run = { api, id, version, up, file, urls: new Map(), etags: new Map(), signing: null, opts: { put: (input, init) => fetch(input, init), sleep: wait, now: () => Date.now(), ...opts } };
  let next = 1;
  const worker = async () => { while (next <= up.partCount) await putPart(run, next++); };
  await Promise.all(Array.from({ length: Math.min(PART_WORKERS, up.partCount) }, worker));
  const parts = Array.from({ length: up.partCount }, (_, i) => ({ part: i + 1, etag: run.etags.get(i + 1) ?? '' }));
  readData(await api.POST('/datasets/{id}/upload/complete', { params: { path: { id } }, body: { version, parts } }));
}

export async function cancelUpload(api: ApiClient, id: string, version: number): Promise<void> {
  const result = await api.DELETE('/datasets/{id}/upload', { params: { path: { id }, query: { version } } });
  if (!result.response.ok) throw new Error(`cancel failed with ${result.response.status}`);
}
