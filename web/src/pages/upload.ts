import type { ApiClient } from '../api/client';
import { readData } from '../api/result';
import { uploadParts, type PartOptions } from '../lib/multipart';

export function detectFormat(fileName: string): 'csv' | 'parquet' | null {
  const lower = fileName.toLowerCase();
  if (lower.endsWith('.csv')) return 'csv';
  if (lower.endsWith('.parquet')) return 'parquet';
  return null;
}

export interface UploadHooks extends PartOptions {
  onStart?: (version: number, inParts: boolean) => void;
}

/** registerAndUpload posts a file up to 1 GiB in one form and puts a larger one in parts. */
export async function registerAndUpload(api: ApiClient, id: string, file: File, hooks: UploadHooks = {}): Promise<number> {
  const format = detectFormat(file.name);
  if (!format) throw new Error('Choose a .csv or .parquet file');
  const size = file.size > 0 ? { size: file.size } : {};
  const registered = readData(await api.POST('/datasets', { body: { id, format, fileName: file.name, ...size } }));
  hooks.onStart?.(registered.version, registered.multipart !== undefined);
  if (registered.multipart) await uploadParts(api, id, registered.version, registered.multipart, file, hooks);
  else await postForm(registered.upload, file);
  return registered.version;
}

async function postForm(upload: { url: string; fields: Record<string, string> } | undefined, file: File): Promise<void> {
  if (!upload) throw new Error('the API returned no upload');
  const form = new FormData();
  for (const [key, value] of Object.entries(upload.fields)) form.append(key, value);
  form.append('file', file);
  const response = await fetch(upload.url, { method: 'POST', body: form });
  if (!response.ok) throw new Error(`upload failed with ${response.status}`);
}
