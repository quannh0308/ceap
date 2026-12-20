import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Card, Fold } from '../../ui/Surfaces';
import { TRIP_CLOCK } from './ModelPlans';

type Replay = components['schemas']['PeakReplay'];

const HOUR = new Intl.DateTimeFormat('en-US', { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'UTC' });
const DEFAULT_ORIGIN = '2016-11-30';

function hourWords(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : HOUR.format(d);
}

/** replayStatus says where a replay stands in one line. */
export function replayStatus(r: Replay): string {
  switch (r.state) {
    case 'forecasting': return `The forecast from ${r.origin} is running. Open this page again in a few minutes and finish the replay.`;
    case 'failed': return `The replay forecast did not run: ${r.reason ?? 'no reason was kept'}.`;
    case 'no_peaks': return `The replay forecast marks no peak in a zone that has a matched pair, so there is no plan.`;
    case 'sent': return r.text ?? '';
    default: return 'No replay yet. A replay forecasts from a past day and reads the days after it as what happened.';
  }
}

function Slots({ r }: { r: Replay }) {
  const slots = r.slots ?? [];
  if (slots.length === 0) return null;
  return (
    <table className="peak-slots replay-slots">
      <caption>{slots.length} pushed zone-hours, forecast and what happened</caption>
      <thead><tr><th scope="col">Zone</th><th scope="col">Hour ({TRIP_CLOCK})</th><th scope="col">Forecast</th><th scope="col">Happened</th><th scope="col">Held out</th><th scope="col">Its forecast</th><th scope="col">Happened</th></tr></thead>
      <tbody>
        {slots.map((s) => (
          <tr key={`${s.zone}-${s.at}`}>
            <td>{s.name}</td><td>{hourWords(s.at)}</td><td>{count(Math.round(s.forecast))}</td><td>{count(s.actual)}</td>
            <td>{s.heldName}</td><td>{count(Math.round(s.heldForecast))}</td><td>{count(s.heldActual)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** PeakReplayCard shows the peak push replay of a trip family, labelled "replay, not a test", and starts or finishes it. */
export function PeakReplayCard({ id, engineer }: { id: string; engineer: boolean }) {
  const api = useApi();
  const client = useQueryClient();
  const q = useQuery({ queryKey: ['peak-replay', id], queryFn: async () => readData(await api.GET('/families/{id}/peak-replay', { params: { path: { id } } })) });
  const run = useMutation({
    mutationFn: async (day: string) => readData(await api.POST('/families/{id}/peak-replay', { params: { path: { id } }, body: { origin: day } })),
    onSuccess: (r) => client.setQueryData(['peak-replay', id], r),
  });
  const r = q.data;
  if (!r) return null;
  const label = r.label.charAt(0).toUpperCase() + r.label.slice(1);
  return (
    <Card title={<>Peak push replay <Chip tone="warning">{label}</Chip></>} label="Peak push replay">
      <p role="status">{replayStatus(r)}</p>
      <Slots r={r} />
      <Sent r={r} />
      <ReplayActions r={r} pending={run.isPending} onRun={(day) => run.mutate(day)} />
      {run.isError && <p role="alert">The replay did not move: {String(run.error)}</p>}
      {engineer && <Queries r={r} />}
    </Card>
  );
}

function Sent({ r }: { r: Replay }) {
  if (r.state !== 'sent') return null;
  return <p className="muted">The plan went only to the test topic {r.topic} at {r.sentAt ? dateTime(r.sentAt) : ''} (message {r.messageId}). No rider got a push.</p>;
}

function ReplayActions({ r, pending, onRun }: { r: Replay; pending: boolean; onRun: (day: string) => void }) {
  const [origin, setOrigin] = useState(DEFAULT_ORIGIN);
  if (r.state === 'forecasting') return <Button variant="tonal" disabled={pending} onClick={() => onRun(r.origin ?? origin)}>Finish the replay</Button>;
  if (r.state !== 'none' && r.state !== 'failed') return null;
  return (
    <Fold title="Replay a past month">
      <label>Forecast from the end of <input type="date" value={origin} onChange={(e) => setOrigin(e.target.value)} aria-label="Last day the forecast may read" /></label>{' '}
      <Button variant="tonal" disabled={pending} onClick={() => onRun(origin)}>Start the replay</Button>
    </Fold>
  );
}

function Queries({ r }: { r: Replay }) {
  if (!r.sql) return null;
  return (
    <Fold title="The queries that read it">
      <pre className="sql">{r.sql}</pre>
      {r.afterSql && <pre className="sql">{r.afterSql}</pre>}
    </Fold>
  );
}
