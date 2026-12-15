import { Link } from 'react-router-dom';
import { dateTime } from '../../lib/format';
import { Chip } from '../../ui/Chip';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useAudit, type AuditEntry } from './docQueries';

const ACTOR_WORDS: Record<string, string> = { ceap: 'CEAP', agent: 'Operations agent' };

function What({ e }: { e: AuditEntry }) {
  const text = (e.text ?? e.verb).replace(' (from before the audit trail)', '');
  return (
    <>
      {e.object.to ? <Link to={e.object.to}>{text}</Link> : text}
      {e.legacy && <> <Chip>from before the audit trail</Chip></>}
      {e.note && <span className="muted"> Note: {e.note}</span>}
    </>
  );
}

function describeWho(e: AuditEntry): string {
  return ACTOR_WORDS[e.actorKind ?? ''] ?? `Person ${e.actor.slice(0, 8)}`;
}

function Row({ e }: { e: AuditEntry }) {
  return (
    <tr>
      <td data-l="When">{dateTime(e.at)}</td>
      <td data-l="Who">{describeWho(e)}</td>
      <td data-l="What"><What e={e} /></td>
      <td data-l="Numbers shown">{e.pins.length === 0 ? 'none' : `${e.pins.length} pinned`}</td>
      <td data-l="What happened after">{e.happenedAfter?.text}</td>
    </tr>
  );
}

export function AuditPage() {
  const audit = useAudit();
  return (
    <div className="page">
      <PageHeader title="Audit trail" subtitle="Who decided what, with the numbers shown at that time, and what happened after. Nobody can edit or delete an entry; each one also has a locked copy." />
      {audit.isPending && <Skeleton label="Reading the audit trail" />}
      {audit.isError && <ErrorState error={audit.error} onRetry={() => void audit.refetch()} />}
      {audit.data && audit.data.items.length === 0 && <EmptyState title="No decision yet" text="Accept a proposal, start an action or share a memo; each decision lands here." />}
      {audit.data && audit.data.items.length > 0 && (
        <Card label="Audit entries">
          <table className="stack">
            <thead><tr><th>When</th><th>Who</th><th>What</th><th>Numbers shown</th><th>What happened after</th></tr></thead>
            <tbody>{audit.data.items.map((e) => <Row key={e.id} e={e} />)}</tbody>
          </table>
        </Card>
      )}
    </div>
  );
}
