import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Fold } from '../../ui/Surfaces';

type BusinessAction = components['schemas']['BusinessAction'];
type PeakPushPlan = components['schemas']['PeakPushPlan'];
type MerchantWarning = components['schemas']['MerchantWarning'];
type ActionAccept = components['schemas']['ActionAccept'];

/** TRIP_CLOCK names the clock of the trip hours: TLC pickup times are New York local time, stored without a zone, so they format as UTC to keep the stored hour. */
export const TRIP_CLOCK = 'New York time';

const HOUR = new Intl.DateTimeFormat('en-US', { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'UTC' });
const TIME = new Intl.DateTimeFormat('en-US', { hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'UTC' });

function hourWords(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : HOUR.format(d);
}

function timeWords(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : TIME.format(d);
}

/** describeAudience says the forecast rides a peak push covers; the taxi data has no rider id, so never people. */
export function describeAudience(p: PeakPushPlan): string {
  const a = p.audience;
  return `${count(Math.round(a.rides))} ${a.label} (80% bounds summed: ${count(Math.round(a.low))} to ${count(Math.round(a.high))}).`;
}

/** PeakDetail shows a peak push: its zone-hours by name, the send times, the held-out zones and how it is read. */
export function PeakDetail({ plan }: { plan: PeakPushPlan }) {
  const held = [...new Set(plan.slots.map((s) => s.heldName || 'a paired zone'))];
  return (
    <div className="model-plan peak-plan">
      {plan.label && <Chip tone="warning">{plan.label.charAt(0).toUpperCase() + plan.label.slice(1)}</Chip>}
      <p>Audience: {describeAudience(plan)}</p>
      <p>Each push goes out {plan.leadMinutes} minutes before its hour, through your app's own push route. CEAP holds no device token.</p>
      <table className="peak-slots">
        <caption>{plan.slots.length} peak zone-hours from the forecast</caption>
        <thead><tr><th scope="col">Zone</th><th scope="col">Peak hour ({TRIP_CLOCK})</th><th scope="col">Push at ({TRIP_CLOCK})</th><th scope="col">Rides expected</th><th scope="col">Held out</th></tr></thead>
        <tbody>
          {plan.slots.map((s) => (
            <tr key={`${s.zone}-${s.at}`}>
              <td>{s.name}</td><td>{hourWords(s.at)}</td><td>{timeWords(s.sendAt)}</td><td>{count(Math.round(s.rides))}</td><td>{s.heldName}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="muted">No push goes to {held.join(', ')}: each is the held-out twin of a pushed zone.</p>
      <Fold title="The text, the fee rule and how CEAP reads it">
        <p>Text: {plan.slots[0]?.text}{plan.slots[0]?.feeLine ? ` ${plan.slots[0].feeLine}` : ''}</p>
        <p>{plan.feePolicy ? 'A fee line shows only where your fee policy covers the zone and hour.' : 'No fee is named: no fee policy is set.'}</p>
        <p>{plan.measure}</p>
        <p>{plan.waits}</p>
        <p>{plan.stop}</p>
      </Fold>
    </div>
  );
}

/** WarningDetail shows a merchant warning: the merchant type, its fraud share, the cards as a count and the holdout. */
export function WarningDetail({ plan }: { plan: MerchantWarning }) {
  return (
    <div className="model-plan warning-plan">
      {plan.label && <Chip tone="warning">{plan.label}</Chip>}
      <p>
        {plan.share.toFixed(2)}% of {count(plan.rows)} payments at {plan.type} were fraud, {plan.times.toFixed(1)}x the overall {plan.overall.toFixed(2)}%.
      </p>
      <p>Audience: {count(plan.cards)} cards used there in the last 30 days of data; {Math.round(plan.holdout * 100)}% are held out at random and get no warning.</p>
      <p>The issuer's own system sends it. The warning never says a card is stolen.</p>
      <Fold title="The text and how CEAP reads it">
        <p>Text: {plan.message}</p>
        <p>{plan.measure}</p>
        {plan.synthetic && <p className="muted">{plan.synthetic}</p>}
      </Fold>
    </div>
  );
}

function useAccept(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (planId: string) => readData(await api.POST('/families/{id}/actions/{planId}/accept', { params: { path: { id, planId } } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['data-proposals', id] }),
  });
}

function Accepted({ accept }: { accept: ActionAccept }) {
  const when = accept.acceptedAt ? ` on ${dateTime(accept.acceptedAt)}` : '';
  return (
    <p className="accepted" role="status">
      <Chip tone="success">Accepted</Chip> by {accept.acceptedBy ?? 'a person'}{when}.{' '}
      {accept.program && <>It is program <Link to={`/programs/${accept.program}`}>{accept.program}</Link>. </>}
      Nothing is sent until a person approves a run and a route is set.
    </p>
  );
}

/** AcceptPlan is the only way a model-driven plan leaves CEAP: a person with the approve right accepts it. */
export function AcceptPlan({ id, action, accept }: { id: string; action: BusinessAction; accept: ActionAccept }) {
  const run = useAccept(id);
  if (accept.acceptedBy || accept.program) return <Accepted accept={accept} />;
  if (!accept.can) return <p className="warning-text">Cannot be accepted: {accept.reason}</p>;
  return (
    <div className="accept-plan">
      <Button variant="filled" disabled={run.isPending} onClick={() => run.mutate(action.id)}>Accept</Button>
      <span className="muted"> Nothing is sent before you accept.</span>
      {run.data && <p role="status">{run.data.text}</p>}
      {run.isError && <p role="alert">The plan was not accepted: {String(run.error)}</p>}
    </div>
  );
}

/** ModelPlan shows the model-driven plan behind an action and its Accept. */
export function ModelPlan({ id, action }: { id: string; action: BusinessAction }) {
  if (!action.peak && !action.warning) return null;
  return (
    <>
      {action.peak && <PeakDetail plan={action.peak} />}
      {action.warning && <WarningDetail plan={action.warning} />}
      {action.accept && <AcceptPlan id={id} action={action} accept={action.accept} />}
    </>
  );
}
