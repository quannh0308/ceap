import type { ApiClient } from '../api/client';
import { readData } from '../api/result';

export function detectFormat(fileName: string): 'csv' | 'parquet' | null {
  const lower = fileName.toLowerCase();
  if (lower.endsWith('.csv')) return 'csv';
  if (lower.endsWith('.parquet')) return 'parquet';
  return null;
}

export async function registerAndUpload(api: ApiClient, id: string, file: File): Promise<number> {
  const format = detectFormat(file.name);
  if (!format) throw new Error('Choose a .csv or .parquet file');
  const registered = readData(await api.POST('/datasets', { body: { id, format, fileName: file.name } }));
  const form = new FormData();
  for (const [key, value] of Object.entries(registered.upload.fields)) form.append(key, value);
  form.append('file', file);
  const response = await fetch(registered.upload.url, { method: 'POST', body: form });
  if (!response.ok) throw new Error(`upload failed with ${response.status}`);
  return registered.version;
}
