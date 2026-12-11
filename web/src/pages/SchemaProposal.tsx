import type { Schema } from './schemaForm';

const SOURCES: Record<string, string> = {
  llm: 'The language model proposed these roles from the column profile and 20 masked sample rows. Fix anything wrong, then confirm.',
  rules: 'Simple rules proposed these roles from the column profile; the language model gave no answer. Fix anything wrong, then confirm.',
  previous: 'These roles come from the confirmed schema of the previous version. Check them, then confirm.',
  user: 'You confirmed these roles. Change them and save again if they are wrong.',
};

export function describeSource(source: string | null): string {
  return SOURCES[source ?? 'rules'] ?? SOURCES.rules;
}

function joinNames(names: string[]): string {
  return names.length > 0 ? names.join(', ') : 'none';
}

export function SchemaProposal({ schema }: { schema: Schema }) {
  const key = schema.entityKey.length > 0 ? schema.entityKey : schema.suggestedKey;
  const notes = Object.entries(schema.meanings).filter(([, text]) => text !== '');
  return (
    <section aria-label="Proposal" className="card">
      <h2>Proposed roles</h2>
      <p>{describeSource(schema.source)}</p>
      <dl className="plain-list">
        <div><dt>Key</dt><dd>{joinNames(key)}</dd></div>
        <div><dt>Time column</dt><dd>{schema.timeColumn ?? 'none'}</dd></div>
        <div><dt>Personal data</dt><dd>{joinNames(schema.piiColumns)}</dd></div>
      </dl>
      {notes.length > 0 && (
        <ul aria-label="Column notes" className="plain-list">
          {notes.map(([column, text]) => <li key={column}><strong>{column}</strong>: {text}</li>)}
        </ul>
      )}
      {schema.reasons.length > 0 && (
        <ul aria-label="Reasons" className="plain-list">
          {schema.reasons.map((r) => <li key={r}>{r}</li>)}
        </ul>
      )}
    </section>
  );
}
