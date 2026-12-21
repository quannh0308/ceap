import { useParams } from 'react-router-dom';
import { count, percent } from '../../lib/format';
import { LinkButton } from '../../ui/Button';
import { Card, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useOpenSource } from '../work/SourcePanel';
import { ActionStart } from './ActionStart';
import { useActions, useCustomers, type DatasetCustomers, type SuggestedAction } from './homeQueries';
import { describeState, NotReady } from './NotReady';

export function listCustomerNumbers(c: DatasetCustomers): { label: string; value: string }[] {
  const rows = [
    { label: 'People', value: count(c.people) },
    { label: 'Came back', value: count(c.repeat) },
    c.active90 !== undefined && { label: 'Active in 90 days', value: count(c.active90) },
    c.active180 !== undefined && { label: 'Active in 180 days', value: count(c.active180) },
    c.maxOrders !== undefined && { label: 'Most orders by one person', value: count(c.maxOrders) },
    c.topRegion && { label: 'Top region', value: `${c.topRegion.label} (${percent(c.topRegion.share)})` },
    c.contactable !== undefined && { label: c.contactable === 0 ? 'Can be contacted (no email or phone column yet)' : 'Can be contacted', value: count(c.contactable) },
  ];
  return rows.filter((r): r is { label: string; value: string } => Boolean(r));
}

function SourceValue({ text, label, pin }: { text: string; label: string; pin?: string }) {
  const open = useOpenSource();
  if (!pin) return <>{text}</>;
  return <button type="button" className="pin-value" onClick={() => open(pin)} aria-label={`${text} ${label}: show the source`}>{text}</button>;
}

function OneQueryNote({ pin }: { pin?: string }) {
  return pin ? <p className="muted">One query counts every number on this page. Click a number to see it.</p> : null;
}

function CustomerNumbers({ data }: { data: DatasetCustomers }) {
  const pin = data.pins?.people;
  return (
    <>
      <ul className="headlines" aria-label="Customer numbers">
        {listCustomerNumbers(data).map((n) => <li key={n.label} className="headline"><span className="headline-value"><SourceValue text={n.value} label={n.label} pin={pin} /></span><span className="headline-label">{n.label}</span></li>)}
      </ul>
      <OneQueryNote pin={pin} />
    </>
  );
}

function SegmentBar({ segments }: { segments: DatasetCustomers['segments'] }) {
  return (
    <div className="segment-bar" aria-hidden="true">
      {segments.map((s, i) => <i key={s.segment} className={`segment-${i % 5}`} style={{ flexGrow: Math.max(s.share, 0.01) }} />)}
    </div>
  );
}

function Segments({ id, data, actions }: { id: string; data: DatasetCustomers; actions: SuggestedAction[] }) {
  return (
    <Card title="Value segments" variant="elevated">
      <p className="muted" title="Recency, frequency and spend: each person gets a score from 1 to 5 on each">Grouped by when people last bought, how often they buy and how much they spend.</p>
      <SegmentBar segments={data.segments} />
      <ul className="segment-list">
        {data.segments.map((s, i) => {
          const action = actions.find((a) => a.id === s.actionId);
          return (
            <li key={s.segment}>
              <span className={`segment-dot segment-${i % 5}`} aria-hidden="true" />
              <strong>{s.label}</strong>
              <span className="muted">{count(s.people)} people, {percent(s.share)}</span>
              {action && <ActionStart datasetId={id} action={action} />}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

export function Customers() {
  const { id = '' } = useParams();
  const customers = useCustomers(id);
  const actions = useActions(id).data?.actions ?? [];
  if (customers.isPending) return <Skeleton label="Loading customers" />;
  if (customers.isError) return <NotReady what="The customer view" error={customers.error} onRetry={() => void customers.refetch()} />;
  const data = customers.data;
  if (data.state !== 'ready') return <NotReady what="The customer view" reason={describeState(data.state, data.reason)} />;
  return (
    <div className="data-page">
      <PageHeader title="Customers" subtitle="Counts and shares only. No personal values are shown." />
      <CustomerNumbers data={data} />
      {data.segments.length > 0 && <Segments id={id} data={data} actions={actions} />}
      <LinkButton to={`/data/${id}/actions`} variant="outlined">See all actions</LinkButton>
    </div>
  );
}
