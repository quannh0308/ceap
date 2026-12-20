import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { count } from '../../lib/format';
import { plainWords } from '../../lib/plainWords';
import { familyName } from '../../lib/words';
import { Button } from '../../ui/Button';
import { Card } from '../../ui/Surfaces';
import type { DataHome } from './homeQueries';

type Reading = NonNullable<DataHome['readings']>[number];

const MONTH = new Intl.DateTimeFormat('en-US', { month: 'short', year: 'numeric', timeZone: 'UTC' });

function month(isoDay: string): string {
  return MONTH.format(new Date(`${isoDay.slice(0, 10)}T00:00:00Z`));
}

export function nameField(dataset: string, column: string): string {
  const words = plainWords(column);
  return `${words.charAt(0).toUpperCase()}${words.slice(1)} in ${familyName(dataset)}`;
}

const STATE_WORDS: Record<string, string> = {
  confirmed: 'You confirmed it: empty means none, so it is not a gap.',
  rejected: 'You said it is a gap, so it stays in the issue list.',
};

/** meansNone is true for a reading that keeps the column out of the gaps: confirmed, or proposed and backed by its name. */
export function meansNone(r: Reading): boolean {
  return r.state === 'confirmed' || (r.state === 'proposed' && Boolean(r.named));
}

function ReadingRow({ id, reading }: { id: string; reading: Reading }) {
  const api = useApi();
  const queries = useQueryClient();
  const answer = useMutation({
    mutationFn: async (meaning: 'none' | 'gap') => readData(await api.PUT('/families/{id}/readings', {
      params: { path: { id } }, body: { dataset: reading.dataset, column: reading.column, meaning },
    })),
    onSuccess: async () => { await queries.invalidateQueries({ queryKey: ['data-home'] }); await queries.invalidateQueries({ queryKey: ['data-actions'] }); },
  });
  return (
    <li className="health-row">
      <p className="health-sentence">{nameField(reading.dataset, reading.column)}: {count(reading.empty)} empty. {reading.reason}.</p>
      <p className="muted">{STATE_WORDS[reading.state] ?? (meansNone(reading) ? 'CEAP reads empty as none until you say otherwise.' : 'It stays a gap until you confirm.')}</p>
      <div className="issue-row">
        <Button variant="outlined" disabled={answer.isPending || reading.state === 'confirmed'} onClick={() => answer.mutate('none')}>Empty means none</Button>
        <Button variant="text" disabled={answer.isPending || reading.state === 'rejected'} onClick={() => answer.mutate('gap')}>It is a gap</Button>
      </div>
    </li>
  );
}

export function Readings({ home }: { home: DataHome }) {
  const readings = home.readings ?? [];
  const absent = home.notCollected ?? [];
  if (readings.length === 0 && absent.length === 0) return null;
  return (
    <Card title="Empty, but not a gap">
      <ul className="plain-list health-list" aria-label="Empty but not a gap">
        {absent.map((a) => (
          <li key={`${a.dataset}:${a.column}`} className="health-row">
            <p className="health-sentence">{a.since
              ? `${nameField(a.dataset, a.column)}: not collected before ${month(a.since)} (about ${count(a.rowsBefore ?? 0)} rows are dated before it, an estimate from the sample).`
              : `${nameField(a.dataset, a.column)}: not collected in this data (${count(a.filled)} of ${count(a.rows)} rows have a value).`}</p>
          </li>
        ))}
        {readings.map((r) => <ReadingRow key={`${r.dataset}:${r.column}`} id={home.id} reading={r} />)}
      </ul>
    </Card>
  );
}
