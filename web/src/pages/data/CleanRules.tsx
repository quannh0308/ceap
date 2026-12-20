import type { components } from '../../api/schema';
import { count, percent } from '../../lib/format';
import { Card } from '../../ui/Surfaces';
import { useDataHome } from './homeQueries';
import { useStory } from './StoryCard';
import { columnName, plainWords } from '../../lib/plainWords';
import { readableName } from '../../lib/words';

type Rule = components['schemas']['CleanRule'];

const KIND_WORDS: Record<string, string> = {
  error: 'Impossible value',
  reversal: 'Reversal, not an error',
  drop: 'Left out of the story',
  refund: 'Likely refund or reversal, not an error',
};

export function monthWords(months: string[] | undefined): string {
  if (!months || months.length === 0) return '';
  return ` Most in ${months.slice(0, 4).join(', ')}${months.length > 4 ? ` and ${months.length - 4} more months` : ''}.`;
}

/** exampleColumns puts the columns the rule reads first, then the rest, at most 6. */
export function exampleColumns(rule: Rule, row: Record<string, string>): string[] {
  const named = [...rule.sql.matchAll(/"([^"]+)"/g)].map((m) => m[1]).filter((c) => c in row);
  return [...new Set([...named, ...Object.keys(row)])].slice(0, 6);
}

function Examples({ rule }: { rule: Rule }) {
  const rows = rule.examples ?? [];
  if (rows.length === 0) return rule.examplesNote ? <p className="muted">{rule.examplesNote}</p> : null;
  const cols = exampleColumns(rule, rows[0]);
  return (
    <details className="story-sql">
      <summary>{rows.length === 1 ? 'One example row' : `${rows.length} example rows`}</summary>
      <div className="table-scroll">
        <table className="data-table compact">
          <caption className="visually-hidden">Example rows of {rule.name}</caption>
          <thead><tr>{cols.map((c) => <th key={c} scope="col">{c}</th>)}</tr></thead>
          <tbody>{rows.map((r, i) => <tr key={i}>{cols.map((c) => <td key={c}>{r[c]}</td>)}</tr>)}</tbody>
        </table>
      </div>
    </details>
  );
}

export function CleanRules({ id }: { id: string }) {
  const story = useStory(id).data;
  const rules = (story?.rules ?? []).filter((r) => r.count > 0);
  if (!story || story.status !== 'built') return null;
  return (
    <Card title="Clean rules" label="Clean rules">
      <p className="muted">CEAP tests every number against plain bounds before it tells the story. Each rule below is stored as data and kept out of every query CEAP writes.</p>
      {rules.length === 0 ? <p>No row breaks a clean rule.</p> : (
        <ul className="plain-list issue-list">
          {rules.map((r) => (
            <li key={r.name} className="quality-issue">
              <div className="issue-row"><strong>{r.name}</strong><span className="muted">{KIND_WORDS[r.kind] ?? r.kind}</span></div>
              <p className="muted">{count(r.count)} rows ({percent(r.share)}).{monthWords(r.months)}</p>
              <details className="story-sql"><summary>Rule</summary><pre>{r.sql}</pre></details>
              <Examples rule={r} />
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

export function Outliers({ id }: { id: string }) {
  const outliers = useDataHome(id).data?.outliers ?? [];
  if (outliers.length === 0) return null;
  return (
    <Card title="Extreme values" label="Extreme values">
      <p className="muted">These values are far from the rest. CEAP treats them as data to check, not as findings.</p>
      <ul className="plain-list outlier-list">{outliers.map((o) => <li key={o.question}>{plainWords(o.finding)}</li>)}</ul>
    </Card>
  );
}

/** FieldStarts lists each field start and empty pattern the source explains, with the rows it covers. */
export function FieldStarts({ id, dataset }: { id: string; dataset?: string }) {
  const story = useStory(id).data;
  const starts = (story?.starts ?? []).filter((s) => !dataset || s.dataset === dataset);
  if (starts.length === 0) return null;
  return (
    <Card title="Fields that start later" label="Field starts">
      <p className="muted">The source did not record these values. CEAP asks nobody to fill the rows they cover.</p>
      <ul className="plain-list start-list">
        {starts.map((s) => <li key={`${s.column}:${s.kind}:${s.value ?? ''}`}><strong>{columnName(s.column) || readableName(s.column)}</strong>: {plainWords(s.text)}</li>)}
      </ul>
    </Card>
  );
}
