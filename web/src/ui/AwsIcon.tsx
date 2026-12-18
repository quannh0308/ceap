import { useState } from 'react';

/** ICON_FILES names the AWS Architecture Icons the build script copies into /aws-icons; the repo holds none of them. */
export const ICON_FILES: Record<string, string> = {
  users: 'users', document: 'doc', chart: 'metrics', gear: 'gear', search: 'search', chat: 'chat',
  s3tables: 's3tables', athena: 'athena', glue: 'glue', stepfunctions: 'sfn', lambda: 'lambda', eventbridge: 'rule', scheduler: 'scheduler',
  run_status: 'user',
};

const GLYPHS: Record<string, string> = {
  users: '👥', document: '▤', chart: '▦', gear: '⚙', search: '⌕', chat: '✉', s3tables: '▤', athena: '▦', glue: '⚙', stepfunctions: '⇶',
  lambda: 'λ', eventbridge: '⚡', scheduler: '⏲', run_status: '☺',
};

export function iconUrl(name: string): string | undefined {
  const file = ICON_FILES[name];
  return file ? `/aws-icons/${file}.svg` : undefined;
}

export function AwsIcon({ name }: { name: string }) {
  const [failed, setFailed] = useState(false);
  const url = iconUrl(name);
  if (!url || failed) return <span className="cd-glyph">{GLYPHS[name] ?? '•'}</span>;
  return <img src={url} alt="" width={32} height={32} onError={() => setFailed(true)} />;
}
