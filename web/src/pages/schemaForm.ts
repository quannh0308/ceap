import type { components } from '../api/schema';

export type ColumnProfile = components['schemas']['ColumnProfile'];
export type Schema = components['schemas']['Schema'];
export type Dataset = components['schemas']['Dataset'];

export interface SchemaDraft {
  entityKey: string[];
  timeColumn: string;
  piiColumns: string[];
  meanings: Record<string, string>;
}

export function draftFromSchema(schema: Schema): SchemaDraft {
  const key = schema.entityKey.length > 0 ? schema.entityKey : schema.suggestedKey;
  return { entityKey: key, timeColumn: schema.timeColumn ?? '', piiColumns: schema.piiColumns, meanings: schema.meanings };
}

export function toggleName(names: string[], name: string, on: boolean): string[] {
  const rest = names.filter((n) => n !== name);
  return on ? [...rest, name] : rest;
}

export function buildProfileRows(columns: ColumnProfile[]) {
  const pick = (label: string, read: (c: ColumnProfile) => string | number | null) => ({
    stat: label,
    ...Object.fromEntries(columns.map((c) => [c.name, read(c)])),
  });
  return {
    shape: [pick('type', (c) => c.type), pick('nulls', (c) => c.nullCount), pick('distinct', (c) => c.distinctCount)],
    values: [
      pick('min', (c) => c.min),
      pick('max', (c) => c.max),
      pick('top value', (c) => c.topValues?.[0]?.value ?? null),
    ],
  };
}
