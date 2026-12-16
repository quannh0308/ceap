import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { dateTime } from '../../lib/format';
import { useUnit } from '../../lib/unit';
import { Chip } from '../../ui/Chip';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { InputPin } from './SourcePanel';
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
  return ACTOR_WORDS[e.actorKind ?? ''] ?? e.actorName ?? `Person ${e.actor.slice(0, 8)}`;
}

function Shown({ e }: { e: AuditEntry }) {
  const [open, setOpen] = useState(false);
  if (e.pins.length === 0) return <>none</>;
  return (
    <>
      <button type="button" className="text-link" aria-expanded={open} onClick={() => setOpen((o) => !o)}>{e.pins.length} pinned</button>
      {open && <ul className="plain-list audit-pins">{e.pins.map((id) => <li key={id}><InputPin id={id} /></li>)}</ul>}
    </>
  );
}

function Row({ e }: { e: AuditEntry }) {
  return (
    <tr id={e.id}>
      <td data-l="When">{dateTime(e.at)}</td>
      <td data-l="Who">{describeWho(e)}</td>
      <td data-l="Unit">{(e.unitPath ?? [e.unit]).join(' › ')}</td>
      <td data-l="What"><What e={e} /></td>
      <td data-l="Numbers shown"><Shown e={e} /></td>
      <td data-l="What happened after">{e.happenedAfter?.text}</td>
    </tr>
  );
}

export function AuditPage() {
  const audit = useAudit(useUnit());
  const { hash } = useLocation();
  useEffect(() => {
    if (audit.data && hash) document.getElementById(hash.slice(1))?.scrollIntoView({ block: 'center' });
  }, [audit.data, hash]);
  return (
    <div className="page">
      <PageHeader title="Audit trail" subtitle="Who decided what, with the numbers shown at that time, and what happened after. Each entry names the unit that owned its object at that time. The unit picker keeps the unit and every unit below it. Nobody can edit or delete an entry; each one also has a locked copy." />
      {audit.isPending && <Skeleton label="Reading the audit trail" />}
      {audit.isError && <ErrorState error={audit.error} onRetry={() => void audit.refetch()} />}
      {audit.data && audit.data.items.length === 0 && <EmptyState title="No decision yet" text="Accept a proposal, start an action or share a memo; each decision lands here." />}
      {audit.data && audit.data.items.length > 0 && (
        <Card label="Audit entries">
          <table className="stack audit-table">
            <thead><tr><th>When</th><th>Who</th><th>Unit</th><th>What</th><th>Numbers shown</th><th>What happened after</th></tr></thead>
            <tbody>{audit.data.items.map((e) => <Row key={e.id} e={e} />)}</tbody>
          </table>
        </Card>
      )}
    </div>
  );
}
